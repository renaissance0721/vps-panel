package proxy

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	relaystore "github.com/renaissance0721/vps-panel/panel/internal/relay"
)

func (s *Service) ListClients(ctx context.Context, proxyID int64) ([]Client, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM proxies JOIN servers ON servers.id = proxies.server_id
		 WHERE proxies.id = ? AND servers.archived_at IS NULL`, proxyID,
	).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("read proxy for client list: %w", err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT clients.id, clients.proxy_id, clients.name, clients.credential_json,
		 clients.client_udp443, clients.enabled, clients.expires_at, clients.traffic_limit_bytes,
		 clients.assigned_user_id, assigned_user.username, clients.billing_period_months,
		 clients.traffic_reset_mode, clients.traffic_reset_weekday,
		 clients.traffic_reset_day, clients.traffic_reset_time,
		 clients.effective_enabled_snapshot,
		 EXISTS(SELECT 1 FROM subscriber_clients WHERE client_id = clients.id),
		 clients.created_at, clients.updated_at,
		 proxies.name, proxies.server_id, servers.name, proxies.entry_host_mode, proxies.entry_host,
		 proxies.protocol, proxies.kernel, proxies.config_json,
		 (SELECT MIN(port) FROM client_relay_ports WHERE client_id = clients.id),
		 (SELECT MAX(port) FROM client_relay_ports WHERE client_id = clients.id),
		 (SELECT COUNT(*) FROM client_relay_ports WHERE client_id = clients.id),
		 metrics.xray_uplink_bytes, metrics.xray_downlink_bytes,
		 metrics.cycle_uplink_bytes, metrics.cycle_downlink_bytes,
		 metrics.cycle_started_at, metrics.last_activity_at, metrics.updated_at
		 FROM clients JOIN proxies ON proxies.id = clients.proxy_id
		 JOIN servers ON servers.id = proxies.server_id
		 LEFT JOIN users AS assigned_user ON assigned_user.id = clients.assigned_user_id
		 LEFT JOIN client_metrics AS metrics ON metrics.client_id = clients.id
		 WHERE clients.proxy_id = ? ORDER BY clients.created_at, clients.id`, proxyID,
	)
	if err != nil {
		return nil, fmt.Errorf("list clients: %w", err)
	}
	defer rows.Close()
	values := make([]Client, 0)
	for rows.Next() {
		value, err := scanClient(rows)
		if err != nil {
			return nil, fmt.Errorf("scan client: %w", err)
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Service) CreateClient(ctx context.Context, proxyID int64, input ClientCreateInput) (Client, Mutation, error) {
	name, err := validateName(input.Name)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	traffic, err := normalizeClientTrafficConfig(input.Traffic)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	now := s.now().UTC().Truncate(time.Second)
	expiresAt := normalizeClientExpiration(input.ExpiresAt)
	effectiveEnabled := Client{Enabled: input.Enabled, ExpiresAt: expiresAt}.LifecycleAt(now).EffectiveEnabled
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("begin client creation: %w", err)
	}
	defer tx.Rollback()
	proxyValue, config, err := getProxyForMutation(ctx, tx, proxyID)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	if proxyValue.Protocol == ProtocolShadowsocks && input.ClientUDP443 {
		return Client{}, Mutation{}, ErrShadowsocksClientUDP443
	}
	if proxyValue.Protocol == ProtocolHysteria2 && (input.ClientUDP443 || traffic.LimitBytes != nil || traffic.ResetMode != TrafficResetNever) {
		return Client{}, Mutation{}, ErrInvalidHysteria2
	}
	credential, err := newCredentialForProxy(proxyValue.Protocol, config)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	if input.Password != nil {
		if proxyValue.Protocol != ProtocolHysteria2 {
			return Client{}, Mutation{}, ErrInvalidHysteria2
		}
		if err := validateHysteriaPassword(ctx, tx, proxyID, 0, *input.Password); err != nil {
			return Client{}, Mutation{}, err
		}
		credential.Password = *input.Password
	}
	credentialJSON, err := json.Marshal(credential)
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("encode client credential: %w", err)
	}
	result, err := tx.ExecContext(ctx,
		`INSERT INTO clients
		 (proxy_id, name, credential_json, client_udp443, enabled, expires_at, traffic_limit_bytes,
		  traffic_reset_mode, traffic_reset_weekday, traffic_reset_day, traffic_reset_time,
		  effective_enabled_snapshot, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		proxyID, name, string(credentialJSON), input.ClientUDP443, input.Enabled,
		nullableTime(expiresAt),
		nullableTrafficLimit(traffic.LimitBytes), traffic.ResetMode, traffic.Weekday, traffic.Day,
		traffic.ResetTime, effectiveEnabled, now.Unix(), now.Unix(),
	)
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("create client: %w", err)
	}
	clientID, err := result.LastInsertId()
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("read client id: %w", err)
	}
	version, err := bumpVersion(ctx, tx, proxyValue.ServerID, now)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	if err := tx.Commit(); err != nil {
		return Client{}, Mutation{}, fmt.Errorf("commit client creation: %w", err)
	}
	value, err := s.GetClient(ctx, clientID)
	return value, Mutation{ServerID: proxyValue.ServerID, Version: version}, err
}

func (s *Service) CreateAssignedClient(ctx context.Context, input AssignedClientCreateInput) (Client, Mutation, error) {
	return s.createAssignedClient(ctx, input, "", 0)
}

// CreateCarpoolNode 在同一事务内创建节点入口，并在需要时创建客户端凭据。
// 已有多个客户端时，按 ID 确定性地选择一个复用。
func (s *Service) CreateCarpoolNode(ctx context.Context, input AssignedClientCreateInput, sourceType string, sourceID int64) (Client, Mutation, error) {
	if (sourceType != "proxy" && sourceType != "relay") || sourceID <= 0 {
		return Client{}, Mutation{}, ErrNotFound
	}
	return s.createAssignedClient(ctx, input, sourceType, sourceID)
}

func (s *Service) createAssignedClient(ctx context.Context, input AssignedClientCreateInput, sourceType string, sourceID int64) (Client, Mutation, error) {
	if err := validateClientRelayPortCount(input.UserRelayPortCount); err != nil {
		return Client{}, Mutation{}, err
	}
	name, err := validateName(input.Name)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	traffic, err := normalizeClientTrafficConfig(input.Traffic)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	now := s.now().UTC().Truncate(time.Second)
	expiresAt := normalizeClientExpiration(input.ExpiresAt)
	effectiveEnabled := Client{Enabled: input.Enabled, ExpiresAt: expiresAt}.LifecycleAt(now).EffectiveEnabled
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("begin assigned client creation: %w", err)
	}
	defer tx.Rollback()
	if err := validateClientAssignment(ctx, tx, &input.UserID, input.BillingPeriodMonths); err != nil {
		return Client{}, Mutation{}, err
	}
	proxyValue, config, err := getProxyForMutation(ctx, tx, input.ProxyID)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	if err := RequireAdminCreatedProxy(ctx, tx, input.ProxyID); err != nil {
		return Client{}, Mutation{}, err
	}
	if sourceType != "" {
		if sourceType == "proxy" && sourceID != input.ProxyID {
			return Client{}, Mutation{}, ErrNotFound
		}
		if sourceType == "relay" {
			r, err := relaystore.NewService(s.db).GetTx(ctx, tx, sourceID)
			if err != nil || !relaystore.CarpoolAvailable(r, input.ProxyID, proxyValue.Protocol) {
				if err != nil && !errors.Is(err, relaystore.ErrNotFound) {
					return Client{}, Mutation{}, err
				}
				return Client{}, Mutation{}, ErrNotFound
			}
		}
		var duplicate int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM carpool_node_assignments WHERE user_id = ? AND source_type = ? AND source_id = ?`, input.UserID, sourceType, sourceID).Scan(&duplicate)
		if err == nil {
			return Client{}, Mutation{}, ErrAssignedClientExists
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Client{}, Mutation{}, err
		}
	}
	var existingID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM clients WHERE proxy_id = ? AND assigned_user_id = ? ORDER BY id LIMIT 1`, input.ProxyID, input.UserID).Scan(&existingID)
	if err == nil {
		if sourceType == "" {
			return Client{}, Mutation{}, ErrAssignedClientExists
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO carpool_node_assignments (user_id, client_id, source_type, source_id, created_at) VALUES (?, ?, ?, ?, ?)`, input.UserID, existingID, sourceType, sourceID, now.Unix()); err != nil {
			return Client{}, Mutation{}, err
		}
		if err := tx.Commit(); err != nil {
			return Client{}, Mutation{}, err
		}
		value, err := s.GetClient(ctx, existingID)
		return value, Mutation{}, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Client{}, Mutation{}, fmt.Errorf("check assigned client duplicate: %w", err)
	}
	if proxyValue.Protocol == ProtocolShadowsocks && input.ClientUDP443 {
		return Client{}, Mutation{}, ErrShadowsocksClientUDP443
	}
	if proxyValue.Protocol == ProtocolHysteria2 && (input.ClientUDP443 || traffic.LimitBytes != nil || traffic.ResetMode != TrafficResetNever) {
		return Client{}, Mutation{}, ErrInvalidHysteria2
	}
	credential, err := newCredentialForProxy(proxyValue.Protocol, config)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	credentialJSON, err := json.Marshal(credential)
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("encode assigned client credential: %w", err)
	}
	result, err := tx.ExecContext(ctx,
		`INSERT INTO clients
		 (proxy_id, assigned_user_id, name, credential_json, client_udp443, enabled, expires_at,
		  traffic_limit_bytes, billing_period_months, traffic_reset_mode, traffic_reset_weekday,
		  traffic_reset_day, traffic_reset_time, effective_enabled_snapshot, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.ProxyID, input.UserID, name, string(credentialJSON), input.ClientUDP443, input.Enabled,
		nullableTime(expiresAt), nullableTrafficLimit(traffic.LimitBytes), nullableInt(input.BillingPeriodMonths),
		traffic.ResetMode, traffic.Weekday, traffic.Day, traffic.ResetTime, effectiveEnabled, now.Unix(), now.Unix(),
	)
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("create assigned client: %w", err)
	}
	clientID, err := result.LastInsertId()
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("read assigned client id: %w", err)
	}
	if sourceType != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO carpool_node_assignments (user_id, client_id, source_type, source_id, created_at) VALUES (?, ?, ?, ?, ?)`, input.UserID, clientID, sourceType, sourceID, now.Unix()); err != nil {
			return Client{}, Mutation{}, err
		}
	}
	if err := reserveClientRelayPorts(ctx, tx, clientID, proxyValue.ServerID, input.UserRelayPortCount, now); err != nil {
		return Client{}, Mutation{}, err
	}
	version, err := bumpVersion(ctx, tx, proxyValue.ServerID, now)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	if err := tx.Commit(); err != nil {
		return Client{}, Mutation{}, fmt.Errorf("commit assigned client creation: %w", err)
	}
	value, err := s.GetClient(ctx, clientID)
	return value, Mutation{ServerID: proxyValue.ServerID, Version: version}, err
}

func (s *Service) GetClient(ctx context.Context, id int64) (Client, error) {
	value, err := scanClient(s.db.QueryRowContext(ctx,
		`SELECT clients.id, clients.proxy_id, clients.name, clients.credential_json,
		 clients.client_udp443, clients.enabled, clients.expires_at, clients.traffic_limit_bytes,
		 clients.assigned_user_id, assigned_user.username, clients.billing_period_months,
		 clients.traffic_reset_mode, clients.traffic_reset_weekday,
		 clients.traffic_reset_day, clients.traffic_reset_time,
		 clients.effective_enabled_snapshot,
		 EXISTS(SELECT 1 FROM subscriber_clients WHERE client_id = clients.id),
		 clients.created_at, clients.updated_at,
		 proxies.name, proxies.server_id, servers.name, proxies.entry_host_mode, proxies.entry_host,
		 proxies.protocol, proxies.kernel, proxies.config_json,
		 (SELECT MIN(port) FROM client_relay_ports WHERE client_id = clients.id),
		 (SELECT MAX(port) FROM client_relay_ports WHERE client_id = clients.id),
		 (SELECT COUNT(*) FROM client_relay_ports WHERE client_id = clients.id),
		 metrics.xray_uplink_bytes, metrics.xray_downlink_bytes,
		 metrics.cycle_uplink_bytes, metrics.cycle_downlink_bytes,
		 metrics.cycle_started_at, metrics.last_activity_at, metrics.updated_at
		 FROM clients
		 JOIN proxies ON proxies.id = clients.proxy_id
		 JOIN servers ON servers.id = proxies.server_id
		 LEFT JOIN users AS assigned_user ON assigned_user.id = clients.assigned_user_id
		 LEFT JOIN client_metrics AS metrics ON metrics.client_id = clients.id
		 WHERE clients.id = ? AND servers.archived_at IS NULL`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Client{}, ErrClientNotFound
	}
	if err != nil {
		return Client{}, fmt.Errorf("get client: %w", err)
	}
	return value, nil
}

func (s *Service) ListAssignedClients(ctx context.Context, userID int64) ([]Client, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT clients.id, clients.proxy_id, clients.name, clients.credential_json,
		 clients.client_udp443, clients.enabled, clients.expires_at, clients.traffic_limit_bytes,
		 clients.assigned_user_id, assigned_user.username, clients.billing_period_months,
		 clients.traffic_reset_mode, clients.traffic_reset_weekday,
		 clients.traffic_reset_day, clients.traffic_reset_time,
		 clients.effective_enabled_snapshot,
		 EXISTS(SELECT 1 FROM subscriber_clients WHERE client_id = clients.id),
		 clients.created_at, clients.updated_at,
		 proxies.name, proxies.server_id, servers.name, proxies.entry_host_mode, proxies.entry_host,
		 proxies.protocol, proxies.kernel, proxies.config_json,
		 (SELECT MIN(port) FROM client_relay_ports WHERE client_id = clients.id),
		 (SELECT MAX(port) FROM client_relay_ports WHERE client_id = clients.id),
		 (SELECT COUNT(*) FROM client_relay_ports WHERE client_id = clients.id),
		 metrics.xray_uplink_bytes, metrics.xray_downlink_bytes,
		 metrics.cycle_uplink_bytes, metrics.cycle_downlink_bytes,
		 metrics.cycle_started_at, metrics.last_activity_at, metrics.updated_at
		 FROM clients
		 JOIN proxies ON proxies.id = clients.proxy_id
		 JOIN servers ON servers.id = proxies.server_id
		 LEFT JOIN users AS assigned_user ON assigned_user.id = clients.assigned_user_id
		 LEFT JOIN client_metrics AS metrics ON metrics.client_id = clients.id
		 WHERE clients.assigned_user_id = ? AND servers.archived_at IS NULL
		 ORDER BY clients.created_at, clients.id`, userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list assigned clients: %w", err)
	}
	defer rows.Close()
	values := make([]Client, 0)
	for rows.Next() {
		value, err := scanClient(rows)
		if err != nil {
			return nil, fmt.Errorf("scan assigned client: %w", err)
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Service) GetAssignedClient(ctx context.Context, userID, clientID int64) (Client, error) {
	value, err := s.GetClient(ctx, clientID)
	if err != nil {
		return Client{}, err
	}
	if value.AssignedUserID == nil || *value.AssignedUserID != userID {
		return Client{}, ErrClientNotFound
	}
	return value, nil
}

func (s *Service) AssignClient(ctx context.Context, id int64, userID *int64, billingPeriodMonths *int) (Client, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Client{}, fmt.Errorf("begin client assignment: %w", err)
	}
	defer tx.Rollback()
	var proxyID int64
	var currentUserID sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT proxy_id, assigned_user_id FROM clients WHERE id = ?`, id).Scan(&proxyID, &currentUserID); errors.Is(err, sql.ErrNoRows) {
		return Client{}, ErrClientNotFound
	} else if err != nil {
		return Client{}, fmt.Errorf("find client for assignment: %w", err)
	}
	if err := validateClientAssignment(ctx, tx, userID, billingPeriodMonths); err != nil {
		return Client{}, err
	}
	if userID != nil && (!currentUserID.Valid || currentUserID.Int64 != *userID) {
		if err := RequireAdminCreatedProxy(ctx, tx, proxyID); err != nil {
			return Client{}, err
		}
	}
	if managed, err := subscriptionManagedClient(ctx, tx, id); err != nil {
		return Client{}, err
	} else if managed {
		return Client{}, ErrSubscriptionManagedClient
	}
	now := s.now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(ctx,
		`UPDATE clients SET assigned_user_id = ?, billing_period_months = ?, updated_at = ? WHERE id = ?`,
		nullableID(userID), nullableInt(billingPeriodMonths), now.Unix(), id,
	); err != nil {
		return Client{}, fmt.Errorf("assign client: %w", err)
	}
	assignmentChanged := (currentUserID.Valid && (userID == nil || currentUserID.Int64 != *userID)) ||
		(!currentUserID.Valid && userID != nil)
	if assignmentChanged {
		if _, err := tx.ExecContext(ctx, `DELETE FROM carpool_node_assignments WHERE client_id = ?`, id); err != nil {
			return Client{}, fmt.Errorf("remove previous carpool node assignments: %w", err)
		}
		if userID != nil {
			// 保留历史重复客户端；直连节点与迁移及新分配流程一样选择最小 ID。
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO carpool_node_assignments
				(user_id, client_id, source_type, source_id, created_at)
				SELECT ?, MIN(id), 'proxy', ?, ? FROM clients
				WHERE assigned_user_id = ? AND proxy_id = ? HAVING COUNT(*) > 0`,
				*userID, proxyID, now.Unix(), *userID, proxyID); err != nil {
				return Client{}, fmt.Errorf("create direct carpool node assignment: %w", err)
			}
		}
	}
	if userID == nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM client_relay_ports WHERE client_id = ?`, id); err != nil {
			return Client{}, fmt.Errorf("release unassigned client relay ports: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Client{}, fmt.Errorf("commit client assignment: %w", err)
	}
	return s.GetClient(ctx, id)
}

func (s *Service) ValidateClientAssignment(ctx context.Context, userID *int64, billingPeriodMonths *int) error {
	return validateClientAssignment(ctx, s.db, userID, billingPeriodMonths)
}

func validateClientAssignment(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID *int64, billingPeriodMonths *int) error {
	if billingPeriodMonths != nil && *billingPeriodMonths != 1 && *billingPeriodMonths != 3 &&
		*billingPeriodMonths != 6 && *billingPeriodMonths != 12 {
		return ErrInvalidBillingPeriod
	}
	if userID == nil {
		return nil
	}
	var role string
	err := query.QueryRowContext(ctx, `SELECT role FROM users WHERE id = ?`, *userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAssignmentUserNotFound
	}
	if err != nil {
		return fmt.Errorf("find assignment user: %w", err)
	}
	if role != "carpool" {
		return ErrInvalidAssignmentRole
	}
	return nil
}

func (s *Service) UpdateClient(ctx context.Context, id int64, input ClientUpdateInput) (Client, Mutation, error) {
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Client{}, Mutation{}, fmt.Errorf("begin client update: %w", err)
	}
	defer tx.Rollback()
	value, serverID, err := getClientForMutation(ctx, tx, id)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	if value.SubscriptionManaged {
		return Client{}, Mutation{}, ErrSubscriptionManagedClient
	}
	if input.Password != nil {
		if value.Protocol != ProtocolHysteria2 {
			return Client{}, Mutation{}, ErrInvalidHysteria2
		}
		if err := validateHysteriaPassword(ctx, tx, value.ProxyID, id, *input.Password); err != nil {
			return Client{}, Mutation{}, err
		}
		encoded, err := json.Marshal(storedCredential{Password: *input.Password})
		if err != nil {
			return Client{}, Mutation{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE clients SET credential_json = ? WHERE id = ?`, string(encoded), id); err != nil {
			return Client{}, Mutation{}, fmt.Errorf("update client credential: %w", err)
		}
		value.Password = *input.Password
	}
	if input.Name != nil {
		value.Name, err = validateName(*input.Name)
		if err != nil {
			return Client{}, Mutation{}, err
		}
	}
	if input.ClientUDP443 != nil {
		if value.Protocol == ProtocolShadowsocks && *input.ClientUDP443 {
			return Client{}, Mutation{}, ErrShadowsocksClientUDP443
		}
		if value.Protocol == ProtocolHysteria2 && *input.ClientUDP443 {
			return Client{}, Mutation{}, ErrInvalidHysteria2
		}
		value.ClientUDP443 = *input.ClientUDP443
	}
	if input.Enabled != nil {
		value.Enabled = *input.Enabled
	}
	if input.ExpiresAtSet {
		value.ExpiresAt = normalizeClientExpiration(input.ExpiresAt)
	}
	if input.Traffic != nil {
		traffic, normalizeErr := normalizeClientTrafficConfig(*input.Traffic)
		if normalizeErr != nil {
			return Client{}, Mutation{}, normalizeErr
		}
		if value.Protocol == ProtocolHysteria2 && (traffic.LimitBytes != nil || traffic.ResetMode != TrafficResetNever) {
			return Client{}, Mutation{}, ErrInvalidHysteria2
		}
		value.TrafficLimitBytes = traffic.LimitBytes
		value.TrafficResetMode = traffic.ResetMode
		value.TrafficResetWeekday = traffic.Weekday
		value.TrafficResetDay = traffic.Day
		value.TrafficResetTime = traffic.ResetTime
	}
	effectiveEnabled := value.LifecycleAt(now).EffectiveEnabled
	if _, err := tx.ExecContext(ctx,
		`UPDATE clients SET name = ?, client_udp443 = ?, enabled = ?, expires_at = ?, traffic_limit_bytes = ?,
		 traffic_reset_mode = ?, traffic_reset_weekday = ?, traffic_reset_day = ?,
		 traffic_reset_time = ?, effective_enabled_snapshot = ?, updated_at = ? WHERE id = ?`,
		value.Name, value.ClientUDP443, value.Enabled, nullableTime(value.ExpiresAt), nullableTrafficLimit(value.TrafficLimitBytes),
		value.TrafficResetMode, value.TrafficResetWeekday, value.TrafficResetDay,
		value.TrafficResetTime, effectiveEnabled, now.Unix(), id,
	); err != nil {
		return Client{}, Mutation{}, fmt.Errorf("update client: %w", err)
	}
	version, err := bumpVersion(ctx, tx, serverID, now)
	if err != nil {
		return Client{}, Mutation{}, err
	}
	if err := tx.Commit(); err != nil {
		return Client{}, Mutation{}, fmt.Errorf("commit client update: %w", err)
	}
	updated, err := s.GetClient(ctx, id)
	return updated, Mutation{ServerID: serverID, Version: version}, err
}

func validateHysteriaPassword(ctx context.Context, tx *sql.Tx, proxyID, exceptID int64, password string) error {
	if strings.TrimSpace(password) == "" || len(password) > 256 || strings.ContainsAny(password, "\x00\r\n") {
		return ErrInvalidHysteria2
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM clients WHERE proxy_id = ? AND id != ? AND json_extract(credential_json, '$.password') = ?)`, proxyID, exceptID, password).Scan(&exists); err != nil {
		return fmt.Errorf("check client credential: %w", err)
	}
	if exists {
		return ErrInvalidHysteria2
	}
	return nil
}

func (s *Service) DeleteClient(ctx context.Context, id int64) (Mutation, error) {
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Mutation{}, fmt.Errorf("begin client deletion: %w", err)
	}
	defer tx.Rollback()
	_, serverID, err := getClientForMutation(ctx, tx, id)
	if err != nil {
		return Mutation{}, err
	}
	if managed, err := subscriptionManagedClient(ctx, tx, id); err != nil {
		return Mutation{}, err
	} else if managed {
		return Mutation{}, ErrSubscriptionManagedClient
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM clients WHERE id = ?`, id); err != nil {
		return Mutation{}, fmt.Errorf("delete client: %w", err)
	}
	version, err := bumpVersion(ctx, tx, serverID, now)
	if err != nil {
		return Mutation{}, err
	}
	if err := tx.Commit(); err != nil {
		return Mutation{}, fmt.Errorf("commit client deletion: %w", err)
	}
	return Mutation{ServerID: serverID, Version: version}, nil
}

func newVLESSCredential() (storedCredential, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return storedCredential{}, fmt.Errorf("generate client UUID: %w", err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(value)
	return storedCredential{UUID: encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32]}, nil
}

func newCredentialForProxy(protocol string, config storedConfig) (storedCredential, error) {
	switch protocol {
	case ProtocolVLESS:
		return newVLESSCredential()
	case ProtocolShadowsocks:
		if config.Shadowsocks == nil {
			return storedCredential{}, errors.New("invalid stored Shadowsocks proxy config")
		}
		password, err := newShadowsocksKey(config.Shadowsocks.Method)
		return storedCredential{Password: password}, err
	case ProtocolHysteria2:
		value := make([]byte, 32)
		if _, err := rand.Read(value); err != nil {
			return storedCredential{}, fmt.Errorf("generate Hysteria2 client password: %w", err)
		}
		return storedCredential{Password: base64.RawURLEncoding.EncodeToString(value)}, nil
	default:
		return storedCredential{}, ErrInvalidProtocol
	}
}

func validUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	_, err := hex.DecodeString(strings.ReplaceAll(value, "-", ""))
	return err == nil
}

func decodeCredential(protocol, value string) (storedCredential, error) {
	var credential storedCredential
	if err := decodeStrict(value, &credential); err != nil {
		return storedCredential{}, errors.New("invalid stored client credential")
	}
	switch protocol {
	case ProtocolVLESS:
		if credential.Password != "" || !validUUID(credential.UUID) {
			return storedCredential{}, errors.New("invalid stored client credential")
		}
	case ProtocolShadowsocks:
		if credential.UUID != "" {
			return storedCredential{}, ErrInvalidShadowsocksCredential
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(credential.Password)
		if err != nil || (len(decoded) != 16 && len(decoded) != 32) {
			return storedCredential{}, ErrInvalidShadowsocksCredential
		}
	case ProtocolHysteria2:
		if credential.UUID != "" || credential.Password == "" || len(credential.Password) > 256 {
			return storedCredential{}, ErrInvalidHysteria2
		}
	default:
		return storedCredential{}, ErrInvalidProtocol
	}
	return credential, nil
}

func scanClient(row rowScanner) (Client, error) {
	var value Client
	var credentialJSON, configJSON string
	var udp443, enabled, effectiveEnabled, subscriptionManaged int
	var expiresAt, trafficLimit sql.NullInt64
	var assignedUserID, billingPeriod, relayPortStart, relayPortEnd sql.NullInt64
	var assignedUsername sql.NullString
	var createdAt, updatedAt int64
	var xrayUplink, xrayDownlink, cycleUplink, cycleDownlink sql.NullInt64
	var cycleStartedAt, lastActivityAt, metricsUpdatedAt sql.NullInt64
	if err := row.Scan(
		&value.ID, &value.ProxyID, &value.Name, &credentialJSON, &udp443, &enabled,
		&expiresAt, &trafficLimit, &assignedUserID, &assignedUsername, &billingPeriod,
		&value.TrafficResetMode, &value.TrafficResetWeekday,
		&value.TrafficResetDay, &value.TrafficResetTime,
		&effectiveEnabled, &subscriptionManaged, &createdAt, &updatedAt, &value.ProxyName, &value.ServerID, &value.ServerName,
		&value.ProxyEntryHostMode, &value.ProxyEntryHost, &value.Protocol, &value.Kernel, &configJSON,
		&relayPortStart, &relayPortEnd, &value.UserRelayPortCount,
		&xrayUplink, &xrayDownlink, &cycleUplink, &cycleDownlink,
		&cycleStartedAt, &lastActivityAt, &metricsUpdatedAt,
	); err != nil {
		return Client{}, err
	}
	credential, err := decodeCredential(value.Protocol, credentialJSON)
	if err != nil {
		return Client{}, err
	}
	config, err := decodeConfig(value.Protocol, configJSON)
	if err != nil {
		return Client{}, err
	}
	if value.Protocol == ProtocolShadowsocks && !validShadowsocksKey(credential.Password, config.Shadowsocks.Method) {
		return Client{}, ErrInvalidShadowsocksCredential
	}
	value.UUID = credential.UUID
	value.Password = credential.Password
	value.ClientUDP443 = udp443 != 0
	value.Enabled = enabled != 0
	value.ExpiresAt = nullableTimeValue(expiresAt)
	if assignedUserID.Valid {
		id := assignedUserID.Int64
		value.AssignedUserID = &id
		value.AssignedUsername = assignedUsername.String
	}
	if billingPeriod.Valid {
		period := int(billingPeriod.Int64)
		value.BillingPeriodMonths = &period
	}
	if relayPortStart.Valid {
		start := int(relayPortStart.Int64)
		value.UserRelayPortStart = &start
	}
	if relayPortEnd.Valid {
		end := int(relayPortEnd.Int64)
		value.UserRelayPortEnd = &end
	}
	value.effectiveEnabled = effectiveEnabled != 0
	value.SubscriptionManaged = subscriptionManaged != 0
	if trafficLimit.Valid && trafficLimit.Int64 > 0 {
		limit := trafficLimit.Int64
		value.TrafficLimitBytes = &limit
	}
	value.CreatedAt = time.Unix(createdAt, 0).UTC()
	value.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	if metricsUpdatedAt.Valid {
		value.Metrics = clientMetricsFromDatabase(
			xrayUplink.Int64, xrayDownlink.Int64, cycleUplink.Int64, cycleDownlink.Int64,
			cycleStartedAt.Int64, lastActivityAt, metricsUpdatedAt.Int64,
		)
	}
	return value, nil
}

func summarizeClient(value Client) ClientSummary {
	return ClientSummary{
		ID: value.ID, ProxyID: value.ProxyID, Name: value.Name, Protocol: value.Protocol, Kernel: value.Kernel,
		AssignedUserID: value.AssignedUserID, AssignedUsername: value.AssignedUsername,
		BillingPeriodMonths: value.BillingPeriodMonths,
		UserRelayPortStart:  value.UserRelayPortStart, UserRelayPortEnd: value.UserRelayPortEnd,
		UserRelayPortCount: value.UserRelayPortCount,
		ClientUDP443:       value.ClientUDP443, Enabled: value.Enabled, ExpiresAt: value.ExpiresAt,
		TrafficLimitBytes: value.TrafficLimitBytes, TrafficResetMode: value.TrafficResetMode,
		TrafficResetWeekday: value.TrafficResetWeekday, TrafficResetDay: value.TrafficResetDay,
		TrafficResetTime: value.TrafficResetTime, Metrics: value.Metrics,
		SubscriptionManaged: value.SubscriptionManaged,
		CreatedAt:           value.CreatedAt, UpdatedAt: value.UpdatedAt,
	}
}

func nullableID(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func getClientForMutation(ctx context.Context, tx *sql.Tx, id int64) (Client, int64, error) {
	var serverID int64
	var decommissionStatus string
	var value Client
	var credentialJSON, configJSON string
	var udp443, enabled, effectiveEnabled, subscriptionManaged int
	var expiresAt, trafficLimit sql.NullInt64
	var cycleUplink, cycleDownlink int64
	var createdAt, updatedAt int64
	err := tx.QueryRowContext(ctx,
		`SELECT clients.id, clients.proxy_id, clients.name, clients.credential_json,
		 clients.client_udp443, clients.enabled, clients.expires_at, clients.traffic_limit_bytes,
		 clients.traffic_reset_mode, clients.traffic_reset_weekday,
		 clients.traffic_reset_day, clients.traffic_reset_time,
		 clients.effective_enabled_snapshot,
		 EXISTS(SELECT 1 FROM subscriber_clients WHERE client_id = clients.id),
		 clients.created_at, clients.updated_at,
		 proxies.protocol, proxies.kernel, proxies.config_json, proxies.server_id, servers.decommission_status,
		 COALESCE(metrics.cycle_uplink_bytes, 0), COALESCE(metrics.cycle_downlink_bytes, 0)
		 FROM clients JOIN proxies ON proxies.id = clients.proxy_id
		 JOIN servers ON servers.id = proxies.server_id
		 LEFT JOIN client_metrics AS metrics ON metrics.client_id = clients.id
		 WHERE clients.id = ? AND servers.archived_at IS NULL`, id,
	).Scan(
		&value.ID, &value.ProxyID, &value.Name, &credentialJSON, &udp443, &enabled,
		&expiresAt, &trafficLimit, &value.TrafficResetMode, &value.TrafficResetWeekday,
		&value.TrafficResetDay, &value.TrafficResetTime,
		&effectiveEnabled, &subscriptionManaged, &createdAt, &updatedAt, &value.Protocol, &value.Kernel, &configJSON, &serverID, &decommissionStatus,
		&cycleUplink, &cycleDownlink,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Client{}, 0, ErrClientNotFound
	}
	if err != nil {
		return Client{}, 0, fmt.Errorf("read client: %w", err)
	}
	if decommissionStatus != "" {
		return Client{}, 0, ErrServerDecommissioning
	}
	credential, err := decodeCredential(value.Protocol, credentialJSON)
	if err != nil {
		return Client{}, 0, err
	}
	config, err := decodeConfig(value.Protocol, configJSON)
	if err != nil {
		return Client{}, 0, err
	}
	if value.Protocol == ProtocolShadowsocks && !validShadowsocksKey(credential.Password, config.Shadowsocks.Method) {
		return Client{}, 0, ErrInvalidShadowsocksCredential
	}
	value.UUID, value.Password, value.ClientUDP443, value.Enabled = credential.UUID, credential.Password, udp443 != 0, enabled != 0
	value.ExpiresAt = nullableTimeValue(expiresAt)
	value.effectiveEnabled = effectiveEnabled != 0
	value.SubscriptionManaged = subscriptionManaged != 0
	if trafficLimit.Valid && trafficLimit.Int64 > 0 {
		limit := trafficLimit.Int64
		value.TrafficLimitBytes = &limit
	}
	value.Metrics = &ClientMetrics{CycleUplinkBytes: cycleUplink, CycleDownlinkBytes: cycleDownlink}
	value.CreatedAt, value.UpdatedAt = time.Unix(createdAt, 0).UTC(), time.Unix(updatedAt, 0).UTC()
	return value, serverID, nil
}

func normalizeClientExpiration(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	normalized := value.UTC().Truncate(time.Second)
	return &normalized
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.Unix()
}

func nullableTimeValue(value sql.NullInt64) *time.Time {
	if !value.Valid {
		return nil
	}
	result := time.Unix(value.Int64, 0).UTC()
	return &result
}

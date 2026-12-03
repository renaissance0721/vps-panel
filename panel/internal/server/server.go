package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
	"github.com/renaissance0721/vps-panel/panel/internal/monitor"
	"github.com/renaissance0721/vps-panel/panel/internal/netutil"
)

func (s *Service) Create(ctx context.Context, name string) (CreatedServer, error) {
	return s.CreateForUser(ctx, name, VisibilityPublic, nil, 0)
}

func (s *Service) CreateForUser(
	ctx context.Context,
	name, visibility string,
	userIDs []int64,
	creatorID int64,
) (CreatedServer, error) {
	return s.CreateWithSettings(ctx, CreateServerInput{
		Name: name, Visibility: visibility, UserIDs: userIDs, CreatorID: creatorID,
	})
}

func (s *Service) CreateWithSettings(ctx context.Context, input CreateServerInput) (CreatedServer, error) {
	if err := validateNetworkMetadata(input.BandwidthMbps, input.NetworkStack); err != nil {
		return CreatedServer{}, err
	}
	var err error
	input.Name, err = normalizeServerName(input.Name)
	if err != nil {
		return CreatedServer{}, err
	}
	input.Vendor, err = normalizeServerVendor(input.Vendor)
	if err != nil {
		return CreatedServer{}, err
	}
	input.BoundDomainIPv4, err = normalizeBoundDomain(input.BoundDomainIPv4)
	if err != nil {
		return CreatedServer{}, err
	}
	input.BoundDomainIPv6, err = normalizeBoundDomain(input.BoundDomainIPv6)
	if err != nil {
		return CreatedServer{}, err
	}
	input.Visibility, err = normalizeVisibility(input.Visibility)
	if err != nil {
		return CreatedServer{}, err
	}
	if input.Visibility == VisibilityPrivate {
		input.UserIDs, err = normalizeAccessUserIDs(input.UserIDs, input.CreatorID)
		if err != nil {
			return CreatedServer{}, err
		}
	} else {
		input.UserIDs = []int64{}
	}
	if input.RenewalPeriodMonths != nil && !validRenewalPeriod(*input.RenewalPeriodMonths) {
		return CreatedServer{}, ErrInvalidRenewalPeriod
	}
	if input.AutoRenew && (input.ExpiresAt == nil || input.RenewalPeriodMonths == nil) {
		return CreatedServer{}, ErrAutoRenewRequirements
	}
	var renewalAnchorDay any
	if input.ExpiresAt == nil {
		input.RenewalPeriodMonths = nil
		input.AutoRenew = false
	} else {
		expiresAt := input.ExpiresAt.UTC().Truncate(time.Second)
		input.ExpiresAt = &expiresAt
		if input.RenewalPeriodMonths == nil {
			input.AutoRenew = false
		} else {
			renewalAnchorDay = expiresAt.In(renewalLocation).Day()
		}
	}
	if input.MonthlyTrafficLimitBytes != nil {
		if *input.MonthlyTrafficLimitBytes < 0 {
			return CreatedServer{}, ErrInvalidTrafficConfig
		}
		if *input.MonthlyTrafficLimitBytes == 0 {
			input.MonthlyTrafficLimitBytes = nil
		}
	}
	if input.TrafficCountMode == "" {
		input.TrafficCountMode = TrafficSingle
	}
	if input.TrafficResetDay == 0 {
		input.TrafficResetDay = defaultTrafficResetDay
	}
	if input.TrafficResetTime == "" {
		input.TrafficResetTime = defaultTrafficResetTime
	}
	if (input.TrafficCountMode != TrafficSingle && input.TrafficCountMode != TrafficBidirectional) ||
		input.TrafficResetDay < 1 || input.TrafficResetDay > 31 ||
		!validTrafficResetTime(input.TrafficResetTime) {
		return CreatedServer{}, ErrInvalidTrafficConfig
	}

	enrollment, err := agentcontrol.NewEnrollment(s.now)
	if err != nil {
		return CreatedServer{}, err
	}
	now := enrollment.CreatedAt

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CreatedServer{}, fmt.Errorf("begin server creation: %w", err)
	}
	defer tx.Rollback()
	var ownerUserID *int64
	var ownerUsername string
	var ownerValue any
	var creatorValue any
	createdByRole := "unknown"
	if input.CreatorID > 0 {
		if err := tx.QueryRowContext(ctx, `SELECT username, role FROM users WHERE id = ?`, input.CreatorID).Scan(&ownerUsername, &createdByRole); errors.Is(err, sql.ErrNoRows) {
			return CreatedServer{}, ErrInvalidServerAccess
		} else if err != nil {
			return CreatedServer{}, fmt.Errorf("read server owner: %w", err)
		}
		if createdByRole != "admin" && createdByRole != "vip" {
			return CreatedServer{}, ErrInvalidServerAccess
		}
		ownerUserID = &input.CreatorID
		ownerValue = input.CreatorID
		creatorValue = input.CreatorID
	}
	var expiresAt, renewalPeriod, monthlyTrafficLimit any
	if input.ExpiresAt != nil {
		expiresAt = input.ExpiresAt.Unix()
	}
	if input.RenewalPeriodMonths != nil {
		renewalPeriod = *input.RenewalPeriodMonths
	}
	if input.MonthlyTrafficLimitBytes != nil {
		monthlyTrafficLimit = *input.MonthlyTrafficLimitBytes
	}

	result, err := tx.ExecContext(ctx,
		`INSERT INTO servers
		 (name, vendor, bandwidth_mbps, network_stack, bound_domain_ipv4, bound_domain_ipv6, owner_user_id, created_by_user_id, created_by_role, status, visibility,
		  expires_at, renewal_period_months, auto_renew, renewal_anchor_day,
		  monthly_traffic_limit_bytes, traffic_count_mode, traffic_reset_day, traffic_reset_time,
		  created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.Name, input.Vendor, input.BandwidthMbps, input.NetworkStack, input.BoundDomainIPv4, input.BoundDomainIPv6, ownerValue, creatorValue, createdByRole, StatusPending, input.Visibility,
		expiresAt, renewalPeriod, input.AutoRenew, renewalAnchorDay,
		monthlyTrafficLimit, input.TrafficCountMode, input.TrafficResetDay, input.TrafficResetTime,
		now.Unix(), now.Unix(),
	)
	if err != nil {
		return CreatedServer{}, fmt.Errorf("create server: %w", err)
	}
	serverID, err := result.LastInsertId()
	if err != nil {
		return CreatedServer{}, fmt.Errorf("read server id: %w", err)
	}
	categoryIDs, err := replaceCategories(ctx, tx, serverID, input.CategoryIDs, now.Unix())
	if err != nil {
		return CreatedServer{}, err
	}
	if input.Visibility == VisibilityPrivate {
		if err := validateAccessUsers(ctx, tx, input.UserIDs); err != nil {
			return CreatedServer{}, err
		}
		if err := replaceServerAccess(ctx, tx, serverID, input.UserIDs); err != nil {
			return CreatedServer{}, err
		}
	}
	if err := enrollment.Insert(ctx, tx, serverID, agentcontrol.PurposeInitial); err != nil {
		return CreatedServer{}, fmt.Errorf("create agent enrollment: %w", err)
	}
	// Inherit defaults while the server is still pending. The Agent's eventual
	// capabilities filter dispatch, not these persistent assignments.
	assigned, err := tx.ExecContext(ctx, `INSERT INTO monitor_probe_servers (task_id, server_id)
		SELECT id, ? FROM monitor_probe_tasks WHERE default_on = 1`, serverID)
	if err != nil {
		return CreatedServer{}, fmt.Errorf("inherit default probes: %w", err)
	}
	count, err := assigned.RowsAffected()
	if err != nil {
		return CreatedServer{}, fmt.Errorf("count inherited probes: %w", err)
	}
	if count > monitor.MaxProbeTasks {
		return CreatedServer{}, monitor.ErrTaskLimit
	}
	if err := tx.Commit(); err != nil {
		return CreatedServer{}, fmt.Errorf("commit server creation: %w", err)
	}

	return CreatedServer{
		Server: Server{
			CategoryIDs:              categoryIDs,
			ID:                       serverID,
			Name:                     input.Name,
			Vendor:                   input.Vendor,
			BandwidthMbps:            input.BandwidthMbps,
			NetworkStack:             input.NetworkStack,
			BoundDomainIPv4:          input.BoundDomainIPv4,
			BoundDomainIPv6:          input.BoundDomainIPv6,
			OwnerUserID:              ownerUserID,
			OwnerUsername:            ownerUsername,
			CreatedByUserID:          ownerUserID,
			CreatedByUsername:        ownerUsername,
			CreatedByRole:            createdByRole,
			Status:                   StatusPending,
			Visibility:               input.Visibility,
			OutboundPreference:       OutboundAuto,
			DesiredStateVersion:      1,
			AccessUserIDs:            input.UserIDs,
			ExpiresAt:                input.ExpiresAt,
			RenewalPeriodMonths:      input.RenewalPeriodMonths,
			AutoRenew:                input.AutoRenew,
			MonthlyTrafficLimitBytes: input.MonthlyTrafficLimitBytes,
			TrafficCountMode:         input.TrafficCountMode,
			TrafficResetDay:          input.TrafficResetDay,
			TrafficResetTime:         input.TrafficResetTime,
			CreatedAt:                now,
			UpdatedAt:                now,
		},
		EnrollmentToken:     enrollment.Token,
		EnrollmentExpiresAt: enrollment.ExpiresAt,
	}, nil
}

func normalizeServerName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxNameLength {
		return "", ErrInvalidName
	}
	return name, nil
}

func normalizeServerVendor(vendor string) (string, error) {
	for _, character := range vendor {
		if unicode.IsControl(character) {
			return "", ErrInvalidVendor
		}
	}
	vendor = strings.TrimSpace(vendor)
	if utf8.RuneCountInString(vendor) > maxVendorLength {
		return "", ErrInvalidVendor
	}
	return vendor, nil
}

func normalizeBoundDomain(value string) (string, error) {
	for _, character := range value {
		if unicode.IsControl(character) {
			return "", ErrInvalidBoundDomain
		}
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", nil
	}
	if strings.HasSuffix(value, ".") {
		value = strings.TrimSuffix(value, ".")
	}
	if value == "" || len(value) > 253 || net.ParseIP(value) != nil {
		return "", ErrInvalidBoundDomain
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrInvalidBoundDomain
		}
		for i := 0; i < len(label); i++ {
			character := label[i]
			if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '-' {
				return "", ErrInvalidBoundDomain
			}
		}
	}
	return value, nil
}

func (s *Service) List(ctx context.Context) ([]Server, error) {
	return s.list(ctx, false, 0)
}

func (s *Service) ListArchived(ctx context.Context) ([]Server, error) {
	return s.list(ctx, true, 0)
}

func (s *Service) ListForUser(ctx context.Context, userID int64) ([]Server, error) {
	return s.list(ctx, false, userID)
}

func (s *Service) ListArchivedForUser(ctx context.Context, userID int64) ([]Server, error) {
	return s.list(ctx, true, userID)
}

// ListPageForUser applies the same access rules as ListForUser before pagination.
func (s *Service) ListPageForUser(ctx context.Context, userID int64, status string, limit, offset int) ([]Server, int, error) {
	if userID <= 0 || limit <= 0 || offset < 0 {
		return nil, 0, errors.New("invalid server page")
	}
	condition, args := serverListCondition(false, userID, status)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers WHERE `+condition, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count servers: %w", err)
	}
	values, err := s.listFiltered(ctx, false, userID, status, limit, offset)
	return values, total, err
}

func (s *Service) list(ctx context.Context, archived bool, userID int64) ([]Server, error) {
	return s.listFiltered(ctx, archived, userID, "", 0, 0)
}

func serverListCondition(archived bool, userID int64, status string) (string, []any) {
	archiveCondition := "servers.archived_at IS NULL"
	if archived {
		archiveCondition = "servers.archived_at IS NOT NULL"
	}
	accessCondition := ""
	arguments := []any{}
	if userID > 0 {
		accessCondition = ` AND (servers.visibility = 'public' OR EXISTS (
			SELECT 1 FROM server_access JOIN users ON users.id = server_access.user_id
			WHERE server_access.server_id = servers.id AND server_access.user_id = ? AND users.role IN ('admin', 'vip')
		))`
		arguments = append(arguments, userID)
	}
	if status != "" && status != "all" {
		accessCondition += " AND servers.status = ?"
		arguments = append(arguments, status)
	}
	return archiveCondition + accessCondition, arguments
}

func (s *Service) listFiltered(ctx context.Context, archived bool, userID int64, status string, limit, offset int) ([]Server, error) {
	condition, arguments := serverListCondition(archived, userID, status)
	page := ""
	orderJoin := ""
	orderBy := "servers.created_at DESC, servers.id DESC"
	if limit > 0 {
		// Match the web list: unordered servers precede ordered ones, with
		// creation order as a stable tie-breaker, before LIMIT/OFFSET.
		orderJoin = " LEFT JOIN user_server_order AS list_order ON list_order.server_id = servers.id AND list_order.user_id = ?"
		arguments = append([]any{userID}, arguments...)
		orderBy = "(list_order.position IS NOT NULL), list_order.position, servers.created_at DESC, servers.id DESC"
		page = " LIMIT ? OFFSET ?"
		arguments = append(arguments, limit, offset)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT servers.id, servers.name, servers.vendor, servers.bandwidth_mbps, servers.network_stack, servers.country_override_code, servers.bound_domain_ipv4, servers.bound_domain_ipv6, servers.owner_user_id, owner.username,
		 servers.created_by_user_id, creator.username, servers.created_by_role,
		 servers.status, servers.visibility, servers.outbound_preference, servers.block_china_inbound, EXISTS(SELECT 1 FROM server_china_inbound_whitelist WHERE server_id = servers.id),
		 servers.desired_state_version, servers.decommissioning_at, servers.decommission_status, servers.decommission_error,
		 COALESCE((SELECT group_concat(server_access.user_id) FROM server_access JOIN users ON users.id = server_access.user_id
		   WHERE server_id = servers.id AND users.role IN ('admin', 'vip')), ''),
		 servers.archived_at, servers.expires_at, servers.renewal_period_months, servers.auto_renew, servers.renewal_anchor_day,
		 servers.monthly_traffic_limit_bytes, servers.traffic_count_mode,
		 servers.traffic_reset_day, servers.traffic_reset_time,
		 agent.last_seen_at, agent.implementation, agent.version, agent.api_version, agent.capabilities_json,
		 agent.upgrade_target_version, agent.upgrade_status, agent.upgrade_error,
		 agent.applied_config_version, agent.config_sync_status, agent.config_sync_error, agent.config_synced_at, agent.config_components_json,
		 system_info.hostname, system_info.os_name, system_info.os_version,
		 system_info.kernel, system_info.arch, system_info.ipv4, system_info.ipv6, system_info.public_ipv4, system_info.public_ipv6, system_info.country_code,
		 system_info.agent_version, system_info.reported_at,
		 metrics.cpu_percent, metrics.memory_used_bytes, metrics.memory_total_bytes,
		 metrics.disk_used_bytes, metrics.disk_total_bytes, metrics.uptime_seconds,
		 metrics.nic_rx_bytes, metrics.nic_tx_bytes, metrics.cycle_rx_bytes, metrics.cycle_tx_bytes,
		 metrics.traffic_adjustment_bytes, metrics.cycle_started_at, metrics.updated_at,
		 servers.created_at, servers.updated_at
		 FROM servers
		 LEFT JOIN users AS owner ON owner.id = servers.owner_user_id
		 LEFT JOIN users AS creator ON creator.id = servers.created_by_user_id
		 LEFT JOIN agents AS agent ON agent.server_id = servers.id
		 LEFT JOIN server_system_info AS system_info ON system_info.server_id = servers.id
		 LEFT JOIN server_metrics AS metrics ON metrics.server_id = servers.id
		 `+orderJoin+` WHERE `+condition+` ORDER BY `+orderBy+page, arguments...,
	)
	if err != nil {
		return nil, fmt.Errorf("list servers: %w", err)
	}
	defer rows.Close()

	servers := make([]Server, 0)
	for rows.Next() {
		value, err := scanServer(rows)
		if err != nil {
			return nil, fmt.Errorf("scan server: %w", err)
		}
		servers = append(servers, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate servers: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.loadCategories(ctx, servers); err != nil {
		return nil, err
	}
	return servers, nil
}

func (s *Service) Get(ctx context.Context, id int64) (Server, error) {
	value, err := scanServer(s.db.QueryRowContext(ctx,
		`SELECT servers.id, servers.name, servers.vendor, servers.bandwidth_mbps, servers.network_stack, servers.country_override_code, servers.bound_domain_ipv4, servers.bound_domain_ipv6, servers.owner_user_id, owner.username,
		 servers.created_by_user_id, creator.username, servers.created_by_role,
		 servers.status, servers.visibility, servers.outbound_preference, servers.block_china_inbound, EXISTS(SELECT 1 FROM server_china_inbound_whitelist WHERE server_id = servers.id),
		 servers.desired_state_version, servers.decommissioning_at, servers.decommission_status, servers.decommission_error,
		 COALESCE((SELECT group_concat(server_access.user_id) FROM server_access JOIN users ON users.id = server_access.user_id
		   WHERE server_id = servers.id AND users.role IN ('admin', 'vip')), ''),
		 servers.archived_at, servers.expires_at, servers.renewal_period_months, servers.auto_renew, servers.renewal_anchor_day,
		 servers.monthly_traffic_limit_bytes, servers.traffic_count_mode,
		 servers.traffic_reset_day, servers.traffic_reset_time,
		 agent.last_seen_at, agent.implementation, agent.version, agent.api_version, agent.capabilities_json,
		 agent.upgrade_target_version, agent.upgrade_status, agent.upgrade_error,
		 agent.applied_config_version, agent.config_sync_status, agent.config_sync_error, agent.config_synced_at, agent.config_components_json,
		 system_info.hostname, system_info.os_name, system_info.os_version,
		 system_info.kernel, system_info.arch, system_info.ipv4, system_info.ipv6, system_info.public_ipv4, system_info.public_ipv6, system_info.country_code,
		 system_info.agent_version, system_info.reported_at,
		 metrics.cpu_percent, metrics.memory_used_bytes, metrics.memory_total_bytes,
		 metrics.disk_used_bytes, metrics.disk_total_bytes, metrics.uptime_seconds,
		 metrics.nic_rx_bytes, metrics.nic_tx_bytes, metrics.cycle_rx_bytes, metrics.cycle_tx_bytes,
		 metrics.traffic_adjustment_bytes, metrics.cycle_started_at, metrics.updated_at,
		 servers.created_at, servers.updated_at
		 FROM servers
		 LEFT JOIN users AS owner ON owner.id = servers.owner_user_id
		 LEFT JOIN users AS creator ON creator.id = servers.created_by_user_id
		 LEFT JOIN agents AS agent ON agent.server_id = servers.id
		 LEFT JOIN server_system_info AS system_info ON system_info.server_id = servers.id
		 LEFT JOIN server_metrics AS metrics ON metrics.server_id = servers.id
		 WHERE servers.id = ? AND servers.archived_at IS NULL`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Server{}, ErrNotFound
	}
	if err != nil {
		return Server{}, fmt.Errorf("get server: %w", err)
	}
	values := []Server{value}
	if err := s.loadCategories(ctx, values); err != nil {
		return Server{}, err
	}
	value = values[0]
	return value, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanServer(row rowScanner) (Server, error) {
	var value Server
	var ownerUserID sql.NullInt64
	var ownerUsername sql.NullString
	var createdByUserID sql.NullInt64
	var createdByUsername sql.NullString
	var accessUserIDs string
	var decommissioningAt, archivedAt, expiresAt, renewalPeriod, renewalAnchorDay, monthlyTrafficLimit, lastSeenAt sql.NullInt64
	var implementation, storedAgentVersion, capabilitiesJSON sql.NullString
	var apiVersion sql.NullInt64
	var upgradeTarget, upgradeStatus, upgradeError sql.NullString
	var appliedConfigVersion, configSyncedAt sql.NullInt64
	var configSyncStatus, configSyncError sql.NullString
	var configComponentsJSON sql.NullString
	var hostname, osName, osVersion, kernel, arch sql.NullString
	var ipv4JSON, ipv6JSON, publicIPv4, publicIPv6, countryCode, agentVersion sql.NullString
	var reportedAt sql.NullInt64
	var cpuPercent sql.NullFloat64
	var memoryUsed, memoryTotal, diskUsed, diskTotal, uptime sql.NullInt64
	var nicRX, nicTX, cycleRX, cycleTX, trafficAdjustment, cycleStartedAt, metricsUpdatedAt sql.NullInt64
	var createdAt, updatedAt int64
	if err := row.Scan(
		&value.ID, &value.Name, &value.Vendor, &value.BandwidthMbps, &value.NetworkStack, &value.CountryOverrideCode, &value.BoundDomainIPv4, &value.BoundDomainIPv6, &ownerUserID, &ownerUsername,
		&createdByUserID, &createdByUsername, &value.CreatedByRole,
		&value.Status, &value.Visibility, &value.OutboundPreference, &value.BlockChinaInbound, &value.ChinaInboundWhitelistConfigured, &value.DesiredStateVersion,
		&decommissioningAt, &value.DecommissionStatus, &value.DecommissionError, &accessUserIDs, &archivedAt, &expiresAt,
		&renewalPeriod, &value.AutoRenew, &renewalAnchorDay,
		&monthlyTrafficLimit, &value.TrafficCountMode, &value.TrafficResetDay, &value.TrafficResetTime,
		&lastSeenAt, &implementation, &storedAgentVersion, &apiVersion, &capabilitiesJSON,
		&upgradeTarget, &upgradeStatus, &upgradeError,
		&appliedConfigVersion, &configSyncStatus, &configSyncError, &configSyncedAt, &configComponentsJSON,
		&hostname, &osName, &osVersion, &kernel, &arch, &ipv4JSON, &ipv6JSON, &publicIPv4, &publicIPv6, &countryCode, &agentVersion, &reportedAt,
		&cpuPercent, &memoryUsed, &memoryTotal, &diskUsed, &diskTotal, &uptime,
		&nicRX, &nicTX, &cycleRX, &cycleTX, &trafficAdjustment, &cycleStartedAt, &metricsUpdatedAt,
		&createdAt, &updatedAt,
	); err != nil {
		return Server{}, err
	}
	if ownerUserID.Valid {
		ownerID := ownerUserID.Int64
		value.OwnerUserID = &ownerID
	}
	value.OwnerUsername = ownerUsername.String
	if createdByUserID.Valid {
		creatorID := createdByUserID.Int64
		value.CreatedByUserID = &creatorID
	}
	value.CreatedByUsername = createdByUsername.String
	if decommissioningAt.Valid {
		decommissionTime := time.Unix(decommissioningAt.Int64, 0).UTC()
		value.DecommissioningAt = &decommissionTime
	}
	if archivedAt.Valid {
		archivedTime := time.Unix(archivedAt.Int64, 0).UTC()
		value.ArchivedAt = &archivedTime
	}
	if expiresAt.Valid {
		expiresTime := time.Unix(expiresAt.Int64, 0).UTC()
		value.ExpiresAt = &expiresTime
	}
	if renewalPeriod.Valid {
		period := int(renewalPeriod.Int64)
		value.RenewalPeriodMonths = &period
	}
	if monthlyTrafficLimit.Valid && monthlyTrafficLimit.Int64 > 0 {
		limit := monthlyTrafficLimit.Int64
		value.MonthlyTrafficLimitBytes = &limit
	}
	if lastSeenAt.Valid {
		lastSeenTime := time.Unix(lastSeenAt.Int64, 0).UTC()
		value.LastSeenAt = &lastSeenTime
	}
	value.AgentImplementation = implementation.String
	value.AgentVersion = storedAgentVersion.String
	value.AgentAPIVersion = int(apiVersion.Int64)
	value.AgentCapabilities = []string{}
	if capabilitiesJSON.Valid {
		if err := json.Unmarshal([]byte(capabilitiesJSON.String), &value.AgentCapabilities); err != nil {
			return Server{}, fmt.Errorf("decode Agent capabilities: %w", err)
		}
	}
	value.AgentUpgradeTarget = upgradeTarget.String
	value.AgentUpgradeStatus = upgradeStatus.String
	value.AgentUpgradeError = upgradeError.String
	value.AgentAppliedConfigVersion = appliedConfigVersion.Int64
	value.AgentConfigSyncStatus = configSyncStatus.String
	value.AgentConfigSyncError = configSyncError.String
	if configComponentsJSON.Valid {
		if err := json.Unmarshal([]byte(configComponentsJSON.String), &value.AgentConfigComponents); err != nil {
			return Server{}, fmt.Errorf("decode Agent component results: %w", err)
		}
	}
	if configSyncedAt.Valid {
		syncedAt := time.Unix(configSyncedAt.Int64, 0).UTC()
		value.AgentConfigSyncedAt = &syncedAt
	}
	if reportedAt.Valid {
		info := SystemInfo{
			Hostname:     hostname.String,
			OSName:       osName.String,
			OSVersion:    osVersion.String,
			Kernel:       kernel.String,
			Arch:         arch.String,
			PublicIPv4:   publicIPv4.String,
			CountryCode:  countryCode.String,
			AgentVersion: agentVersion.String,
			ReportedAt:   time.Unix(reportedAt.Int64, 0).UTC(),
		}
		if err := json.Unmarshal([]byte(ipv4JSON.String), &info.IPv4); err != nil {
			return Server{}, fmt.Errorf("decode server IPv4 addresses: %w", err)
		}
		if err := json.Unmarshal([]byte(ipv6JSON.String), &info.IPv6); err != nil {
			return Server{}, fmt.Errorf("decode server IPv6 addresses: %w", err)
		}
		info.PublicIPv6 = netutil.EffectivePublicIPv6(publicIPv6.String, info.IPv6)
		value.SystemInfo = &info
	}
	if metricsUpdatedAt.Valid {
		metrics := &Metrics{
			CPUPercent:             cpuPercent.Float64,
			MemoryUsedBytes:        memoryUsed.Int64,
			MemoryTotalBytes:       memoryTotal.Int64,
			DiskUsedBytes:          diskUsed.Int64,
			DiskTotalBytes:         diskTotal.Int64,
			UptimeSeconds:          uptime.Int64,
			NICRXBytes:             nicRX.Int64,
			NICTXBytes:             nicTX.Int64,
			CycleRXBytes:           cycleRX.Int64,
			CycleTXBytes:           cycleTX.Int64,
			TrafficAdjustmentBytes: trafficAdjustment.Int64,
			UpdatedAt:              time.Unix(metricsUpdatedAt.Int64, 0).UTC(),
		}
		if cycleStartedAt.Valid {
			startedAt := time.Unix(cycleStartedAt.Int64, 0).UTC()
			metrics.CycleStartedAt = &startedAt
		}
		value.Metrics = metrics
	}
	value.CreatedAt = time.Unix(createdAt, 0).UTC()
	value.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	if accessUserIDs != "" {
		for _, rawID := range strings.Split(accessUserIDs, ",") {
			userID, err := strconv.ParseInt(rawID, 10, 64)
			if err != nil || userID <= 0 {
				return Server{}, fmt.Errorf("decode server access user ID: %q", rawID)
			}
			value.AccessUserIDs = append(value.AccessUserIDs, userID)
		}
		sort.Slice(value.AccessUserIDs, func(i, j int) bool {
			return value.AccessUserIDs[i] < value.AccessUserIDs[j]
		})
	}
	return value, nil
}

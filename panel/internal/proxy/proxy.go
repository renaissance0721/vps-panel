package proxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/listener"
	"github.com/renaissance0721/vps-panel/panel/internal/netutil"
	"github.com/renaissance0721/vps-panel/panel/internal/noderole"
	"github.com/renaissance0721/vps-panel/panel/internal/operation"
	relaystore "github.com/renaissance0721/vps-panel/panel/internal/relay"
)

type preparedCreate struct {
	protocol, kernel, name, clientName, listenFamily, entryHostMode, entryHost, nodeRole string
	configJSON, credentialJSON                                                           []byte
}

// New kernel choices require an explicit Agent capability; legacy fallback is
// deliberately not used for this feature.
const Hysteria2XrayCapability = "proxy.hysteria2.xray"
const Hysteria2IsolatedCapability = "proxy.hysteria2.isolated"
const Hysteria2SingboxCapability = "proxy.hysteria2.singbox"

func requireHY2KernelCapabilities(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, serverID int64, kernel string, migration bool) error {
	var implementation, raw string
	var apiVersion int
	err := query.QueryRowContext(ctx, `SELECT implementation, api_version, capabilities_json FROM agents WHERE server_id = ?`, serverID).Scan(&implementation, &apiVersion, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidKernel
	}
	if err != nil {
		return err
	}
	var capabilities []string
	if implementation == "" || apiVersion != 1 || json.Unmarshal([]byte(raw), &capabilities) != nil {
		return ErrInvalidKernel
	}
	needed := map[string]bool{Hysteria2IsolatedCapability: false}
	if kernel == KernelXray || migration {
		needed[Hysteria2XrayCapability] = false
	}
	if kernel == KernelSingbox || migration {
		needed[Hysteria2SingboxCapability] = false
	}
	for _, name := range capabilities {
		if _, ok := needed[name]; ok {
			needed[name] = true
		}
	}
	for _, present := range needed {
		if !present {
			return ErrInvalidKernel
		}
	}
	return nil
}

func prepareCreateInput(input CreateInput) (preparedCreate, error) {
	if input.NodeRole == "" {
		input.NodeRole = noderole.Direct
	}
	if err := noderole.Validate(input.NodeRole); err != nil {
		return preparedCreate{}, err
	}
	protocol, err := normalizeProtocol(input.Protocol)
	if err != nil {
		return preparedCreate{}, err
	}
	kernel := protocolKernels[protocol][0]
	if input.Kernel != "" && !supportsKernel(protocol, input.Kernel) {
		return preparedCreate{}, ErrInvalidKernel
	}
	if input.Kernel != "" {
		kernel = input.Kernel
	}
	name, err := validateName(input.Name)
	if err != nil {
		return preparedCreate{}, err
	}
	clientName, err := validateName(input.FirstClientName)
	if err != nil {
		return preparedCreate{}, err
	}
	if input.ServerID <= 0 {
		return preparedCreate{}, ErrServerNotFound
	}
	if err := validatePort(input.ListenPort); err != nil {
		return preparedCreate{}, err
	}
	listenFamily, err := normalizeListenFamily(input.ListenFamily)
	if err != nil {
		return preparedCreate{}, err
	}
	entryHostMode, entryHost, err := normalizeEntryHost(input.EntryHostMode, input.EntryHost)
	if err != nil {
		return preparedCreate{}, err
	}
	if err := validateEntryHostFamily(listenFamily, entryHost); err != nil {
		return preparedCreate{}, err
	}
	var config storedConfig
	var credential storedCredential
	if protocol != ProtocolHysteria2 && (input.PortHoppingEnabled || input.PortHoppingStart != 0 || input.PortHoppingEnd != 0) {
		return preparedCreate{}, ErrInvalidPortHopping
	}
	switch protocol {
	case ProtocolVLESS:
		config, err = newStoredConfig(input.Security, input.ServerName, input.TLSMode, input.Certificate, input.PrivateKey, input.RealityTarget)
		if err == nil {
			credential, err = newVLESSCredential()
		}
	case ProtocolShadowsocks:
		if input.FirstClientUDP443 {
			return preparedCreate{}, ErrShadowsocksClientUDP443
		}
		config, credential, err = newShadowsocksConfigAndCredential(input.Method)
	case ProtocolHysteria2:
		if input.FirstClientUDP443 || input.UpMbps < 0 || input.DownMbps < 0 || len(input.ObfsPassword) > 256 || input.Security != "" && input.Security != SecurityTLS || input.Method != "" || input.RealityTarget != "" {
			return preparedCreate{}, ErrInvalidHysteria2
		}
		config, err = newStoredConfig(SecurityTLS, input.ServerName, input.TLSMode, input.Certificate, input.PrivateKey, "")
		if err == nil {
			config.Transport, config.ServerFlow, config.Fingerprint = "", "", ""
			config.Hysteria2 = &storedHysteria2{UpMbps: input.UpMbps, DownMbps: input.DownMbps, ObfsPassword: input.ObfsPassword, PortHoppingEnabled: input.PortHoppingEnabled, PortHoppingStart: input.PortHoppingStart, PortHoppingEnd: input.PortHoppingEnd}
			if err = validatePortHopping(config.Hysteria2, input.ListenPort); err != nil {
				return preparedCreate{}, err
			}
			credential, err = newCredentialForProxy(protocol, config)
		}
	}
	if err != nil {
		return preparedCreate{}, err
	}
	configJSON, err := json.Marshal(config)
	if err != nil {
		return preparedCreate{}, fmt.Errorf("encode proxy config: %w", err)
	}
	credentialJSON, err := json.Marshal(credential)
	if err != nil {
		return preparedCreate{}, fmt.Errorf("encode client credential: %w", err)
	}
	return preparedCreate{
		protocol: protocol, kernel: kernel, name: name, clientName: clientName, listenFamily: listenFamily, nodeRole: input.NodeRole,
		entryHostMode: entryHostMode, entryHost: entryHost,
		configJSON: configJSON, credentialJSON: credentialJSON,
	}, nil
}

func ValidateCreateInput(input CreateInput) error {
	_, err := prepareCreateInput(input)
	return err
}

func (s *Service) Create(ctx context.Context, input CreateInput) (Proxy, Mutation, error) {
	prepared, err := prepareCreateInput(input)
	if err != nil {
		return Proxy{}, Mutation{}, err
	}
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("begin proxy creation: %w", err)
	}
	defer tx.Rollback()

	if err := ensureActiveServer(ctx, tx, input.ServerID); err != nil {
		return Proxy{}, Mutation{}, err
	}
	if prepared.protocol == ProtocolHysteria2 && prepared.kernel == KernelXray {
		if err := requireHY2KernelCapabilities(ctx, tx, input.ServerID, prepared.kernel, false); err != nil {
			return Proxy{}, Mutation{}, err
		}
	}
	if prepared.listenFamily == ListenFamilyIPv6 {
		state, err := readServerIPv6State(ctx, tx, input.ServerID)
		if err != nil {
			return Proxy{}, Mutation{}, err
		}
		if state.reported && !state.stack {
			return Proxy{}, Mutation{}, ErrIPv6Unavailable
		}
		if prepared.entryHostMode == EntryHostAuto && state.public == "" {
			return Proxy{}, Mutation{}, ErrConnectionAddressUnavailable
		}
	}
	if err := relaystore.ProxyPortAvailable(ctx, tx, input.ServerID, input.ListenPort, prepared.protocol); err != nil {
		if errors.Is(err, relaystore.ErrPortConflict) {
			return Proxy{}, Mutation{}, ErrPortConflict
		}
		return Proxy{}, Mutation{}, err
	}
	if input.PortHoppingEnabled {
		if err := listener.HoppingRangeAvailable(ctx, tx, input.ServerID, input.PortHoppingStart, input.PortHoppingEnd, 0); err != nil {
			if errors.Is(err, listener.ErrConflict) {
				return Proxy{}, Mutation{}, ErrPortConflict
			}
			return Proxy{}, Mutation{}, err
		}
	}
	result, err := tx.ExecContext(ctx,
		`INSERT INTO proxies
		 (server_id, name, protocol, kernel, listen_family, listen_port, entry_host_mode, entry_host, enabled, config_json, created_at, updated_at, node_role)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.ServerID, prepared.name, prepared.protocol, prepared.kernel, prepared.listenFamily, input.ListenPort, prepared.entryHostMode, prepared.entryHost, input.Enabled,
		string(prepared.configJSON), now.Unix(), now.Unix(), prepared.nodeRole,
	)
	if isUniqueConstraint(err) || listener.IsConflict(err) {
		return Proxy{}, Mutation{}, ErrPortConflict
	}
	if err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("create proxy: %w", err)
	}
	proxyID, err := result.LastInsertId()
	if err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("read proxy id: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO clients
		 (proxy_id, name, credential_json, client_udp443, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 1, ?, ?)`,
		proxyID, prepared.clientName, string(prepared.credentialJSON), input.FirstClientUDP443, now.Unix(), now.Unix(),
	); err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("create first proxy client: %w", err)
	}
	version, err := bumpVersion(ctx, tx, input.ServerID, now)
	if err != nil {
		return Proxy{}, Mutation{}, err
	}
	if err := operation.RecordTx(ctx, tx, input.ServerID, "proxy", proxyID, "create", version, now); err != nil {
		return Proxy{}, Mutation{}, err
	}
	if err := tx.Commit(); err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("commit proxy creation: %w", err)
	}
	value, err := s.Get(ctx, proxyID)
	if err != nil {
		return Proxy{}, Mutation{}, err
	}
	return value, Mutation{ServerID: input.ServerID, Version: version}, nil
}

func (s *Service) List(ctx context.Context) ([]Proxy, error) {
	return s.list(ctx, "")
}

func (s *Service) ListDistributable(ctx context.Context) ([]Proxy, error) {
	return s.list(ctx, " AND servers.created_by_role = 'admin'")
}

func (s *Service) list(ctx context.Context, originCondition string) ([]Proxy, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT proxies.id, proxies.server_id, servers.name, system_info.ipv4, system_info.ipv6,
		 system_info.public_ipv4, system_info.public_ipv6, proxies.name, proxies.protocol, proxies.listen_family, proxies.listen_port,
		 proxies.entry_host_mode, proxies.entry_host, proxies.enabled,
		 proxies.config_json, proxies.created_at, proxies.updated_at, proxies.node_role, proxies.kernel
		 FROM proxies
		 JOIN servers ON servers.id = proxies.server_id
		 LEFT JOIN server_system_info AS system_info ON system_info.server_id = servers.id
		 WHERE servers.archived_at IS NULL`+originCondition+`
		 ORDER BY proxies.created_at DESC, proxies.id DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list proxies: %w", err)
	}
	defer rows.Close()
	values := make([]Proxy, 0)
	for rows.Next() {
		value, _, err := scanProxy(rows)
		if err != nil {
			return nil, fmt.Errorf("scan proxy: %w", err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate proxies: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	migrationRows, err := s.db.QueryContext(ctx, `SELECT proxy_id, target_kernel, status, requested_version FROM hysteria2_kernel_migrations`)
	if err != nil {
		return nil, fmt.Errorf("list Hysteria2 kernel migrations: %w", err)
	}
	defer migrationRows.Close()
	migrations := make(map[int64]KernelMigration)
	for migrationRows.Next() {
		var id int64
		var migration KernelMigration
		if err := migrationRows.Scan(&id, &migration.TargetKernel, &migration.Status, &migration.RequestedVersion); err != nil {
			return nil, err
		}
		migrations[id] = migration
	}
	if err := migrationRows.Err(); err != nil {
		return nil, err
	}
	for i := range values {
		if migration, ok := migrations[values[i].ID]; ok {
			values[i].KernelMigration = &migration
		}
	}
	return values, nil
}

func RequireAdminCreatedProxy(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, proxyID int64) error {
	var role string
	err := query.QueryRowContext(ctx, `SELECT servers.created_by_role
		FROM proxies JOIN servers ON servers.id = proxies.server_id
		WHERE proxies.id = ? AND servers.archived_at IS NULL`, proxyID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read proxy server creator: %w", err)
	}
	if role != "admin" {
		return ErrNotDistributable
	}
	return nil
}

func (s *Service) Get(ctx context.Context, id int64) (Proxy, error) {
	value, _, err := scanProxy(s.db.QueryRowContext(ctx,
		`SELECT proxies.id, proxies.server_id, servers.name, system_info.ipv4, system_info.ipv6,
		 system_info.public_ipv4, system_info.public_ipv6, proxies.name, proxies.protocol, proxies.listen_family, proxies.listen_port,
		 proxies.entry_host_mode, proxies.entry_host, proxies.enabled,
		 proxies.config_json, proxies.created_at, proxies.updated_at, proxies.node_role, proxies.kernel
		 FROM proxies
		 JOIN servers ON servers.id = proxies.server_id
		 LEFT JOIN server_system_info AS system_info ON system_info.server_id = servers.id
		 WHERE proxies.id = ? AND servers.archived_at IS NULL`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Proxy{}, ErrNotFound
	}
	if err != nil {
		return Proxy{}, fmt.Errorf("get proxy: %w", err)
	}
	clients, err := s.ListClients(ctx, id)
	if err != nil {
		return Proxy{}, err
	}
	value.Clients = make([]ClientSummary, 0, len(clients))
	for _, client := range clients {
		value.Clients = append(value.Clients, summarizeClient(client))
	}
	var migration KernelMigration
	err = s.db.QueryRowContext(ctx, `SELECT target_kernel, status, requested_version FROM hysteria2_kernel_migrations WHERE proxy_id = ?`, id).Scan(&migration.TargetKernel, &migration.Status, &migration.RequestedVersion)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Proxy{}, fmt.Errorf("read Hysteria2 kernel migration: %w", err)
	}
	if err == nil {
		value.KernelMigration = &migration
	}
	return value, nil
}

type proxyUpdateQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func prepareUpdate(ctx context.Context, query proxyUpdateQuery, id int64, input UpdateInput) (Proxy, storedConfig, error) {
	value, config, err := getProxyForMutation(ctx, query, id)
	if err != nil {
		return Proxy{}, storedConfig{}, err
	}
	previous := value
	if input.NodeRole != nil {
		if err := noderole.Validate(*input.NodeRole); err != nil {
			return Proxy{}, storedConfig{}, err
		}
		value.NodeRole = *input.NodeRole
	}
	if input.Protocol != nil {
		protocol, protocolErr := normalizeProtocol(*input.Protocol)
		if protocolErr != nil {
			return Proxy{}, storedConfig{}, protocolErr
		}
		if protocol != value.Protocol {
			return Proxy{}, storedConfig{}, ErrImmutableProtocol
		}
	}
	if input.Kernel != nil && *input.Kernel != value.Kernel {
		if value.Protocol != ProtocolHysteria2 || !supportsKernel(value.Protocol, *input.Kernel) {
			return Proxy{}, storedConfig{}, ErrInvalidKernel
		}
		// Either direction requires an Agent that can manage and recover both
		// implementations, even when the selected destination is sing-box.
		if err := requireHY2KernelCapabilities(ctx, query, value.ServerID, *input.Kernel, true); err != nil {
			return Proxy{}, storedConfig{}, err
		}
		value.Kernel = *input.Kernel
	}
	if input.Name != nil {
		value.Name, err = validateName(*input.Name)
		if err != nil {
			return Proxy{}, storedConfig{}, err
		}
	}
	if input.ListenPort != nil {
		if err := validatePort(*input.ListenPort); err != nil {
			return Proxy{}, storedConfig{}, err
		}
		value.ListenPort = *input.ListenPort
	}
	if input.ListenFamily != nil {
		value.ListenFamily, err = normalizeListenFamily(*input.ListenFamily)
		if err != nil {
			return Proxy{}, storedConfig{}, err
		}
	}
	entryHostMode, entryHost := value.EntryHostMode, value.EntryHost
	if input.EntryHostMode != nil {
		entryHostMode = *input.EntryHostMode
	}
	if input.EntryHost != nil {
		entryHost = *input.EntryHost
	}
	value.EntryHostMode, value.EntryHost, err = normalizeEntryHost(entryHostMode, entryHost)
	if err != nil {
		return Proxy{}, storedConfig{}, err
	}
	if err := validateEntryHostFamily(value.ListenFamily, value.EntryHost); err != nil {
		return Proxy{}, storedConfig{}, err
	}
	if value.ListenFamily == ListenFamilyIPv6 && (value.ListenFamily != previous.ListenFamily || value.EntryHostMode != previous.EntryHostMode ||
		value.EntryHost != previous.EntryHost || value.ListenPort != previous.ListenPort || (input.Enabled != nil && *input.Enabled != value.Enabled)) {
		state, stateErr := readServerIPv6State(ctx, query, value.ServerID)
		if stateErr != nil {
			return Proxy{}, storedConfig{}, stateErr
		}
		if state.reported && !state.stack {
			return Proxy{}, storedConfig{}, ErrIPv6Unavailable
		}
		if value.EntryHostMode == EntryHostAuto && state.public == "" {
			return Proxy{}, storedConfig{}, ErrConnectionAddressUnavailable
		}
	}
	if input.Enabled != nil {
		value.Enabled = *input.Enabled
	}
	if value.Protocol != ProtocolHysteria2 && (input.PortHoppingEnabled != nil || input.PortHoppingStart != nil || input.PortHoppingEnd != nil) {
		return Proxy{}, storedConfig{}, ErrInvalidPortHopping
	}
	switch value.Protocol {
	case ProtocolVLESS:
		if input.Method != nil {
			return Proxy{}, storedConfig{}, ErrInvalidShadowsocksMethod
		}
		if err := updateStoredConfig(&config, input); err != nil {
			return Proxy{}, storedConfig{}, err
		}
	case ProtocolShadowsocks:
		if config.Shadowsocks == nil {
			return Proxy{}, storedConfig{}, errors.New("invalid stored Shadowsocks proxy config")
		}
		if input.Method != nil {
			method, methodErr := normalizeShadowsocksMethod(*input.Method)
			if methodErr != nil {
				return Proxy{}, storedConfig{}, methodErr
			}
			if method != config.Shadowsocks.Method {
				return Proxy{}, storedConfig{}, ErrImmutableShadowsocksMethod
			}
		}
		if input.Security != nil || input.TLSMode != nil || input.ServerName != nil || input.Certificate != nil || input.PrivateKey != nil || input.RealityTarget != nil {
			return Proxy{}, storedConfig{}, ErrInvalidShadowsocksUpdate
		}
	case ProtocolHysteria2:
		if config.Hysteria2 == nil || input.Method != nil || input.RealityTarget != nil || (input.Security != nil && *input.Security != SecurityTLS) {
			return Proxy{}, storedConfig{}, ErrInvalidHysteria2
		}
		settings := *config.Hysteria2
		if input.UpMbps != nil {
			settings.UpMbps = *input.UpMbps
		}
		if input.DownMbps != nil {
			settings.DownMbps = *input.DownMbps
		}
		if input.ObfsPassword != nil {
			settings.ObfsPassword = *input.ObfsPassword
		}
		if input.PortHoppingEnabled != nil {
			settings.PortHoppingEnabled = *input.PortHoppingEnabled
		}
		if input.PortHoppingStart != nil {
			settings.PortHoppingStart = *input.PortHoppingStart
		}
		if input.PortHoppingEnd != nil {
			settings.PortHoppingEnd = *input.PortHoppingEnd
		}
		if err := validatePortHopping(&settings, value.ListenPort); err != nil {
			return Proxy{}, storedConfig{}, err
		}
		if settings.UpMbps < 0 || settings.DownMbps < 0 || len(settings.ObfsPassword) > 256 {
			return Proxy{}, storedConfig{}, ErrInvalidHysteria2
		}
		if err := updateStoredConfig(&config, input); err != nil {
			return Proxy{}, storedConfig{}, err
		}
		config.Transport, config.ServerFlow, config.Fingerprint = "", "", ""
		config.Hysteria2 = &settings
	default:
		return Proxy{}, storedConfig{}, ErrInvalidProtocol
	}
	if err := relaystore.ProxyPortAvailable(ctx, query, value.ServerID, value.ListenPort, value.Protocol, value.ID); err != nil {
		if errors.Is(err, relaystore.ErrPortConflict) {
			return Proxy{}, storedConfig{}, ErrPortConflict
		}
		return Proxy{}, storedConfig{}, err
	}
	if config.Hysteria2 != nil && config.Hysteria2.PortHoppingEnabled {
		if err := listener.HoppingRangeAvailable(ctx, query, value.ServerID, config.Hysteria2.PortHoppingStart, config.Hysteria2.PortHoppingEnd, value.ID); err != nil {
			if errors.Is(err, listener.ErrConflict) {
				return Proxy{}, storedConfig{}, ErrPortConflict
			}
			return Proxy{}, storedConfig{}, err
		}
	}
	value.Config = publicConfig(config)
	return value, config, nil
}

// ProxyRuntimeChanged preserves existing configuration update behavior while excluding node role.
func ProxyRuntimeChanged(previous, value Proxy) bool {
	return previous.Kernel != value.Kernel || previous.Name != value.Name || previous.ListenFamily != value.ListenFamily || previous.ListenPort != value.ListenPort ||
		previous.EntryHostMode != value.EntryHostMode || previous.EntryHost != value.EntryHost ||
		previous.Enabled != value.Enabled || previous.Config != value.Config
}

func (s *Service) ValidateUpdate(ctx context.Context, id int64, input UpdateInput) (Proxy, error) {
	value, _, err := prepareUpdate(ctx, s.db, id, input)
	return value, err
}

func (s *Service) Update(ctx context.Context, id int64, input UpdateInput) (Proxy, Mutation, error) {
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("begin proxy update: %w", err)
	}
	defer tx.Rollback()
	previous, previousConfig, err := getProxyForMutation(ctx, tx, id)
	if err != nil {
		return Proxy{}, Mutation{}, err
	}
	value, config, err := prepareUpdate(ctx, tx, id, input)
	if err != nil {
		return Proxy{}, Mutation{}, err
	}
	var pending bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hysteria2_kernel_migrations WHERE proxy_id = ? AND status = 'pending')`, id).Scan(&pending); err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("read Hysteria2 kernel migration: %w", err)
	}
	if pending {
		return Proxy{}, Mutation{}, ErrKernelMigrationPending
	}
	if previous.Kernel != value.Kernel {
		if value.Protocol == ProtocolHysteria2 && value.Kernel == KernelSingbox {
			var referenced bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_published_nodes WHERE target_proxy_id = ?)`, id).Scan(&referenced); err != nil {
				return Proxy{}, Mutation{}, fmt.Errorf("check Hysteria2 subscription references: %w", err)
			}
			if referenced {
				return Proxy{}, Mutation{}, ErrHysteriaSubscriptionMigration
			}
		}
		comparison := value
		comparison.Kernel = previous.Kernel
		if ProxyRuntimeChanged(previous, comparison) || previous.NodeRole != value.NodeRole || !reflect.DeepEqual(previousConfig, config) {
			return Proxy{}, Mutation{}, ErrKernelMigrationSeparate
		}
		version, err := bumpVersion(ctx, tx, value.ServerID, now)
		if err != nil {
			return Proxy{}, Mutation{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO hysteria2_kernel_migrations (proxy_id, source_kernel, target_kernel, requested_version, status)
			VALUES (?, ?, ?, ?, 'pending') ON CONFLICT(proxy_id) DO UPDATE SET source_kernel = excluded.source_kernel,
			target_kernel = excluded.target_kernel, requested_version = excluded.requested_version, status = 'pending'`, id, previous.Kernel, value.Kernel, version); err != nil {
			return Proxy{}, Mutation{}, fmt.Errorf("save Hysteria2 kernel migration: %w", err)
		}
		if err := operation.RecordTx(ctx, tx, value.ServerID, "proxy", id, "update", version, now); err != nil {
			return Proxy{}, Mutation{}, err
		}
		if err := tx.Commit(); err != nil {
			return Proxy{}, Mutation{}, fmt.Errorf("commit Hysteria2 kernel migration: %w", err)
		}
		updated, err := s.Get(ctx, id)
		return updated, Mutation{ServerID: value.ServerID, Version: version}, err
	}
	var version int64
	if ProxyRuntimeChanged(previous, value) || !reflect.DeepEqual(previousConfig, config) {
		configJSON, err := json.Marshal(config)
		if err != nil {
			return Proxy{}, Mutation{}, fmt.Errorf("encode proxy config: %w", err)
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE proxies SET name = ?, listen_family = ?, listen_port = ?, entry_host_mode = ?, entry_host = ?, enabled = ?, config_json = ?, updated_at = ?, node_role = ? WHERE id = ?`,
			value.Name, value.ListenFamily, value.ListenPort, value.EntryHostMode, value.EntryHost, value.Enabled, string(configJSON), now.Unix(), value.NodeRole, id,
		)
		if isUniqueConstraint(err) || listener.IsConflict(err) {
			return Proxy{}, Mutation{}, ErrPortConflict
		}
		if err != nil {
			return Proxy{}, Mutation{}, fmt.Errorf("update proxy: %w", err)
		}
		version, err = bumpVersion(ctx, tx, value.ServerID, now)
		if err != nil {
			return Proxy{}, Mutation{}, err
		}
		if err := operation.RecordTx(ctx, tx, value.ServerID, "proxy", id, "update", version, now); err != nil {
			return Proxy{}, Mutation{}, err
		}
	} else if _, err := tx.ExecContext(ctx, `UPDATE proxies SET node_role = ?, updated_at = ? WHERE id = ?`, value.NodeRole, now.Unix(), id); err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("update proxy node role: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Proxy{}, Mutation{}, fmt.Errorf("commit proxy update: %w", err)
	}
	updated, err := s.Get(ctx, id)
	return updated, Mutation{ServerID: value.ServerID, Version: version}, err
}

func (s *Service) Delete(ctx context.Context, id int64) (Mutation, error) {
	return s.DeleteWithManagedPurge(ctx, id, true)
}

func (s *Service) ValidateDeleteWithManagedPurge(ctx context.Context, id int64, allowManagedPurge bool) error {
	_, err := validateDelete(ctx, s.db, id, allowManagedPurge)
	return err
}

func (s *Service) DeleteWithManagedPurge(ctx context.Context, id int64, allowManagedPurge bool) (Mutation, error) {
	now := s.now().UTC().Truncate(time.Second)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Mutation{}, fmt.Errorf("begin proxy deletion: %w", err)
	}
	defer tx.Rollback()
	mutation, err := s.DeleteWithManagedPurgeTx(ctx, tx, id, allowManagedPurge, now)
	if err != nil {
		return Mutation{}, err
	}
	if err := tx.Commit(); err != nil {
		return Mutation{}, fmt.Errorf("commit proxy deletion: %w", err)
	}
	return mutation, nil
}

// DeleteWithManagedPurgeTx validates and deletes a Proxy in the caller's transaction.
func (s *Service) DeleteWithManagedPurgeTx(ctx context.Context, tx *sql.Tx, id int64, allowManagedPurge bool, now time.Time) (Mutation, error) {
	value, err := validateDelete(ctx, tx, id, allowManagedPurge)
	if err != nil {
		return Mutation{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM proxies WHERE id = ?`, id); err != nil {
		return Mutation{}, fmt.Errorf("delete proxy: %w", err)
	}
	version, err := bumpVersion(ctx, tx, value.ServerID, now)
	if err != nil {
		return Mutation{}, err
	}
	if err := operation.RecordTx(ctx, tx, value.ServerID, "proxy", id, "delete", version, now); err != nil {
		return Mutation{}, err
	}
	return Mutation{ServerID: value.ServerID, Version: version}, nil
}

func validateDelete(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64, allowManagedPurge bool) (Proxy, error) {
	value, _, err := getProxyForMutation(ctx, query, id)
	if err != nil {
		return Proxy{}, err
	}
	var pending bool
	if err := query.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hysteria2_kernel_migrations WHERE proxy_id = ? AND status = 'pending')`, id).Scan(&pending); err != nil {
		return Proxy{}, err
	}
	if pending {
		return Proxy{}, ErrKernelMigrationPending
	}
	var subscriptionReferenced bool
	if err := query.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM subscription_published_nodes
		WHERE target_proxy_id = ?
	)`, id).Scan(&subscriptionReferenced); err != nil {
		return Proxy{}, fmt.Errorf("check subscription published node proxy references: %w", err)
	}
	if subscriptionReferenced {
		return Proxy{}, ErrReferencedBySubscription
	}
	referenced, err := relaystore.IsProxyReferenced(ctx, query, id)
	if err != nil {
		return Proxy{}, err
	}
	if referenced {
		return Proxy{}, ErrReferencedByRelay
	}
	var proxyCount int
	if err := query.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM proxies WHERE server_id = ?`, value.ServerID,
	).Scan(&proxyCount); err != nil {
		return Proxy{}, fmt.Errorf("count server proxies: %w", err)
	}
	if proxyCount == 1 && !allowManagedPurge {
		return Proxy{}, ErrManagedRuntimePurgeUnsupported
	}
	return value, nil
}

func scanProxy(row rowScanner) (Proxy, storedConfig, error) {
	var value Proxy
	var ipv4JSON, ipv6JSON, publicIPv4, publicIPv6 sql.NullString
	var enabled int
	var configJSON string
	var createdAt, updatedAt int64
	if err := row.Scan(&value.ID, &value.ServerID, &value.ServerName, &ipv4JSON, &ipv6JSON,
		&publicIPv4, &publicIPv6, &value.Name, &value.Protocol, &value.ListenFamily, &value.ListenPort, &value.EntryHostMode, &value.EntryHost, &enabled,
		&configJSON, &createdAt, &updatedAt, &value.NodeRole, &value.Kernel); err != nil {
		return Proxy{}, storedConfig{}, err
	}
	if !supportsKernel(value.Protocol, value.Kernel) {
		return Proxy{}, storedConfig{}, ErrInvalidKernel
	}
	entryHostMode, entryHost, err := normalizeEntryHost(value.EntryHostMode, value.EntryHost)
	if err != nil || entryHostMode != value.EntryHostMode || entryHost != value.EntryHost {
		return Proxy{}, storedConfig{}, errors.New("invalid stored proxy entry host")
	}
	listenFamily, err := normalizeListenFamily(value.ListenFamily)
	if err != nil || listenFamily != value.ListenFamily || validateEntryHostFamily(listenFamily, entryHost) != nil {
		return Proxy{}, storedConfig{}, errors.New("invalid stored proxy listen family")
	}
	config, err := decodeConfig(value.Protocol, configJSON)
	if err != nil {
		return Proxy{}, storedConfig{}, err
	}
	value.ServerPublicIPv4 = publicIPv4.String
	value.Enabled = enabled != 0
	value.Config = publicConfig(config)
	value.CreatedAt = time.Unix(createdAt, 0).UTC()
	value.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	_ = json.Unmarshal([]byte(ipv4JSON.String), &value.ServerIPv4)
	_ = json.Unmarshal([]byte(ipv6JSON.String), &value.ServerIPv6)
	if value.ServerIPv4 == nil {
		value.ServerIPv4 = []string{}
	}
	if value.ServerIPv6 == nil {
		value.ServerIPv6 = []string{}
	}
	value.ServerPublicIPv6 = netutil.EffectivePublicIPv6(publicIPv6.String, value.ServerIPv6)
	value.EntryAddress, err = resolveEntryAddress(value.ListenFamily, value.EntryHostMode, value.EntryHost, value.ServerPublicIPv4, value.ServerPublicIPv6)
	if err != nil && !errors.Is(err, ErrConnectionAddressUnavailable) {
		return Proxy{}, storedConfig{}, err
	}
	return value, config, nil
}

func getProxyForMutation(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) (Proxy, storedConfig, error) {
	var decommissionStatus string
	err := query.QueryRowContext(ctx,
		`SELECT servers.decommission_status FROM proxies
		 JOIN servers ON servers.id = proxies.server_id
		 WHERE proxies.id = ? AND servers.archived_at IS NULL`, id,
	).Scan(&decommissionStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return Proxy{}, storedConfig{}, ErrNotFound
	}
	if err != nil {
		return Proxy{}, storedConfig{}, fmt.Errorf("read proxy server lifecycle: %w", err)
	}
	if decommissionStatus != "" {
		return Proxy{}, storedConfig{}, ErrServerDecommissioning
	}
	value, config, err := scanProxy(query.QueryRowContext(ctx,
		`SELECT proxies.id, proxies.server_id, servers.name, system_info.ipv4, system_info.ipv6,
		 system_info.public_ipv4, system_info.public_ipv6, proxies.name, proxies.protocol, proxies.listen_family, proxies.listen_port,
		 proxies.entry_host_mode, proxies.entry_host, proxies.enabled,
		 proxies.config_json, proxies.created_at, proxies.updated_at, proxies.node_role, proxies.kernel
		 FROM proxies JOIN servers ON servers.id = proxies.server_id
		 LEFT JOIN server_system_info AS system_info ON system_info.server_id = servers.id
		 WHERE proxies.id = ? AND servers.archived_at IS NULL`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Proxy{}, storedConfig{}, ErrNotFound
	}
	if err != nil {
		return Proxy{}, storedConfig{}, fmt.Errorf("read proxy: %w", err)
	}
	return value, config, nil
}

func ensureActiveServer(ctx context.Context, tx *sql.Tx, serverID int64) error {
	var id int64
	var decommissionStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT id, decommission_status FROM servers WHERE id = ? AND archived_at IS NULL`, serverID,
	).Scan(&id, &decommissionStatus); errors.Is(err, sql.ErrNoRows) {
		return ErrServerNotFound
	} else if err != nil {
		return fmt.Errorf("read proxy server: %w", err)
	}
	if decommissionStatus != "" {
		return ErrServerDecommissioning
	}
	return nil
}

type serverIPv6State struct {
	reported bool
	stack    bool
	public   string
}

func readServerIPv6State(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, serverID int64) (serverIPv6State, error) {
	var systemInfoID sql.NullInt64
	var publicIPv6, ipv6JSON sql.NullString
	err := query.QueryRowContext(ctx,
		`SELECT system_info.server_id, system_info.public_ipv6, system_info.ipv6 FROM servers
		 LEFT JOIN server_system_info AS system_info ON system_info.server_id = servers.id
		 WHERE servers.id = ? AND servers.archived_at IS NULL`, serverID,
	).Scan(&systemInfoID, &publicIPv6, &ipv6JSON)
	if errors.Is(err, sql.ErrNoRows) {
		return serverIPv6State{}, ErrServerNotFound
	}
	if err != nil {
		return serverIPv6State{}, fmt.Errorf("read server IPv6 state: %w", err)
	}
	var addresses []string
	_ = json.Unmarshal([]byte(ipv6JSON.String), &addresses)
	public := netutil.EffectivePublicIPv6(publicIPv6.String, addresses)
	return serverIPv6State{
		reported: systemInfoID.Valid,
		stack:    netutil.HasIPv6Stack(addresses) || public != "",
		public:   public,
	}, nil
}

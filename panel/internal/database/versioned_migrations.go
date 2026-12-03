package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const LatestSchemaVersion = 57

const serverCategoriesStatement = `CREATE TABLE IF NOT EXISTS server_categories (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE COLLATE NOCASE, sort_order INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`
const serverCategoryAssignmentsStatement = `CREATE TABLE IF NOT EXISTS server_category_assignments (server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE, category_id INTEGER NOT NULL REFERENCES server_categories(id) ON DELETE CASCADE, created_at INTEGER NOT NULL, PRIMARY KEY (server_id, category_id))`
const serverCategoryAssignmentsIndexStatement = `CREATE INDEX IF NOT EXISTS idx_server_category_assignments_category_id ON server_category_assignments(category_id)`

func createServerCategories(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{serverCategoriesStatement, serverCategoryAssignmentsStatement, serverCategoryAssignmentsIndexStatement} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

const hysteria2KernelMigrationsStatement = `CREATE TABLE IF NOT EXISTS hysteria2_kernel_migrations (
	proxy_id INTEGER PRIMARY KEY REFERENCES proxies(id) ON DELETE CASCADE,
	source_kernel TEXT NOT NULL CHECK (source_kernel IN ('xray', 'sing-box')),
	target_kernel TEXT NOT NULL CHECK (target_kernel IN ('xray', 'sing-box')),
	requested_version INTEGER NOT NULL CHECK (requested_version > 0),
	status TEXT NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
	CHECK (source_kernel != target_kernel)
)`

const chinaInboundWhitelistStatement = `CREATE TABLE IF NOT EXISTS server_china_inbound_whitelist (
	server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
	address TEXT NOT NULL,
	remark TEXT NOT NULL DEFAULT '',
	position INTEGER NOT NULL,
	PRIMARY KEY (server_id, address), UNIQUE (server_id, position)
)`

type migration struct {
	version            int
	name               string
	up                 func(context.Context, *sql.Tx) error
	disableForeignKeys bool
}

var migrations = []migration{
	{version: 1, name: "legacy_baseline", up: createBaselineSchema},
	{version: 2, name: "server_listener_reservations", up: createListenerReservations},
	{version: 3, name: "configuration_operations", up: createConfigurationOperations},
	{version: 4, name: "subscription_templates_and_routing_presets", up: createSubscriptionConfiguration},
	{version: 5, name: "audit_logs", up: createAuditLogs},
	{version: 6, name: "materialize_subscription_plan_routing", up: materializeSubscriptionPlanRouting},
	{version: 7, name: "routing_presets_as_runtime_profiles", up: migrateRoutingPresetsAsRuntimeProfiles},
	{version: 8, name: "personal_subscriptions", up: createPersonalSubscriptions},
	{version: 9, name: "personal_subscription_node_instances", up: migratePersonalSubscriptionNodeInstances},
	{version: 10, name: "routing_bindings", up: migrateRoutingBindings},
	{version: 11, name: "monitor_probes", up: createMonitorProbes},
	{version: 12, name: "monitor_probe_default_on", up: addMonitorProbeDefaultOn},
	{version: 13, name: "user_landing_order", up: createUserLandingOrder},
	{version: 14, name: "case_sensitive_usernames", up: migrateCaseSensitiveUsernames, disableForeignKeys: true},
	{version: 15, name: "user_account_order", up: createUserAccountOrder},
	{version: 16, name: "telegram_notifications", up: createNotifications},
	{version: 17, name: "server_access_management_users", up: cleanupServerAccessUsers},
	{version: 18, name: "materialize_default_probe_assignments", up: materializeDefaultProbeAssignments},
	{version: 19, name: "subscription_client_templates", up: migrateSubscriptionClientTemplates},
	{version: 20, name: "shared_text_rule_providers", up: migrateSharedTextRuleProviders},
	{version: 21, name: "server_bound_domain", up: addServerBoundDomain},
	{version: 22, name: "dual_stack_entry_addresses", up: migrateDualStackEntryAddresses},
	{version: 23, name: "improve_default_cn_routing", up: improveDefaultCNRouting},
	{version: 24, name: "mail_settings", up: createMailSettings},
	{version: 25, name: "rename_user_role_to_carpool", up: renameUserRoleToCarpool, disableForeignKeys: true},
	{version: 26, name: "account_email_verification", up: createAccountEmailVerification},
	{version: 27, name: "account_email_password_reset", up: extendAccountTokensForPasswordReset},
	{version: 28, name: "subscription_list_order", up: createSubscriptionListOrder},
	{version: 29, name: "node_roles", up: addNodeRoles},
	{version: 30, name: "server_network_metadata", up: addServerNetworkMetadata},
	{version: 31, name: "server_system_info_country", up: addServerSystemInfoCountry},
	{version: 32, name: "carpool_node_assignments", up: createCarpoolNodeAssignments},
	{version: 33, name: "server_country_override", up: addServerCountryOverride},
	{version: 34, name: "mcp_access", up: createMCPAccess},
	{version: 35, name: "mcp_change_plans", up: createMCPChangePlans},
	{version: 36, name: "retire_mcp_approvals", up: retireMCPApprovals},
	{version: 37, name: "remote_subscription_sources", up: createRemoteSubscriptions},
	{version: 38, name: "personal_remote_sources", up: migratePersonalRemoteSources},
	{version: 39, name: "manual_remote_sources", up: addManualRemoteSourceMode},
	{version: 40, name: "china_inbound_whitelist", up: createChinaInboundWhitelist},
	{version: 41, name: "personal_node_dialer_proxy", up: addPersonalNodeDialerProxy},
	{version: 42, name: "socks5_external_nodes", up: migrateSOCKS5ExternalNodes, disableForeignKeys: true},
	{version: 43, name: "remote_subscription_connectors", up: addRemoteSubscriptionConnectors},
	{version: 44, name: "connector_proxy_settings", up: createConnectorProxySettings},
	{version: 45, name: "remove_subscription_connectors", up: removeSubscriptionConnectors},
	{version: 46, name: "personal_shadowrocket_defaults", up: addPersonalShadowrocketDefaults},
	{version: 47, name: "optional_personal_node_names", up: allowAutomaticPersonalNodeNames},
	{version: 48, name: "agent_component_results", up: addAgentComponentResults},
	{version: 49, name: "proxy_kernel", up: addProxyKernel},
	{version: 50, name: "hysteria2_proxy_listeners", up: migrateHysteria2ProxyListeners, disableForeignKeys: true},
	{version: 51, name: "hysteria2_port_hopping_conflicts", up: addHysteria2PortHoppingConflicts},
	{version: 52, name: "hysteria2_udp_hopping_constraints", up: updateHysteria2PortHoppingConflicts},
	{version: 53, name: "hysteria2_kernel_migrations", up: createHysteria2KernelMigrations},
	{version: 54, name: "server_vendor", up: addServerVendor},
	{version: 55, name: "server_categories", up: createServerCategories},
	{version: 56, name: "personal_airport_dns", up: addPersonalAirportDNS},
	{version: 57, name: "server_category_sort_order", up: addServerCategorySortOrder},
}

func addServerCategorySortOrder(ctx context.Context, tx *sql.Tx) error {
	exists, err := migrationColumnExists(ctx, tx, "server_categories", "sort_order")
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE server_categories ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("add server_categories.sort_order: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE server_categories SET sort_order = id WHERE sort_order = 0`); err != nil {
		return fmt.Errorf("backfill server_categories.sort_order: %w", err)
	}
	return nil
}

func addPersonalAirportDNS(ctx context.Context, tx *sql.Tx) error {
	for _, column := range []struct{ table, name, definition string }{
		{"remote_subscription_sources", "hosts_ciphertext", `TEXT`},
		{"remote_subscription_sources", "hosts_status", `TEXT NOT NULL DEFAULT 'unknown' CHECK(hosts_status IN ('unknown','available','absent','unsupported'))`},
		{"personal_subscription_groups", "airport_dns_source_id", `INTEGER REFERENCES remote_subscription_sources(id) ON DELETE SET NULL`},
	} {
		exists, err := migrationColumnExists(ctx, tx, column.table, column.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := tx.ExecContext(ctx, `ALTER TABLE `+column.table+` ADD COLUMN `+column.name+` `+column.definition); err != nil {
			return err
		}
	}
	return nil
}

func addServerVendor(ctx context.Context, tx *sql.Tx) error {
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('servers') WHERE name = 'vendor'`).Scan(&exists); err != nil {
		return fmt.Errorf("check server vendor column: %w", err)
	}
	if exists != 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE servers ADD COLUMN vendor TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add server vendor: %w", err)
	}
	return nil
}

func createHysteria2KernelMigrations(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, hysteria2KernelMigrationsStatement)
	return err
}

func migrateHysteria2ProxyListeners(ctx context.Context, tx *sql.Tx) error {
	var sequence sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(seq) FROM sqlite_sequence WHERE name='proxies'`).Scan(&sequence); err != nil {
		return err
	}
	for _, statement := range []string{
		`DROP TRIGGER IF EXISTS listener_hopping_insert_conflict`,
		`DROP TRIGGER IF EXISTS listener_hopping_update_conflict`,
		`CREATE TABLE proxies_v50 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			protocol TEXT NOT NULL CHECK (protocol IN ('vless','shadowsocks','hysteria2')),
			kernel TEXT NOT NULL DEFAULT 'xray' CHECK (kernel IN ('xray','sing-box')),
			listen_family TEXT NOT NULL DEFAULT 'ipv4' CHECK (listen_family IN ('ipv4','ipv6')),
			listen_port INTEGER NOT NULL CHECK (listen_port BETWEEN 1 AND 65535),
			entry_host_mode TEXT NOT NULL DEFAULT 'auto' CHECK (entry_host_mode IN ('auto','manual')),
			entry_host TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0,1)),
			config_json TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
			node_role TEXT NOT NULL DEFAULT 'direct' CHECK (node_role IN ('direct','landing'))
		)`,
		`INSERT INTO proxies_v50 (id,server_id,name,protocol,kernel,listen_family,listen_port,entry_host_mode,entry_host,enabled,config_json,created_at,updated_at,node_role)
		 SELECT id,server_id,name,protocol,kernel,listen_family,listen_port,entry_host_mode,entry_host,enabled,config_json,created_at,updated_at,node_role FROM proxies`,
		`DROP TABLE proxies`,
		`ALTER TABLE proxies_v50 RENAME TO proxies`,
		`CREATE INDEX idx_proxies_server_id ON proxies(server_id)`,
		`CREATE TRIGGER proxies_listener_insert AFTER INSERT ON proxies BEGIN
		 INSERT INTO server_listener_reservations (server_id,resource_type,resource_id,port,network,created_at)
		 VALUES (NEW.server_id,'proxy',NEW.id,NEW.listen_port,CASE NEW.protocol WHEN 'shadowsocks' THEN 'both' WHEN 'hysteria2' THEN 'udp' ELSE 'tcp' END,NEW.created_at); END`,
		`CREATE TRIGGER proxies_listener_update AFTER UPDATE OF server_id,listen_port,protocol ON proxies BEGIN
		 UPDATE server_listener_reservations SET server_id=NEW.server_id,port=NEW.listen_port,
		 network=CASE NEW.protocol WHEN 'shadowsocks' THEN 'both' WHEN 'hysteria2' THEN 'udp' ELSE 'tcp' END
		 WHERE resource_type='proxy' AND resource_id=NEW.id; END`,
		`CREATE TRIGGER proxies_listener_delete AFTER DELETE ON proxies BEGIN
		 DELETE FROM server_listener_reservations WHERE resource_type='proxy' AND resource_id=OLD.id; END`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if sequence.Valid {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sqlite_sequence(name,seq) SELECT 'proxies',? WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name='proxies')`, sequence.Int64); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq=MAX(seq,?) WHERE name='proxies'`, sequence.Int64); err != nil {
			return err
		}
	}
	return nil
}

func addProxyKernel(ctx context.Context, tx *sql.Tx) error {
	exists, err := migrationColumnExists(ctx, tx, "proxies", "kernel")
	if err != nil || exists {
		return err
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE proxies ADD COLUMN kernel TEXT NOT NULL DEFAULT 'xray' CHECK (kernel IN ('xray', 'sing-box'))`)
	return err
}

func addAgentComponentResults(ctx context.Context, tx *sql.Tx) error {
	exists, err := migrationColumnExists(ctx, tx, "agents", "config_components_json")
	if err != nil || exists {
		return err
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE agents ADD COLUMN config_components_json TEXT NOT NULL DEFAULT '{}'`)
	return err
}

func allowAutomaticPersonalNodeNames(ctx context.Context, tx *sql.Tx) error {
	var sequence sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(seq) FROM sqlite_sequence WHERE name='personal_subscription_nodes'`).Scan(&sequence); err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE TABLE personal_subscription_nodes_v47 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			group_id INTEGER NOT NULL REFERENCES personal_subscription_groups(id) ON DELETE CASCADE,
			source_type TEXT NOT NULL CHECK (source_type IN ('proxy', 'relay', 'landing', 'remote_source', 'remote_node')),
			source_id INTEGER NOT NULL CHECK (source_id > 0), display_name TEXT CHECK (display_name IS NULL OR display_name != ''),
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)), position INTEGER NOT NULL CHECK (position > 0),
			entry_host TEXT CHECK (entry_host IS NULL OR entry_host != ''),
			entry_port INTEGER CHECK (entry_port IS NULL OR entry_port BETWEEN 1 AND 65535),
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, dialer_proxy TEXT NOT NULL DEFAULT '',
			UNIQUE (group_id, display_name), UNIQUE (group_id, position))`,
		`INSERT INTO personal_subscription_nodes_v47 (id,group_id,source_type,source_id,display_name,enabled,position,entry_host,entry_port,created_at,updated_at,dialer_proxy)
		 SELECT id,group_id,source_type,source_id,NULLIF(display_name,''),enabled,position,entry_host,entry_port,created_at,updated_at,dialer_proxy
		 FROM personal_subscription_nodes`,
		`DROP TABLE personal_subscription_nodes`,
		`ALTER TABLE personal_subscription_nodes_v47 RENAME TO personal_subscription_nodes`,
		`CREATE INDEX idx_personal_subscription_nodes_source ON personal_subscription_nodes(source_type, source_id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if sequence.Valid {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sqlite_sequence(name,seq) SELECT 'personal_subscription_nodes',? WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name='personal_subscription_nodes')`, sequence.Int64); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq=MAX(seq,?) WHERE name='personal_subscription_nodes'`, sequence.Int64)
		return err
	}
	return nil
}

func addPersonalShadowrocketDefaults(ctx context.Context, tx *sql.Tx) error {
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('personal_subscription_groups') WHERE name='shadowrocket_defaults_json'`).Scan(&exists); err != nil || exists != 0 {
		return err
	}
	_, err := tx.ExecContext(ctx, `ALTER TABLE personal_subscription_groups ADD COLUMN shadowrocket_defaults_json TEXT NOT NULL DEFAULT '{}'
		CHECK (json_valid(shadowrocket_defaults_json) AND json_type(shadowrocket_defaults_json) = 'object')`)
	return err
}

func removeSubscriptionConnectors(ctx context.Context, tx *sql.Tx) error {
	// Keep the existing source and node rows, including the encrypted URL.
	// Manual mode keeps provider URLs outside the network refresh scheduler.
	for _, statement := range []string{
		`UPDATE remote_subscription_sources SET source_mode='manual', refresh_method='server',
			connector_id=NULL, refresh_claim='', refresh_lease_until=NULL, last_error=''
			WHERE refresh_method='local_connector'`,
		`ALTER TABLE remote_subscription_sources DROP COLUMN connector_id`,
		`ALTER TABLE remote_subscription_sources DROP COLUMN refresh_method`,
		`DROP TABLE remote_subscription_connectors`,
		`DROP TABLE connector_proxy_settings`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func createConnectorProxySettings(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS connector_proxy_settings (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		trusted_proxy_ips_json TEXT NOT NULL
	)`)
	return err
}

func addRemoteSubscriptionConnectors(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS remote_subscription_connectors (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			pair_expires_at INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_remote_subscription_connectors_owner ON remote_subscription_connectors(owner_user_id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	for _, column := range []struct{ name, definition string }{
		{"refresh_method", `TEXT NOT NULL DEFAULT 'server'
			CHECK(refresh_method IN ('server','local_connector') AND (source_mode='url' OR refresh_method='server'))`},
		{"connector_id", `INTEGER REFERENCES remote_subscription_connectors(id) ON DELETE SET NULL
			CHECK(connector_id IS NULL OR refresh_method='local_connector')`},
	} {
		exists, err := migrationColumnExists(ctx, tx, "remote_subscription_sources", column.name)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := tx.ExecContext(ctx, `ALTER TABLE remote_subscription_sources ADD COLUMN `+column.name+" "+column.definition); err != nil {
				return err
			}
		}
	}
	return nil
}

func migrateSOCKS5ExternalNodes(ctx context.Context, tx *sql.Tx) error {
	var sequence int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'landing_nodes'), 0)`).Scan(&sequence); err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE TABLE landing_nodes_v42 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_user_id INTEGER NOT NULL REFERENCES users(id),
			name TEXT NOT NULL,
			visibility TEXT NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'public')),
			protocol TEXT NOT NULL CHECK (protocol IN ('vless', 'shadowsocks', 'socks5')),
			host TEXT NOT NULL,
			port INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
			uri TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			node_role TEXT NOT NULL DEFAULT 'direct' CHECK (node_role IN ('direct', 'landing'))
		)`,
		`INSERT INTO landing_nodes_v42 (id, owner_user_id, name, visibility, protocol, host, port, uri, created_at, updated_at, node_role)
		 SELECT id, owner_user_id, name, visibility, protocol, host, port, uri, created_at, updated_at, node_role FROM landing_nodes`,
		`DROP TABLE landing_nodes`,
		`ALTER TABLE landing_nodes_v42 RENAME TO landing_nodes`,
		`CREATE INDEX idx_landing_nodes_owner_user_id ON landing_nodes(owner_user_id)`,
		`CREATE INDEX idx_landing_nodes_visibility ON landing_nodes(visibility)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate external node protocols: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sqlite_sequence(name, seq)
		SELECT 'landing_nodes', ? WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'landing_nodes')`, sequence); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = MAX(seq, ?) WHERE name = 'landing_nodes'`, sequence)
	return err
}

func addPersonalNodeDialerProxy(ctx context.Context, tx *sql.Tx) error {
	exists, err := migrationColumnExists(ctx, tx, "personal_subscription_nodes", "dialer_proxy")
	if err != nil || exists {
		return err
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE personal_subscription_nodes ADD COLUMN dialer_proxy TEXT NOT NULL DEFAULT ''`)
	return err
}

func createChinaInboundWhitelist(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, chinaInboundWhitelistStatement)
	return err
}

func addManualRemoteSourceMode(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(remote_subscription_sources)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &kind, &notnull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "source_mode" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE remote_subscription_sources ADD COLUMN source_mode TEXT NOT NULL DEFAULT 'url' CHECK(source_mode IN ('url','manual'))`)
	return err
}

func migratePersonalRemoteSources(ctx context.Context, tx *sql.Tx) error {
	var sequence sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(seq) FROM sqlite_sequence WHERE name='personal_subscription_nodes'`).Scan(&sequence); err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE TABLE personal_subscription_nodes_v38 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			group_id INTEGER NOT NULL REFERENCES personal_subscription_groups(id) ON DELETE CASCADE,
			source_type TEXT NOT NULL CHECK (source_type IN ('proxy', 'relay', 'landing', 'remote_source', 'remote_node')),
			source_id INTEGER NOT NULL CHECK (source_id > 0), display_name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)), position INTEGER NOT NULL CHECK (position > 0),
			entry_host TEXT CHECK (entry_host IS NULL OR entry_host != ''),
			entry_port INTEGER CHECK (entry_port IS NULL OR entry_port BETWEEN 1 AND 65535),
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
			UNIQUE (group_id, display_name), UNIQUE (group_id, position))`,
		`INSERT INTO personal_subscription_nodes_v38 SELECT * FROM personal_subscription_nodes`,
		`DROP TABLE personal_subscription_nodes`,
		`ALTER TABLE personal_subscription_nodes_v38 RENAME TO personal_subscription_nodes`,
		`CREATE INDEX idx_personal_subscription_nodes_source ON personal_subscription_nodes(source_type, source_id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate personal remote sources: %w", err)
		}
	}
	if sequence.Valid {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sqlite_sequence(name,seq) SELECT 'personal_subscription_nodes',? WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name='personal_subscription_nodes')`, sequence.Int64); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq=MAX(seq,?) WHERE name='personal_subscription_nodes'`, sequence.Int64); err != nil {
			return err
		}
	}
	return nil
}

func createRemoteSubscriptions(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS remote_subscription_sources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			url_ciphertext TEXT NOT NULL,
			user_agent TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0, 1)),
			interval_seconds INTEGER NOT NULL CHECK(interval_seconds BETWEEN 300 AND 604800 AND interval_seconds % 60 = 0),
			last_attempt_at INTEGER,
			last_success_at INTEGER,
			refresh_claim TEXT NOT NULL DEFAULT '',
			refresh_lease_until INTEGER,
			last_error TEXT NOT NULL DEFAULT '',
			warnings_json TEXT NOT NULL DEFAULT '[]',
			upload INTEGER, download INTEGER, total INTEGER, expire INTEGER,
			revision INTEGER NOT NULL DEFAULT 1,
			cache_generation INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_remote_subscription_sources_owner ON remote_subscription_sources(owner_user_id, id)`,
		`CREATE TABLE IF NOT EXISTS remote_subscription_nodes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_id INTEGER NOT NULL REFERENCES remote_subscription_sources(id) ON DELETE CASCADE,
			identity TEXT NOT NULL,
			original_name TEXT NOT NULL,
			display_name TEXT NOT NULL,
			protocol TEXT NOT NULL,
			format TEXT NOT NULL,
			payload_ciphertext TEXT NOT NULL,
			position INTEGER NOT NULL CHECK(position >= 0),
			generation INTEGER NOT NULL,
			UNIQUE(source_id, identity)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_remote_subscription_nodes_source ON remote_subscription_nodes(source_id, position, id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// Older write tokens authorized only server.rename. Do not silently broaden
// their authority when read_write becomes a general management scope.
func retireMCPApprovals(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `UPDATE mcp_change_plans SET status='revoked' WHERE status IN ('pending','approved')`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE mcp_tokens SET access_scope='read' WHERE access_scope='read_write'`); err != nil {
		return err
	}
	return nil
}

func createMCPChangePlans(ctx context.Context, tx *sql.Tx) error {
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('mcp_settings') WHERE name='write_enabled'`).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE mcp_settings ADD COLUMN write_enabled INTEGER NOT NULL DEFAULT 0 CHECK (write_enabled IN (0, 1))`); err != nil {
			return err
		}
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('mcp_tokens') WHERE name='access_scope'`).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE mcp_tokens ADD COLUMN access_scope TEXT NOT NULL DEFAULT 'read' CHECK(access_scope IN ('read','read_write'))`); err != nil {
			return err
		}
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS server_change_revisions (server_id INTEGER PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE, revision INTEGER NOT NULL DEFAULT 1)`,
		`INSERT OR IGNORE INTO server_change_revisions(server_id,revision) SELECT id,1 FROM servers`,
		`CREATE TRIGGER IF NOT EXISTS server_change_revision_create AFTER INSERT ON servers BEGIN INSERT INTO server_change_revisions(server_id,revision) VALUES(NEW.id,1); END`,
		`CREATE TRIGGER IF NOT EXISTS server_change_revision AFTER UPDATE ON servers
		 WHEN OLD.name IS NOT NEW.name OR OLD.visibility IS NOT NEW.visibility OR OLD.owner_user_id IS NOT NEW.owner_user_id
		 OR OLD.bandwidth_mbps IS NOT NEW.bandwidth_mbps OR OLD.network_stack IS NOT NEW.network_stack
		 OR OLD.country_override_code IS NOT NEW.country_override_code OR OLD.bound_domain_ipv4 IS NOT NEW.bound_domain_ipv4 OR OLD.bound_domain_ipv6 IS NOT NEW.bound_domain_ipv6
		 OR OLD.outbound_preference IS NOT NEW.outbound_preference OR OLD.block_china_inbound IS NOT NEW.block_china_inbound
		 OR OLD.archived_at IS NOT NEW.archived_at OR OLD.decommission_status IS NOT NEW.decommission_status
		 OR OLD.expires_at IS NOT NEW.expires_at OR OLD.renewal_period_months IS NOT NEW.renewal_period_months
		 OR OLD.auto_renew IS NOT NEW.auto_renew OR OLD.renewal_anchor_day IS NOT NEW.renewal_anchor_day
		 OR OLD.monthly_traffic_limit_bytes IS NOT NEW.monthly_traffic_limit_bytes OR OLD.traffic_count_mode IS NOT NEW.traffic_count_mode
		 OR OLD.traffic_reset_day IS NOT NEW.traffic_reset_day OR OLD.traffic_reset_time IS NOT NEW.traffic_reset_time BEGIN
		 UPDATE server_change_revisions SET revision = revision + 1 WHERE server_id = NEW.id; END`,
		`CREATE TRIGGER IF NOT EXISTS server_access_revision_add AFTER INSERT ON server_access BEGIN UPDATE server_change_revisions SET revision=revision+1 WHERE server_id=NEW.server_id; END`,
		`CREATE TRIGGER IF NOT EXISTS server_access_revision_remove AFTER DELETE ON server_access BEGIN UPDATE server_change_revisions SET revision=revision+1 WHERE server_id=OLD.server_id; END`,
		`CREATE TABLE IF NOT EXISTS mcp_token_capabilities (token_id INTEGER NOT NULL REFERENCES mcp_tokens(id),
		 capability TEXT NOT NULL CHECK (capability = 'server.rename'), PRIMARY KEY(token_id, capability))`,
		`CREATE TABLE IF NOT EXISTS mcp_change_plans (
		 id TEXT PRIMARY KEY, instance_id TEXT NOT NULL, token_id INTEGER NOT NULL REFERENCES mcp_tokens(id),
		 owner_user_id INTEGER NOT NULL, request_id TEXT NOT NULL, request_hash TEXT NOT NULL,
		 server_id INTEGER NOT NULL, old_name TEXT NOT NULL, new_name TEXT NOT NULL, resource_revision INTEGER NOT NULL,
		 plan_hash TEXT NOT NULL, status TEXT NOT NULL CHECK(status IN ('pending','approved','rejected','committed','conflicted','expired','revoked')),
		 created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, approved_at INTEGER, approval_expires_at INTEGER,
		 approved_by INTEGER, approved_hash TEXT NOT NULL DEFAULT '', consumed_at INTEGER, UNIQUE(token_id, request_id))`,
		`CREATE INDEX IF NOT EXISTS mcp_change_plans_owner ON mcp_change_plans(owner_user_id, status, created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS mcp_change_events (id INTEGER PRIMARY KEY AUTOINCREMENT, plan_id TEXT NOT NULL REFERENCES mcp_change_plans(id),
		 token_id INTEGER NOT NULL, actor_user_id INTEGER NOT NULL, event TEXT NOT NULL, created_at INTEGER NOT NULL,
		 server_id INTEGER NOT NULL, plan_hash TEXT NOT NULL, request_id TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS mcp_change_events_plan ON mcp_change_events(plan_id, id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create MCP change plans: %w", err)
		}
	}
	return nil
}

func createMCPAccess(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS mcp_settings (id INTEGER PRIMARY KEY CHECK (id = 1), enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)))`,
		`INSERT OR IGNORE INTO mcp_settings (id, enabled) VALUES (1, 0)`,
		`CREATE TABLE IF NOT EXISTS mcp_tokens (
			id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL,
			token_hash BLOB NOT NULL UNIQUE, token_prefix TEXT NOT NULL,
			owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			scope TEXT NOT NULL CHECK (scope = 'read'), created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL, last_used_at INTEGER, revoked_at INTEGER
		)`,
		`CREATE TABLE IF NOT EXISTS mcp_audit_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT, token_id INTEGER NOT NULL REFERENCES mcp_tokens(id),
			owner_user_id INTEGER NOT NULL, tool_name TEXT NOT NULL, called_at INTEGER NOT NULL,
			duration_ms INTEGER NOT NULL, success INTEGER NOT NULL, error_code TEXT NOT NULL DEFAULT '',
			request_id TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_mcp_audit_logs_called_at ON mcp_audit_logs(called_at DESC, id DESC)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create MCP access: %w", err)
		}
	}
	return nil
}

// The baseline is historical; fresh databases also run this migration.
func addServerCountryOverride(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `ALTER TABLE servers ADD COLUMN country_override_code TEXT`)
	if err != nil {
		return fmt.Errorf("add server country override: %w", err)
	}
	return nil
}

func createCarpoolNodeAssignments(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS carpool_node_assignments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			client_id INTEGER NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
			source_type TEXT NOT NULL CHECK (source_type IN ('proxy', 'relay')),
			source_id INTEGER NOT NULL CHECK (source_id > 0),
			created_at INTEGER NOT NULL,
			UNIQUE (user_id, source_type, source_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_carpool_node_assignments_user ON carpool_node_assignments(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_carpool_node_assignments_client ON carpool_node_assignments(client_id)`,
		`CREATE INDEX IF NOT EXISTS idx_carpool_node_assignments_source ON carpool_node_assignments(source_type, source_id)`,
		`CREATE TRIGGER IF NOT EXISTS delete_carpool_relay_assignments AFTER DELETE ON relays
		 BEGIN DELETE FROM carpool_node_assignments WHERE source_type = 'relay' AND source_id = OLD.id; END`,
		`INSERT OR IGNORE INTO carpool_node_assignments (user_id, client_id, source_type, source_id, created_at)
		 SELECT assigned_user_id, MIN(id), 'proxy', proxy_id, MIN(created_at)
		 FROM clients WHERE assigned_user_id IS NOT NULL GROUP BY assigned_user_id, proxy_id`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create carpool node assignments: %w", err)
		}
	}
	return nil
}

func addServerSystemInfoCountry(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE server_system_info ADD COLUMN country_code TEXT NOT NULL DEFAULT ''
		 CHECK (country_code = '' OR (length(country_code) = 2 AND country_code GLOB '[A-Z][A-Z]'))`,
		`ALTER TABLE server_system_info ADD COLUMN country_ip TEXT NOT NULL DEFAULT ''
		 CHECK (length(country_ip) <= 45)`,
		`ALTER TABLE server_system_info ADD COLUMN country_lookup_at INTEGER NOT NULL DEFAULT 0
		 CHECK (typeof(country_lookup_at) = 'integer' AND country_lookup_at >= 0)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("add server system information country: %w", err)
		}
	}
	return nil
}

func addServerNetworkMetadata(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE servers ADD COLUMN bandwidth_mbps INTEGER
		 CHECK (bandwidth_mbps IS NULL OR (typeof(bandwidth_mbps) = 'integer' AND bandwidth_mbps BETWEEN 1 AND 10000000))`,
		`ALTER TABLE servers ADD COLUMN network_stack TEXT
		 CHECK (network_stack IS NULL OR network_stack IN ('ipv4', 'ipv6', 'dual'))`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("add server network metadata: %w", err)
		}
	}
	return nil
}

// The baseline remains historical; fresh databases also run this migration.
func addNodeRoles(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []string{"proxies", "landing_nodes"} {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN node_role TEXT NOT NULL DEFAULT 'direct' CHECK (node_role IN ('direct', 'landing'))"); err != nil {
			return fmt.Errorf("add %s node role: %w", table, err)
		}
	}
	return nil
}

const userPersonalSubscriptionOrderStatement = `CREATE TABLE IF NOT EXISTS user_personal_subscription_order (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	personal_subscription_id INTEGER NOT NULL REFERENCES personal_subscription_groups(id) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	PRIMARY KEY (user_id, personal_subscription_id),
	UNIQUE (user_id, position)
)`

const userPublishedNodeOrderStatement = `CREATE TABLE IF NOT EXISTS user_published_node_order (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	published_node_id INTEGER NOT NULL REFERENCES subscription_published_nodes(id) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	PRIMARY KEY (user_id, published_node_id),
	UNIQUE (user_id, position)
)`

func createSubscriptionListOrder(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{userPersonalSubscriptionOrderStatement, userPublishedNodeOrderStatement} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func extendAccountTokensForPasswordReset(ctx context.Context, tx *sql.Tx) error {
	var sequence int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'account_tokens'), 0)`).Scan(&sequence); err != nil {
		return fmt.Errorf("read account token sequence: %w", err)
	}
	statement := strings.Replace(accountTokensStatement, "IF NOT EXISTS account_tokens", "account_tokens_v27", 1)
	statement = strings.Replace(statement, "'verify_email', 'change_email'", "'verify_email', 'change_email', 'reset_password'", 1)
	for _, statement := range []string{
		statement,
		`INSERT INTO account_tokens_v27 SELECT id, user_id, purpose, target, token_hash, expires_at, used_at, created_at FROM account_tokens`,
		`DROP TABLE account_tokens`,
		`ALTER TABLE account_tokens_v27 RENAME TO account_tokens`,
		`CREATE UNIQUE INDEX idx_account_tokens_active_email ON account_tokens(user_id)
		 WHERE used_at IS NULL AND purpose IN ('verify_email', 'change_email')`,
		`CREATE UNIQUE INDEX idx_account_tokens_active_password_reset ON account_tokens(user_id)
		 WHERE used_at IS NULL AND purpose = 'reset_password'`,
		accountTokensExpiryStatement,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("extend account tokens for password reset: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = MAX(seq, ?) WHERE name = 'account_tokens'`, sequence); err != nil {
		return fmt.Errorf("restore account token sequence: %w", err)
	}
	return nil
}

const accountTokensStatement = `CREATE TABLE IF NOT EXISTS account_tokens (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	purpose TEXT NOT NULL CHECK (purpose IN ('verify_email', 'change_email')),
	target TEXT NOT NULL CHECK (target != '' AND target = trim(target) AND target = lower(target)),
	token_hash TEXT NOT NULL UNIQUE,
	expires_at INTEGER NOT NULL,
	used_at INTEGER,
	created_at INTEGER NOT NULL
)`

const accountTokensActiveStatement = `CREATE UNIQUE INDEX IF NOT EXISTS idx_account_tokens_active_email
	ON account_tokens(user_id) WHERE used_at IS NULL`

const accountTokensExpiryStatement = `CREATE INDEX IF NOT EXISTS idx_account_tokens_expires_at
	ON account_tokens(expires_at)`

func renameUserRoleToCarpool(ctx context.Context, tx *sql.Tx) error {
	var userSequence, invitationSequence int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'users'), 0)`).Scan(&userSequence); err != nil {
		return fmt.Errorf("read users sequence: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'admin_invitations'), 0)`).Scan(&invitationSequence); err != nil {
		return fmt.Errorf("read admin invitations sequence: %w", err)
	}
	for _, statement := range []string{
		`CREATE TABLE users_v25 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL CHECK (role IN ('admin', 'vip', 'carpool', 'subscriber')),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`INSERT INTO users_v25 (id, username, password_hash, role, created_at, updated_at)
		 SELECT id, username, password_hash, CASE role WHEN 'user' THEN 'carpool' ELSE role END, created_at, updated_at
		 FROM users`,
		`DROP TABLE users`,
		`ALTER TABLE users_v25 RENAME TO users`,
		`CREATE TABLE admin_invitations_v25 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			token_hash TEXT NOT NULL UNIQUE,
			created_by INTEGER NOT NULL REFERENCES users(id),
			expires_at INTEGER NOT NULL,
			used_at INTEGER,
			role TEXT NOT NULL DEFAULT 'vip' CHECK (role IN ('vip', 'carpool', 'subscriber')),
			created_at INTEGER NOT NULL
		)`,
		`INSERT INTO admin_invitations_v25 (id, token_hash, created_by, expires_at, used_at, role, created_at)
		 SELECT id, token_hash, created_by, expires_at, used_at,
		 CASE role WHEN 'user' THEN 'carpool' ELSE role END, created_at FROM admin_invitations`,
		`DROP TABLE admin_invitations`,
		`ALTER TABLE admin_invitations_v25 RENAME TO admin_invitations`,
		`CREATE INDEX idx_admin_invitations_active ON admin_invitations(used_at, expires_at)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rename user role to carpool: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = MAX(seq, ?) WHERE name = 'users'`, userSequence); err != nil {
		return fmt.Errorf("restore users sequence: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = MAX(seq, ?) WHERE name = 'admin_invitations'`, invitationSequence); err != nil {
		return fmt.Errorf("restore admin invitations sequence: %w", err)
	}
	return nil
}

func createAccountEmailVerification(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE users ADD COLUMN email TEXT
		 CHECK (email IS NULL OR (email != '' AND email = trim(email) AND email = lower(email)))`,
		`ALTER TABLE users ADD COLUMN email_verified_at INTEGER
		 CHECK (email_verified_at IS NULL OR email IS NOT NULL)`,
		`CREATE UNIQUE INDEX idx_users_email_unique ON users(lower(email)) WHERE email IS NOT NULL`,
		accountTokensStatement,
		accountTokensActiveStatement,
		accountTokensExpiryStatement,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create account email verification schema: %w", err)
		}
	}
	return nil
}

const mailSettingsStatement = `CREATE TABLE IF NOT EXISTS mail_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
	host TEXT NOT NULL DEFAULT '',
	port INTEGER NOT NULL DEFAULT 587 CHECK (port BETWEEN 1 AND 65535),
	security TEXT NOT NULL DEFAULT 'starttls' CHECK (security IN ('tls', 'starttls', 'none')),
	username TEXT NOT NULL DEFAULT '',
	password_ciphertext TEXT NOT NULL DEFAULT '',
	from_address TEXT NOT NULL DEFAULT '',
	from_name TEXT NOT NULL DEFAULT 'VPS Panel',
	reply_to TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
)`

const mailSettingsDefaultsStatement = `INSERT OR IGNORE INTO mail_settings (id, created_at, updated_at) VALUES (1, 0, 0)`

func createMailSettings(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{mailSettingsStatement, mailSettingsDefaultsStatement} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

const (
	defaultLanProviderYAML = `Lan:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Lan/Lan.list`
	defaultChinaDomainProviderYAML = `ChinaDomain:
  type: http
  behavior: domain
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.list`
)

func improveDefaultCNRouting(ctx context.Context, tx *sql.Tx) error {
	var id int64
	var groupsJSON, providersYAML, rulesJSON string
	err := tx.QueryRowContext(ctx, `SELECT id, groups_json, rule_providers_yaml, rules_json
		FROM subscription_routing_presets WHERE is_default = 1`).Scan(&id, &groupsJSON, &providersYAML, &rulesJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read default routing preset: %w", err)
	}

	var document yaml.Node
	if err := yaml.Unmarshal([]byte(providersYAML), &document); err != nil || len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return errors.New("decode default routing providers")
	}
	root := document.Content[0]
	for _, provider := range []struct{ name, source string }{
		{"Lan", defaultLanProviderYAML},
		{"ChinaDomain", defaultChinaDomainProviderYAML},
	} {
		if migrationYAMLMappingHasKey(root, provider.name) {
			continue
		}
		var addition yaml.Node
		if err := yaml.Unmarshal([]byte(provider.source), &addition); err != nil {
			return fmt.Errorf("decode %s routing provider: %w", provider.name, err)
		}
		if len(addition.Content) != 1 || addition.Content[0].Kind != yaml.MappingNode {
			return fmt.Errorf("decode %s routing provider", provider.name)
		}
		root.Content = append(root.Content, addition.Content[0].Content...)
	}
	encodedProviders, err := yaml.Marshal(&document)
	if err != nil {
		return fmt.Errorf("encode default routing providers: %w", err)
	}

	var rules []string
	if err := decodeMigrationJSON(rulesJSON, &rules); err != nil {
		return fmt.Errorf("decode default routing rules: %w", err)
	}
	rules = upgradeDefaultCNRoutingRules(rules)
	encodedRules, err := json.Marshal(rules)
	if err != nil {
		return fmt.Errorf("encode default routing rules: %w", err)
	}
	if err := validateMigratedRouting(groupsJSON, string(encodedRules), string(encodedProviders)); err != nil {
		return fmt.Errorf("validate improved default routing: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscription_routing_presets
		SET rule_providers_yaml = ?, rules_json = ? WHERE id = ? AND is_default = 1`,
		string(encodedProviders), string(encodedRules), id); err != nil {
		return fmt.Errorf("store improved default routing: %w", err)
	}
	return nil
}

func migrationYAMLMappingHasKey(root *yaml.Node, name string) bool {
	for index := 0; index+1 < len(root.Content); index += 2 {
		if root.Content[index].Value == name {
			return true
		}
	}
	return false
}

func upgradeDefaultCNRoutingRules(rules []string) []string {
	remaining := make([]string, 0, len(rules))
	matchIndex := -1
	for _, rule := range rules {
		if migrationRuleMatches(rule, "RULE-SET", "Lan", "DIRECT") ||
			migrationRuleMatches(rule, "RULE-SET", "ChinaDomain", "DIRECT") ||
			migrationRuleMatches(rule, "GEOIP", "CN", "DIRECT") ||
			migrationRuleMatches(rule, "GEOIP", "CN", "DIRECT", "no-resolve") {
			continue
		}
		if matchIndex < 0 && migrationRuleType(rule) == "MATCH" {
			matchIndex = len(remaining)
		}
		remaining = append(remaining, rule)
	}
	if matchIndex < 0 {
		matchIndex = len(remaining)
	}
	result := make([]string, 0, len(remaining)+3)
	result = append(result, "RULE-SET,Lan,DIRECT")
	result = append(result, remaining[:matchIndex]...)
	result = append(result, "RULE-SET,ChinaDomain,DIRECT", "GEOIP,CN,DIRECT")
	result = append(result, remaining[matchIndex:]...)
	return result
}

func migrationRuleMatches(rule string, expected ...string) bool {
	parts := strings.Split(rule, ",")
	if len(parts) != len(expected) {
		return false
	}
	for index := range parts {
		if strings.TrimSpace(parts[index]) != expected[index] {
			return false
		}
	}
	return true
}

func migrationRuleType(rule string) string {
	if index := strings.IndexByte(rule, ','); index >= 0 {
		return strings.TrimSpace(rule[:index])
	}
	return strings.TrimSpace(rule)
}

func addServerBoundDomain(ctx context.Context, tx *sql.Tx) error {
	exists, err := migrationColumnExists(ctx, tx, "servers", "bound_domain")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	ipv4Exists, err := migrationColumnExists(ctx, tx, "servers", "bound_domain_ipv4")
	if err != nil {
		return err
	}
	if ipv4Exists {
		return nil
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE servers ADD COLUMN bound_domain TEXT NOT NULL DEFAULT ''`)
	return err
}

func migrateDualStackEntryAddresses(ctx context.Context, tx *sql.Tx) error {
	boundDomainExists, err := migrationColumnExists(ctx, tx, "servers", "bound_domain")
	if err != nil {
		return err
	}
	boundDomainIPv4Exists, err := migrationColumnExists(ctx, tx, "servers", "bound_domain_ipv4")
	if err != nil {
		return err
	}
	if boundDomainExists && !boundDomainIPv4Exists {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE servers RENAME COLUMN bound_domain TO bound_domain_ipv4`); err != nil {
			return fmt.Errorf("rename server IPv4 bound domain: %w", err)
		}
	}
	for _, column := range []struct {
		table     string
		name      string
		statement string
	}{
		{"servers", "bound_domain_ipv6", `ALTER TABLE servers ADD COLUMN bound_domain_ipv6 TEXT NOT NULL DEFAULT ''`},
		{"server_system_info", "public_ipv6", `ALTER TABLE server_system_info ADD COLUMN public_ipv6 TEXT NOT NULL DEFAULT ''`},
		{"proxies", "listen_family", `ALTER TABLE proxies ADD COLUMN listen_family TEXT NOT NULL DEFAULT 'ipv4' CHECK (listen_family IN ('ipv4', 'ipv6'))`},
	} {
		exists, err := migrationColumnExists(ctx, tx, column.table, column.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := tx.ExecContext(ctx, column.statement); err != nil {
			return fmt.Errorf("add %s.%s: %w", column.table, column.name, err)
		}
	}
	return nil
}

func migrateSharedTextRuleProviders(ctx context.Context, tx *sql.Tx) error {
	var id int64
	var groups, rules, source string
	err := tx.QueryRowContext(ctx, `SELECT id, groups_json, rules_json, rule_providers_yaml
		FROM subscription_routing_presets WHERE is_default = 1`).Scan(&id, &groups, &rules, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := validateMigratedRouting(groups, rules, source); err != nil {
		return err
	}
	// These are the exact URLs shipped before schema 20, not runtime URL
	// inference. Even the editable default preset may contain custom sources.
	legacyPaths := map[string]string{
		"OpenAI/OpenAI.yaml":             "OpenAI/OpenAI.list",
		"Claude/Claude.yaml":             "Claude/Claude.list",
		"Gemini/Gemini.yaml":             "Gemini/Gemini.list",
		"YouTube/YouTube.yaml":           "YouTube/YouTube.list",
		"Netflix/Netflix_Classical.yaml": "Netflix/Netflix.list",
		"Telegram/Telegram.yaml":         "Telegram/Telegram.list",
		"TikTok/TikTok.yaml":             "TikTok/TikTok.list",
		"Apple/Apple_Classical.yaml":     "Apple/Apple.list",
		"Copilot/Copilot.yaml":           "Copilot/Copilot.list",
		"Microsoft/Microsoft.yaml":       "Microsoft/Microsoft.list",
	}
	const base = "https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/"
	var providers map[string]map[string]any
	if err := yaml.Unmarshal([]byte(source), &providers); err != nil {
		return fmt.Errorf("decode default routing providers: %w", err)
	}
	changed := false
	for _, provider := range providers {
		if provider["type"] != "http" || provider["behavior"] != "classical" || provider["format"] != "yaml" {
			continue
		}
		for oldPath, newPath := range legacyPaths {
			if provider["url"] == base+"Clash/"+oldPath {
				provider["url"] = base + "Surge/" + newPath
				provider["format"] = "text"
				changed = true
				break
			}
		}
	}
	if !changed {
		return nil
	}
	encoded, err := yaml.Marshal(providers)
	if err != nil {
		return fmt.Errorf("encode default routing providers: %w", err)
	}
	if err := validateMigratedRouting(groups, rules, string(encoded)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE subscription_routing_presets SET rule_providers_yaml = ? WHERE id = ? AND is_default = 1`, string(encoded), id)
	return err
}

func migrateSubscriptionClientTemplates(ctx context.Context, tx *sql.Tx) error {
	// Rename in place: preserve template IDs, contents, references and sequence.
	for _, statement := range []string{
		`ALTER TABLE subscription_templates RENAME COLUMN config_yaml TO content`,
		`ALTER TABLE subscription_templates ADD COLUMN type TEXT NOT NULL DEFAULT 'mihomo' CHECK (type IN ('mihomo', 'shadowrocket'))`,
		`ALTER TABLE subscription_plans ADD COLUMN shadowrocket_template_id INTEGER REFERENCES subscription_templates(id) ON DELETE RESTRICT`,
		`ALTER TABLE personal_subscription_groups ADD COLUMN shadowrocket_template_id INTEGER REFERENCES subscription_templates(id) ON DELETE RESTRICT`,
		`CREATE INDEX idx_subscription_plans_shadowrocket_template ON subscription_plans(shadowrocket_template_id)`,
		`CREATE INDEX idx_personal_subscription_groups_shadowrocket_template ON personal_subscription_groups(shadowrocket_template_id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func materializeDefaultProbeAssignments(ctx context.Context, tx *sql.Tx) error {
	// Preserve the former global scope, including pending servers and disabled
	// tasks. Capability filtering remains a runtime concern.
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO monitor_probe_servers (task_id, server_id)
		SELECT t.id, s.id FROM monitor_probe_tasks t CROSS JOIN servers s
		WHERE t.default_on = 1 AND s.archived_at IS NULL AND s.decommission_status = ''`)
	return err
}

func cleanupServerAccessUsers(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM server_access
		WHERE user_id IN (SELECT id FROM users WHERE role NOT IN ('admin', 'vip'))`)
	return err
}

const notificationSettingsStatement = `CREATE TABLE IF NOT EXISTS notification_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	telegram_bot_token TEXT NOT NULL DEFAULT '',
	telegram_chat_id TEXT NOT NULL DEFAULT '',
	online_enabled INTEGER NOT NULL DEFAULT 1 CHECK (online_enabled IN (0, 1)),
	offline_grace_minutes INTEGER NOT NULL DEFAULT 3 CHECK (offline_grace_minutes BETWEEN 1 AND 60),
	recovery_enabled INTEGER NOT NULL DEFAULT 1 CHECK (recovery_enabled IN (0, 1)),
	traffic_enabled INTEGER NOT NULL DEFAULT 1 CHECK (traffic_enabled IN (0, 1)),
	traffic_threshold_percent INTEGER NOT NULL DEFAULT 80 CHECK (traffic_threshold_percent BETWEEN 50 AND 100),
	traffic_step_percent INTEGER NOT NULL DEFAULT 10 CHECK (traffic_step_percent IN (5, 10, 20)),
	traffic_full_enabled INTEGER NOT NULL DEFAULT 1 CHECK (traffic_full_enabled IN (0, 1)),
	updated_at INTEGER NOT NULL
)`

const notificationStateStatement = `CREATE TABLE IF NOT EXISTS server_notification_state (
	server_id INTEGER PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
	offline_notified_at INTEGER,
	offline_started_at INTEGER,
	traffic_cycle_started_at INTEGER,
	traffic_last_notified_step INTEGER NOT NULL DEFAULT 0 CHECK (traffic_last_notified_step BETWEEN 0 AND 100),
	updated_at INTEGER NOT NULL
)`

const notificationDefaultsStatement = `INSERT OR IGNORE INTO notification_settings (id, updated_at) VALUES (1, 0)`

func createNotifications(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{notificationSettingsStatement, notificationStateStatement, notificationDefaultsStatement} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

const userAccountOrderStatement = `CREATE TABLE IF NOT EXISTS user_account_order (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	account_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	PRIMARY KEY (user_id, account_user_id),
	UNIQUE (user_id, position)
)`

func createUserAccountOrder(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, userAccountOrderStatement)
	return err
}

func migrateCaseSensitiveUsernames(ctx context.Context, tx *sql.Tx) error {
	// Keep the AUTOINCREMENT high-water mark, including previously deleted IDs.
	var sequence int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'users'), 0)`).Scan(&sequence); err != nil {
		return err
	}
	// users has no application-defined indexes or triggers. Its UNIQUE index
	// is recreated by the new table, now using SQLite's default BINARY collation.
	// Copy first and rename last so child foreign keys continue to name users.
	for _, statement := range []string{
		`CREATE TABLE users_v14 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL CHECK (role IN ('admin', 'vip', 'user', 'carpool', 'subscriber')),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`INSERT INTO users_v14 (id, username, password_hash, role, created_at, updated_at)
		 SELECT id, username, password_hash, role, created_at, updated_at FROM users`,
		`DROP TABLE users`,
		`ALTER TABLE users_v14 RENAME TO users`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild users with case-sensitive usernames: %w", err)
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = MAX(seq, ?) WHERE name = 'users'`, sequence)
	return err
}

func createUserLandingOrder(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE user_landing_order (
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		landing_id INTEGER NOT NULL REFERENCES landing_nodes(id) ON DELETE CASCADE,
		position INTEGER NOT NULL,
		PRIMARY KEY (user_id, landing_id),
		UNIQUE (user_id, position)
	)`)
	return err
}

func addMonitorProbeDefaultOn(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `ALTER TABLE monitor_probe_tasks ADD COLUMN default_on INTEGER NOT NULL DEFAULT 0 CHECK(default_on IN (0,1))`)
	return err
}

func createMonitorProbes(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE monitor_probe_tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			type TEXT NOT NULL CHECK (type IN ('tcp', 'icmp')),
			target TEXT NOT NULL,
			port INTEGER,
			interval_seconds INTEGER NOT NULL CHECK (interval_seconds BETWEEN 5 AND 86400),
			enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			CHECK ((type = 'tcp' AND port IS NOT NULL AND port BETWEEN 1 AND 65535)
			    OR (type = 'icmp' AND port IS NULL))
		)`,
		`CREATE TABLE monitor_probe_servers (
			task_id INTEGER NOT NULL REFERENCES monitor_probe_tasks(id) ON DELETE CASCADE,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			PRIMARY KEY (task_id, server_id)
		)`,
		`CREATE INDEX idx_monitor_probe_servers_server ON monitor_probe_servers(server_id)`,
		`CREATE TABLE monitor_probe_records (
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			task_id INTEGER NOT NULL REFERENCES monitor_probe_tasks(id) ON DELETE CASCADE,
			ts INTEGER NOT NULL,
			outcome TEXT NOT NULL CHECK (outcome IN ('success', 'timeout', 'dns_error', 'connect_error', 'permission_error', 'cancelled')),
			latency_ms REAL,
			CHECK ((outcome = 'success' AND latency_ms IS NOT NULL AND latency_ms >= 0)
			    OR (outcome != 'success' AND latency_ms IS NULL))
		)`,
		`CREATE INDEX idx_monitor_probe_records_history ON monitor_probe_records(server_id, task_id, ts)`,
		`CREATE INDEX idx_monitor_probe_records_ts ON monitor_probe_records(ts)`,
		`CREATE INDEX idx_monitor_probe_records_task ON monitor_probe_records(task_id)`,
		`CREATE TRIGGER monitor_probe_server_archived AFTER UPDATE OF archived_at ON servers
		 WHEN NEW.archived_at IS NOT NULL
		 BEGIN
			DELETE FROM monitor_probe_servers WHERE server_id = NEW.id;
			DELETE FROM monitor_probe_records WHERE server_id = NEW.id;
		 END`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create monitor probes: %w", err)
		}
	}
	return nil
}

func migrateRoutingBindings(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE subscription_plans ADD COLUMN routing_bindings_json TEXT NOT NULL DEFAULT '{}'`,
		`ALTER TABLE personal_subscription_groups ADD COLUMN routing_bindings_json TEXT NOT NULL DEFAULT '{}'`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("add subscription routing bindings: %w", err)
		}
	}

	type migratedPreset struct {
		id       int64
		groups   string
		bindings map[string][]int64
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, groups_json FROM subscription_routing_presets ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list routing presets for binding migration: %w", err)
	}
	presets := make([]migratedPreset, 0)
	for rows.Next() {
		var id int64
		var groupsJSON string
		if err := rows.Scan(&id, &groupsJSON); err != nil {
			rows.Close()
			return fmt.Errorf("scan routing preset for binding migration: %w", err)
		}
		var groups []migratedRoutingGroup
		if err := decodeMigrationJSON(groupsJSON, &groups); err != nil {
			rows.Close()
			return fmt.Errorf("decode routing preset %d groups for binding migration: %w", id, err)
		}
		seenKeys := make(map[string]struct{}, len(groups))
		bindings := make(map[string][]int64)
		for index := range groups {
			key := strings.TrimSpace(groups[index].Key)
			if _, duplicate := seenKeys[key]; key == "" || duplicate {
				key = migrationRoutingGroupKey(id, index+1, seenKeys)
			}
			groups[index].Key = key
			seenKeys[key] = struct{}{}
			if len(groups[index].NodeIDs) != 0 {
				bindings[key] = append([]int64(nil), groups[index].NodeIDs...)
			}
			groups[index].NodeIDs = nil
		}
		encoded, err := json.Marshal(groups)
		if err != nil {
			rows.Close()
			return fmt.Errorf("encode routing preset %d groups for binding migration: %w", id, err)
		}
		presets = append(presets, migratedPreset{id: id, groups: string(encoded), bindings: bindings})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate routing presets for binding migration: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close routing presets for binding migration: %w", err)
	}
	for _, preset := range presets {
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_routing_presets SET groups_json = ? WHERE id = ?`,
			preset.groups, preset.id); err != nil {
			return fmt.Errorf("store routing preset %d groups for binding migration: %w", preset.id, err)
		}
	}

	presetBindings := make(map[int64]map[string][]int64, len(presets))
	for _, preset := range presets {
		presetBindings[preset.id] = preset.bindings
	}
	planRows, err := tx.QueryContext(ctx, `SELECT id, routing_preset_id FROM subscription_plans
		WHERE routing_preset_id IS NOT NULL ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list plans for routing binding migration: %w", err)
	}
	type migratedPlan struct{ id, presetID int64 }
	plans := make([]migratedPlan, 0)
	for planRows.Next() {
		var value migratedPlan
		if err := planRows.Scan(&value.id, &value.presetID); err != nil {
			planRows.Close()
			return fmt.Errorf("scan plan for routing binding migration: %w", err)
		}
		plans = append(plans, value)
	}
	if err := planRows.Err(); err != nil {
		planRows.Close()
		return fmt.Errorf("iterate plans for routing binding migration: %w", err)
	}
	if err := planRows.Close(); err != nil {
		return fmt.Errorf("close plans for routing binding migration: %w", err)
	}
	for _, plan := range plans {
		legacy := presetBindings[plan.presetID]
		if len(legacy) == 0 {
			continue
		}
		allowed := make(map[int64]struct{})
		nodeRows, err := tx.QueryContext(ctx,
			`SELECT published_node_id FROM subscription_plan_nodes WHERE plan_id = ?`, plan.id)
		if err != nil {
			return fmt.Errorf("list plan %d nodes for routing binding migration: %w", plan.id, err)
		}
		for nodeRows.Next() {
			var nodeID int64
			if err := nodeRows.Scan(&nodeID); err != nil {
				nodeRows.Close()
				return fmt.Errorf("scan plan %d node for routing binding migration: %w", plan.id, err)
			}
			allowed[nodeID] = struct{}{}
		}
		if err := nodeRows.Err(); err != nil {
			nodeRows.Close()
			return fmt.Errorf("iterate plan %d nodes for routing binding migration: %w", plan.id, err)
		}
		if err := nodeRows.Close(); err != nil {
			return fmt.Errorf("close plan %d nodes for routing binding migration: %w", plan.id, err)
		}
		bindings := make(map[string][]int64)
		for key, nodeIDs := range legacy {
			for _, nodeID := range nodeIDs {
				if _, exists := allowed[nodeID]; exists {
					bindings[key] = append(bindings[key], nodeID)
				}
			}
			if len(bindings[key]) == 0 {
				delete(bindings, key)
			}
		}
		encoded, err := json.Marshal(bindings)
		if err != nil {
			return fmt.Errorf("encode plan %d routing bindings: %w", plan.id, err)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE subscription_plans SET routing_bindings_json = ? WHERE id = ?`, encoded, plan.id); err != nil {
			return fmt.Errorf("store plan %d routing bindings: %w", plan.id, err)
		}
	}
	return nil
}

func migrationRoutingGroupKey(presetID int64, position int, existing map[string]struct{}) string {
	base := fmt.Sprintf("grp_%d_%d", presetID, position)
	value := base
	for suffix := 2; ; suffix++ {
		if _, exists := existing[value]; !exists {
			return value
		}
		value = fmt.Sprintf("%s_%d", base, suffix)
	}
}

func migratePersonalSubscriptionNodeInstances(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE personal_subscription_nodes_v9 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			group_id INTEGER NOT NULL REFERENCES personal_subscription_groups(id) ON DELETE CASCADE,
			source_type TEXT NOT NULL CHECK (source_type IN ('proxy', 'relay', 'landing')),
			source_id INTEGER NOT NULL CHECK (source_id > 0),
			display_name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			position INTEGER NOT NULL CHECK (position > 0),
			entry_host TEXT CHECK (entry_host IS NULL OR entry_host != ''),
			entry_port INTEGER CHECK (entry_port IS NULL OR entry_port BETWEEN 1 AND 65535),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			UNIQUE (group_id, display_name),
			UNIQUE (group_id, position)
		)`,
		`INSERT INTO personal_subscription_nodes_v9
			(id, group_id, source_type, source_id, display_name, enabled, position,
			 entry_host, entry_port, created_at, updated_at)
		 SELECT personal.id, personal.group_id,
			CASE
				WHEN personal.source_type = 'published' AND published.mode = 'relay' AND published.relay_id IS NOT NULL THEN 'relay'
				WHEN personal.source_type = 'published' THEN 'proxy'
				ELSE personal.source_type
			END,
			CASE
				WHEN personal.source_type = 'published' AND published.mode = 'relay' AND published.relay_id IS NOT NULL THEN published.relay_id
				WHEN personal.source_type = 'published' THEN published.target_proxy_id
				ELSE personal.source_id
			END,
			personal.display_name, personal.enabled, personal.position,
			CASE
				WHEN personal.source_type = 'published' AND published.mode = 'direct' AND published.entry_host_mode = 'manual'
					THEN published.entry_host
				ELSE NULL
			END,
			NULL, personal.created_at, personal.updated_at
		 FROM personal_subscription_nodes AS personal
		 LEFT JOIN subscription_published_nodes AS published
			ON personal.source_type = 'published' AND published.id = personal.source_id
		 WHERE personal.source_type != 'published' OR published.id IS NOT NULL`,
		`DROP TABLE personal_subscription_nodes`,
		`ALTER TABLE personal_subscription_nodes_v9 RENAME TO personal_subscription_nodes`,
		`CREATE INDEX idx_personal_subscription_nodes_source
			ON personal_subscription_nodes(source_type, source_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate personal subscription node instances: %w", err)
		}
	}
	return nil
}

func createPersonalSubscriptions(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE personal_subscription_groups (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			subscription_title TEXT NOT NULL DEFAULT '',
			token TEXT NOT NULL UNIQUE,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			client_name TEXT NOT NULL,
			routing_preset_id INTEGER NOT NULL REFERENCES subscription_routing_presets(id) ON DELETE RESTRICT,
			mihomo_template_id INTEGER REFERENCES subscription_templates(id) ON DELETE RESTRICT,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX idx_personal_subscription_groups_owner
			ON personal_subscription_groups(owner_user_id, created_at DESC, id DESC)`,
		`CREATE INDEX idx_personal_subscription_groups_routing
			ON personal_subscription_groups(routing_preset_id)`,
		`CREATE INDEX idx_personal_subscription_groups_mihomo_template
			ON personal_subscription_groups(mihomo_template_id)`,
		`CREATE TABLE personal_subscription_nodes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			group_id INTEGER NOT NULL REFERENCES personal_subscription_groups(id) ON DELETE CASCADE,
			source_type TEXT NOT NULL CHECK (source_type IN ('proxy', 'published', 'landing')),
			source_id INTEGER NOT NULL CHECK (source_id > 0),
			display_name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			position INTEGER NOT NULL CHECK (position > 0),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			UNIQUE (group_id, source_type, source_id),
			UNIQUE (group_id, display_name),
			UNIQUE (group_id, position)
		)`,
		`CREATE INDEX idx_personal_subscription_nodes_source
			ON personal_subscription_nodes(source_type, source_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create personal subscription schema: %w", err)
		}
	}
	return nil
}

func migrate(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hasVersions, err := migrationTableExists(ctx, db)
	if err != nil {
		return err
	}
	if !hasVersions {
		hasLegacy, err := hasApplicationTables(ctx, db)
		if err != nil {
			return err
		}
		if hasLegacy {
			if err := migrateLegacySchema(db); err != nil {
				return fmt.Errorf("bootstrap legacy schema: %w", err)
			}
			if err := recordLegacyBaseline(ctx, db); err != nil {
				return err
			}
		} else if err := applyMigration(ctx, db, migrations[0]); err != nil {
			return err
		}
	}

	versions, err := appliedMigrationVersions(ctx, db)
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		// A table with no rows can only be a partially initialized legacy
		// database. Finish the legacy bootstrap before recording v1.
		hasLegacy, err := hasApplicationTables(ctx, db)
		if err != nil {
			return err
		}
		if hasLegacy {
			if err := migrateLegacySchema(db); err != nil {
				return fmt.Errorf("bootstrap unversioned schema: %w", err)
			}
			if err := recordLegacyBaseline(ctx, db); err != nil {
				return err
			}
			versions = []int{1}
		} else if err := applyMigration(ctx, db, migrations[0]); err != nil {
			return err
		} else {
			versions = []int{1}
		}
	}
	if err := validateMigrationHistory(versions); err != nil {
		return err
	}
	current := versions[len(versions)-1]
	if current > LatestSchemaVersion {
		return fmt.Errorf("database schema version %d is newer than supported version %d", current, LatestSchemaVersion)
	}
	for _, item := range migrations {
		if item.version <= current {
			continue
		}
		if err := applyMigration(ctx, db, item); err != nil {
			return err
		}
	}
	return nil
}

func createBaselineSchema(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, schemaMigrationsStatement); err != nil {
		return fmt.Errorf("create schema migration history: %w", err)
	}
	for _, statement := range schemaStatements() {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create baseline schema: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, subscriptionSourceServerIndexStatement); err != nil {
		return fmt.Errorf("create baseline subscription source server index: %w", err)
	}
	return nil
}

func applyMigration(ctx context.Context, db *sql.DB, item migration) (resultErr error) {
	connection, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open schema migration connection: %w", err)
	}
	defer connection.Close()
	if item.disableForeignKeys {
		// SQLite requires this before BEGIN, on the same connection as the
		// rebuild. Otherwise DROP TABLE can cascade-delete child records.
		if _, err := connection.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("disable migration foreign keys: %w", err)
		}
		defer func() {
			if _, err := connection.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("restore migration foreign keys: %w", err))
			}
		}()
	}
	tx, err := connection.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema migration %d (%s): %w", item.version, item.name, err)
	}
	defer tx.Rollback()
	if err := item.up(ctx, tx); err != nil {
		return fmt.Errorf("apply schema migration %d (%s): %w", item.version, item.name, err)
	}
	if err := checkForeignKeys(ctx, tx); err != nil {
		return fmt.Errorf("validate schema migration %d (%s): %w", item.version, item.name, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
		item.version, item.name, time.Now().UTC().Unix(),
	); err != nil {
		return fmt.Errorf("record schema migration %d (%s): %w", item.version, item.name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema migration %d (%s): %w", item.version, item.name, err)
	}
	return nil
}

const schemaMigrationsStatement = `CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	applied_at INTEGER NOT NULL
)`

func recordLegacyBaseline(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin legacy schema bootstrap: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, schemaMigrationsStatement); err != nil {
		return fmt.Errorf("create schema migration history: %w", err)
	}
	if err := checkForeignKeys(ctx, tx); err != nil {
		return fmt.Errorf("validate legacy schema bootstrap: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO schema_migrations (version, name, applied_at) VALUES (1, ?, ?)`,
		migrations[0].name, time.Now().UTC().Unix(),
	); err != nil {
		return fmt.Errorf("record legacy schema baseline: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit legacy schema bootstrap: %w", err)
	}
	return nil
}

func migrationTableExists(ctx context.Context, db *sql.DB) (bool, error) {
	var count int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`,
	).Scan(&count); err != nil {
		return false, fmt.Errorf("inspect schema migration history: %w", err)
	}
	return count == 1, nil
}

func hasApplicationTables(ctx context.Context, db *sql.DB) (bool, error) {
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name != 'schema_migrations'`).Scan(&count); err != nil {
		return false, fmt.Errorf("inspect existing database schema: %w", err)
	}
	return count != 0, nil
}

func appliedMigrationVersions(ctx context.Context, db *sql.DB) ([]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("list applied schema migrations: %w", err)
	}
	defer rows.Close()
	versions := make([]int, 0, LatestSchemaVersion)
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return nil, fmt.Errorf("scan applied schema migration: %w", err)
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate applied schema migrations: %w", err)
	}
	return versions, nil
}

func validateMigrationHistory(versions []int) error {
	for index, version := range versions {
		if version != index+1 {
			return fmt.Errorf("schema migration history is incomplete: expected version %d, found %d", index+1, version)
		}
	}
	return nil
}

func checkForeignKeys(ctx context.Context, query interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) error {
	rows, err := query.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("run foreign key check: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		var table string
		var rowID sql.NullInt64
		var parent string
		var constraint int
		if err := rows.Scan(&table, &rowID, &parent, &constraint); err != nil {
			return fmt.Errorf("scan foreign key violation: %w", err)
		}
		return fmt.Errorf("foreign key violation in %s row %v referencing %s", table, rowID, parent)
	}
	return rows.Err()
}

func createListenerReservations(ctx context.Context, tx *sql.Tx) error {
	if conflict, err := existingListenerConflict(ctx, tx); err != nil {
		return err
	} else if conflict != "" {
		return errors.New(conflict)
	}
	statements := []string{
		`CREATE TABLE server_listener_reservations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			resource_type TEXT NOT NULL CHECK (resource_type IN ('proxy', 'relay', 'client_relay')),
			resource_id INTEGER NOT NULL,
			port INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
			network TEXT NOT NULL CHECK (network IN ('tcp', 'udp', 'both')),
			created_at INTEGER NOT NULL,
			UNIQUE (resource_type, resource_id, port)
		)`,
		`CREATE INDEX idx_server_listener_reservations_server_port
			ON server_listener_reservations(server_id, port)`,
		`CREATE TRIGGER server_listener_reservations_insert_conflict
			BEFORE INSERT ON server_listener_reservations
			WHEN EXISTS (
				SELECT 1 FROM server_listener_reservations AS existing
				WHERE existing.server_id = NEW.server_id AND existing.port = NEW.port
				AND (existing.network = 'both' OR NEW.network = 'both' OR existing.network = NEW.network)
				AND NOT (
					NEW.resource_type = 'relay' AND existing.resource_type = 'client_relay'
					AND COALESCE((SELECT source_client_id FROM relays WHERE id = NEW.resource_id), -1) =
						existing.resource_id
				)
				AND NOT (
					NEW.resource_type = 'client_relay' AND existing.resource_type = 'relay'
					AND NEW.resource_id = COALESCE(
						(SELECT source_client_id FROM relays WHERE id = existing.resource_id), -1)
				)
			)
			BEGIN SELECT RAISE(ABORT, 'listener reservation conflict'); END`,
		`CREATE TRIGGER server_listener_reservations_update_conflict
			BEFORE UPDATE OF server_id, port, network ON server_listener_reservations
			WHEN EXISTS (
				SELECT 1 FROM server_listener_reservations AS existing
				WHERE existing.id != OLD.id AND existing.server_id = NEW.server_id AND existing.port = NEW.port
				AND (existing.network = 'both' OR NEW.network = 'both' OR existing.network = NEW.network)
				AND NOT (
					NEW.resource_type = 'relay' AND existing.resource_type = 'client_relay'
					AND COALESCE((SELECT source_client_id FROM relays WHERE id = NEW.resource_id), -1) =
						existing.resource_id
				)
				AND NOT (
					NEW.resource_type = 'client_relay' AND existing.resource_type = 'relay'
					AND NEW.resource_id = COALESCE(
						(SELECT source_client_id FROM relays WHERE id = existing.resource_id), -1)
				)
			)
			BEGIN SELECT RAISE(ABORT, 'listener reservation conflict'); END`,
		`INSERT INTO server_listener_reservations
			(server_id, resource_type, resource_id, port, network, created_at)
			SELECT server_id, 'proxy', id, listen_port,
				CASE WHEN protocol = 'shadowsocks' THEN 'both' ELSE 'tcp' END, created_at FROM proxies`,
		`INSERT INTO server_listener_reservations
			(server_id, resource_type, resource_id, port, network, created_at)
			SELECT server_id, 'relay', id, listen_port,
				CASE WHEN network = 'tcp,udp' THEN 'both' ELSE network END, created_at FROM relays`,
		`INSERT INTO server_listener_reservations
			(server_id, resource_type, resource_id, port, network, created_at)
			SELECT server_id, 'client_relay', client_id, port, 'tcp', created_at FROM client_relay_ports`,
		`CREATE TRIGGER proxies_listener_insert AFTER INSERT ON proxies BEGIN
			INSERT INTO server_listener_reservations
				(server_id, resource_type, resource_id, port, network, created_at)
			VALUES (NEW.server_id, 'proxy', NEW.id, NEW.listen_port,
				CASE WHEN NEW.protocol = 'shadowsocks' THEN 'both' ELSE 'tcp' END, NEW.created_at);
		END`,
		`CREATE TRIGGER proxies_listener_update AFTER UPDATE OF server_id, listen_port, protocol ON proxies BEGIN
			UPDATE server_listener_reservations SET server_id = NEW.server_id, port = NEW.listen_port,
				network = CASE WHEN NEW.protocol = 'shadowsocks' THEN 'both' ELSE 'tcp' END
			WHERE resource_type = 'proxy' AND resource_id = NEW.id;
		END`,
		`CREATE TRIGGER proxies_listener_delete AFTER DELETE ON proxies BEGIN
			DELETE FROM server_listener_reservations WHERE resource_type = 'proxy' AND resource_id = OLD.id;
		END`,
		`CREATE TRIGGER relays_listener_insert AFTER INSERT ON relays BEGIN
			INSERT INTO server_listener_reservations
				(server_id, resource_type, resource_id, port, network, created_at)
			VALUES (NEW.server_id, 'relay', NEW.id, NEW.listen_port,
				CASE WHEN NEW.network = 'tcp,udp' THEN 'both' ELSE NEW.network END, NEW.created_at);
		END`,
		`CREATE TRIGGER relays_listener_update AFTER UPDATE OF server_id, listen_port, network ON relays BEGIN
			UPDATE server_listener_reservations SET server_id = NEW.server_id, port = NEW.listen_port,
				network = CASE WHEN NEW.network = 'tcp,udp' THEN 'both' ELSE NEW.network END
			WHERE resource_type = 'relay' AND resource_id = NEW.id;
		END`,
		`CREATE TRIGGER relays_listener_delete AFTER DELETE ON relays BEGIN
			DELETE FROM server_listener_reservations WHERE resource_type = 'relay' AND resource_id = OLD.id;
		END`,
		`CREATE TRIGGER client_relay_listener_insert AFTER INSERT ON client_relay_ports BEGIN
			INSERT INTO server_listener_reservations
				(server_id, resource_type, resource_id, port, network, created_at)
			VALUES (NEW.server_id, 'client_relay', NEW.client_id, NEW.port, 'tcp', NEW.created_at);
		END`,
		`CREATE TRIGGER client_relay_listener_update AFTER UPDATE OF client_id, server_id, port ON client_relay_ports BEGIN
			UPDATE server_listener_reservations SET server_id = NEW.server_id,
				resource_id = NEW.client_id, port = NEW.port
			WHERE resource_type = 'client_relay' AND resource_id = OLD.client_id AND port = OLD.port;
		END`,
		`CREATE TRIGGER client_relay_listener_delete AFTER DELETE ON client_relay_ports BEGIN
			DELETE FROM server_listener_reservations
			WHERE resource_type = 'client_relay' AND resource_id = OLD.client_id AND port = OLD.port;
		END`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create listener reservation schema: %w", err)
		}
	}
	return nil
}

func existingListenerConflict(ctx context.Context, tx *sql.Tx) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT server_id, port, resource_type, resource_id, network, client_id FROM (
		SELECT server_id, listen_port AS port, 'proxy' AS resource_type, id AS resource_id,
			CASE WHEN protocol = 'shadowsocks' THEN 'both' ELSE 'tcp' END AS network, NULL AS client_id FROM proxies
		UNION ALL
		SELECT server_id, listen_port, 'relay', id,
			CASE WHEN network = 'tcp,udp' THEN 'both' ELSE network END, source_client_id FROM relays
		UNION ALL
		SELECT server_id, port, 'client_relay', client_id, 'tcp', client_id FROM client_relay_ports
	) ORDER BY server_id, port, resource_type, resource_id`)
	if err != nil {
		return "", fmt.Errorf("inspect existing listener reservations: %w", err)
	}
	defer rows.Close()
	type occupied struct {
		resourceType string
		resourceID   int64
		network      string
		clientID     sql.NullInt64
	}
	byAddress := make(map[string][]occupied)
	for rows.Next() {
		var serverID, resourceID int64
		var port int
		var resourceType, network string
		var clientID sql.NullInt64
		if err := rows.Scan(&serverID, &port, &resourceType, &resourceID, &network, &clientID); err != nil {
			return "", fmt.Errorf("scan existing listener reservation: %w", err)
		}
		key := fmt.Sprintf("%d:%d", serverID, port)
		for _, other := range byAddress[key] {
			sharedClientReservation := clientID.Valid && other.clientID.Valid && clientID.Int64 == other.clientID.Int64 &&
				((resourceType == "relay" && other.resourceType == "client_relay") ||
					(resourceType == "client_relay" && other.resourceType == "relay"))
			if networksOverlap(network, other.network) && !sharedClientReservation {
				return fmt.Sprintf("listener conflict on server %d port %d between %s %d (%s) and %s %d (%s)",
					serverID, port, other.resourceType, other.resourceID, other.network, resourceType, resourceID, network), nil
			}
		}
		byAddress[key] = append(byAddress[key], occupied{
			resourceType: resourceType, resourceID: resourceID, network: network, clientID: clientID,
		})
	}
	return "", rows.Err()
}

func networksOverlap(left, right string) bool {
	return left == "both" || right == "both" || left == right
}

func createConfigurationOperations(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE configuration_operations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			resource_type TEXT NOT NULL,
			resource_id INTEGER NOT NULL,
			action TEXT NOT NULL CHECK (action IN ('create', 'update', 'delete', 'reconcile')),
			desired_state_version INTEGER NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('pending', 'sent', 'applied', 'failed', 'superseded')),
			error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			applied_at INTEGER
		)`,
		`CREATE INDEX idx_configuration_operations_server_status
			ON configuration_operations(server_id, status, desired_state_version)`,
		`CREATE INDEX idx_configuration_operations_created_at
			ON configuration_operations(created_at DESC, id DESC)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create configuration operation schema: %w", err)
		}
	}
	return nil
}

func createSubscriptionConfiguration(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE subscription_routing_presets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			groups_json TEXT NOT NULL,
			rules_json TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE subscription_templates (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			config_yaml TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`ALTER TABLE subscription_plans ADD COLUMN routing_preset_id INTEGER
			REFERENCES subscription_routing_presets(id) ON DELETE RESTRICT`,
		`ALTER TABLE subscription_plans ADD COLUMN template_id INTEGER
			REFERENCES subscription_templates(id) ON DELETE RESTRICT`,
		`CREATE INDEX idx_subscription_plans_routing_preset ON subscription_plans(routing_preset_id)`,
		`CREATE INDEX idx_subscription_plans_template ON subscription_plans(template_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create subscription configuration schema: %w", err)
		}
	}
	return nil
}

type legacyRoutingGroup struct {
	ID      string                     `json:"id"`
	Name    string                     `json:"name"`
	Type    string                     `json:"type"`
	Members []legacyRoutingGroupMember `json:"members"`
}

type legacyRoutingGroupMember struct {
	Type            string `json:"type"`
	PublishedNodeID int64  `json:"published_node_id,omitempty"`
	GroupID         string `json:"group_id,omitempty"`
}

type legacyRoutingRule struct {
	Type          string `json:"type"`
	Value         string `json:"value,omitempty"`
	TargetGroupID string `json:"target_group_id"`
}

type migratedRoutingGroup struct {
	Key        string   `json:"key,omitempty"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Proxies    []string `json:"proxies"`
	NodeIDs    []int64  `json:"node_ids,omitempty"`
	IncludeAll bool     `json:"include_all,omitempty"`
}

func materializeSubscriptionPlanRouting(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE subscription_plans ADD COLUMN routing_groups_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE subscription_plans ADD COLUMN routing_rules_json TEXT NOT NULL DEFAULT '[]'`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("add subscription plan routing columns: %w", err)
		}
	}

	type convertedPreset struct {
		groups string
		rules  string
	}
	converted := make(map[int64]convertedPreset)
	rows, err := tx.QueryContext(ctx, `SELECT id, groups_json, rules_json FROM subscription_routing_presets ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list routing presets for migration: %w", err)
	}
	for rows.Next() {
		var id int64
		var groupsJSON, rulesJSON string
		if err := rows.Scan(&id, &groupsJSON, &rulesJSON); err != nil {
			rows.Close()
			return fmt.Errorf("scan routing preset for migration: %w", err)
		}
		groups, rules, err := convertLegacyRoutingPreset(groupsJSON, rulesJSON)
		if err != nil {
			rows.Close()
			return fmt.Errorf("convert routing preset %d: %w", id, err)
		}
		converted[id] = convertedPreset{groups: groups, rules: rules}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate routing presets for migration: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close routing presets for migration: %w", err)
	}
	for id, value := range converted {
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_routing_presets SET groups_json = ?, rules_json = ? WHERE id = ?`,
			value.groups, value.rules, id); err != nil {
			return fmt.Errorf("store converted routing preset %d: %w", id, err)
		}
	}

	planRows, err := tx.QueryContext(ctx, `SELECT id, routing_preset_id FROM subscription_plans WHERE routing_preset_id IS NOT NULL ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list plans with routing presets: %w", err)
	}
	type planPreset struct{ planID, presetID int64 }
	plans := make([]planPreset, 0)
	for planRows.Next() {
		var value planPreset
		if err := planRows.Scan(&value.planID, &value.presetID); err != nil {
			planRows.Close()
			return fmt.Errorf("scan plan routing preset: %w", err)
		}
		plans = append(plans, value)
	}
	if err := planRows.Err(); err != nil {
		planRows.Close()
		return fmt.Errorf("iterate plan routing presets: %w", err)
	}
	if err := planRows.Close(); err != nil {
		return fmt.Errorf("close plan routing presets: %w", err)
	}
	for _, plan := range plans {
		preset, exists := converted[plan.presetID]
		if !exists {
			return fmt.Errorf("plan %d references missing routing preset %d", plan.planID, plan.presetID)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_plans
			SET routing_groups_json = ?, routing_rules_json = ? WHERE id = ?`, preset.groups, preset.rules, plan.planID); err != nil {
			return fmt.Errorf("materialize routing preset for plan %d: %w", plan.planID, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscription_plans SET routing_preset_id = NULL WHERE routing_preset_id IS NOT NULL`); err != nil {
		return fmt.Errorf("clear legacy plan routing preset references: %w", err)
	}
	return nil
}

func convertLegacyRoutingPreset(groupsJSON, rulesJSON string) (string, string, error) {
	var oldGroups []legacyRoutingGroup
	if err := decodeMigrationJSON(groupsJSON, &oldGroups); err != nil {
		return "", "", fmt.Errorf("decode groups_json: %w", err)
	}
	var oldRules []legacyRoutingRule
	if err := decodeMigrationJSON(rulesJSON, &oldRules); err != nil {
		return "", "", fmt.Errorf("decode rules_json: %w", err)
	}
	if len(oldGroups) == 0 {
		return "", "", errors.New("groups must not be empty")
	}
	groupNames := make(map[string]string, len(oldGroups))
	seenNames := make(map[string]struct{}, len(oldGroups))
	for _, group := range oldGroups {
		name := strings.TrimSpace(group.Name)
		if group.ID == "" || name == "" || group.Type != "select" || len(group.Members) == 0 {
			return "", "", fmt.Errorf("group %q has invalid id, name, type, or members", group.ID)
		}
		if _, exists := groupNames[group.ID]; exists {
			return "", "", fmt.Errorf("duplicate group id %q", group.ID)
		}
		if _, exists := seenNames[name]; exists {
			return "", "", fmt.Errorf("duplicate group name %q", name)
		}
		groupNames[group.ID] = name
		seenNames[name] = struct{}{}
	}
	newGroups := make([]migratedRoutingGroup, 0, len(oldGroups))
	for _, group := range oldGroups {
		value := migratedRoutingGroup{Name: groupNames[group.ID], Type: "select", Proxies: []string{}, NodeIDs: []int64{}}
		seenProxies := make(map[string]struct{})
		seenNodeIDs := make(map[int64]struct{})
		for _, member := range group.Members {
			switch member.Type {
			case "direct":
				if member.PublishedNodeID != 0 || member.GroupID != "" {
					return "", "", fmt.Errorf("group %q has invalid DIRECT member", group.ID)
				}
				if _, exists := seenProxies["DIRECT"]; !exists {
					value.Proxies = append(value.Proxies, "DIRECT")
					seenProxies["DIRECT"] = struct{}{}
				}
			case "published_node":
				if member.PublishedNodeID <= 0 || member.GroupID != "" {
					return "", "", fmt.Errorf("group %q has invalid published node member", group.ID)
				}
				if _, exists := seenNodeIDs[member.PublishedNodeID]; !exists {
					value.NodeIDs = append(value.NodeIDs, member.PublishedNodeID)
					seenNodeIDs[member.PublishedNodeID] = struct{}{}
				}
			case "group":
				name, exists := groupNames[member.GroupID]
				if !exists || member.PublishedNodeID != 0 || member.GroupID == group.ID {
					return "", "", fmt.Errorf("group %q has invalid group reference %q", group.ID, member.GroupID)
				}
				if _, exists := seenProxies[name]; !exists {
					value.Proxies = append(value.Proxies, name)
					seenProxies[name] = struct{}{}
				}
			default:
				return "", "", fmt.Errorf("group %q has unknown member type %q", group.ID, member.Type)
			}
		}
		newGroups = append(newGroups, value)
	}
	if migratedRoutingGroupsCyclic(newGroups) {
		return "", "", errors.New("routing groups contain a cycle")
	}
	newRules := make([]string, 0, len(oldRules))
	for _, rule := range oldRules {
		target, exists := groupNames[rule.TargetGroupID]
		if !exists {
			return "", "", fmt.Errorf("rule references unknown group %q", rule.TargetGroupID)
		}
		switch rule.Type {
		case "MATCH":
			if strings.TrimSpace(rule.Value) != "" {
				return "", "", errors.New("MATCH rule contains a value")
			}
			newRules = append(newRules, "MATCH,"+target)
		case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "GEOIP", "GEOSITE":
			value := strings.TrimSpace(rule.Value)
			if value == "" || strings.ContainsAny(value, "\r\n,") {
				return "", "", fmt.Errorf("%s rule contains an invalid value", rule.Type)
			}
			newRules = append(newRules, strings.Join([]string{rule.Type, value, target}, ","))
		default:
			return "", "", fmt.Errorf("unknown rule type %q", rule.Type)
		}
	}
	groups, err := json.Marshal(newGroups)
	if err != nil {
		return "", "", fmt.Errorf("encode migrated groups: %w", err)
	}
	rules, err := json.Marshal(newRules)
	if err != nil {
		return "", "", fmt.Errorf("encode migrated rules: %w", err)
	}
	return string(groups), string(rules), nil
}

func migratedRoutingGroupsCyclic(groups []migratedRoutingGroup) bool {
	byName := make(map[string]migratedRoutingGroup, len(groups))
	for _, group := range groups {
		byName[group.Name] = group
	}
	visiting, visited := make(map[string]bool), make(map[string]bool)
	var visit func(string) bool
	visit = func(name string) bool {
		if visiting[name] {
			return true
		}
		if visited[name] {
			return false
		}
		visiting[name] = true
		for _, member := range byName[name].Proxies {
			if _, exists := byName[member]; exists && visit(member) {
				return true
			}
		}
		visiting[name] = false
		visited[name] = true
		return false
	}
	for name := range byName {
		if visit(name) {
			return true
		}
	}
	return false
}

func decodeMigrationJSON(raw string, value any) error {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return errors.New("unexpected trailing JSON value")
	} else if !errors.Is(err, io.EOF) {
		return fmt.Errorf("decode trailing JSON data: %w", err)
	}
	return nil
}

const defaultRoutingGroupsJSON = `[{"name":"🚀 默认代理","type":"select","proxies":["DIRECT"],"include_all":true},{"name":"🤖 AI","type":"select","proxies":["🚀 默认代理"],"include_all":true},{"name":"▶️ YouTube","type":"select","proxies":["🚀 默认代理"],"include_all":true},{"name":"🎬 Netflix","type":"select","proxies":["🚀 默认代理"],"include_all":true},{"name":"✈️ Telegram","type":"select","proxies":["🚀 默认代理"],"include_all":true},{"name":"🎵 TikTok","type":"select","proxies":["🚀 默认代理"],"include_all":true},{"name":"🍎 Apple","type":"select","proxies":["DIRECT","🚀 默认代理"],"include_all":true},{"name":"Ⓜ️ Microsoft","type":"select","proxies":["DIRECT","🚀 默认代理"],"include_all":true}]`

const defaultRoutingRulesJSON = `["RULE-SET,Lan,DIRECT","RULE-SET,OpenAI,🤖 AI","RULE-SET,Claude,🤖 AI","RULE-SET,Gemini,🤖 AI","RULE-SET,YouTube,▶️ YouTube","RULE-SET,Netflix,🎬 Netflix","RULE-SET,Telegram,✈️ Telegram","RULE-SET,TikTok,🎵 TikTok","RULE-SET,Apple,🍎 Apple","RULE-SET,Copilot,Ⓜ️ Microsoft","RULE-SET,Microsoft,Ⓜ️ Microsoft","RULE-SET,ChinaDomain,DIRECT","GEOIP,CN,DIRECT","MATCH,🚀 默认代理"]`

const defaultRoutingProvidersYAML = `Lan:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Lan/Lan.list
OpenAI:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/OpenAI/OpenAI.list
Claude:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Claude/Claude.list
Gemini:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Gemini/Gemini.list
YouTube:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/YouTube/YouTube.list
Netflix:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Netflix/Netflix.list
Telegram:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Telegram/Telegram.list
TikTok:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/TikTok/TikTok.list
Apple:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Apple/Apple.list
Copilot:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Copilot/Copilot.list
Microsoft:
  type: http
  behavior: classical
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/Microsoft/Microsoft.list
ChinaDomain:
  type: http
  behavior: domain
  format: text
  interval: 86400
  url: https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.list`

func migrateRoutingPresetsAsRuntimeProfiles(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE subscription_routing_presets ADD COLUMN rule_providers_yaml TEXT NOT NULL DEFAULT '{}'`,
		`ALTER TABLE subscription_routing_presets ADD COLUMN is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1))`,
		`CREATE UNIQUE INDEX idx_subscription_routing_presets_default
			ON subscription_routing_presets(is_default) WHERE is_default = 1`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("extend subscription routing presets: %w", err)
		}
	}

	now := time.Now().UTC().Unix()
	result, err := tx.ExecContext(ctx, `INSERT INTO subscription_routing_presets
		(name, enabled, groups_json, rules_json, rule_providers_yaml, is_default, created_at, updated_at)
		VALUES ('默认分流', 1, ?, ?, ?, 1, ?, ?)`,
		defaultRoutingGroupsJSON, defaultRoutingRulesJSON, defaultRoutingProvidersYAML, now, now)
	if err != nil {
		return fmt.Errorf("create default subscription routing preset: %w", err)
	}
	defaultID, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("read default subscription routing preset id: %w", err)
	}

	type templateRouting struct {
		providers string
		has       bool
		enabled   bool
	}
	templateRoutings := make(map[int64]templateRouting)
	templateRows, err := tx.QueryContext(ctx, `SELECT id, enabled, config_yaml FROM subscription_templates ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list subscription templates for routing migration: %w", err)
	}
	type migratedTemplate struct {
		id         int64
		configYAML string
	}
	migratedTemplates := make([]migratedTemplate, 0)
	for templateRows.Next() {
		var id int64
		var enabled int
		var configYAML string
		if err := templateRows.Scan(&id, &enabled, &configYAML); err != nil {
			templateRows.Close()
			return fmt.Errorf("scan subscription template for routing migration: %w", err)
		}
		cleaned, providers, hasProviders, err := stripTemplateRoutingSections(configYAML)
		if err != nil {
			templateRows.Close()
			return fmt.Errorf("migrate subscription template %d: %w", id, err)
		}
		templateRoutings[id] = templateRouting{providers: providers, has: hasProviders, enabled: enabled != 0}
		migratedTemplates = append(migratedTemplates, migratedTemplate{id: id, configYAML: cleaned})
	}
	if err := templateRows.Err(); err != nil {
		templateRows.Close()
		return fmt.Errorf("iterate subscription templates for routing migration: %w", err)
	}
	if err := templateRows.Close(); err != nil {
		return fmt.Errorf("close subscription templates for routing migration: %w", err)
	}
	for _, value := range migratedTemplates {
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_templates SET config_yaml = ? WHERE id = ?`,
			value.configYAML, value.id); err != nil {
			return fmt.Errorf("store migrated subscription template %d: %w", value.id, err)
		}
	}

	presetRows, err := tx.QueryContext(ctx,
		`SELECT id, groups_json, rules_json FROM subscription_routing_presets WHERE is_default = 0 ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list existing routing presets for provider migration: %w", err)
	}
	type existingPreset struct {
		id     int64
		groups string
		rules  string
	}
	existingPresets := make([]existingPreset, 0)
	for presetRows.Next() {
		var value existingPreset
		if err := presetRows.Scan(&value.id, &value.groups, &value.rules); err != nil {
			presetRows.Close()
			return fmt.Errorf("scan existing routing preset for provider migration: %w", err)
		}
		if err := validateMigratedRouting(value.groups, value.rules, defaultRoutingProvidersYAML); err != nil {
			presetRows.Close()
			return fmt.Errorf("validate existing routing preset %d: %w", value.id, err)
		}
		existingPresets = append(existingPresets, value)
	}
	if err := presetRows.Err(); err != nil {
		presetRows.Close()
		return fmt.Errorf("iterate existing routing presets for provider migration: %w", err)
	}
	if err := presetRows.Close(); err != nil {
		return fmt.Errorf("close existing routing presets for provider migration: %w", err)
	}
	for _, value := range existingPresets {
		if _, err := tx.ExecContext(ctx,
			`UPDATE subscription_routing_presets SET rule_providers_yaml = ? WHERE id = ?`,
			defaultRoutingProvidersYAML, value.id); err != nil {
			return fmt.Errorf("store providers for existing routing preset %d: %w", value.id, err)
		}
	}

	planRows, err := tx.QueryContext(ctx, `SELECT id, name, routing_groups_json, routing_rules_json, template_id
		FROM subscription_plans ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list subscription plans for routing migration: %w", err)
	}
	type migratedPlan struct {
		id, routingPresetID int64
	}
	plans := make([]migratedPlan, 0)
	for planRows.Next() {
		var id int64
		var name, groupsJSON, rulesJSON string
		var templateID sql.NullInt64
		if err := planRows.Scan(&id, &name, &groupsJSON, &rulesJSON, &templateID); err != nil {
			planRows.Close()
			return fmt.Errorf("scan subscription plan for routing migration: %w", err)
		}
		var groups []migratedRoutingGroup
		if err := decodeMigrationJSON(groupsJSON, &groups); err != nil {
			planRows.Close()
			return fmt.Errorf("decode subscription plan %d routing groups: %w", id, err)
		}
		var rules []string
		if err := decodeMigrationJSON(rulesJSON, &rules); err != nil {
			planRows.Close()
			return fmt.Errorf("decode subscription plan %d routing rules: %w", id, err)
		}
		routingPresetID := defaultID
		if len(groups) != 0 || len(rules) != 0 {
			if len(groups) == 0 {
				planRows.Close()
				return fmt.Errorf("subscription plan %d has rules without routing groups", id)
			}
			providers := defaultRoutingProvidersYAML
			if templateID.Valid {
				if template, exists := templateRoutings[templateID.Int64]; exists && template.enabled && template.has {
					providers = template.providers
				}
			}
			if err := validateMigratedRouting(groupsJSON, rulesJSON, providers); err != nil {
				planRows.Close()
				return fmt.Errorf("validate subscription plan %d routing: %w", id, err)
			}
			created, err := tx.ExecContext(ctx, `INSERT INTO subscription_routing_presets
				(name, enabled, groups_json, rules_json, rule_providers_yaml, is_default, created_at, updated_at)
				VALUES (?, 1, ?, ?, ?, 0, ?, ?)`, name+" 分流（迁移）", groupsJSON, rulesJSON, providers, now, now)
			if err != nil {
				planRows.Close()
				return fmt.Errorf("create migrated routing preset for subscription plan %d: %w", id, err)
			}
			routingPresetID, err = created.LastInsertId()
			if err != nil {
				planRows.Close()
				return fmt.Errorf("read migrated routing preset id for subscription plan %d: %w", id, err)
			}
		}
		plans = append(plans, migratedPlan{id: id, routingPresetID: routingPresetID})
	}
	if err := planRows.Err(); err != nil {
		planRows.Close()
		return fmt.Errorf("iterate subscription plans for routing migration: %w", err)
	}
	if err := planRows.Close(); err != nil {
		return fmt.Errorf("close subscription plans for routing migration: %w", err)
	}
	for _, plan := range plans {
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_plans
			SET routing_preset_id = ?, routing_groups_json = '[]', routing_rules_json = '[]' WHERE id = ?`,
			plan.routingPresetID, plan.id); err != nil {
			return fmt.Errorf("store routing preset reference for subscription plan %d: %w", plan.id, err)
		}
	}
	return nil
}

func stripTemplateRoutingSections(source string) (string, string, bool, error) {
	if len(source) > 64<<10 {
		return "", "", false, errors.New("template YAML exceeds the supported size")
	}
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(source), &document); err != nil || len(document.Content) != 1 ||
		document.Content[0].Kind != yaml.MappingNode || !safeMigrationYAMLNode(document.Content[0]) {
		if err != nil {
			return "", "", false, fmt.Errorf("decode template YAML: %w", err)
		}
		return "", "", false, errors.New("template YAML root must be a safe mapping")
	}
	root := document.Content[0]
	seen := make(map[string]struct{}, len(root.Content)/2)
	content := make([]*yaml.Node, 0, len(root.Content))
	providers, hasProviders := "", false
	for index := 0; index < len(root.Content); index += 2 {
		key, value := root.Content[index], root.Content[index+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return "", "", false, errors.New("template YAML contains a non-string top-level key")
		}
		if _, exists := seen[key.Value]; exists {
			return "", "", false, fmt.Errorf("template YAML contains duplicate key %q", key.Value)
		}
		seen[key.Value] = struct{}{}
		switch key.Value {
		case "rule-providers":
			if value.Kind != yaml.MappingNode {
				return "", "", false, errors.New("template rule-providers must be a mapping")
			}
			encoded, err := yaml.Marshal(value)
			if err != nil {
				return "", "", false, fmt.Errorf("encode template rule-providers: %w", err)
			}
			providers, hasProviders = strings.TrimSpace(string(encoded)), true
		case "proxies", "proxy-groups", "rules":
		default:
			content = append(content, key, value)
		}
	}
	root.Content = content
	encoded, err := yaml.Marshal(&document)
	if err != nil {
		return "", "", false, fmt.Errorf("encode migrated template YAML: %w", err)
	}
	return strings.TrimSpace(string(encoded)), providers, hasProviders, nil
}

func validateMigratedRouting(groupsJSON, rulesJSON, providersYAML string) error {
	var groups []migratedRoutingGroup
	if err := decodeMigrationJSON(groupsJSON, &groups); err != nil {
		return fmt.Errorf("decode groups: %w", err)
	}
	if len(groups) == 0 {
		return errors.New("routing groups must not be empty")
	}
	var rules []string
	if err := decodeMigrationJSON(rulesJSON, &rules); err != nil {
		return fmt.Errorf("decode rules: %w", err)
	}
	providers, err := migrationProviderNames(providersYAML)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		parts := strings.Split(rule, ",")
		if len(parts) >= 3 && strings.TrimSpace(parts[0]) == "RULE-SET" {
			provider := strings.TrimSpace(parts[1])
			if _, exists := providers[provider]; !exists {
				return fmt.Errorf("rule %q references missing rule provider %q", rule, provider)
			}
		}
	}
	return nil
}

func migrationProviderNames(source string) (map[string]struct{}, error) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(source), &document); err != nil || len(document.Content) != 1 ||
		document.Content[0].Kind != yaml.MappingNode || !safeMigrationYAMLNode(document.Content[0]) {
		if err != nil {
			return nil, fmt.Errorf("decode rule providers YAML: %w", err)
		}
		return nil, errors.New("rule providers YAML root must be a safe mapping")
	}
	root := document.Content[0]
	names := make(map[string]struct{}, len(root.Content)/2)
	for index := 0; index < len(root.Content); index += 2 {
		key := root.Content[index]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || strings.TrimSpace(key.Value) == "" {
			return nil, errors.New("rule providers YAML contains an invalid key")
		}
		if _, exists := names[key.Value]; exists {
			return nil, fmt.Errorf("rule providers YAML contains duplicate key %q", key.Value)
		}
		names[key.Value] = struct{}{}
	}
	return names, nil
}

func safeMigrationYAMLNode(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode || node.Anchor != "" {
		return false
	}
	allowedTags := map[string]bool{
		"": true, "!!map": true, "!!seq": true, "!!str": true, "!!bool": true,
		"!!int": true, "!!float": true, "!!null": true, "tag:yaml.org,2002:map": true,
		"tag:yaml.org,2002:seq": true, "tag:yaml.org,2002:str": true,
		"tag:yaml.org,2002:bool": true, "tag:yaml.org,2002:int": true,
		"tag:yaml.org,2002:float": true, "tag:yaml.org,2002:null": true,
	}
	if !allowedTags[node.Tag] {
		return false
	}
	for _, child := range node.Content {
		if !safeMigrationYAMLNode(child) {
			return false
		}
	}
	return true
}

func createAuditLogs(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE audit_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at INTEGER NOT NULL,
			actor_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			actor_username TEXT NOT NULL,
			action TEXT NOT NULL,
			resource_type TEXT NOT NULL,
			resource_id INTEGER,
			summary TEXT NOT NULL,
			request_id TEXT NOT NULL
		)`,
		`CREATE INDEX idx_audit_logs_created_at ON audit_logs(created_at DESC, id DESC)`,
		`CREATE INDEX idx_audit_logs_action ON audit_logs(action, created_at DESC)`,
		`CREATE INDEX idx_audit_logs_actor ON audit_logs(actor_user_id, created_at DESC)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("create audit log schema: %w", err)
		}
	}
	return nil
}

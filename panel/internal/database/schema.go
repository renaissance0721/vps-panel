package database

// schemaStatements defines the current schema without altering migration order.
func schemaStatements() []string {
	return []string{
		mailSettingsStatement,
		mailSettingsDefaultsStatement,
		notificationSettingsStatement,
		notificationStateStatement,
		notificationDefaultsStatement,
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL CHECK (role IN ('admin', 'vip', 'carpool', 'subscriber')),
			email TEXT CHECK (email IS NULL OR (email != '' AND email = trim(email) AND email = lower(email))),
			email_verified_at INTEGER CHECK (email_verified_at IS NULL OR email IS NOT NULL),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		userAccountOrderStatement,
		`CREATE TABLE IF NOT EXISTS admin_invitations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			token_hash TEXT NOT NULL UNIQUE,
			created_by INTEGER NOT NULL REFERENCES users(id),
			expires_at INTEGER NOT NULL,
			used_at INTEGER,
			role TEXT NOT NULL DEFAULT 'vip' CHECK (role IN ('vip', 'carpool', 'subscriber')),
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_admin_invitations_active
			ON admin_invitations(used_at, expires_at)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			expires_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at)`,
		accountTokensStatement,
		accountTokensActiveStatement,
		accountTokensExpiryStatement,
		`CREATE TABLE IF NOT EXISTS password_change_requests (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			proposed_password_hash TEXT,
			status TEXT NOT NULL DEFAULT 'pending'
				CHECK (status IN ('pending', 'approved', 'rejected')),
			reviewed_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_at INTEGER NOT NULL,
			reviewed_at INTEGER
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_password_change_requests_pending
			ON password_change_requests(user_id) WHERE status = 'pending'`,
		`CREATE TABLE IF NOT EXISTS servers (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			bound_domain_ipv4 TEXT NOT NULL DEFAULT '',
			bound_domain_ipv6 TEXT NOT NULL DEFAULT '',
			owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_by_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_by_role TEXT NOT NULL DEFAULT 'unknown'
				CHECK (created_by_role IN ('admin', 'vip', 'unknown')),
			status TEXT NOT NULL CHECK (status IN ('pending', 'online', 'offline')),
			visibility TEXT NOT NULL DEFAULT 'public'
				CHECK (visibility IN ('public', 'private')),
			outbound_preference TEXT NOT NULL DEFAULT 'auto'
				CHECK (outbound_preference IN ('auto', 'prefer_ipv4', 'prefer_ipv6')),
			block_china_inbound INTEGER NOT NULL DEFAULT 0
				CHECK (block_china_inbound IN (0, 1)),
			desired_state_version INTEGER NOT NULL DEFAULT 1,
			decommissioning_at INTEGER,
			decommission_status TEXT NOT NULL DEFAULT ''
				CHECK (decommission_status IN ('', 'pending', 'failed')),
			decommission_error TEXT NOT NULL DEFAULT '',
			archived_at INTEGER,
			expires_at INTEGER,
			renewal_period_months INTEGER
				CHECK (renewal_period_months IS NULL OR renewal_period_months IN (1, 3, 6, 12, 24, 36)),
			auto_renew INTEGER NOT NULL DEFAULT 0 CHECK (auto_renew IN (0, 1)),
			renewal_anchor_day INTEGER
				CHECK (renewal_anchor_day IS NULL OR renewal_anchor_day BETWEEN 1 AND 31),
			monthly_traffic_limit_bytes INTEGER CHECK (monthly_traffic_limit_bytes >= 0),
			traffic_count_mode TEXT NOT NULL DEFAULT 'single'
				CHECK (traffic_count_mode IN ('single', 'bidirectional')),
			traffic_reset_day INTEGER NOT NULL DEFAULT 1
				CHECK (traffic_reset_day BETWEEN 1 AND 31),
			traffic_reset_time TEXT NOT NULL DEFAULT '00:00',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		chinaInboundWhitelistStatement,
		serverCategoriesStatement,
		serverCategoryAssignmentsStatement,
		serverCategoryAssignmentsIndexStatement,
		`CREATE TABLE IF NOT EXISTS server_access (
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			PRIMARY KEY (server_id, user_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_server_access_server_id ON server_access(server_id)`,
		`CREATE INDEX IF NOT EXISTS idx_server_access_user_id ON server_access(user_id)`,
		`CREATE TABLE IF NOT EXISTS user_server_order (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			PRIMARY KEY (user_id, server_id),
			UNIQUE (user_id, position)
		)`,
		`CREATE TABLE IF NOT EXISTS agent_enrollments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			purpose TEXT NOT NULL DEFAULT 'initial' CHECK (purpose IN ('initial', 'rebind')),
			expires_at INTEGER NOT NULL,
			used_at INTEGER,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_enrollments_server_id
			ON agent_enrollments(server_id)`,
		`CREATE TABLE IF NOT EXISTS agents (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL UNIQUE REFERENCES servers(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			implementation TEXT NOT NULL DEFAULT '',
			version TEXT NOT NULL,
			api_version INTEGER NOT NULL DEFAULT 0,
			capabilities_json TEXT NOT NULL DEFAULT '[]',
			registered_at INTEGER NOT NULL,
			last_seen_at INTEGER,
			applied_config_version INTEGER NOT NULL DEFAULT 0,
			config_sync_status TEXT NOT NULL DEFAULT 'pending'
				CHECK (config_sync_status IN ('pending', 'success', 'failed')),
			config_sync_error TEXT NOT NULL DEFAULT '',
			config_components_json TEXT NOT NULL DEFAULT '{}',
			config_synced_at INTEGER,
			upgrade_target_version TEXT NOT NULL DEFAULT '',
			upgrade_status TEXT NOT NULL DEFAULT ''
				CHECK (upgrade_status IN ('', 'upgrading', 'failed')),
			upgrade_error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS server_system_info (
			server_id INTEGER PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
			hostname TEXT NOT NULL,
			os_name TEXT NOT NULL,
			os_version TEXT NOT NULL,
			kernel TEXT NOT NULL,
			arch TEXT NOT NULL,
			ipv4 TEXT NOT NULL,
			ipv6 TEXT NOT NULL,
			public_ipv4 TEXT NOT NULL DEFAULT '',
			public_ipv6 TEXT NOT NULL DEFAULT '',
			agent_version TEXT NOT NULL,
			reported_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS server_metrics (
			server_id INTEGER PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
			cpu_percent REAL NOT NULL,
			memory_used_bytes INTEGER NOT NULL,
			memory_total_bytes INTEGER NOT NULL,
			disk_used_bytes INTEGER NOT NULL,
			disk_total_bytes INTEGER NOT NULL,
			uptime_seconds INTEGER NOT NULL,
			nic_rx_bytes INTEGER NOT NULL DEFAULT 0,
			nic_tx_bytes INTEGER NOT NULL DEFAULT 0,
			cycle_rx_bytes INTEGER NOT NULL DEFAULT 0,
			cycle_tx_bytes INTEGER NOT NULL DEFAULT 0,
			traffic_adjustment_bytes INTEGER NOT NULL DEFAULT 0,
			cycle_started_at INTEGER,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS proxies (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			protocol TEXT NOT NULL CHECK (protocol IN ('vless', 'shadowsocks', 'hysteria2')),
			kernel TEXT NOT NULL DEFAULT 'xray' CHECK (kernel IN ('xray', 'sing-box')),
			listen_family TEXT NOT NULL DEFAULT 'ipv4'
				CHECK (listen_family IN ('ipv4', 'ipv6')),
			listen_port INTEGER NOT NULL CHECK (listen_port BETWEEN 1 AND 65535),
			entry_host_mode TEXT NOT NULL DEFAULT 'auto'
				CHECK (entry_host_mode IN ('auto', 'manual')),
			entry_host TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			config_json TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_proxies_server_id ON proxies(server_id)`,
		hysteria2KernelMigrationsStatement,
		`CREATE TABLE IF NOT EXISTS user_proxy_order (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			proxy_id INTEGER NOT NULL REFERENCES proxies(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			PRIMARY KEY (user_id, proxy_id),
			UNIQUE (user_id, position)
		)`,
		`CREATE TABLE IF NOT EXISTS landing_nodes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_user_id INTEGER NOT NULL REFERENCES users(id),
			name TEXT NOT NULL,
			visibility TEXT NOT NULL DEFAULT 'private'
				CHECK (visibility IN ('private', 'public')),
			protocol TEXT NOT NULL CHECK (protocol IN ('vless', 'shadowsocks')),
			host TEXT NOT NULL,
			port INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
			uri TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_landing_nodes_owner_user_id ON landing_nodes(owner_user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_landing_nodes_visibility ON landing_nodes(visibility)`,
		`CREATE TABLE IF NOT EXISTS relays (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			owner_user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
			source_client_id INTEGER REFERENCES clients(id) ON DELETE RESTRICT,
			name TEXT NOT NULL,
			listen_address TEXT NOT NULL DEFAULT '0.0.0.0',
			listen_port INTEGER NOT NULL CHECK (listen_port BETWEEN 1 AND 65535),
			entry_host_mode TEXT NOT NULL DEFAULT 'auto'
				CHECK (entry_host_mode IN ('auto', 'manual')),
			entry_host TEXT NOT NULL DEFAULT '',
			target_type TEXT NOT NULL CHECK (target_type IN ('proxy', 'landing', 'manual')),
			target_proxy_id INTEGER REFERENCES proxies(id) ON DELETE RESTRICT,
			target_client_id INTEGER NULL REFERENCES clients(id) ON DELETE SET NULL,
			target_landing_id INTEGER NULL REFERENCES landing_nodes(id) ON DELETE RESTRICT,
			target_host TEXT NOT NULL DEFAULT '',
			target_port INTEGER CHECK (target_port BETWEEN 1 AND 65535),
			network TEXT NOT NULL CHECK (network IN ('tcp', 'udp', 'tcp,udp')),
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			CHECK (
				(target_type = 'proxy' AND target_proxy_id IS NOT NULL AND target_landing_id IS NULL AND target_host = '' AND target_port IS NULL)
				OR
				(target_type = 'landing' AND target_proxy_id IS NULL AND target_client_id IS NULL AND target_landing_id IS NOT NULL AND target_host = '' AND target_port IS NULL)
				OR
				(target_type = 'manual' AND target_proxy_id IS NULL AND target_client_id IS NULL AND target_landing_id IS NULL AND target_host != '' AND target_port IS NOT NULL)
			)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_relays_server_id ON relays(server_id)`,
		`CREATE INDEX IF NOT EXISTS idx_relays_target_proxy_id ON relays(target_proxy_id)`,
		`CREATE TABLE IF NOT EXISTS subscription_published_nodes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			mode TEXT NOT NULL CHECK (mode IN ('direct', 'relay')),
			target_proxy_id INTEGER NOT NULL REFERENCES proxies(id) ON DELETE RESTRICT,
			source_server_id INTEGER REFERENCES servers(id) ON DELETE RESTRICT,
			relay_id INTEGER REFERENCES relays(id) ON DELETE SET NULL,
			entry_host_mode TEXT NOT NULL DEFAULT 'inherit'
				CHECK (entry_host_mode IN ('inherit', 'auto', 'manual')),
			entry_host TEXT NOT NULL DEFAULT '',
			entry_port_mode TEXT NOT NULL DEFAULT 'inherit'
				CHECK (entry_port_mode IN ('inherit', 'auto', 'manual')),
			traffic_multiplier_bp INTEGER NOT NULL DEFAULT 100
				CHECK (traffic_multiplier_bp BETWEEN 10 AND 500),
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			CHECK (
				(mode = 'direct' AND source_server_id IS NULL AND relay_id IS NULL)
				OR
				(mode = 'relay' AND source_server_id IS NOT NULL AND relay_id IS NOT NULL)
			)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_subscription_published_nodes_target_proxy
			ON subscription_published_nodes(target_proxy_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_subscription_published_nodes_relay
			ON subscription_published_nodes(relay_id) WHERE relay_id IS NOT NULL`,
		`CREATE TABLE IF NOT EXISTS subscription_plans (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			subscription_title TEXT,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			traffic_limit_bytes INTEGER CHECK (traffic_limit_bytes IS NULL OR traffic_limit_bytes >= 0),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS subscription_plan_nodes (
			plan_id INTEGER NOT NULL REFERENCES subscription_plans(id) ON DELETE CASCADE,
			published_node_id INTEGER NOT NULL REFERENCES subscription_published_nodes(id) ON DELETE RESTRICT,
			position INTEGER NOT NULL CHECK (position > 0),
			PRIMARY KEY (plan_id, published_node_id),
			UNIQUE (plan_id, position)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_subscription_plan_nodes_node
			ON subscription_plan_nodes(published_node_id)`,
		`CREATE TABLE IF NOT EXISTS user_relay_order (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			relay_id INTEGER NOT NULL REFERENCES relays(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			PRIMARY KEY (user_id, relay_id),
			UNIQUE (user_id, position)
		)`,
		`CREATE TABLE IF NOT EXISTS clients (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			proxy_id INTEGER NOT NULL REFERENCES proxies(id) ON DELETE CASCADE,
			assigned_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			name TEXT NOT NULL,
			credential_json TEXT NOT NULL,
			client_udp443 INTEGER NOT NULL DEFAULT 0 CHECK (client_udp443 IN (0, 1)),
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			expires_at INTEGER,
			traffic_limit_bytes INTEGER CHECK (traffic_limit_bytes >= 0),
			billing_period_months INTEGER
				CHECK (billing_period_months IS NULL OR billing_period_months IN (1, 3, 6, 12)),
			traffic_reset_mode TEXT NOT NULL DEFAULT 'never'
				CHECK (traffic_reset_mode IN ('never', 'daily', 'weekly', 'monthly')),
			traffic_reset_weekday INTEGER NOT NULL DEFAULT 1
				CHECK (traffic_reset_weekday BETWEEN 1 AND 7),
			traffic_reset_day INTEGER NOT NULL DEFAULT 1
				CHECK (traffic_reset_day BETWEEN 1 AND 31),
			traffic_reset_time TEXT NOT NULL DEFAULT '00:00',
			effective_enabled_snapshot INTEGER NOT NULL DEFAULT 1 CHECK (effective_enabled_snapshot IN (0, 1)),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_clients_proxy_id ON clients(proxy_id)`,
		`CREATE TABLE IF NOT EXISTS client_relay_ports (
			client_id INTEGER NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
			server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
			port INTEGER NOT NULL CHECK (port BETWEEN 20000 AND 29999),
			created_at INTEGER NOT NULL,
			PRIMARY KEY (client_id, port),
			UNIQUE (server_id, port)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_client_relay_ports_server_id ON client_relay_ports(server_id)`,
		`CREATE TABLE IF NOT EXISTS subscriber_profiles (
			user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			plan_id INTEGER REFERENCES subscription_plans(id) ON DELETE SET NULL,
			enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
			expires_at INTEGER,
			traffic_reset_mode TEXT NOT NULL DEFAULT 'never'
				CHECK (traffic_reset_mode IN ('never', 'monthly')),
			traffic_reset_day INTEGER NOT NULL DEFAULT 1 CHECK (traffic_reset_day BETWEEN 1 AND 31),
			traffic_reset_time TEXT NOT NULL DEFAULT '00:00',
			billing_period_months INTEGER
				CHECK (billing_period_months IS NULL OR billing_period_months IN (1, 3, 6, 12)),
			subscription_token TEXT NOT NULL UNIQUE,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_subscriber_profiles_plan_id ON subscriber_profiles(plan_id)`,
		`CREATE TABLE IF NOT EXISTS subscriber_clients (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			proxy_id INTEGER NOT NULL REFERENCES proxies(id) ON DELETE RESTRICT,
			client_id INTEGER NOT NULL UNIQUE REFERENCES clients(id) ON DELETE CASCADE,
			charged_uplink_bytes INTEGER NOT NULL DEFAULT 0 CHECK (charged_uplink_bytes >= 0),
			charged_downlink_bytes INTEGER NOT NULL DEFAULT 0 CHECK (charged_downlink_bytes >= 0),
			charge_uplink_remainder INTEGER NOT NULL DEFAULT 0 CHECK (charge_uplink_remainder BETWEEN 0 AND 99),
			charge_downlink_remainder INTEGER NOT NULL DEFAULT 0 CHECK (charge_downlink_remainder BETWEEN 0 AND 99),
			created_at INTEGER NOT NULL,
			PRIMARY KEY (user_id, proxy_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_subscriber_clients_proxy_id ON subscriber_clients(proxy_id)`,
		`CREATE TABLE IF NOT EXISTS subscriber_usage (
			user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			archived_uplink_bytes INTEGER NOT NULL DEFAULT 0 CHECK (archived_uplink_bytes >= 0),
			archived_downlink_bytes INTEGER NOT NULL DEFAULT 0 CHECK (archived_downlink_bytes >= 0),
			cycle_started_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS client_metrics (
			client_id INTEGER PRIMARY KEY REFERENCES clients(id) ON DELETE CASCADE,
			xray_uplink_bytes INTEGER NOT NULL CHECK (xray_uplink_bytes >= 0),
			xray_downlink_bytes INTEGER NOT NULL CHECK (xray_downlink_bytes >= 0),
			cycle_uplink_bytes INTEGER NOT NULL DEFAULT 0 CHECK (cycle_uplink_bytes >= 0),
			cycle_downlink_bytes INTEGER NOT NULL DEFAULT 0 CHECK (cycle_downlink_bytes >= 0),
			cycle_started_at INTEGER NOT NULL,
			last_activity_at INTEGER,
			updated_at INTEGER NOT NULL
		)`,
	}
}

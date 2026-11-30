package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestAgentComponentResultsMigrationPreservesExistingRecords(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "migration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE agents (id INTEGER PRIMARY KEY, version TEXT NOT NULL); INSERT INTO agents VALUES (1, 'legacy')`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := addAgentComponentResults(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err := addAgentComponentResults(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var version, components string
	if err := db.QueryRow(`SELECT version, config_components_json FROM agents WHERE id = 1`).Scan(&version, &components); err != nil {
		t.Fatal(err)
	}
	if version != "legacy" || components != "{}" {
		t.Fatalf("legacy record = %q, %q", version, components)
	}
}

func TestPersonalChainMigrationPreservesExistingNode(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, item := range migrations[:40] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES (1, 'admin', 'hash', 'admin', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO personal_subscription_groups (id, owner_user_id, name, token, client_name, routing_preset_id, created_at, updated_at) VALUES (1, 1, 'legacy', 'token', 'admin', (SELECT id FROM subscription_routing_presets WHERE is_default = 1), 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO personal_subscription_nodes (id, group_id, source_type, source_id, display_name, enabled, position, created_at, updated_at) VALUES (42, 1, 'landing', 9, 'legacy-node', 1, 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(context.Background(), db, migrations[40]); err != nil {
		t.Fatal(err)
	}
	var id, sourceID int64
	var name, upstream string
	if err := db.QueryRow(`SELECT id, source_id, display_name, dialer_proxy FROM personal_subscription_nodes`).Scan(&id, &sourceID, &name, &upstream); err != nil {
		t.Fatal(err)
	}
	if id != 42 || sourceID != 9 || name != "legacy-node" || upstream != "" {
		t.Fatalf("legacy node changed: %d %d %q %q", id, sourceID, name, upstream)
	}
	for _, item := range migrations[41:] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	assertLatestMigrationHistory(t, db)
	assertForeignKeysValid(t, db)
}

func TestMigrationSixToSevenCreatesRuntimeRoutingProfiles(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, "panel.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range migrations[:5] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	oldGroups := `[{"id":"default","name":"Default","type":"select","members":[{"type":"published_node","published_node_id":7},{"type":"direct"}]},{"id":"stream","name":"Streaming","type":"select","members":[{"type":"group","group_id":"default"}]}]`
	oldRules := `[{"type":"DOMAIN-SUFFIX","value":"example.com","target_group_id":"stream"},{"type":"MATCH","target_group_id":"default"}]`
	if _, err := db.Exec(`INSERT INTO subscription_routing_presets
		(id, name, enabled, groups_json, rules_json, created_at, updated_at) VALUES (1, 'Legacy', 1, ?, ?, 1, 1)`, oldGroups, oldRules); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO subscription_plans
		(id, name, enabled, routing_preset_id, created_at, updated_at) VALUES (2, 'Plan', 1, 1, 1, 1)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := applyMigration(context.Background(), db, migrations[5]); err != nil {
		db.Close()
		t.Fatal(err)
	}
	customTemplate := `dns:
  enable: false
proxies: []
rule-providers:
  Custom:
    type: http
    behavior: classical
    format: yaml
    interval: 86400
    url: https://example.com/custom.yaml
proxy-groups:
  - name: Default
    type: select
    proxies: [DIRECT]
rules:
  - RULE-SET,Custom,Default
  - MATCH,Default`
	if _, err := db.Exec(`INSERT INTO subscription_templates
		(id, name, enabled, config_yaml, created_at, updated_at) VALUES (3, 'Custom', 1, ?, 1, 1)`, customTemplate); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE subscription_plans SET template_id = 3,
		routing_rules_json = '["RULE-SET,Custom,Default","MATCH,Default"]' WHERE id = 2`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO subscription_plans
		(id, name, enabled, routing_groups_json, routing_rules_json, created_at, updated_at)
		VALUES (4, 'Default Plan', 1, '[]', '[]', 1, 1)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := applyMigration(context.Background(), db, migrations[6]); err != nil {
		db.Close()
		t.Fatal(err)
	}
	defer db.Close()

	var defaultID int64
	var defaultName string
	var defaultEnabled int
	var defaultGroups, defaultProviders, defaultRules string
	if err := db.QueryRow(`SELECT id, name, enabled, groups_json, rule_providers_yaml, rules_json
		FROM subscription_routing_presets WHERE is_default = 1`).
		Scan(&defaultID, &defaultName, &defaultEnabled, &defaultGroups, &defaultProviders, &defaultRules); err != nil {
		t.Fatal(err)
	}
	var groups []migratedRoutingGroup
	var rules []string
	var providers map[string]any
	if err := json.Unmarshal([]byte(defaultGroups), &groups); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(defaultRules), &rules); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte(defaultProviders), &providers); err != nil {
		t.Fatal(err)
	}
	if defaultName != "默认分流" || defaultEnabled != 1 ||
		defaultGroups != defaultRoutingGroupsJSON || defaultProviders != defaultRoutingProvidersYAML ||
		defaultRules != defaultRoutingRulesJSON || len(groups) != 8 || len(providers) != 12 || len(rules) != 14 ||
		groups[0].Name != "🚀 默认代理" || rules[len(rules)-1] != "MATCH,🚀 默认代理" {
		t.Fatalf("default routing = name %q, enabled %d, groups %v, providers %v, rules %v",
			defaultName, defaultEnabled, groups, providers, rules)
	}

	var planRoutingID, defaultPlanRoutingID int64
	var planGroups, planRules, migratedProviders string
	if err := db.QueryRow(`SELECT routing_preset_id, routing_groups_json, routing_rules_json
		FROM subscription_plans WHERE id = 2`).Scan(&planRoutingID, &planGroups, &planRules); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT routing_preset_id FROM subscription_plans WHERE id = 4`).Scan(&defaultPlanRoutingID); err != nil {
		t.Fatal(err)
	}
	if planRoutingID == defaultID || defaultPlanRoutingID != defaultID || planGroups != "[]" || planRules != "[]" {
		t.Fatalf("migrated plan refs = custom %d, default %d, default id %d, legacy %s/%s",
			planRoutingID, defaultPlanRoutingID, defaultID, planGroups, planRules)
	}
	if err := db.QueryRow(`SELECT rule_providers_yaml FROM subscription_routing_presets WHERE id = ?`, planRoutingID).
		Scan(&migratedProviders); err != nil || !strings.Contains(migratedProviders, "Custom:") {
		t.Fatalf("migrated plan providers = %q, %v", migratedProviders, err)
	}
	var cleanedTemplate string
	if err := db.QueryRow(`SELECT config_yaml FROM subscription_templates WHERE id = 3`).Scan(&cleanedTemplate); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"proxies:", "proxy-groups:", "rule-providers:", "rules:"} {
		if strings.Contains(cleanedTemplate, forbidden) {
			t.Fatalf("migrated template still contains %q:\n%s", forbidden, cleanedTemplate)
		}
	}
	if !strings.Contains(cleanedTemplate, "dns:") {
		t.Fatalf("migrated template lost base config:\n%s", cleanedTemplate)
	}
	var existingProviders string
	if err := db.QueryRow(`SELECT rule_providers_yaml FROM subscription_routing_presets WHERE id = 1`).Scan(&existingProviders); err != nil ||
		!strings.Contains(existingProviders, "OpenAI:") {
		t.Fatalf("existing preset providers = %q, %v", existingProviders, err)
	}
	if _, err := db.Exec(`INSERT INTO subscription_routing_presets
		(name, enabled, groups_json, rules_json, rule_providers_yaml, is_default, created_at, updated_at)
		VALUES ('Another Default', 1, '[]', '[]', '{}', 1, 1, 1)`); err == nil {
		t.Fatal("second default routing preset unexpectedly inserted")
	}
	for _, item := range migrations[7:] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	assertLatestMigrationHistory(t, db)
}

func TestPersonalShadowrocketDefaultsMigrateAndSurviveReopen(t *testing.T) {
	dir := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	legacy.SetMaxOpenConns(1)
	if err := configure(legacy); err != nil {
		t.Fatal(err)
	}
	for _, item := range migrations[:45] {
		if err := applyMigration(t.Context(), legacy, item); err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{
		`INSERT INTO users(id,username,password_hash,role,created_at,updated_at) VALUES (1,'owner','stub','vip',1,1)`,
		`INSERT INTO personal_subscription_groups(id,owner_user_id,name,token,client_name,routing_preset_id,routing_bindings_json,created_at,updated_at)
		  SELECT 1,1,'Personal','unchanged','owner',id,'{"grp_ai":[7,6]}',1,1 FROM subscription_routing_presets WHERE is_default=1`,
		`INSERT INTO personal_subscription_nodes(id,group_id,source_type,source_id,display_name,position,created_at,updated_at)
		  VALUES (6,1,'landing',1,'Second',2,1,1), (7,1,'landing',2,'First',1,1,1)`,
	} {
		if _, err := legacy.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	read := func(db *sql.DB, expected string) {
		t.Helper()
		var token, bindings, order, defaults string
		err := db.QueryRow(`SELECT g.token, g.routing_bindings_json,
			(SELECT json_group_array(id ORDER BY position) FROM personal_subscription_nodes WHERE group_id=g.id),
			g.shadowrocket_defaults_json FROM personal_subscription_groups g WHERE g.id=1`).Scan(&token, &bindings, &order, &defaults)
		if err != nil || token != "unchanged" || bindings != `{"grp_ai":[7,6]}` || order != "[7,6]" || defaults != expected {
			t.Fatalf("unexpected reopened subscription: %q %q %q %q %v", token, bindings, order, defaults, err)
		}
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	assertLatestMigrationHistory(t, db)
	assertForeignKeysValid(t, db)
	read(db, "{}")
	value := `{"grp_ai":{"type":"node","node_id":7}}`
	if _, err := db.Exec("UPDATE personal_subscription_groups SET shadowrocket_defaults_json=? WHERE id=1", value); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	read(reopened, value)
}

func TestOptionalPersonalNodeNamesMigration(t *testing.T) {
	dir := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	legacy.SetMaxOpenConns(1)
	if err := configure(legacy); err != nil {
		t.Fatal(err)
	}
	for _, item := range migrations[:46] {
		if err := applyMigration(t.Context(), legacy, item); err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{
		`INSERT INTO users(id,username,password_hash,role,created_at,updated_at) VALUES(1,'owner','stub','vip',1,1)`,
		`INSERT INTO personal_subscription_groups(id,owner_user_id,name,token,client_name,routing_preset_id,routing_bindings_json,shadowrocket_defaults_json,created_at,updated_at)
		 SELECT 1,1,'Personal','same-token','owner',id,'{"grp_ai":[7]}','{"grp_ai":{"type":"node","node_id":7}}',1,1 FROM subscription_routing_presets WHERE is_default=1`,
		`INSERT INTO personal_subscription_nodes(id,group_id,source_type,source_id,display_name,enabled,position,entry_host,entry_port,created_at,updated_at,dialer_proxy)
		 VALUES(7,1,'landing',9,'Custom',0,1,'entry.example.test',443,10,11,'Chain'),(90,1,'remote_node',10,'Removed',1,2,NULL,NULL,1,1,'')`,
		`DELETE FROM personal_subscription_nodes WHERE id=90`,
	} {
		if _, err := legacy.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	assertLatestMigrationHistory(t, db)
	assertForeignKeysValid(t, db)
	var preserved int
	err = db.QueryRow(`SELECT COUNT(*) FROM personal_subscription_nodes n JOIN personal_subscription_groups g ON g.id=n.group_id
		WHERE n.id=7 AND n.display_name='Custom' AND n.source_type='landing' AND n.source_id=9 AND n.enabled=0 AND n.position=1
		AND n.entry_host='entry.example.test' AND n.entry_port=443 AND n.created_at=10 AND n.updated_at=11 AND n.dialer_proxy='Chain'
		AND g.token='same-token' AND g.routing_bindings_json='{"grp_ai":[7]}' AND g.shadowrocket_defaults_json='{"grp_ai":{"type":"node","node_id":7}}'`).Scan(&preserved)
	if err != nil || preserved != 1 {
		t.Fatalf("migration lost saved node or references: %d %v", preserved, err)
	}
	result, err := db.Exec(`INSERT INTO personal_subscription_nodes(group_id,source_type,source_id,position,created_at,updated_at)
		VALUES(1,'landing',9,2,1,1),(1,'landing',9,3,1,1)`)
	if err != nil {
		t.Fatal(err)
	}
	if last, err := result.LastInsertId(); err != nil || last != 92 {
		t.Fatalf("node sequence = %d, %v", last, err)
	}
	if _, err := db.Exec(`UPDATE personal_subscription_nodes SET display_name='Custom' WHERE id=91`); err == nil {
		t.Fatal("duplicate explicit override accepted")
	}
}

func TestLatestMigrationCreatesPersonalSubscriptionSchema(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, item := range migrations {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"personal_subscription_groups", "personal_subscription_nodes"} {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("table %s count = %d, %v", table, count, err)
		}
	}
	assertLatestMigrationHistory(t, db)
	assertForeignKeysValid(t, db)
}

func TestMigrationNineCreatesNodeInstancesAndMigratesPublishedSources(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, item := range migrations[:8] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	var routingID int64
	if err := db.QueryRow(`SELECT id FROM subscription_routing_presets WHERE is_default = 1`).Scan(&routingID); err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`INSERT INTO users (id, username, password_hash, role, created_at, updated_at)
		 VALUES (100, 'owner', 'hash', 'admin', 1, 1)`,
		`INSERT INTO servers (id, name, status, created_at, updated_at)
		 VALUES (1, 'Target', 'online', 1, 1), (2, 'Source', 'online', 1, 1)`,
		`INSERT INTO server_system_info
		 (server_id, hostname, os_name, os_version, kernel, arch, ipv4, ipv6, public_ipv4, agent_version, reported_at)
		 VALUES (1, 'target', 'Linux', '1', 'kernel', 'amd64', '[]', '[]', '1.1.1.1', 'v1', 1),
		        (2, 'source', 'Linux', '1', 'kernel', 'amd64', '[]', '[]', '2.2.2.2', 'v1', 1)`,
		`INSERT INTO proxies (id, server_id, name, protocol, listen_port, config_json, created_at, updated_at)
		 VALUES (10, 1, 'Target Proxy', 'vless', 443, '{}', 1, 1)`,
		`INSERT INTO relays
		 (id, server_id, name, listen_port, target_type, target_proxy_id, network, created_at, updated_at)
		 VALUES (20, 2, 'Relay', 20000, 'proxy', 10, 'tcp', 1, 1)`,
		`INSERT INTO subscription_published_nodes
		 (id, name, mode, target_proxy_id, source_server_id, relay_id, entry_host_mode, entry_host,
		  entry_port_mode, traffic_multiplier_bp, enabled, created_at, updated_at)
		 VALUES (30, 'Direct', 'direct', 10, NULL, NULL, 'manual', 'direct.example.com', 'inherit', 100, 1, 1, 1),
		        (31, 'Relayed', 'relay', 10, 2, 20, 'auto', '', 'manual', 100, 1, 1, 1)`,
		`INSERT INTO personal_subscription_groups
		 (id, owner_user_id, name, subscription_title, token, enabled, client_name, routing_preset_id, created_at, updated_at)
		 VALUES (40, 100, 'Personal', '', 'personal-token', 1, 'owner', ` + fmt.Sprint(routingID) + `, 1, 1)`,
		`INSERT INTO personal_subscription_nodes
		 (id, group_id, source_type, source_id, display_name, enabled, position, created_at, updated_at)
		 VALUES (50, 40, 'published', 30, 'Direct Instance', 1, 1, 1, 1),
		        (51, 40, 'published', 31, 'Relay Instance', 1, 2, 1, 1),
		        (52, 40, 'proxy', 10, 'Proxy Instance', 1, 3, 1, 1)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyMigration(context.Background(), db, migrations[8]); err != nil {
		t.Fatal(err)
	}
	var sourceType, entryHost string
	var sourceID int64
	if err := db.QueryRow(`SELECT source_type, source_id, entry_host
		FROM personal_subscription_nodes WHERE id = 50`).Scan(&sourceType, &sourceID, &entryHost); err != nil {
		t.Fatal(err)
	}
	if sourceType != "proxy" || sourceID != 10 || entryHost != "direct.example.com" {
		t.Fatalf("migrated direct source = %s/%d/%q", sourceType, sourceID, entryHost)
	}
	if err := db.QueryRow(`SELECT source_type, source_id
		FROM personal_subscription_nodes WHERE id = 51`).Scan(&sourceType, &sourceID); err != nil {
		t.Fatal(err)
	}
	if sourceType != "relay" || sourceID != 20 {
		t.Fatalf("migrated relay source = %s/%d", sourceType, sourceID)
	}
	if _, err := db.Exec(`INSERT INTO personal_subscription_nodes
		(group_id, source_type, source_id, display_name, enabled, position, entry_host, entry_port, created_at, updated_at)
		VALUES (40, 'proxy', 10, 'Second Proxy Instance', 1, 4, '2001:db8::1', 8443, 1, 1)`); err != nil {
		t.Fatalf("duplicate source instance insert: %v", err)
	}
	for _, item := range migrations[9:] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	assertLatestMigrationHistory(t, db)
	assertForeignKeysValid(t, db)
}

func TestMigrationTenMovesPresetNodeIDsToPlanBindings(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, item := range migrations[:9] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	statements := []string{
		`INSERT INTO users (id, username, password_hash, role, created_at, updated_at)
		 VALUES (100, 'owner', 'hash', 'admin', 1, 1)`,
		`INSERT INTO servers (id, name, created_by_role, status, created_at, updated_at)
		 VALUES (1, 'Server', 'admin', 'online', 1, 1)`,
		`INSERT INTO proxies (id, server_id, name, protocol, listen_port, config_json, created_at, updated_at)
		 VALUES (10, 1, 'Proxy', 'vless', 443, '{}', 1, 1)`,
		`INSERT INTO subscription_published_nodes
		 (id, name, mode, target_proxy_id, entry_host_mode, entry_host, entry_port_mode,
		  traffic_multiplier_bp, enabled, created_at, updated_at)
		 VALUES (3, 'Three', 'direct', 10, 'inherit', '', 'inherit', 100, 1, 1, 1),
		        (4, 'Four', 'direct', 10, 'inherit', '', 'inherit', 100, 1, 1, 1),
		        (7, 'Seven', 'direct', 10, 'inherit', '', 'inherit', 100, 1, 1, 1),
		        (9, 'Nine', 'direct', 10, 'inherit', '', 'inherit', 100, 1, 1, 1)`,
		`INSERT INTO subscription_routing_presets
		 (id, name, enabled, groups_json, rules_json, rule_providers_yaml, is_default, created_at, updated_at)
		 VALUES (100, 'Legacy bindings', 1,
		 '[{"name":"UK","type":"select","proxies":["DIRECT"],"node_ids":[3,4,7]}]',
		 '["MATCH,UK"]', '{}', 0, 1, 1)`,
		`INSERT INTO subscription_plans
		 (id, name, enabled, routing_preset_id, created_at, updated_at)
		 VALUES (200, 'Plan', 1, 100, 1, 1)`,
		`INSERT INTO subscription_plan_nodes (plan_id, published_node_id, position)
		 VALUES (200, 3, 1), (200, 7, 2), (200, 9, 3)`,
		`INSERT INTO personal_subscription_groups
		 (id, owner_user_id, name, subscription_title, token, enabled, client_name,
		  routing_preset_id, created_at, updated_at)
		 VALUES (300, 100, 'Personal', '', 'token', 1, 'owner', 100, 1, 1)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyMigration(context.Background(), db, migrations[9]); err != nil {
		t.Fatal(err)
	}
	var groupsJSON, bindingsJSON, personalBindings string
	if err := db.QueryRow(`SELECT groups_json FROM subscription_routing_presets WHERE id = 100`).Scan(&groupsJSON); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT routing_bindings_json FROM subscription_plans WHERE id = 200`).Scan(&bindingsJSON); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT routing_bindings_json FROM personal_subscription_groups WHERE id = 300`).Scan(&personalBindings); err != nil {
		t.Fatal(err)
	}
	var groups []migratedRoutingGroup
	var bindings map[string][]int64
	if err := json.Unmarshal([]byte(groupsJSON), &groups); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(bindingsJSON), &bindings); err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Key == "" || len(groups[0].NodeIDs) != 0 ||
		!slices.Equal(bindings[groups[0].Key], []int64{3, 7}) || personalBindings != "{}" ||
		strings.Contains(groupsJSON, "node_ids") {
		t.Fatalf("migration 10 groups/bindings = %s / %s / %s", groupsJSON, bindingsJSON, personalBindings)
	}
	for _, item := range migrations[10:] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	assertLatestMigrationHistory(t, db)
	assertForeignKeysValid(t, db)
}

func TestMigrationSixRejectsCorruptRoutingJSONAtomically(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, "panel.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range migrations[:5] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO subscription_routing_presets
		(id, name, enabled, groups_json, rules_json, created_at, updated_at)
		VALUES (1, 'Broken', 1,
		'[{"id":"default","name":"Default","type":"select","members":[{"type":"direct"}],"unknown":true}]',
		'[{"type":"MATCH","target_group_id":"default"}]', 1, 1)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if migrated, err := Open(dataDir); err == nil {
		migrated.Close()
		t.Fatal("corrupt routing preset unexpectedly migrated")
	} else if !strings.Contains(err.Error(), `unknown field "unknown"`) {
		t.Fatalf("corrupt routing migration error = %v", err)
	}
	inspect, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer inspect.Close()
	var version, newColumns int
	if err := inspect.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := inspect.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('subscription_plans')
		WHERE name IN ('routing_groups_json', 'routing_rules_json')`).Scan(&newColumns); err != nil {
		t.Fatal(err)
	}
	if version != 5 || newColumns != 0 {
		t.Fatalf("failed migration state = version %d, new columns %d", version, newColumns)
	}
}

func TestMigrationSevenRejectsUnsafeTemplateAtomically(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, item := range migrations[:6] {
		if err := applyMigration(context.Background(), db, item); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO subscription_templates
		(name, enabled, config_yaml, created_at, updated_at)
		VALUES ('Unsafe', 1, ?, 1, 1)`, "dns: &shared\n  enable: true\ntun: *shared"); err != nil {
		t.Fatal(err)
	}

	err = applyMigration(context.Background(), db, migrations[6])
	if err == nil || !strings.Contains(err.Error(), "safe mapping") {
		t.Fatalf("unsafe template migration error = %v", err)
	}
	var version, addedColumns int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('subscription_routing_presets')
		WHERE name IN ('rule_providers_yaml', 'is_default')`).Scan(&addedColumns); err != nil {
		t.Fatal(err)
	}
	if version != 6 || addedColumns != 0 {
		t.Fatalf("failed migration state = version %d, added columns %d", version, addedColumns)
	}
}

func TestLegacySchemaFixturesBootstrapToLatestAndReopen(t *testing.T) {
	tests := []struct {
		name        string
		fixture     string
		replace     string
		seed        []string
		assertValue func(*testing.T, *sql.DB)
	}{
		{
			name: "subscriber", fixture: "legacy_before_subscriber.sql",
			replace: "CREATE TABLE IF NOT EXISTS subscriber_profiles",
			seed: []string{
				`INSERT INTO users (id, username, password_hash, role, created_at, updated_at)
				 VALUES (10, 'legacy-subscriber', 'hash', 'subscriber', 10, 11)`,
			},
			assertValue: func(t *testing.T, db *sql.DB) {
				var mode string
				if err := db.QueryRow(`SELECT traffic_reset_mode FROM subscriber_profiles WHERE user_id = 10`).Scan(&mode); err != nil || mode != "never" {
					t.Fatalf("migrated subscriber reset mode = %q, %v", mode, err)
				}
				var count int
				if err := db.QueryRow(`SELECT COUNT(*) FROM subscriber_usage WHERE user_id = 10`).Scan(&count); err != nil || count != 1 {
					t.Fatalf("subscriber usage rows = %d, %v", count, err)
				}
			},
		},
		{
			name: "source_server", fixture: "legacy_before_source_server.sql",
			replace: "CREATE TABLE IF NOT EXISTS subscription_published_nodes",
			seed:    sourceServerFixtureSeed(),
			assertValue: func(t *testing.T, db *sql.DB) {
				var sourceServerID int64
				if err := db.QueryRow(`SELECT source_server_id FROM subscription_published_nodes WHERE id = 40`).Scan(&sourceServerID); err != nil || sourceServerID != 1 {
					t.Fatalf("migrated source server = %d, %v", sourceServerID, err)
				}
				var oldColumn int
				if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('subscription_published_nodes') WHERE name = 'source_proxy_id'`).Scan(&oldColumn); err != nil || oldColumn != 0 {
					t.Fatalf("legacy source_proxy_id count = %d, %v", oldColumn, err)
				}
			},
		},
		{
			name: "endpoint", fixture: "legacy_before_endpoint.sql",
			replace: "CREATE TABLE IF NOT EXISTS subscription_published_nodes",
			seed: []string{
				`INSERT INTO servers (id, name, created_by_role, status, created_at, updated_at)
				 VALUES (1, 'Target', 'admin', 'online', 1, 1)`,
				`INSERT INTO proxies (id, server_id, name, protocol, listen_port, config_json, created_at, updated_at)
				 VALUES (10, 1, 'Target Proxy', 'vless', 443, '{}', 1, 1)`,
				`INSERT INTO subscription_published_nodes
				 (id, name, mode, target_proxy_id, source_server_id, relay_id, traffic_multiplier_bp, enabled, created_at, updated_at)
				 VALUES (40, 'Legacy Direct', 'direct', 10, NULL, NULL, 100, 1, 1, 1)`,
			},
			assertValue: func(t *testing.T, db *sql.DB) {
				var hostMode, host, portMode string
				if err := db.QueryRow(`SELECT entry_host_mode, entry_host, entry_port_mode
					FROM subscription_published_nodes WHERE id = 40`).Scan(&hostMode, &host, &portMode); err != nil {
					t.Fatal(err)
				}
				if hostMode != "inherit" || host != "" || portMode != "inherit" {
					t.Fatalf("migrated endpoint = %q/%q/%q", hostMode, host, portMode)
				}
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			prepareLegacyFixture(t, dataDir, test.fixture, test.replace, test.seed)
			db, err := Open(dataDir)
			if err != nil {
				t.Fatalf("open legacy fixture: %v", err)
			}
			defer db.Close()
			assertLatestMigrationHistory(t, db)
			test.assertValue(t, db)
			assertForeignKeysValid(t, db)
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(dataDir)
			if err != nil {
				t.Fatalf("reopen migrated fixture: %v", err)
			}
			defer db.Close()
			assertLatestMigrationHistory(t, db)
			assertForeignKeysValid(t, db)
		})
	}
}

func TestListenerMigrationConflictIsExplicitAndAtomic(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, "panel.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacy.SetMaxOpenConns(1)
	for _, statement := range schemaStatements() {
		if _, err := legacy.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		`INSERT INTO servers (id, name, created_by_role, status, created_at, updated_at)
		 VALUES (1, 'Server', 'admin', 'online', 1, 1)`,
		`INSERT INTO proxies (id, server_id, name, protocol, listen_port, config_json, created_at, updated_at)
		 VALUES (10, 1, 'Proxy', 'vless', 443, '{}', 1, 1)`,
		`INSERT INTO relays (id, server_id, name, listen_port, target_type, target_host, target_port, network, created_at, updated_at)
		 VALUES (20, 1, 'Relay', 443, 'manual', 'example.com', 443, 'tcp', 1, 1)`,
	} {
		if _, err := legacy.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	if db, err := Open(dataDir); err == nil {
		db.Close()
		t.Fatal("conflicting legacy listeners unexpectedly migrated")
	} else if !strings.Contains(err.Error(), "listener conflict on server 1 port 443") ||
		!strings.Contains(err.Error(), "proxy 10") || !strings.Contains(err.Error(), "relay 20") {
		t.Fatalf("listener migration error = %v", err)
	}
	inspect, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var history, reservations int
	if err := inspect.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&history); err != nil {
		t.Fatal(err)
	}
	if err := inspect.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'server_listener_reservations'`).Scan(&reservations); err != nil {
		t.Fatal(err)
	}
	if history != 1 || reservations != 0 {
		t.Fatalf("failed migration state = history %d, reservation tables %d", history, reservations)
	}
	if _, err := inspect.Exec(`UPDATE relays SET listen_port = 444 WHERE id = 20`); err != nil {
		t.Fatal(err)
	}
	if err := inspect.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dataDir)
	if err != nil {
		t.Fatalf("resume migration after conflict repair: %v", err)
	}
	defer db.Close()
	assertLatestMigrationHistory(t, db)
}

func prepareLegacyFixture(t *testing.T, dataDir, fixtureName, replace string, seed []string) {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("testdata", "schema", fixtureName))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	for _, statement := range schemaStatements() {
		if strings.Contains(statement, replace) {
			statement = string(fixture)
		}
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("prepare %s: %v", fixtureName, err)
		}
	}
	for _, statement := range seed {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("seed %s: %v", fixtureName, err)
		}
	}
}

func sourceServerFixtureSeed() []string {
	return []string{
		`INSERT INTO servers (id, name, created_by_role, status, created_at, updated_at)
		 VALUES (1, 'Source', 'admin', 'online', 1, 1), (2, 'Target', 'admin', 'online', 1, 1)`,
		`INSERT INTO proxies (id, server_id, name, protocol, listen_port, config_json, created_at, updated_at)
		 VALUES (10, 1, 'Source Proxy', 'vless', 443, '{}', 1, 1),
		        (20, 2, 'Target Proxy', 'vless', 8443, '{}', 1, 1)`,
		`INSERT INTO relays
		 (id, server_id, name, listen_port, target_type, target_proxy_id, network, created_at, updated_at)
		 VALUES (30, 1, 'Relay', 20000, 'proxy', 20, 'tcp', 1, 1)`,
		`INSERT INTO subscription_published_nodes
		 (id, name, mode, target_proxy_id, source_proxy_id, relay_id, traffic_multiplier_bp, enabled, created_at, updated_at)
		 VALUES (40, 'Legacy Relay', 'relay', 20, 10, 30, 100, 1, 1, 1)`,
	}
}

func assertLatestMigrationHistory(t *testing.T, db *sql.DB) {
	t.Helper()
	var count, latest int
	if err := db.QueryRow(`SELECT COUNT(*), MAX(version) FROM schema_migrations`).Scan(&count, &latest); err != nil {
		t.Fatal(err)
	}
	if count != LatestSchemaVersion || latest != LatestSchemaVersion {
		t.Fatalf("migration history count/latest = %d/%d, want %d", count, latest, LatestSchemaVersion)
	}
}

func assertForeignKeysValid(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign_key_check returned a violation")
	}
}

func TestHysteria2KernelMigrationSchemaPreservesV52Data(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO servers (id, name, created_by_role, status, created_at, updated_at) VALUES (1, 'existing', 'admin', 'offline', 1, 1)`,
		`INSERT INTO proxies (id, server_id, name, protocol, kernel, listen_port, config_json, created_at, updated_at) VALUES (1, 1, 'existing', 'hysteria2', 'sing-box', 443, '{}', 1, 1)`,
		`DROP TABLE hysteria2_kernel_migrations`,
		`DELETE FROM schema_migrations WHERE version >= 53`,
	} {
		if _, err := db.Exec(statement); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name, kernel string
	if err := db.QueryRow(`SELECT name, kernel FROM proxies WHERE id = 1`).Scan(&name, &kernel); err != nil || name != "existing" || kernel != "sing-box" {
		t.Fatalf("existing proxy was not preserved: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO hysteria2_kernel_migrations (proxy_id, source_kernel, target_kernel, requested_version, status) VALUES (1, 'sing-box', 'xray', 1, 'pending')`); err != nil {
		t.Fatal(err)
	}
	assertForeignKeysValid(t, db)
	assertLatestMigrationHistory(t, db)
}

func TestHysteria2HoppingV52MigrationPreservesLegacyRanges(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hopping.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE proxies(id INTEGER PRIMARY KEY, server_id INTEGER, listen_port INTEGER, protocol TEXT, config_json TEXT);
 CREATE TABLE server_listener_reservations(id INTEGER PRIMARY KEY,server_id INTEGER,resource_type TEXT,resource_id INTEGER,port INTEGER,network TEXT);
 INSERT INTO proxies VALUES(1,1,443,'hysteria2','{"hysteria2":{"port_hopping_enabled":true,"port_hopping_start":20000,"port_hopping_end":30000}}');`)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = updateHysteria2PortHoppingConflicts(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var end int
	if err = db.QueryRow(`SELECT json_extract(config_json,'$.hysteria2.port_hopping_end') FROM proxies WHERE id=1`).Scan(&end); err != nil || end != 30000 {
		t.Fatalf("legacy config changed: %d %v", end, err)
	}
	for _, tc := range []struct {
		network  string
		conflict bool
	}{{"tcp", false}, {"udp", true}, {"both", true}} {
		_, err = db.Exec(`INSERT INTO server_listener_reservations(server_id,resource_type,resource_id,port,network) VALUES(1,'relay',5,20001,?)`, tc.network)
		if (err != nil) != tc.conflict {
			t.Fatalf("%s conflict=%v", tc.network, err)
		}
	}
	for _, bounds := range [][2]int{{1, 1024}, {20000, 30000}} {
		_, err = db.Exec(`UPDATE proxies SET config_json=json_set(config_json,'$.hysteria2.port_hopping_start',?,'$.hysteria2.port_hopping_end',?) WHERE id=1`, bounds[0], bounds[1])
		if err == nil {
			t.Fatalf("invalid range accepted: %v", bounds)
		}
	}
}

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPCoreCategoriesAndServerFields(t *testing.T) {
	f, cleanup := newWriteFixture(t)
	defer cleanup()
	cat := f.call(t, "create_server_category", map[string]any{"name": "A"}, true)
	id := objectID(t, cat, "category")
	second := objectID(t, f.call(t, "create_server_category", map[string]any{"name": "B"}, true), "category")
	var before int64
	if err := f.db.QueryRow(`SELECT desired_state_version FROM servers WHERE id=?`, f.serverID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	f.call(t, "update_server", map[string]any{"server_id": f.serverID, "category_ids": []int64{id, second}}, true)
	details := f.call(t, "get_server_details", map[string]any{"server_id": f.serverID}, true)
	if len(details["category_ids"].([]any)) != 2 {
		t.Fatal("categories not returned")
	}
	for _, key := range []string{"bound_domain_ipv4", "bound_domain_ipv6", "outbound_preference", "block_china_inbound", "china_inbound_whitelist_configured", "owner_user_id", "renewal_period_months", "monthly_traffic_limit_bytes", "decommission_status"} {
		if _, ok := details[key]; !ok {
			t.Fatalf("missing %s", key)
		}
	}
	var after int64
	if err := f.db.QueryRow(`SELECT desired_state_version FROM servers WHERE id=?`, f.serverID).Scan(&after); err != nil || before != after {
		t.Fatal("metadata changed desired state")
	}
	f.call(t, "set_server_category_order", map[string]any{"category_ids": []int64{second, id}, "dry_run": true}, true)
	f.call(t, "set_server_category_order", map[string]any{"category_ids": []int64{id, id}}, false)
	f.call(t, "set_server_category_order", map[string]any{"category_ids": []int64{second, id}}, true)
	f.call(t, "rename_server_category", map[string]any{"id": id, "name": "renamed"}, true)
	f.call(t, "delete_server_category", map[string]any{"id": id, "expected_name": "wrong"}, false)
	f.call(t, "delete_server_category", map[string]any{"id": id, "expected_name": "renamed"}, true)
	f.call(t, "update_server", map[string]any{"server_id": f.serverID, "category_ids": []int64{}}, true)
	f.call(t, "update_server", map[string]any{"server_id": f.hiddenID, "category_ids": []int64{second}}, false)
	created := f.call(t, "create_server", map[string]any{"name": "with category", "category_ids": []int64{second}, "traffic_count_mode": "bidirectional", "traffic_reset_day": 12, "traffic_reset_time": "04:30"}, true)
	createdID := objectID(t, created, "server")
	var count int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM servers WHERE id=? AND traffic_count_mode='bidirectional' AND traffic_reset_day=12 AND traffic_reset_time='04:30'`, createdID).Scan(&count); err != nil || count != 1 {
		t.Fatal("traffic fields not persisted")
	}
	f.call(t, "update_server", map[string]any{"server_id": f.serverID, "owner_user_id": nil}, true)
	var ownerID int64
	if err := f.db.QueryRow(`SELECT owner_user_id FROM mcp_tokens WHERE id=?`, f.tokenID).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	f.call(t, "update_server", map[string]any{"server_id": f.serverID, "owner_user_id": ownerID}, true)
	f.call(t, "create_server", map[string]any{"name": "invalid traffic", "traffic_reset_day": 0}, false)
	read := phase1Session(t, f.handler, f.cookie)
	result, err := read.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_server_category", Arguments: map[string]any{"name": "forbidden"}})
	if err != nil || !result.IsError {
		t.Fatal("read token created category")
	}
	var auditCount int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM mcp_audit_logs WHERE token_id=? AND tool_name='set_server_category_order'`, f.tokenID).Scan(&auditCount); err != nil || auditCount < 1 {
		t.Fatal("category audit missing")
	}
}

func TestMCPCoreRemoteImportAndRedaction(t *testing.T) {
	f, cleanup := newWriteFixture(t)
	defer cleanup()
	handler := NewHandlerWithBackup(f.db, t.TempDir(), "dev", BackupConfig{DataDir: t.TempDir()})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: mcpBearerTransport{base: http.DefaultTransport, token: f.token}}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	f.session = session
	foreign := performRequest(t, handler, "POST", "/api/remote-subscriptions", map[string]any{"name": "Other owner", "mode": "manual", "enabled": true, "interval_seconds": 300}, f.memberCookie)
	var foreignBody struct {
		Source struct {
			ID int64 `json:"id"`
		} `json:"source"`
	}
	if foreign.Code != http.StatusCreated || json.Unmarshal(foreign.Body.Bytes(), &foreignBody) != nil {
		t.Fatal("foreign source fixture failed")
	}
	f.call(t, "get_remote_subscription", map[string]any{"id": foreignBody.Source.ID}, false)
	f.call(t, "list_remote_subscription_nodes", map[string]any{"id": foreignBody.Source.ID}, false)
	source := f.call(t, "create_remote_subscription", map[string]any{"name": "Airport", "mode": "manual", "enabled": true, "interval_seconds": 300, "user_agent": "private-agent-secret"}, true)
	id := objectID(t, source, "source")
	content := "hosts:\n  airport.example: target.example\nproxies:\n  - {name: Airport, type: ss, server: airport.example, port: 443, cipher: aes-128-gcm, password: synthetic-password}\n"
	imported := f.call(t, "import_remote_subscription", map[string]any{"id": id, "content": content}, true)
	listed := f.call(t, "list_remote_subscriptions", map[string]any{"limit": 1}, true)
	detail := f.call(t, "get_remote_subscription", map[string]any{"id": id}, true)
	nodes := f.call(t, "list_remote_subscription_nodes", map[string]any{"id": id, "limit": 1}, true)
	for _, v := range []any{source, imported, listed, detail, nodes} {
		raw, _ := json.Marshal(v)
		for _, secret := range []string{"synthetic-password", "private-agent-secret", "airport.example", "target.example"} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("sensitive airport data leaked")
			}
		}
	}
	f.call(t, "update_remote_subscription", map[string]any{"id": id, "name": "Renamed"}, true)
	var agent string
	if err := f.db.QueryRow(`SELECT user_agent FROM remote_subscription_sources WHERE id=?`, id).Scan(&agent); err != nil || agent != "private-agent-secret" {
		t.Fatal("omitted source settings changed")
	}
	f.call(t, "test_remote_subscription", map[string]any{"id": id}, false)
	f.call(t, "delete_remote_subscription", map[string]any{"id": id, "expected_name": "wrong"}, false)
	f.call(t, "delete_remote_subscription", map[string]any{"id": id, "expected_name": "Renamed"}, true)
}

func TestMCPCoreToolsAuditNamesAndWritePermissions(t *testing.T) {
	f, cleanup := newWriteFixture(t)
	defer cleanup()
	read := phase1Session(t, f.handler, f.cookie)
	names := []string{"list_server_categories", "create_server_category", "rename_server_category", "delete_server_category", "set_server_category_order", "list_remote_subscriptions", "get_remote_subscription", "list_remote_subscription_nodes", "create_remote_subscription", "update_remote_subscription", "delete_remote_subscription", "refresh_remote_subscription", "test_remote_subscription", "import_remote_subscription", "get_server_china_whitelist", "set_server_china_whitelist", "list_monitor_probes", "create_monitor_probe", "update_monitor_probe", "delete_monitor_probe", "get_server_probe_assignments", "set_server_probe_assignments", "get_proxy", "get_relay", "list_relay_clients"}
	tools, err := read.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	available := map[string]bool{}
	for _, v := range tools.Tools {
		available[v.Name] = true
	}
	for _, name := range names {
		if !available[name] {
			t.Fatalf("missing tool %s", name)
		}
		_, err := read.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil {
			t.Fatalf("call %s: %v", name, err)
		}
		var count int
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM mcp_audit_logs WHERE tool_name=?`, name).Scan(&count); err != nil || count == 0 {
			t.Fatalf("missing audit for %s", name)
		}
	}
}

func TestMCPCoreProbeAndWhitelist(t *testing.T) {
	f, cleanup := newWriteFixture(t)
	defer cleanup()
	probe := f.call(t, "create_monitor_probe", map[string]any{"name": "Test probe", "type": "icmp", "target": "example.com", "interval_seconds": 60, "default_on": false}, true)
	id := objectID(t, probe, "task")
	f.call(t, "list_monitor_probes", map[string]any{}, true)
	f.call(t, "update_monitor_probe", map[string]any{"id": id, "name": "Renamed probe"}, true)
	f.call(t, "set_server_probe_assignments", map[string]any{"server_id": f.serverID, "task_ids": []int64{id}}, true)
	f.call(t, "get_server_probe_assignments", map[string]any{"server_id": f.serverID}, true)
	f.call(t, "get_server_probe_assignments", map[string]any{"server_id": f.hiddenID}, false)
	f.call(t, "set_server_china_whitelist", map[string]any{"server_id": f.serverID, "entries": []map[string]any{{"address": "192.0.2.1", "remark": "test"}}}, true)
	f.call(t, "get_server_china_whitelist", map[string]any{"server_id": f.hiddenID}, false)
	f.call(t, "get_server_china_whitelist", map[string]any{"server_id": f.serverID}, true)
	f.call(t, "delete_monitor_probe", map[string]any{"id": id, "expected_name": "wrong"}, false)
	f.call(t, "delete_monitor_probe", map[string]any{"id": id, "expected_name": "Renamed probe"}, true)
}

func TestMCPCoreProxyRelayDetailsRedacted(t *testing.T) {
	f, cleanup := newWriteFixture(t)
	defer cleanup()
	proxy := f.call(t, "create_proxy", map[string]any{"server_id": f.serverID, "name": "Proxy", "listen_port": 8443, "security": "reality", "entry_host_mode": "manual", "entry_host": "node.example.com", "server_name": "www.example.com", "reality_target": "www.example.com:443", "first_client_name": "client"}, true)
	proxyID := objectID(t, proxy, "proxy")
	clients := f.call(t, "list_proxy_clients", map[string]any{"id": proxyID}, true)["items"].([]any)
	clientID := int64(clients[0].(map[string]any)["id"].(float64))
	relay := f.call(t, "create_relay", map[string]any{"server_id": f.serverID, "name": "Relay", "listen_port": 9500, "entry_host_mode": "manual", "entry_host": "relay.example.com", "target_type": "proxy", "target_proxy_id": proxyID, "target_client_id": clientID, "network": "tcp"}, true)
	relayID := objectID(t, relay, "relay")
	detail := f.call(t, "get_proxy", map[string]any{"id": proxyID}, true)
	f.call(t, "get_relay", map[string]any{"id": relayID}, true)
	summaries := f.call(t, "list_relay_clients", map[string]any{"id": relayID}, true)
	config := detail["proxy"].(map[string]any)["config"].(map[string]any)
	if config["server_name"] != "www.example.com" || config["reality_target"] != "www.example.com:443" {
		t.Fatal("proxy config missing")
	}
	for _, v := range []any{detail, summaries} {
		raw, _ := json.Marshal(v)
		for _, forbidden := range []string{"password", "uuid", "private_key", "credential", "\"uri\""} {
			if strings.Contains(strings.ToLower(string(raw)), forbidden) {
				t.Fatalf("secret field %s returned", forbidden)
			}
		}
	}
	f.call(t, "get_proxy", map[string]any{"id": 999999}, false)
	f.call(t, "get_relay", map[string]any{"id": 999999}, false)
}

func TestMCPCoreEnrollmentVariant(t *testing.T) {
	f, cleanup := newWriteFixture(t)
	defer cleanup()
	handler := NewHandlerWithBackup(f.db, t.TempDir(), "dev", BackupConfig{Domain: "panel.example.com"})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: mcpBearerTransport{base: http.DefaultTransport, token: f.token}}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, variant := range []string{"standard", "lite", "probe", "invalid"} {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_agent_enrollment", Arguments: map[string]any{"server_id": f.serverID, "variant": variant}})
		if err != nil || result.IsError != (variant == "invalid") {
			t.Fatalf("variant %s failed: %v", variant, err)
		}
		if variant == "invalid" {
			continue
		}
		command := result.StructuredContent.(map[string]any)["agent_installation_command"].(string)
		if variant == "standard" && strings.Contains(command, "--variant") || variant != "standard" && !strings.Contains(command, "--variant "+variant) {
			t.Fatalf("variant %s missing", variant)
		}
	}
}

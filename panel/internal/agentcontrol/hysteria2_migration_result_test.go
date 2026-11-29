package agentcontrol

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/database"
)

func migrationResultFixture(t *testing.T, capabilities string) (*sql.DB, *Service) {
	t.Helper()
	db, err := database.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, statement := range []string{
		`INSERT INTO servers (id, name, created_by_role, status, desired_state_version, created_at, updated_at) VALUES (1, 'test', 'admin', 'offline', 10, 1, 1)`,
		`INSERT INTO agents (id, server_id, token_hash, version, implementation, api_version, capabilities_json, registered_at, last_seen_at, created_at, updated_at)
		 VALUES (1, 1, 'token', 'test', 'vps-panel-agent', 1, '` + capabilities + `', 1, 1, 1, 1)`,
		`INSERT INTO proxies (id, server_id, name, protocol, kernel, listen_port, config_json, created_at, updated_at) VALUES (1, 1, 'hy2', 'hysteria2', 'sing-box', 443, '{}', 1, 1)`,
		`INSERT INTO hysteria2_kernel_migrations (proxy_id, source_kernel, target_kernel, requested_version, status) VALUES (1, 'sing-box', 'xray', 10, 'pending')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return db, NewService(db, time.Now)
}

func TestHysteria2MigrationRequiresExplicitVersionedReceipt(t *testing.T) {
	const supported = `["proxy.hysteria2.singbox","proxy.hysteria2.xray","proxy.hysteria2.isolated"]`
	components := map[string]string{"xray": "success", "realm": "success", "china_firewall": "success", "hy2_instances": "success"}
	t.Run("missing confirmation", func(t *testing.T) {
		db, service := migrationResultFixture(t, supported)
		if err := service.RecordConfigResult(t.Context(), 1, 1, ConfigResult{Version: 10, Status: ConfigSyncSuccess}); err != nil {
			t.Fatal(err)
		}
		var kernel, status string
		if err := db.QueryRow(`SELECT p.kernel, a.config_sync_status FROM proxies p JOIN agents a ON a.server_id=p.server_id WHERE p.id=1`).Scan(&kernel, &status); err != nil {
			t.Fatal(err)
		}
		if kernel != "sing-box" || status != ConfigSyncFailed {
			t.Fatal("unconfirmed migration was recorded as successful")
		}
	})
	t.Run("confirmed and retried", func(t *testing.T) {
		db, service := migrationResultFixture(t, supported)
		if _, err := db.Exec(`INSERT INTO clients (id, proxy_id, name, credential_json, created_at, updated_at) VALUES (1, 1, 'client', '{}', 1, 1);
			INSERT INTO client_metrics (client_id, xray_uplink_bytes, xray_downlink_bytes, cycle_uplink_bytes, cycle_downlink_bytes, cycle_started_at, updated_at) VALUES (1, 100, 200, 500, 600, 1, 1)`); err != nil {
			t.Fatal(err)
		}
		result := ConfigResult{Version: 10, Status: ConfigSyncSuccess, Components: components, Hysteria2Migrations: []Hysteria2MigrationResult{{ProxyID: 1, RequestedVersion: 10, Status: "success"}}}
		for i := 0; i < 2; i++ {
			if err := service.RecordConfigResult(t.Context(), 1, 1, result); err != nil {
				t.Fatal(err)
			}
		}
		var kernel, status string
		if err := db.QueryRow(`SELECT p.kernel, m.status FROM proxies p JOIN hysteria2_kernel_migrations m ON m.proxy_id=p.id WHERE p.id=1`).Scan(&kernel, &status); err != nil {
			t.Fatal(err)
		}
		if kernel != "xray" || status != "succeeded" {
			t.Fatal("confirmed migration was not committed")
		}
		var uplink, downlink, cycleUplink, cycleDownlink int64
		if err := db.QueryRow(`SELECT xray_uplink_bytes, xray_downlink_bytes, cycle_uplink_bytes, cycle_downlink_bytes FROM client_metrics WHERE client_id=1`).Scan(&uplink, &downlink, &cycleUplink, &cycleDownlink); err != nil || uplink != 0 || downlink != 0 || cycleUplink != 500 || cycleDownlink != 600 {
			t.Fatal("migration did not preserve traffic totals while resetting the Xray baseline")
		}
	})
	t.Run("wrong version", func(t *testing.T) {
		_, service := migrationResultFixture(t, supported)
		result := ConfigResult{Version: 10, Status: ConfigSyncSuccess, Components: components, Hysteria2Migrations: []Hysteria2MigrationResult{{ProxyID: 1, RequestedVersion: 9, Status: "success"}}}
		if err := service.RecordConfigResult(t.Context(), 1, 1, result); !errors.Is(err, ErrInvalidConfigResult) {
			t.Fatalf("wrong version result = %v", err)
		}
	})
	t.Run("failed rollback keeps source", func(t *testing.T) {
		db, service := migrationResultFixture(t, supported)
		result := ConfigResult{Version: 10, Status: ConfigSyncFailed, Hysteria2Migrations: []Hysteria2MigrationResult{{ProxyID: 1, RequestedVersion: 10, Status: "failed"}}}
		if err := service.RecordConfigResult(t.Context(), 1, 1, result); err != nil {
			t.Fatal(err)
		}
		var kernel, status string
		if err := db.QueryRow(`SELECT p.kernel, m.status FROM proxies p JOIN hysteria2_kernel_migrations m ON m.proxy_id=p.id WHERE p.id=1`).Scan(&kernel, &status); err != nil || kernel != "sing-box" || status != "failed" {
			t.Fatal("failed migration did not retain the confirmed source")
		}
	})
	t.Run("unknown outcome remains pending", func(t *testing.T) {
		db, service := migrationResultFixture(t, supported)
		result := ConfigResult{Version: 10, Status: ConfigSyncFailed, Hysteria2Migrations: []Hysteria2MigrationResult{{ProxyID: 1, RequestedVersion: 10, Status: "unknown"}}}
		if err := service.RecordConfigResult(t.Context(), 1, 1, result); err != nil {
			t.Fatal(err)
		}
		var kernel, status string
		if err := db.QueryRow(`SELECT p.kernel, m.status FROM proxies p JOIN hysteria2_kernel_migrations m ON m.proxy_id=p.id WHERE p.id=1`).Scan(&kernel, &status); err != nil || kernel != "sing-box" || status != "pending" {
			t.Fatal("unknown result was presented as a completed rollback")
		}
	})
	t.Run("final Xray traffic is preserved", func(t *testing.T) {
		db, service := migrationResultFixture(t, supported)
		if _, err := db.Exec(`UPDATE proxies SET kernel = 'xray' WHERE id = 1;
			UPDATE hysteria2_kernel_migrations SET source_kernel = 'xray', target_kernel = 'sing-box' WHERE proxy_id = 1;
			INSERT INTO clients (id, proxy_id, name, credential_json, created_at, updated_at) VALUES (1, 1, 'client', '{}', 1, 1);
			INSERT INTO client_metrics (client_id, xray_uplink_bytes, xray_downlink_bytes, cycle_uplink_bytes, cycle_downlink_bytes, cycle_started_at, updated_at) VALUES (1, 50, 75, 100, 150, 1, 1)`); err != nil {
			t.Fatal(err)
		}
		result := ConfigResult{Version: 10, Status: ConfigSyncSuccess, Components: components,
			Hysteria2Migrations: []Hysteria2MigrationResult{{ProxyID: 1, RequestedVersion: 10, Status: "success", FinalTraffic: []Hysteria2FinalTraffic{{ClientID: 1, UplinkBytes: 70, DownlinkBytes: 90}}}}}
		if err := service.RecordConfigResult(t.Context(), 1, 1, result); err != nil {
			t.Fatal(err)
		}
		var kernel string
		var uplink, downlink int64
		if err := db.QueryRow(`SELECT p.kernel, m.cycle_uplink_bytes, m.cycle_downlink_bytes FROM proxies p JOIN clients c ON c.proxy_id=p.id JOIN client_metrics m ON m.client_id=c.id WHERE p.id=1`).Scan(&kernel, &uplink, &downlink); err != nil || kernel != "sing-box" || uplink != 120 || downlink != 165 {
			t.Fatal("final Xray traffic was not preserved before switching")
		}
	})
	t.Run("rollback preserves final Xray traffic", func(t *testing.T) {
		db, service := migrationResultFixture(t, supported)
		if _, err := db.Exec(`UPDATE proxies SET kernel = 'xray' WHERE id = 1;
			UPDATE hysteria2_kernel_migrations SET source_kernel = 'xray', target_kernel = 'sing-box' WHERE proxy_id = 1;
			INSERT INTO clients (id, proxy_id, name, credential_json, created_at, updated_at) VALUES (1, 1, 'client', '{}', 1, 1);
			INSERT INTO client_metrics (client_id, xray_uplink_bytes, xray_downlink_bytes, cycle_uplink_bytes, cycle_downlink_bytes, cycle_started_at, updated_at) VALUES (1, 50, 75, 100, 150, 1, 1)`); err != nil {
			t.Fatal(err)
		}
		result := ConfigResult{Version: 10, Status: ConfigSyncFailed,
			Hysteria2Migrations: []Hysteria2MigrationResult{{ProxyID: 1, RequestedVersion: 10, Status: "failed", SourceRestarted: true, FinalTraffic: []Hysteria2FinalTraffic{{ClientID: 1, UplinkBytes: 70, DownlinkBytes: 90}}}}}
		for i := 0; i < 2; i++ {
			if err := service.RecordConfigResult(t.Context(), 1, 1, result); err != nil {
				t.Fatal(err)
			}
		}
		var kernel string
		var uplink, downlink, baselineUp, baselineDown int64
		if err := db.QueryRow(`SELECT p.kernel, m.cycle_uplink_bytes, m.cycle_downlink_bytes, m.xray_uplink_bytes, m.xray_downlink_bytes FROM proxies p JOIN clients c ON c.proxy_id=p.id JOIN client_metrics m ON m.client_id=c.id WHERE p.id=1`).Scan(&kernel, &uplink, &downlink, &baselineUp, &baselineDown); err != nil || kernel != "xray" || uplink != 120 || downlink != 165 || baselineUp != 0 || baselineDown != 0 {
			t.Fatal("rollback lost or counted final Xray traffic twice")
		}
	})
	t.Run("unsupported agent", func(t *testing.T) {
		db, service := migrationResultFixture(t, `[]`)
		result := ConfigResult{Version: 10, Status: ConfigSyncSuccess, Components: components, Hysteria2Migrations: []Hysteria2MigrationResult{{ProxyID: 1, RequestedVersion: 10, Status: "success"}}}
		if err := service.RecordConfigResult(t.Context(), 1, 1, result); err != nil {
			t.Fatal(err)
		}
		var kernel string
		if err := db.QueryRow(`SELECT kernel FROM proxies WHERE id=1`).Scan(&kernel); err != nil || kernel != "sing-box" {
			t.Fatal("unsupported Agent changed the confirmed kernel")
		}
	})
}

func TestInactiveHY2ClientsDoNotRequireRuntimeComponents(t *testing.T) {
	db, service := migrationResultFixture(t, `[]`)
	if _, err := db.Exec(`DELETE FROM hysteria2_kernel_migrations WHERE proxy_id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE proxies SET kernel = 'xray', enabled = 1,
		config_json = '{"hysteria2":{"port_hopping_enabled":true,"port_hopping_start":20000,"port_hopping_end":20100}}' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO clients (id, proxy_id, name, credential_json, effective_enabled_snapshot, created_at, updated_at) VALUES (1, 1, 'inactive', '{}', 0, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordConfigResult(t.Context(), 1, 1, ConfigResult{Version: 10, Status: ConfigSyncSuccess}); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT config_sync_status FROM agents WHERE id = 1`).Scan(&status); err != nil || status != ConfigSyncSuccess {
		t.Fatalf("inactive client should not require runtime: %q %v", status, err)
	}
}

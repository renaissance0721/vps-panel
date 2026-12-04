package agentcontrol

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/operation"
	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
)

func (s *Service) RecordConfigResult(ctx context.Context, agentID, serverID int64, result ConfigResult) error {
	if result.Version <= 0 ||
		(result.Status != ConfigSyncSuccess && result.Status != ConfigSyncFailed) ||
		len(result.Message) > maxConfigSyncErrorBytes {
		return ErrInvalidConfigResult
	}
	for name, status := range result.Components {
		if name == "firewall_environment" {
			if status != "supported" && status != "unsupported" && status != "unknown" && status != "temporarily_unavailable" {
				return ErrInvalidConfigResult
			}
			continue
		}
		if (name != "xray" && name != "singbox" && name != "realm" && name != "china_firewall" && name != "hy2_port_hopping" && name != "hy2_instances") ||
			(status != "success" && status != "failed" && status != "unsupported" && status != "unknown") {
			return ErrInvalidConfigResult
		}
	}
	if result.Components != nil {
		for _, name := range []string{"xray", "realm", "china_firewall"} {
			if result.Components[name] == "" {
				return ErrInvalidConfigResult
			}
		}
		if result.Status == ConfigSyncSuccess && (result.Components["xray"] != "success" || result.Components["realm"] != "success" || result.Components["singbox"] != "" && result.Components["singbox"] != "success" || result.Components["hy2_instances"] != "" && result.Components["hy2_instances"] != "success" || result.Components["hy2_port_hopping"] != "" && result.Components["hy2_port_hopping"] != "success" || result.Components["china_firewall"] == "failed" || result.Components["china_firewall"] == "unsupported") {
			return ErrInvalidConfigResult
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Agent config result: %w", err)
	}
	defer tx.Rollback()

	var desiredVersion, appliedVersion int64
	var decommissionStatus, upgradeStatus string
	err = tx.QueryRowContext(ctx,
		`SELECT servers.desired_state_version, agents.applied_config_version, servers.decommission_status, agents.upgrade_status
		 FROM agents JOIN servers ON servers.id = agents.server_id
		 WHERE agents.id = ? AND agents.server_id = ? AND servers.archived_at IS NULL`,
		agentID, serverID,
	).Scan(&desiredVersion, &appliedVersion, &decommissionStatus, &upgradeStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidAgentToken
	}
	if err != nil {
		return fmt.Errorf("read Agent config state: %w", err)
	}
	if decommissionStatus != "" && upgradeStatus == AgentUpgradeUpgrading {
		return ErrAgentUpgradeInProgress
	}
	if result.Version > desiredVersion {
		return ErrConfigVersionAhead
	}
	if result.Version < appliedVersion {
		return nil
	}
	if result.Version < desiredVersion {
		return nil
	}
	if result.Components != nil && result.Status == ConfigSyncSuccess && result.Components["china_firewall"] != "success" {
		var enabled bool
		if err := tx.QueryRowContext(ctx, `SELECT block_china_inbound FROM servers WHERE id = ?`, serverID).Scan(&enabled); err != nil {
			return err
		}
		if enabled {
			return ErrInvalidConfigResult
		}
	}
	// An older Agent may ignore an additive desired-state field and claim success.
	// Never record that claim for an enabled, nonempty whitelist.
	if result.Status == ConfigSyncSuccess && result.Version == desiredVersion {
		var needsWhitelist bool
		var implementation, version, capabilitiesJSON string
		var apiVersion int
		if err := tx.QueryRowContext(ctx, `SELECT servers.block_china_inbound AND servers.decommission_status = '' AND EXISTS(SELECT 1 FROM server_china_inbound_whitelist WHERE server_id = servers.id), agents.implementation, agents.version, agents.api_version, agents.capabilities_json FROM agents JOIN servers ON servers.id = agents.server_id WHERE agents.id = ? AND servers.id = ?`, agentID, serverID).Scan(&needsWhitelist, &implementation, &version, &apiVersion, &capabilitiesJSON); err != nil {
			return err
		}
		if needsWhitelist {
			capabilities, err := DecodeCapabilities(capabilitiesJSON)
			if err != nil {
				return err
			}
			if !DeclaresCapability(Metadata{Implementation: implementation, Version: version, APIVersion: apiVersion, Capabilities: capabilities}, CapabilityFirewallCNWhitelist) {
				result.Status = ConfigSyncFailed
				result.Message = "当前 Agent 不支持中国 IP 入站白名单，请升级 Agent"
			}
		}
		var needsHoppingIPv4, needsHoppingIPv6 bool
		if err := tx.QueryRowContext(ctx, `SELECT
			EXISTS(SELECT 1 FROM proxies p JOIN servers s ON s.id = p.server_id WHERE p.server_id = ? AND s.decommission_status = '' AND p.enabled = 1 AND p.protocol = 'hysteria2' AND EXISTS (SELECT 1 FROM clients c WHERE c.proxy_id = p.id AND c.effective_enabled_snapshot = 1) AND p.listen_family = 'ipv4' AND json_extract(p.config_json, '$.hysteria2.port_hopping_enabled') = 1),
			EXISTS(SELECT 1 FROM proxies p JOIN servers s ON s.id = p.server_id WHERE p.server_id = ? AND s.decommission_status = '' AND p.enabled = 1 AND p.protocol = 'hysteria2' AND EXISTS (SELECT 1 FROM clients c WHERE c.proxy_id = p.id AND c.effective_enabled_snapshot = 1) AND p.listen_family = 'ipv6' AND json_extract(p.config_json, '$.hysteria2.port_hopping_enabled') = 1)`, serverID, serverID).Scan(&needsHoppingIPv4, &needsHoppingIPv6); err != nil {
			return err
		}
		if needsHoppingIPv4 || needsHoppingIPv6 {
			capabilities, err := DecodeCapabilities(capabilitiesJSON)
			if err != nil {
				return err
			}
			metadata := Metadata{Implementation: implementation, Version: version, APIVersion: apiVersion, Capabilities: capabilities}
			if !DeclaresCapability(metadata, CapabilityHysteria2PortHopping) ||
				(needsHoppingIPv4 && !DeclaresCapability(metadata, CapabilityHysteria2HoppingIPv4)) ||
				(needsHoppingIPv6 && !DeclaresCapability(metadata, CapabilityHysteria2HoppingIPv6)) || result.Components["hy2_port_hopping"] != "success" {
				result.Status = ConfigSyncFailed
				result.Message = "Agent 未确认 Hysteria2 端口跳跃规则已应用"
			}
		}
		var needsIsolatedXray bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM proxies p JOIN servers s ON s.id = p.server_id WHERE p.server_id = ? AND s.decommission_status = '' AND p.enabled = 1 AND p.protocol = 'hysteria2' AND EXISTS (SELECT 1 FROM clients c WHERE c.proxy_id = p.id AND c.effective_enabled_snapshot = 1) AND p.kernel = 'xray')`, serverID).Scan(&needsIsolatedXray); err != nil {
			return err
		}
		if needsIsolatedXray {
			capabilities, err := DecodeCapabilities(capabilitiesJSON)
			if err != nil {
				return err
			}
			metadata := Metadata{Implementation: implementation, Version: version, APIVersion: apiVersion, Capabilities: capabilities}
			if !DeclaresCapability(metadata, CapabilityProxyHysteria2Xray) || !DeclaresCapability(metadata, CapabilityHysteria2Isolated) || result.Components["hy2_instances"] != "success" {
				result.Status = ConfigSyncFailed
				result.Message = "Agent 未确认 Xray Hysteria2 实例已应用"
			}
		}
	}
	if err := applyHysteria2MigrationResults(ctx, tx, agentID, serverID, s.now().UTC(), &result); err != nil {
		return err
	}

	now := s.now().UTC().Truncate(time.Second).Unix()
	if result.Status == ConfigSyncSuccess {
		_, err = tx.ExecContext(ctx,
			`UPDATE agents
			 SET applied_config_version = ?, config_sync_status = ?,
			     config_sync_error = '', config_synced_at = ?, updated_at = ?
			 WHERE id = ? AND server_id = ?`,
			max(appliedVersion, result.Version), ConfigSyncSuccess, now, now, agentID, serverID,
		)
	} else {
		_, err = tx.ExecContext(ctx,
			`UPDATE agents
			 SET config_sync_status = ?, config_sync_error = ?,
			     config_synced_at = ?, updated_at = ?
			 WHERE id = ? AND server_id = ?`,
			ConfigSyncFailed, result.Message, now, now, agentID, serverID,
		)
	}
	if err != nil {
		return fmt.Errorf("save Agent config result: %w", err)
	}
	var componentResult *ComponentResults
	if result.Components != nil {
		componentResult = &ComponentResults{Version: result.Version, Statuses: result.Components}
	}
	components, err := json.Marshal(componentResult)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agents SET config_components_json = ? WHERE id = ? AND server_id = ?`, string(components), agentID, serverID); err != nil {
		return fmt.Errorf("save Agent component results: %w", err)
	}
	if err := operation.RecordReceiptTx(ctx, tx, serverID, result.Version, result.Status, result.Message, time.Unix(now, 0)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit Agent config result: %w", err)
	}
	return nil
}

// Kernel is the confirmed runtime, so a normal config receipt is insufficient
// to change it. Each pending node needs an explicit, versioned result.
func applyHysteria2MigrationResults(ctx context.Context, tx *sql.Tx, agentID, serverID int64, now time.Time, result *ConfigResult) error {
	type migrationRow struct {
		id, version            int64
		source, target, status string
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.proxy_id, m.requested_version, m.source_kernel, m.target_kernel, m.status
		FROM hysteria2_kernel_migrations m JOIN proxies p ON p.id = m.proxy_id WHERE p.server_id = ?`, serverID)
	if err != nil {
		return fmt.Errorf("read Hysteria2 migration results: %w", err)
	}
	migrations := make(map[int64]migrationRow)
	for rows.Next() {
		var item migrationRow
		if err := rows.Scan(&item.id, &item.version, &item.source, &item.target, &item.status); err != nil {
			rows.Close()
			return err
		}
		migrations[item.id] = item
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	reports := make(map[int64]Hysteria2MigrationResult, len(result.Hysteria2Migrations))
	for _, report := range result.Hysteria2Migrations {
		item, ok := migrations[report.ProxyID]
		if !ok || report.ProxyID <= 0 || report.RequestedVersion != item.version || report.RequestedVersion > result.Version ||
			(report.Status != "success" && report.Status != "failed" && report.Status != "unknown") || len(report.FinalTraffic) > 10000 ||
			(len(report.FinalTraffic) != 0 && (report.Status == "unknown" || item.source != "xray")) ||
			(report.SourceRestarted && (report.Status != "failed" || item.source != "xray")) {
			return ErrInvalidConfigResult
		}
		if _, exists := reports[report.ProxyID]; exists {
			return ErrInvalidConfigResult
		}
		reports[report.ProxyID] = report
	}
	needsCapability := len(reports) != 0
	for _, item := range migrations {
		if item.status == "pending" {
			needsCapability = true
			if report, exists := reports[item.id]; result.Status == ConfigSyncSuccess && (!exists || report.Status != "success" || result.Components["hy2_instances"] != "success") {
				result.Status = ConfigSyncFailed
				result.Message = "Agent 未确认 Hysteria2 内核切换结果"
			}
		}
	}
	if !needsCapability {
		return nil
	}
	var implementation, version, capabilitiesJSON string
	var apiVersion int
	if err := tx.QueryRowContext(ctx, `SELECT implementation, version, api_version, capabilities_json FROM agents WHERE id = ? AND server_id = ?`, agentID, serverID).Scan(&implementation, &version, &apiVersion, &capabilitiesJSON); err != nil {
		return err
	}
	capabilities, err := DecodeCapabilities(capabilitiesJSON)
	if err != nil {
		return err
	}
	metadata := Metadata{Implementation: implementation, Version: version, APIVersion: apiVersion, Capabilities: capabilities}
	if !DeclaresCapability(metadata, CapabilityHysteria2Isolated) || !DeclaresCapability(metadata, CapabilityProxyHysteria2Xray) || !DeclaresCapability(metadata, CapabilityProxyHysteria2) {
		result.Status = ConfigSyncFailed
		result.Message = "Agent 不支持 Hysteria2 内核切换"
		return nil
	}
	for id, report := range reports {
		item := migrations[id]
		if item.status != "pending" {
			// A repeated receipt after the Panel committed the result is safe.
			if (item.status == "succeeded" && report.Status == "success") || (item.status == "failed" && report.Status == "failed") {
				continue
			}
			return ErrInvalidConfigResult
		}
		if item.source == "xray" && len(report.FinalTraffic) != 0 && ((report.Status == "success" && result.Status == ConfigSyncSuccess) || (report.Status == "failed" && result.Status == ConfigSyncFailed)) {
			traffic := make([]proxystore.ClientTrafficReport, 0, len(report.FinalTraffic))
			seen := make(map[int64]bool, len(report.FinalTraffic))
			for _, sample := range report.FinalTraffic {
				if sample.ClientID <= 0 || sample.UplinkBytes < 0 || sample.DownlinkBytes < 0 || seen[sample.ClientID] {
					return ErrInvalidConfigResult
				}
				seen[sample.ClientID] = true
				var owner int64
				err := tx.QueryRowContext(ctx, `SELECT proxy_id FROM clients WHERE id = ?`, sample.ClientID).Scan(&owner)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil || owner != id {
					return ErrInvalidConfigResult
				}
				traffic = append(traffic, proxystore.ClientTrafficReport{ClientID: sample.ClientID, UplinkBytes: sample.UplinkBytes, DownlinkBytes: sample.DownlinkBytes})
			}
			changed, err := proxystore.RecordClientTrafficTx(ctx, tx, serverID, traffic, now)
			if err != nil {
				return err
			}
			if changed {
				if _, err := proxystore.BumpServerVersionsTx(ctx, tx, []int64{serverID}, now); err != nil {
					return err
				}
				result.Status = ConfigSyncFailed
				result.Message = "客户端状态已变化，Agent 将重新同步后完成内核切换"
				return nil
			}
		}
		if report.Status == "success" && result.Status == ConfigSyncSuccess {
			if item.target == "xray" {
				if _, err := tx.ExecContext(ctx, `INSERT INTO client_metrics
					(client_id, xray_uplink_bytes, xray_downlink_bytes, cycle_uplink_bytes, cycle_downlink_bytes, cycle_started_at, updated_at)
					SELECT id, 0, 0, 0, 0, ?, ? FROM clients WHERE proxy_id = ?
					ON CONFLICT(client_id) DO UPDATE SET xray_uplink_bytes = 0, xray_downlink_bytes = 0`, now.Unix(), now.Unix(), id); err != nil {
					return fmt.Errorf("reset Hysteria2 Xray traffic baseline: %w", err)
				}
			}
			updated, err := tx.ExecContext(ctx, `UPDATE proxies SET kernel = ? WHERE id = ? AND server_id = ? AND protocol = 'hysteria2' AND kernel = ?`, item.target, id, serverID, item.source)
			if err != nil {
				return err
			}
			if count, err := updated.RowsAffected(); err != nil || count != 1 {
				return ErrInvalidConfigResult
			}
			if _, err := tx.ExecContext(ctx, `UPDATE hysteria2_kernel_migrations SET status = 'succeeded' WHERE proxy_id = ? AND requested_version = ?`, id, item.version); err != nil {
				return err
			}
		} else if report.Status == "failed" && result.Status == ConfigSyncFailed {
			if report.SourceRestarted {
				if _, err := tx.ExecContext(ctx, `UPDATE client_metrics SET xray_uplink_bytes = 0, xray_downlink_bytes = 0 WHERE client_id IN (SELECT id FROM clients WHERE proxy_id = ?)`, id); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE hysteria2_kernel_migrations SET status = 'failed' WHERE proxy_id = ? AND requested_version = ?`, id, item.version); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) RecordDesiredStateFailure(ctx context.Context, agentID, serverID int64, message string) error {
	if message == "" || len(message) > maxConfigSyncErrorBytes {
		return ErrInvalidConfigResult
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin desired state failure: %w", err)
	}
	defer tx.Rollback()
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT servers.desired_state_version
		FROM agents JOIN servers ON servers.id = agents.server_id
		WHERE agents.id = ? AND agents.server_id = ? AND servers.archived_at IS NULL`, agentID, serverID).Scan(&version); errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidAgentToken
	} else if err != nil {
		return fmt.Errorf("read desired state failure version: %w", err)
	}
	now := s.now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(ctx, `UPDATE agents
		SET config_sync_status = ?, config_sync_error = ?, config_synced_at = ?, updated_at = ?
		WHERE id = ? AND server_id = ?`, ConfigSyncFailed, message, now.Unix(), now.Unix(), agentID, serverID); err != nil {
		return fmt.Errorf("save desired state failure: %w", err)
	}
	if err := operation.RecordReceiptTx(ctx, tx, serverID, version, ConfigSyncFailed, message, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit desired state failure: %w", err)
	}
	return nil
}

package agentcontrol

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"

	"github.com/renaissance0721/vps-panel/panel/internal/operation"
	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
	relaystore "github.com/renaissance0721/vps-panel/panel/internal/relay"
	subscriptionstore "github.com/renaissance0721/vps-panel/panel/internal/subscription"
)

var ErrChinaWhitelistUnsupported = errors.New("Agent does not support China inbound whitelist")
var ErrSingboxUnsupported = errors.New("Agent does not support Sing-box Hysteria2")
var ErrHysteria2PortHoppingUnsupported = errors.New("Agent does not support Hysteria2 port hopping")
var ErrHysteria2MigrationUnsupported = errors.New("Agent does not support Hysteria2 kernel migration")

func (s *Service) GetDesiredState(ctx context.Context, agentID, serverID int64) (DesiredState, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DesiredState{}, fmt.Errorf("begin desired state read: %w", err)
	}
	defer tx.Rollback()
	var state DesiredState
	var decommissionStatus, upgradeStatus string
	err = tx.QueryRowContext(ctx,
		`SELECT servers.desired_state_version, servers.decommission_status, agents.upgrade_status,
		        servers.block_china_inbound, servers.outbound_preference
		 FROM agents JOIN servers ON servers.id = agents.server_id
		 WHERE agents.id = ? AND agents.server_id = ? AND servers.archived_at IS NULL`,
		agentID, serverID,
	).Scan(&state.Version, &decommissionStatus, &upgradeStatus, &state.BlockChinaInbound, &state.OutboundPreference)
	if errors.Is(err, sql.ErrNoRows) {
		return DesiredState{}, ErrInvalidAgentToken
	}
	if err != nil {
		return DesiredState{}, fmt.Errorf("read desired state: %w", err)
	}
	if decommissionStatus != "" {
		if upgradeStatus == AgentUpgradeUpgrading {
			return DesiredState{}, ErrAgentUpgradeInProgress
		}
		state.Decommission = true
		state.BlockChinaInbound = false
		state.XrayPurge = true
		state.SingboxPurge = true
		var implementation, capabilitiesJSON string
		var apiVersion int
		if err := tx.QueryRowContext(ctx, `SELECT implementation, api_version, capabilities_json FROM agents WHERE id = ?`, agentID).Scan(&implementation, &apiVersion, &capabilitiesJSON); err != nil {
			return DesiredState{}, err
		}
		capabilities, err := DecodeCapabilities(capabilitiesJSON)
		if err != nil {
			return DesiredState{}, err
		}
		state.SupportsSingbox = DeclaresCapability(Metadata{Implementation: implementation, APIVersion: apiVersion, Capabilities: capabilities}, CapabilityProxyHysteria2)
		state.SingboxProxies = []proxystore.DesiredProxy{}
		state.RealmPurge = true
		state.Proxies = []proxystore.DesiredProxy{}
		state.Relays = []relaystore.DesiredRelay{}
		if err := operation.MarkSentTx(ctx, tx, serverID, state.Version, s.now()); err != nil {
			return DesiredState{}, err
		}
		if err := tx.Commit(); err != nil {
			return DesiredState{}, fmt.Errorf("commit decommission desired state read: %w", err)
		}
		return state, nil
	}
	now := s.now().UTC()
	relays := relaystore.NewService(s.db)
	subscriptions := subscriptionstore.NewService(s.db, relays)
	affectedServerIDs, err := subscriptions.ReconcileServerSubscribersTx(ctx, tx, serverID, now)
	if err != nil {
		return DesiredState{}, err
	}
	ordinaryChanged, err := proxystore.ReconcileClientLifecycleStateTx(ctx, tx, serverID, now)
	if err != nil {
		return DesiredState{}, err
	}
	if ordinaryChanged {
		affectedServerIDs = append(affectedServerIDs, serverID)
	}
	mutations, err := proxystore.BumpServerVersionsTx(ctx, tx, affectedServerIDs, now)
	if err != nil {
		return DesiredState{}, err
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT desired_state_version, block_china_inbound, outbound_preference
		 FROM servers WHERE id = ? AND archived_at IS NULL`, serverID,
	).Scan(&state.Version, &state.BlockChinaInbound, &state.OutboundPreference); err != nil {
		return DesiredState{}, fmt.Errorf("refresh desired state after client lifecycle reconciliation: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT address FROM server_china_inbound_whitelist WHERE server_id = ? ORDER BY position`, serverID)
	if err != nil {
		return DesiredState{}, fmt.Errorf("read China whitelist: %w", err)
	}
	state.ChinaInboundWhitelist = []string{}
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			rows.Close()
			return DesiredState{}, err
		}
		state.ChinaInboundWhitelist = append(state.ChinaInboundWhitelist, address)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return DesiredState{}, err
	}
	if err := rows.Close(); err != nil {
		return DesiredState{}, err
	}
	if state.BlockChinaInbound && len(state.ChinaInboundWhitelist) != 0 {
		var implementation, version, capabilitiesJSON string
		var apiVersion int
		if err := tx.QueryRowContext(ctx, `SELECT implementation, version, api_version, capabilities_json FROM agents WHERE id = ?`, agentID).Scan(&implementation, &version, &apiVersion, &capabilitiesJSON); err != nil {
			return DesiredState{}, err
		}
		capabilities, err := DecodeCapabilities(capabilitiesJSON)
		if err != nil {
			return DesiredState{}, err
		}
		metadata := Metadata{Implementation: implementation, Version: version, APIVersion: apiVersion, Capabilities: capabilities}
		if !DeclaresCapability(metadata, CapabilityFirewallCNWhitelist) && !DeclaresCapability(metadata, CapabilityComponentResults) {
			return DesiredState{}, ErrChinaWhitelistUnsupported
		}
	}
	allProxies, err := proxystore.ListDesired(ctx, tx, serverID)
	if err != nil {
		return DesiredState{}, err
	}
	state.Proxies, state.SingboxProxies = []proxystore.DesiredProxy{}, []proxystore.DesiredProxy{}
	for _, value := range allProxies {
		switch value.Kernel {
		case proxystore.KernelXray:
			state.Proxies = append(state.Proxies, value)
		case proxystore.KernelSingbox:
			state.SingboxProxies = append(state.SingboxProxies, value)
		default:
			return DesiredState{}, errors.New("invalid proxy kernel")
		}
	}
	var capabilitiesJSON, implementation string
	var apiVersion int
	if err := tx.QueryRowContext(ctx, `SELECT implementation, api_version, capabilities_json FROM agents WHERE id = ?`, agentID).Scan(&implementation, &apiVersion, &capabilitiesJSON); err != nil {
		return DesiredState{}, err
	}
	capabilities, err := DecodeCapabilities(capabilitiesJSON)
	if err != nil {
		return DesiredState{}, err
	}
	state.SupportsSingbox = DeclaresCapability(Metadata{Implementation: implementation, APIVersion: apiVersion, Capabilities: capabilities}, CapabilityProxyHysteria2)
	state.SupportsHopping = DeclaresCapability(Metadata{Implementation: implementation, APIVersion: apiVersion, Capabilities: capabilities}, CapabilityHysteria2PortHopping)
	metadata := Metadata{Implementation: implementation, APIVersion: apiVersion, Capabilities: capabilities}
	if DeclaresCapability(metadata, CapabilityHysteria2Isolated) {
		state.Hysteria2InventoryComplete = true
		active := make(map[int64]bool)
		for _, proxy := range allProxies {
			if proxy.Protocol == proxystore.ProtocolHysteria2 {
				active[proxy.ID] = true
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, kernel FROM proxies WHERE server_id = ? AND protocol = 'hysteria2' ORDER BY id`, serverID)
		if err != nil {
			return DesiredState{}, err
		}
		for rows.Next() {
			var item InactiveHysteria2
			if err := rows.Scan(&item.ID, &item.Kernel); err != nil {
				rows.Close()
				return DesiredState{}, err
			}
			if !active[item.ID] {
				state.InactiveHysteria2 = append(state.InactiveHysteria2, item)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return DesiredState{}, err
		}
		if err := rows.Close(); err != nil {
			return DesiredState{}, err
		}
	}
	migrationRows, err := tx.QueryContext(ctx, `SELECT m.proxy_id, m.source_kernel, m.target_kernel, m.requested_version, p.enabled, p.kernel, p.protocol
		FROM hysteria2_kernel_migrations m JOIN proxies p ON p.id = m.proxy_id
		WHERE p.server_id = ? AND m.status = 'pending' ORDER BY m.proxy_id`, serverID)
	if err != nil {
		return DesiredState{}, fmt.Errorf("read Hysteria2 migrations: %w", err)
	}
	for migrationRows.Next() {
		var migration Hysteria2Migration
		var currentKernel, protocol string
		if err := migrationRows.Scan(&migration.ProxyID, &migration.SourceKernel, &migration.TargetKernel, &migration.RequestedVersion, &migration.Enabled, &currentKernel, &protocol); err != nil {
			migrationRows.Close()
			return DesiredState{}, err
		}
		if protocol != proxystore.ProtocolHysteria2 || currentKernel != migration.SourceKernel || migration.RequestedVersion > state.Version ||
			!DeclaresCapability(metadata, CapabilityHysteria2Isolated) ||
			((migration.SourceKernel == proxystore.KernelSingbox || migration.TargetKernel == proxystore.KernelSingbox) && !state.SupportsSingbox) ||
			((migration.SourceKernel == proxystore.KernelXray || migration.TargetKernel == proxystore.KernelXray) && !DeclaresCapability(metadata, CapabilityProxyHysteria2Xray)) {
			migrationRows.Close()
			return DesiredState{}, ErrHysteria2MigrationUnsupported
		}
		state.Hysteria2Migrations = append(state.Hysteria2Migrations, migration)
	}
	if err := migrationRows.Err(); err != nil {
		migrationRows.Close()
		return DesiredState{}, err
	}
	if err := migrationRows.Close(); err != nil {
		return DesiredState{}, err
	}
	for _, value := range state.Proxies {
		if value.Protocol == proxystore.ProtocolHysteria2 && (!DeclaresCapability(metadata, CapabilityProxyHysteria2Xray) || !DeclaresCapability(metadata, CapabilityHysteria2Isolated)) {
			return DesiredState{}, ErrHysteria2MigrationUnsupported
		}
	}
	hoppingProxies := append(append([]proxystore.DesiredProxy{}, state.SingboxProxies...), state.Proxies...)
	for _, value := range hoppingProxies {
		if value.Hysteria2 != nil && value.Hysteria2.PortHoppingEnabled {
			familyCapability := CapabilityHysteria2HoppingIPv4
			if value.Listen == "::" {
				familyCapability = CapabilityHysteria2HoppingIPv6
			}
			if !state.SupportsHopping || !DeclaresCapability(Metadata{Implementation: implementation, APIVersion: apiVersion, Capabilities: capabilities}, familyCapability) {
				return DesiredState{}, ErrHysteria2PortHoppingUnsupported
			}
		}
	}
	var hasProxies, hasSingbox, hasRelays bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM proxies WHERE server_id = ? AND kernel = 'xray'),
		        EXISTS(SELECT 1 FROM proxies WHERE server_id = ? AND kernel = 'sing-box'),
		        EXISTS(SELECT 1 FROM relays WHERE server_id = ?)`, serverID, serverID, serverID,
	).Scan(&hasProxies, &hasSingbox, &hasRelays); err != nil {
		return DesiredState{}, fmt.Errorf("read managed runtime presence: %w", err)
	}
	state.XrayPurge = !hasProxies
	state.SingboxPurge = !hasSingbox
	for _, migration := range state.Hysteria2Migrations {
		if migration.SourceKernel == proxystore.KernelXray || migration.TargetKernel == proxystore.KernelXray {
			state.XrayPurge = false
		}
		if migration.SourceKernel == proxystore.KernelSingbox || migration.TargetKernel == proxystore.KernelSingbox {
			state.SingboxPurge = false
		}
	}
	if hasSingbox && !state.SupportsSingbox {
		return DesiredState{}, ErrSingboxUnsupported
	}
	state.RealmPurge = !hasRelays
	state.Relays, err = relays.ListDesired(ctx, tx, serverID)
	if err != nil {
		return DesiredState{}, err
	}
	if err := operation.MarkSentTx(ctx, tx, serverID, state.Version, s.now()); err != nil {
		return DesiredState{}, err
	}
	if err := tx.Commit(); err != nil {
		return DesiredState{}, fmt.Errorf("commit desired state read: %w", err)
	}
	for _, mutation := range mutations {
		if mutation.ServerID == serverID {
			continue
		}
		if err := s.NotifyConfigChanged(mutation.ServerID, mutation.Version); err != nil {
			log.Printf("notify Agent for server %d config version %d: %v", mutation.ServerID, mutation.Version, err)
		}
	}
	return state, nil
}

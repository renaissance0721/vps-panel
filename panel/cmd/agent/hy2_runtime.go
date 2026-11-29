package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
)

const hy2IsolatedModeMarker = "vps-panel-hy2-isolated-v1\n"

// hy2Runtime coordinates isolated Hysteria2 services. The Xray and sing-box
// binaries remain owned by their existing managers.
type hy2Runtime struct {
	root, modePath, conversionPath, migrationDir string
	legacy                                       *singboxManager
	xray                                         *xrayManager
	hopping                                      *hy2HoppingManager
	instance                                     func(int64, string) (*hy2Instance, error)
	prepare                                      func(context.Context, desiredState, map[int64]hy2RuntimeProxy) error
	reconcileFirewall                            func(context.Context, []firewallRule) error
	verify                                       func(context.Context, *hy2Instance, desiredProxy) error
	snapshotTraffic                              func(context.Context, *hy2Instance) ([]agentcontrol.Hysteria2FinalTraffic, error)
	legacyEnabled                                func(context.Context) (bool, error)
}

func newHY2Runtime(legacy *singboxManager, xray *xrayManager, hopping *hy2HoppingManager) *hy2Runtime {
	m := &hy2Runtime{legacy: legacy, xray: xray, hopping: hopping,
		modePath: "/var/lib/vps-panel/agent/hy2-isolated", conversionPath: "/var/lib/vps-panel/agent/hy2-conversion.json", migrationDir: "/var/lib/vps-panel/agent/hy2-migrations"}
	m.instance = func(id int64, kernel string) (*hy2Instance, error) {
		environment, err := detectHostEnvironment()
		if err != nil {
			return nil, err
		}
		return newHY2Instance(m.root, environment.InitSystem, id, kernel, runXrayCommand)
	}
	m.prepare = m.prepareDependencies
	m.reconcileFirewall = legacy.firewall.reconcileRules
	m.verify = func(ctx context.Context, instance *hy2Instance, proxy desiredProxy) error {
		return probeHY2Service(ctx, legacy.binaryPath, instance.dir, proxy)
	}
	m.snapshotTraffic = snapshotIsolatedXrayTraffic
	m.legacyEnabled = func(ctx context.Context) (bool, error) { return systemdServiceEnabled(ctx, legacy.service) }
	return m
}

func (m *hy2Runtime) modeEnabled() (bool, error) {
	data, exists, err := readOptionalFile(m.modePath)
	if err != nil || !exists {
		return false, err
	}
	if string(data) != hy2IsolatedModeMarker {
		return false, errors.New("unrecognized Hysteria2 isolated-mode marker")
	}
	return true, nil
}

func (m *hy2Runtime) needed(ctx context.Context, state desiredState) (bool, error) {
	enabled, err := m.modeEnabled()
	if err != nil || enabled || len(state.Hysteria2Migrations) != 0 {
		return enabled || len(state.Hysteria2Migrations) != 0, err
	}
	if pending, err := pathExists(m.conversionPath); err != nil || pending {
		return pending, err
	}
	entries, err := os.ReadDir(m.migrationDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
			return true, nil
		}
	}
	instances, err := m.instances()
	if err != nil {
		return false, err
	}
	for _, instance := range instances {
		if pending, err := pathExists(instance.journalPath); err != nil {
			return false, err
		} else if pending {
			return true, nil
		}
		active, err := instance.isActive(ctx)
		if err != nil {
			return false, err
		}
		if active {
			return true, nil
		}
	}
	for _, proxy := range state.Xray.Proxies {
		if proxy.Protocol == "hysteria2" {
			return true, nil
		}
	}
	return false, nil
}

type hy2RuntimeProxy struct {
	proxy  desiredProxy
	kernel string
}

func isolatedHY2Proxies(state desiredState) (map[int64]hy2RuntimeProxy, error) {
	values := make(map[int64]hy2RuntimeProxy)
	add := func(proxy desiredProxy, kernel string) error {
		if proxy.Protocol != "hysteria2" || proxy.ID <= 0 {
			return errUnsupportedManagedConfig
		}
		if _, exists := values[proxy.ID]; exists {
			return errUnsupportedManagedConfig
		}
		values[proxy.ID] = hy2RuntimeProxy{proxy: proxy, kernel: kernel}
		return nil
	}
	if state.Singbox != nil {
		for _, proxy := range state.Singbox.Proxies {
			if err := add(proxy, "sing-box"); err != nil {
				return nil, err
			}
		}
	}
	for _, proxy := range state.Xray.Proxies {
		if proxy.Protocol == "hysteria2" {
			if err := add(proxy, "xray"); err != nil {
				return nil, err
			}
		}
	}
	return values, nil
}

// statsAddress keeps an existing private endpoint stable; otherwise it asks
// the kernel for an available loopback port and checks all managed configs.
func (m *hy2Runtime) statsAddress(instance *hy2Instance) (string, error) {
	data, exists, err := readOptionalFile(instance.configPath)
	if err != nil {
		return "", err
	}
	if exists {
		var config renderedXrayConfig
		if json.Unmarshal(data, &config) != nil || !validHY2StatsAddress(config.API.Listen) {
			return "", errors.New("invalid isolated Xray statistics address")
		}
		return config.API.Listen, nil
	}
	instances, err := m.instances()
	if err != nil {
		return "", err
	}
	used := map[string]bool{managedXrayStatsAPIAddress: true}
	for _, other := range instances {
		if other.kernel != "xray" {
			continue
		}
		data, exists, err := readOptionalFile(other.configPath)
		if err != nil {
			return "", err
		}
		if exists {
			var config renderedXrayConfig
			if json.Unmarshal(data, &config) != nil || !validHY2StatsAddress(config.API.Listen) {
				return "", errors.New("invalid isolated Xray statistics address")
			}
			used[config.API.Listen] = true
		}
	}
	for i := 0; i < 20; i++ {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		address := listener.Addr().String()
		if err := listener.Close(); err != nil {
			return "", err
		}
		if !used[address] {
			return address, nil
		}
	}
	return "", errors.New("no available isolated Xray statistics address")
}

func (m *hy2Runtime) instances() ([]*hy2Instance, error) {
	dir := rootedPath(m.root, "/etc/vps-panel/hy2")
	if err := checkHY2PathAncestors(dir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []*hy2Instance
	for _, entry := range entries {
		id, err := strconv.ParseInt(entry.Name(), 10, 64)
		if err != nil || id <= 0 || !entry.IsDir() {
			continue
		}
		for _, kernel := range []string{"sing-box", "xray"} {
			instance, err := m.instance(id, kernel)
			if err != nil {
				return nil, err
			}
			marker, exists, err := readOptionalFile(instance.markerPath)
			if err != nil {
				return nil, err
			}
			if !exists {
				continue
			}
			if string(marker) != instance.marker() {
				return nil, errHY2InstanceOwnership
			}
			result = append(result, instance)
		}
	}
	return result, nil
}

func (m *hy2Runtime) migrationPath(id int64) string {
	return filepath.Join(m.migrationDir, strconv.FormatInt(id, 10)+".json")
}

func (m *hy2Runtime) migration(value agentcontrol.Hysteria2Migration, refresh func(context.Context) error) (*hy2Migration, error) {
	source, err := m.instance(value.ProxyID, value.SourceKernel)
	if err != nil {
		return nil, err
	}
	target, err := m.instance(value.ProxyID, value.TargetKernel)
	if err != nil {
		return nil, err
	}
	return &hy2Migration{source: source, target: target, requestedVersion: value.RequestedVersion, journalPath: m.migrationPath(value.ProxyID), checkHopping: refresh, applyHopping: refresh, verifyTarget: m.verify, snapshotTraffic: m.snapshotTraffic}, nil
}

func snapshotIsolatedXrayTraffic(ctx context.Context, instance *hy2Instance) ([]agentcontrol.Hysteria2FinalTraffic, error) {
	if err := instance.requireOwned(); err != nil {
		return nil, err
	}
	data, exists, err := readOptionalFile(instance.configPath)
	if err != nil || !exists {
		return nil, errors.New("Hysteria2 Xray traffic configuration is unavailable")
	}
	if _, _, err := instance.previousEndpoint(data); err != nil {
		return nil, err
	}
	var config renderedXrayConfig
	if json.Unmarshal(data, &config) != nil || !validHY2StatsAddress(config.API.Listen) {
		return nil, errors.New("Hysteria2 Xray traffic endpoint is invalid")
	}
	collector := &xrayStatsCollector{binaryPath: instance.binaryPath, configPath: instance.configPath, apiAddress: config.API.Listen, runCommand: runXrayStatsCommand}
	clients, err := collector.collect(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]agentcontrol.Hysteria2FinalTraffic, 0, len(clients))
	for _, client := range clients {
		result = append(result, agentcontrol.Hysteria2FinalTraffic{ClientID: client.ClientID, UplinkBytes: client.UplinkBytes, DownlinkBytes: client.DownlinkBytes})
	}
	return result, nil
}

func (m *hy2Runtime) prepareDependencies(ctx context.Context, state desiredState, values map[int64]hy2RuntimeProxy) error {
	if err := m.prepareBinaries(ctx, state, values); err != nil {
		return err
	}
	singboxDomains, xrayDomains := map[string]bool{}, map[string]bool{}
	for _, domain := range m.xray.acmeDomains {
		xrayDomains[domain] = true
	}
	for _, value := range values {
		if desiredTLSMode(value.proxy.TLS) != "acme" {
			continue
		}
		needsSingbox, needsXray := value.kernel == "sing-box", value.kernel == "xray"
		for _, request := range state.Hysteria2Migrations {
			if request.ProxyID == value.proxy.ID {
				needsSingbox = needsSingbox || request.TargetKernel == "sing-box"
				needsXray = needsXray || request.TargetKernel == "xray"
			}
		}
		if needsSingbox && !singboxDomains[value.proxy.ServerName] {
			if m.legacy.acme == nil {
				return errManagedACME
			}
			if _, err := m.legacy.acme.ensureCertificate(ctx, value.proxy.ServerName); err != nil {
				return fmt.Errorf("prepare Hysteria2 certificate: %w", err)
			}
			singboxDomains[value.proxy.ServerName] = true
		}
		if needsXray && !xrayDomains[value.proxy.ServerName] {
			if m.xray.acme == nil {
				return errManagedACME
			}
			if _, err := m.xray.acme.ensureCertificate(ctx, value.proxy.ServerName); err != nil {
				return fmt.Errorf("prepare Hysteria2 certificate: %w", err)
			}
			xrayDomains[value.proxy.ServerName] = true
		}
	}
	m.legacy.domains = m.legacy.domains[:0]
	for domain := range singboxDomains {
		m.legacy.domains = append(m.legacy.domains, domain)
	}
	sort.Strings(m.legacy.domains)
	m.xray.acmeDomains = m.xray.acmeDomains[:0]
	for domain := range xrayDomains {
		m.xray.acmeDomains = append(m.xray.acmeDomains, domain)
	}
	sort.Strings(m.xray.acmeDomains)
	return nil
}

func (m *hy2Runtime) conversion(targets []hy2LegacyTarget, refresh func(context.Context) error) *hy2LegacyConversion {
	return &hy2LegacyConversion{legacy: m.legacy, targets: targets, journalPath: m.conversionPath,
		legacyActive: func(ctx context.Context) (bool, error) {
			return (&hy2Instance{service: m.legacy.service}).isActive(ctx)
		},
		legacyEnabled: m.legacyEnabled,
		checkHopping:  refresh, applyHopping: refresh, verifyTarget: m.verify}
}

func (m *hy2Runtime) writeMode() error {
	if err := ensureSecureDirectory(filepath.Dir(m.modePath), 0700); err != nil {
		return err
	}
	return writeHY2DurableFile(m.modePath, []byte(hy2IsolatedModeMarker))
}

func (m *hy2Runtime) activate(ctx context.Context, state desiredState, values map[int64]hy2RuntimeProxy, refresh func(context.Context) error) error {
	inactive := make(map[int64]bool, len(state.InactiveHysteria2))
	for _, item := range state.InactiveHysteria2 {
		if item.ID <= 0 || inactive[item.ID] || (item.Kernel != "sing-box" && item.Kernel != "xray") {
			return errUnsupportedManagedConfig
		}
		if _, active := values[item.ID]; active {
			return errUnsupportedManagedConfig
		}
		inactive[item.ID] = true
	}
	data, pending, err := readOptionalFile(m.conversionPath)
	if err != nil {
		return err
	}
	if pending {
		var journal hy2LegacyConversionJournal
		if json.Unmarshal(data, &journal) != nil || journal.Version != 1 || len(journal.Targets) == 0 {
			return errors.New("invalid legacy Hysteria2 conversion journal")
		}
		var targets []hy2LegacyTarget
		for _, id := range journal.Targets {
			instance, err := m.instance(id, "sing-box")
			if err != nil {
				return err
			}
			targets = append(targets, hy2LegacyTarget{instance: instance, proxy: desiredProxy{ID: id}})
		}
		conversion := m.conversion(targets, refresh)
		converted, err := conversion.recover(ctx)
		if err != nil {
			return err
		}
		if converted {
			if err := m.writeMode(); err != nil {
				return err
			}
			return conversion.commit(ctx)
		}
	}
	enabled, err := m.modeEnabled()
	if err != nil || enabled {
		return err
	}
	legacyUnitExists, err := pathExists(m.legacy.service.Path())
	if err != nil {
		return err
	}
	if legacyUnitExists {
		managed, err := regularFileExists(m.legacy.markerPath)
		if err != nil || !managed {
			return errSingboxConflict
		}
		active, err := (&hy2Instance{service: m.legacy.service}).isActive(ctx)
		if err != nil {
			return err
		}
		if active {
			idsByID := make(map[int64]bool)
			for id, value := range values {
				if value.kernel == "sing-box" {
					idsByID[id] = true
				}
			}
			// If persisted Panel state already points at Xray but the legacy
			// shared process still owns that node, first isolate its existing
			// listener. The normal reconciliation then performs the handover.
			legacyData, exists, err := readOptionalFile(m.legacy.configPath)
			if err != nil || !exists {
				return errors.New("shared sing-box configuration is unavailable")
			}
			var legacyConfig singboxConfig
			if json.Unmarshal(legacyData, &legacyConfig) != nil {
				return errors.New("shared sing-box configuration is invalid")
			}
			for _, inbound := range legacyConfig.Inbounds {
				text, ok := strings.CutPrefix(inbound.Tag, "proxy-")
				id, parseErr := strconv.ParseInt(text, 10, 64)
				if ok && parseErr == nil && id > 0 {
					if value, present := values[id]; present && value.kernel == "xray" {
						idsByID[id] = true
					}
				}
			}
			var ids []int64
			for id := range idsByID {
				ids = append(ids, id)
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			var targets []hy2LegacyTarget
			for _, id := range ids {
				instance, err := m.instance(id, "sing-box")
				if err != nil {
					return err
				}
				targets = append(targets, hy2LegacyTarget{instance: instance, proxy: values[id].proxy})
			}
			if len(targets) == 0 {
				data, exists, err := readOptionalFile(m.legacy.configPath)
				if err != nil || !exists {
					return errors.New("shared sing-box configuration is unavailable")
				}
				var old singboxConfig
				if json.Unmarshal(data, &old) != nil || len(old.Inbounds) == 0 {
					return errors.New("shared sing-box configuration is invalid")
				}
				for _, inbound := range old.Inbounds {
					text, ok := strings.CutPrefix(inbound.Tag, "proxy-")
					id, parseErr := strconv.ParseInt(text, 10, 64)
					_, stillActive := values[id]
					if inbound.Type != "hysteria2" || !ok || parseErr != nil || id <= 0 || stillActive || (!inactive[id] && !state.Hysteria2InventoryComplete && (state.Singbox == nil || !state.Singbox.Purge)) {
						return errors.New("shared sing-box listener is absent from the conversion")
					}
				}
				if err := m.legacy.disable(ctx); err != nil {
					return err
				}
				return m.writeMode()
			}
			conversion := m.conversion(targets, refresh)
			conversion.inactiveIDs = inactive
			conversion.inventoryComplete = state.Hysteria2InventoryComplete
			conversion.activeIDs = make(map[int64]bool, len(values))
			for id := range values {
				conversion.activeIDs[id] = true
			}
			if err := conversion.start(ctx); err != nil {
				return err
			}
			if err := m.writeMode(); err != nil {
				return err
			}
			return conversion.commit(ctx)
		}
		if m.legacyEnabled == nil {
			return errors.New("shared sing-box enablement check is unavailable")
		}
		enabled, err := m.legacyEnabled(ctx)
		if err != nil {
			return err
		}
		if enabled {
			if err := m.legacy.service.Disable(ctx); err != nil {
				return err
			}
		}
	}
	return m.writeMode()
}

func (m *hy2Runtime) applyMigrations(ctx context.Context, state desiredState, values map[int64]hy2RuntimeProxy, refresh func(context.Context) error) ([]agentcontrol.Hysteria2MigrationResult, error) {
	var reports []agentcontrol.Hysteria2MigrationResult
	var failures []error
	for _, request := range state.Hysteria2Migrations {
		report := agentcontrol.Hysteria2MigrationResult{ProxyID: request.ProxyID, RequestedVersion: request.RequestedVersion, Status: "unknown"}
		value, ok := values[request.ProxyID]
		if !ok {
			pending, inspectErr := pathExists(m.migrationPath(request.ProxyID))
			if inspectErr != nil {
				failures = append(failures, inspectErr)
				reports = append(reports, report)
				continue
			}
			err := m.confirmIdleMigration(ctx, request)
			if err == nil && pending {
				migration, migrationErr := m.migration(request, refresh)
				if migrationErr == nil {
					_, migrationErr = migration.read()
				}
				if migrationErr == nil {
					report.Status, report.FinalTraffic, report.SourceRestarted = "failed", migration.finalTraffic, migration.sourceRestarted
					failures = append(failures, errors.New("inactive Hysteria2 migration was rolled back"))
				} else {
					failures = append(failures, migrationErr)
				}
			} else if err == nil {
				report.Status = "success"
			} else {
				failures = append(failures, err)
			}
			reports = append(reports, report)
			continue
		}
		if value.kernel != request.SourceKernel {
			failures = append(failures, fmt.Errorf("Hysteria2 node %d has no active source configuration", request.ProxyID))
			reports = append(reports, report)
			continue
		}
		migration, err := m.migration(request, refresh)
		if err == nil {
			migration.target.outboundPreference = state.Xray.OutboundPreference
			pending, inspectErr := pathExists(migration.journalPath)
			if inspectErr != nil {
				err = inspectErr
			} else if !pending {
				// An ordinary per-node update may have been interrupted before
				// this migration was requested. Restore its journal first.
				err = m.rollbackInstances(ctx, []*hy2Instance{migration.source, migration.target})
			}
		}
		if err == nil {
			var switched bool
			switched, err = migration.recover(ctx)
			if err == nil {
				journal, readErr := migration.read()
				if readErr != nil {
					err = readErr
				} else if journal != nil && journal.Phase == "rolled_back" {
					if !m.sourceRestored(ctx, migration) {
						err = errors.New("Hysteria2 rollback source is not healthy")
					} else {
						report.Status = "failed"
						report.FinalTraffic = migration.finalTraffic
						report.SourceRestarted = migration.sourceRestarted
						failures = append(failures, errors.New("Hysteria2 migration was rolled back"))
						reports = append(reports, report)
						continue
					}
				}
			}
			if err == nil {
				statsAddress := ""
				if request.TargetKernel == "xray" {
					statsAddress, err = m.statsAddress(migration.target)
				}
				if err == nil {
					if switched {
						migration.source.restored = false
						err = migration.updateSwitched(ctx, value.proxy, statsAddress)
					} else {
						var alreadyRunning bool
						alreadyRunning, err = m.targetAlreadyRunning(ctx, migration, value.proxy, statsAddress, refresh)
						if err == nil && !alreadyRunning {
							if _, err = migration.target.prepare(ctx, value.proxy, statsAddress); err == nil {
								err = refresh(ctx)
							}
							if err == nil {
								migration.source.outboundPreference = state.Xray.OutboundPreference
								err = m.ensureMigrationSource(ctx, migration.source, value.proxy)
							}
						}
						if err == nil && !alreadyRunning {
							migration.source.restored = false
							err = migration.start(ctx, value.proxy, statsAddress)
						}
					}
				}
			}
		}
		if err == nil {
			report.Status = "success"
			report.FinalTraffic = migration.finalTraffic
		} else {
			pending, inspectErr := pathExists(m.migrationPath(request.ProxyID))
			rolledBack := false
			if pending && migration != nil {
				journal, e := migration.read()
				rolledBack = e == nil && journal != nil && journal.Phase == "rolled_back"
			}
			if inspectErr == nil && (!pending || rolledBack) && migration != nil && m.sourceRestored(ctx, migration) {
				report.Status = "failed"
				report.FinalTraffic = migration.finalTraffic
				report.SourceRestarted = migration.source.kernel == "xray" && (migration.source.restored || migration.sourceRestarted)
			}
			failures = append(failures, err)
		}
		reports = append(reports, report)
	}
	return reports, errors.Join(failures...)
}

func (m *hy2Runtime) ensureMigrationSource(ctx context.Context, source *hy2Instance, proxy desiredProxy) error {
	marker, exists, err := readOptionalFile(source.markerPath)
	if err != nil {
		return err
	}
	if exists {
		if string(marker) != source.marker() || source.requireOwned() != nil {
			return errHY2InstanceOwnership
		}
		active, err := source.isActive(ctx)
		if err != nil {
			return err
		}
		if active {
			data, exists, err := readOptionalFile(source.configPath)
			if err != nil || !exists {
				return errors.New("Hysteria2 source configuration is unavailable")
			}
			address, port, err := source.previousEndpoint(data)
			if err != nil || address != proxy.Listen || port != proxy.Port {
				return errors.New("Hysteria2 source endpoint does not match desired state")
			}
			return source.waitHealthy(ctx, address, port)
		}
	}
	statsAddress := ""
	if source.kernel == "xray" {
		statsAddress, err = m.statsAddress(source)
		if err != nil {
			return err
		}
	}
	if err := source.apply(ctx, proxy, statsAddress); err != nil {
		return err
	}
	if err := m.verify(ctx, source, proxy); err != nil {
		recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return errors.Join(err, source.recover(recoveryCtx))
	}
	return source.commit()
}

func (m *hy2Runtime) sourceRestored(ctx context.Context, migration *hy2Migration) bool {
	if migration.source.requireOwned() != nil {
		return false
	}
	config, exists, err := readOptionalFile(migration.source.configPath)
	if err != nil || !exists {
		return false
	}
	address, port, err := migration.source.previousEndpoint(config)
	if err != nil || migration.source.waitHealthy(ctx, address, port) != nil {
		return false
	}
	marker, targetOwned, err := readOptionalFile(migration.target.markerPath)
	if err != nil {
		return false
	}
	if targetOwned {
		if string(marker) != migration.target.marker() || migration.target.requireOwned() != nil {
			return false
		}
		active, err := migration.target.isActive(ctx)
		if err != nil || active {
			return false
		}
	}
	return true
}

// A previous interrupted deployment may already have the requested kernel
// running while the Panel still records the old one. Confirm ownership and
// the complete candidate before reporting convergence.
func (m *hy2Runtime) targetAlreadyRunning(ctx context.Context, migration *hy2Migration, proxy desiredProxy, statsAddress string, refresh func(context.Context) error) (bool, error) {
	for _, instance := range []*hy2Instance{migration.source, migration.target} {
		if pending, err := pathExists(instance.journalPath); err != nil {
			return false, err
		} else if pending {
			return false, errors.New("Hysteria2 instance has an unresolved transaction")
		}
	}
	sourceMarker, sourceOwned, err := readOptionalFile(migration.source.markerPath)
	if err != nil {
		return false, err
	}
	sourceUnit, err := pathExists(migration.source.service.Path())
	if err != nil {
		return false, err
	}
	if !sourceOwned && sourceUnit {
		return false, errHY2InstanceOwnership
	}
	if sourceOwned {
		if string(sourceMarker) != migration.source.marker() || migration.source.requireOwned() != nil {
			return false, errHY2InstanceOwnership
		}
		active, err := migration.source.isActive(ctx)
		if err != nil {
			return false, err
		}
		if active {
			return false, nil
		}
	}
	targetMarker, targetOwned, err := readOptionalFile(migration.target.markerPath)
	if err != nil || !targetOwned {
		return false, err
	}
	if string(targetMarker) != migration.target.marker() || migration.target.requireOwned() != nil {
		return false, errHY2InstanceOwnership
	}
	active, err := migration.target.isActive(ctx)
	if err != nil || !active {
		return false, err
	}
	current, exists, err := readOptionalFile(migration.target.configPath)
	if err != nil || !exists {
		return false, errors.New("running Hysteria2 target configuration is unavailable")
	}
	candidate, err := migration.target.validateCandidate(ctx, proxy, statsAddress)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(current, candidate) {
		return false, errors.New("running Hysteria2 target differs from desired configuration")
	}
	if err := m.verify(ctx, migration.target, proxy); err != nil {
		return false, err
	}
	if err := refresh(ctx); err != nil {
		return false, err
	}
	if sourceOwned && sourceUnit {
		enabled, err := migration.source.serviceEnabled(ctx, migration.source.service)
		if err != nil {
			return false, err
		}
		if enabled {
			if err := migration.source.service.Disable(ctx); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// An inactive node has no listener to hand over. Both owned services must be
// inactive and disabled before the Panel may record the new kernel.
func (m *hy2Runtime) confirmIdleMigration(ctx context.Context, request agentcontrol.Hysteria2Migration) error {
	if pending, err := pathExists(m.migrationPath(request.ProxyID)); err != nil {
		return err
	} else if pending {
		migration, err := m.migration(request, func(context.Context) error { return nil })
		if err != nil {
			return err
		}
		journal, err := migration.read()
		if err != nil || journal == nil {
			return errors.New("inactive Hysteria2 migration journal is invalid")
		}
		if journal.Phase == "switched" {
			if err := migration.save("rollback"); err != nil {
				return err
			}
		}
		if err := migration.rollback(ctx); err != nil {
			return err
		}
	}
	for _, kernel := range []string{request.TargetKernel, request.SourceKernel} {
		instance, err := m.instance(request.ProxyID, kernel)
		if err != nil {
			return err
		}
		marker, exists, err := readOptionalFile(instance.markerPath)
		if err != nil {
			return err
		}
		unitExists, err := pathExists(instance.service.Path())
		if err != nil {
			return err
		}
		if !exists {
			if unitExists {
				return errHY2InstanceOwnership
			}
			continue
		}
		if string(marker) != instance.marker() || instance.requireOwned() != nil {
			return errHY2InstanceOwnership
		}
		if pending, err := pathExists(instance.journalPath); err != nil {
			return err
		} else if pending {
			return errors.New("inactive Hysteria2 instance has a pending transaction")
		}
		active, err := instance.isActive(ctx)
		if err != nil {
			return errors.New("Hysteria2 instance is not confirmed inactive")
		}
		if active {
			if kernel != request.SourceKernel {
				return errors.New("inactive Hysteria2 target is unexpectedly active")
			}
			if err := instance.stopForMigration(ctx); err != nil {
				return err
			}
			if err := instance.commit(); err != nil {
				return err
			}
			continue
		}
		if !unitExists {
			continue
		}
		enabled, err := instance.serviceEnabled(ctx, instance.service)
		if err != nil {
			return err
		}
		if enabled {
			if err := instance.service.Disable(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *hy2Runtime) rollbackInstances(ctx context.Context, instances []*hy2Instance) error {
	var failures []error
	for i := len(instances) - 1; i >= 0; i-- {
		pending, err := pathExists(instances[i].journalPath)
		if err == nil && pending {
			err = instances[i].recover(ctx)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (m *hy2Runtime) reconcileMigrationJournals(ctx context.Context, state desiredState, values map[int64]hy2RuntimeProxy, refresh func(context.Context) error) error {
	entries, err := os.ReadDir(m.migrationDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	pending := make(map[int64]int64, len(state.Hysteria2Migrations))
	for _, request := range state.Hysteria2Migrations {
		pending[request.ProxyID] = request.RequestedVersion
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id, err := strconv.ParseInt(entry.Name()[:len(entry.Name())-len(".json")], 10, 64)
		if err != nil || id <= 0 {
			return errors.New("invalid Hysteria2 migration journal name")
		}
		data, exists, err := readOptionalFile(filepath.Join(m.migrationDir, entry.Name()))
		if err != nil || !exists {
			return errors.New("Hysteria2 migration journal is unavailable")
		}
		var journal hy2MigrationJournal
		if json.Unmarshal(data, &journal) != nil || journal.ID != id {
			return errors.New("invalid Hysteria2 migration journal")
		}
		if version, ok := pending[id]; ok && version == journal.RequestedVersion {
			continue
		}
		request := agentcontrol.Hysteria2Migration{ProxyID: id, SourceKernel: journal.Source, TargetKernel: journal.Target, RequestedVersion: journal.RequestedVersion}
		migration, err := m.migration(request, refresh)
		if err != nil {
			return err
		}
		if journal.Phase == "rollback" {
			if _, err := migration.recover(ctx); err != nil {
				return err
			}
			journal.Phase = "rolled_back"
		}
		if journal.Phase == "rolled_back" {
			value, active := values[id]
			if active {
				if value.kernel != journal.Source || !m.sourceRestored(ctx, migration) {
					return errors.New("cannot confirm restored Hysteria2 source")
				}
			} else {
				if !state.Hysteria2InventoryComplete {
					return errors.New("cannot confirm inactive Hysteria2 source")
				}
				for _, item := range state.InactiveHysteria2 {
					if item.ID == id && item.Kernel != journal.Source {
						return errors.New("inactive Hysteria2 source does not match Panel")
					}
				}
				for _, instance := range []*hy2Instance{migration.source, migration.target} {
					marker, exists, err := readOptionalFile(instance.markerPath)
					if err != nil {
						return err
					}
					if !exists {
						continue
					}
					if string(marker) != instance.marker() || instance.requireOwned() != nil {
						return errHY2InstanceOwnership
					}
					running, err := instance.isActive(ctx)
					if err != nil || running {
						return errors.New("inactive Hysteria2 instance is not stopped")
					}
				}
			}
			if err := migration.removeJournal(); err != nil {
				return err
			}
			continue
		}
		value, ok := values[id]
		if !ok && state.Hysteria2InventoryComplete {
			confirmed := true // An absent node was deleted from the Panel.
			for _, item := range state.InactiveHysteria2 {
				if item.ID == id {
					confirmed = item.Kernel == journal.Target
					break
				}
			}
			if confirmed {
				if err := migration.acknowledgeInactive(ctx); err != nil {
					return err
				}
				continue
			}
		}
		if !ok || value.kernel != journal.Target {
			return errors.New("cannot confirm completed Hysteria2 migration with the Panel")
		}
		if err := migration.acknowledge(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (m *hy2Runtime) apply(ctx context.Context, state desiredState, refresh func(context.Context) error) ([]agentcontrol.Hysteria2MigrationResult, error) {
	values, err := isolatedHY2Proxies(state)
	if err != nil {
		return nil, err
	}
	if m.prepare == nil || m.reconcileFirewall == nil || m.verify == nil {
		return nil, errors.New("isolated Hysteria2 runtime is not configured")
	}
	if err := m.prepare(ctx, state, values); err != nil {
		return nil, err
	}
	if err := m.activate(ctx, state, values, refresh); err != nil {
		return nil, err
	}
	if err := m.reconcileMigrationJournals(ctx, state, values, refresh); err != nil {
		return nil, err
	}
	// A migration is processed independently of ordinary configuration
	// updates so that unrelated nodes are never restarted during the switch.
	if len(state.Hysteria2Migrations) != 0 {
		rules, err := m.activeFirewallRules(ctx, values)
		if err != nil {
			return nil, err
		}
		if err := m.reconcileFirewall(ctx, rules); err != nil {
			return nil, err
		}
		return m.applyMigrations(ctx, state, values, refresh)
	}
	instances, err := m.instances()
	if err != nil {
		return nil, err
	}
	oldFirewallRules := make([]firewallRule, 0, len(instances))
	for _, instance := range instances {
		if pending, err := pathExists(m.migrationPath(instance.id)); err != nil {
			return nil, err
		} else if pending {
			return nil, errors.New("Hysteria2 migration awaits Panel acknowledgement")
		}
		if pending, err := pathExists(instance.journalPath); err != nil {
			return nil, err
		} else if pending {
			if err := instance.recover(ctx); err != nil {
				return nil, err
			}
		}
		active, err := instance.isActive(ctx)
		if err != nil {
			return nil, err
		}
		if active {
			config, exists, err := readOptionalFile(instance.configPath)
			if err != nil || !exists {
				return nil, errors.New("active Hysteria2 instance has no owned configuration")
			}
			_, port, err := instance.previousEndpoint(config)
			if err != nil {
				return nil, err
			}
			oldFirewallRules = append(oldFirewallRules, firewallRule{port: port, protocol: "udp"})
		}
	}
	var changed []*hy2Instance
	rollback := func(cause error) error {
		recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return errors.Join(cause, m.rollbackInstances(recoveryCtx, changed), m.reconcileFirewall(recoveryCtx, oldFirewallRules))
	}
	for _, instance := range instances {
		value, keep := values[instance.id]
		if keep && value.kernel == instance.kernel {
			continue
		}
		active, err := instance.isActive(ctx)
		if err != nil {
			return nil, rollback(err)
		}
		if active {
			if err := instance.stopForMigration(ctx); err != nil {
				return nil, rollback(err)
			}
			changed = append(changed, instance)
		} else {
			unitExists, err := pathExists(instance.service.Path())
			if err != nil {
				return nil, rollback(err)
			}
			if unitExists {
				enabled, err := instance.serviceEnabled(ctx, instance.service)
				if err != nil {
					return nil, rollback(err)
				}
				if enabled {
					if err := instance.service.Disable(ctx); err != nil {
						return nil, rollback(err)
					}
				}
			}
		}
	}
	var ids []int64
	for id := range values {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var rules []firewallRule
	for _, id := range ids {
		value := values[id]
		instance, err := m.instance(id, value.kernel)
		if err != nil {
			return nil, rollback(err)
		}
		instance.outboundPreference = state.Xray.OutboundPreference
		statsAddress := ""
		if value.kernel == "xray" {
			statsAddress, err = m.statsAddress(instance)
			if err != nil {
				return nil, rollback(err)
			}
		}
		if err := instance.apply(ctx, value.proxy, statsAddress); err != nil {
			return nil, rollback(err)
		}
		changed = append(changed, instance)
		if err := m.verify(ctx, instance, value.proxy); err != nil {
			return nil, rollback(err)
		}
		rules = append(rules, firewallRule{port: value.proxy.Port, protocol: "udp"})
	}
	if err := m.reconcileFirewall(ctx, rules); err != nil {
		return nil, rollback(err)
	}
	if err := refresh(ctx); err != nil {
		return nil, rollback(err)
	}
	for _, instance := range changed {
		if err := instance.commit(); err != nil {
			return nil, err
		}
	}
	if state.Hysteria2InventoryComplete {
		inactive := make(map[int64]string, len(state.InactiveHysteria2))
		for _, item := range state.InactiveHysteria2 {
			inactive[item.ID] = item.Kernel
		}
		for _, instance := range instances {
			value, active := values[instance.id]
			if (active && value.kernel == instance.kernel) || inactive[instance.id] == instance.kernel {
				continue
			}
			if err := removeInactiveHY2Instance(ctx, instance); err != nil {
				return nil, err
			}
		}
		if len(values) == 0 && len(inactive) == 0 && state.Singbox != nil && state.Singbox.Purge {
			if err := m.legacy.purge(ctx); err != nil {
				return nil, err
			}
			if err := os.Remove(m.modePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			if err := syncHY2Directory(filepath.Dir(m.modePath)); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}

func removeInactiveHY2Instance(ctx context.Context, instance *hy2Instance) error {
	if err := instance.requireOwned(); err != nil {
		return err
	}
	entries, err := os.ReadDir(instance.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || (name != "config.json" && name != "transaction.json" && name != ".managed-by-vps-panel" && !hy2TemporaryConfigName(name)) {
			return errHY2InstanceOwnership
		}
	}
	if pending, err := pathExists(instance.journalPath); err != nil {
		return err
	} else if pending {
		return errors.New("cannot remove Hysteria2 instance with a pending transaction")
	}
	active, err := instance.isActive(ctx)
	if err != nil || active {
		return errors.New("cannot remove active Hysteria2 instance")
	}
	unitExists, err := pathExists(instance.service.Path())
	if err != nil {
		return err
	}
	if unitExists {
		enabled, err := instance.serviceEnabled(ctx, instance.service)
		if err != nil {
			return err
		}
		if enabled {
			if err := instance.service.Disable(ctx); err != nil {
				return err
			}
		}
		if err := os.Remove(instance.service.Path()); err != nil {
			return err
		}
	}
	if err := instance.service.DaemonReload(ctx); err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ".managed-by-vps-panel" {
			continue
		}
		if err := os.Remove(filepath.Join(instance.dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	remaining, err := os.ReadDir(instance.dir)
	if err != nil || len(remaining) != 1 || remaining[0].Name() != ".managed-by-vps-panel" {
		return errHY2InstanceOwnership
	}
	if err := os.Remove(instance.markerPath); err != nil {
		return err
	}
	return os.Remove(instance.dir)
}

func (m *hy2Runtime) activeFirewallRules(ctx context.Context, values map[int64]hy2RuntimeProxy) ([]firewallRule, error) {
	rules := make([]firewallRule, 0, len(values))
	for _, value := range values {
		rules = append(rules, firewallRule{port: value.proxy.Port, protocol: "udp"})
	}
	instances, err := m.instances()
	if err != nil {
		return nil, err
	}
	for _, instance := range instances {
		if err := instance.requireOwned(); err != nil {
			return nil, err
		}
		active, err := instance.isActive(ctx)
		if err != nil {
			return nil, err
		}
		if !active {
			continue
		}
		data, exists, err := readOptionalFile(instance.configPath)
		if err != nil || !exists {
			return nil, errors.New("active Hysteria2 instance has no owned configuration")
		}
		_, port, err := instance.previousEndpoint(data)
		if err != nil {
			return nil, err
		}
		rules = append(rules, firewallRule{port: port, protocol: "udp"})
	}
	return rules, nil
}

// purge removes only individually owned services and files. Unknown files or
// altered unit definitions stop cleanup before their owning instance is touched.
func (m *hy2Runtime) purge(ctx context.Context) error {
	data, pending, err := readOptionalFile(m.conversionPath)
	if err != nil {
		return err
	}
	if pending {
		var journal hy2LegacyConversionJournal
		if json.Unmarshal(data, &journal) != nil || journal.Version != 1 || len(journal.Targets) == 0 {
			return errors.New("invalid legacy Hysteria2 conversion journal")
		}
		var targets []hy2LegacyTarget
		for _, id := range journal.Targets {
			instance, err := m.instance(id, "sing-box")
			if err != nil {
				return err
			}
			targets = append(targets, hy2LegacyTarget{instance: instance, proxy: desiredProxy{ID: id}})
		}
		conversion := m.conversion(targets, func(context.Context) error { return nil })
		converted, err := conversion.recover(ctx)
		if err != nil {
			return err
		}
		if converted {
			if err := conversion.commit(ctx); err != nil {
				return err
			}
		}
	}
	instances, err := m.instances()
	if err != nil {
		return err
	}
	// Check all ownership boundaries before stopping any service.
	for _, instance := range instances {
		if err := instance.requireOwned(); err != nil {
			return err
		}
		entries, err := os.ReadDir(instance.dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || (name != "config.json" && name != "transaction.json" && name != ".managed-by-vps-panel" && !hy2TemporaryConfigName(name)) {
				return errHY2InstanceOwnership
			}
		}
	}
	for _, instance := range instances {
		active, err := instance.isActive(ctx)
		if err != nil {
			return err
		}
		if active {
			if err := instance.service.Stop(ctx); err != nil {
				return err
			}
		}
		unitExists, err := pathExists(instance.service.Path())
		if err != nil {
			return err
		}
		if unitExists {
			enabled, err := instance.serviceEnabled(ctx, instance.service)
			if err != nil {
				return err
			}
			if enabled {
				if err := instance.service.Disable(ctx); err != nil {
					return err
				}
			}
			if err := os.Remove(instance.service.Path()); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := instance.service.DaemonReload(ctx); err != nil {
			return err
		}
		entries, err := os.ReadDir(instance.dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name() == ".managed-by-vps-panel" {
				continue
			}
			name := entry.Name()
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || (name != "config.json" && name != "transaction.json" && !hy2TemporaryConfigName(name)) {
				return errHY2InstanceOwnership
			}
			if err := os.Remove(filepath.Join(instance.dir, entry.Name())); err != nil {
				return err
			}
		}
		remaining, err := os.ReadDir(instance.dir)
		if err != nil || len(remaining) != 1 || remaining[0].Name() != ".managed-by-vps-panel" {
			return errHY2InstanceOwnership
		}
		if err := os.Remove(instance.markerPath); err != nil {
			return err
		}
		if err := os.Remove(instance.dir); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(m.migrationDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || filepath.Ext(entry.Name()) != ".json" {
			return errHY2InstanceOwnership
		}
		id, err := strconv.ParseInt(strings.TrimSuffix(entry.Name(), ".json"), 10, 64)
		if err != nil || id <= 0 {
			return errHY2InstanceOwnership
		}
		data, exists, err := readOptionalFile(filepath.Join(m.migrationDir, entry.Name()))
		var journal hy2MigrationJournal
		if err != nil || !exists || json.Unmarshal(data, &journal) != nil || journal.ID != id || journal.Version != 1 {
			return errHY2InstanceOwnership
		}
		if err := os.Remove(filepath.Join(m.migrationDir, entry.Name())); err != nil {
			return err
		}
	}
	mode, err := m.modeEnabled()
	if err != nil {
		return err
	}
	if mode {
		if err := os.Remove(m.modePath); err != nil {
			return err
		}
		if err := syncHY2Directory(filepath.Dir(m.modePath)); err != nil {
			return err
		}
	}
	return nil
}

func hy2TemporaryConfigName(name string) bool {
	return strings.HasSuffix(name, ".json") && (strings.HasPrefix(name, ".candidate-") || strings.HasPrefix(name, ".health-"))
}

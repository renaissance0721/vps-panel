package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
	"github.com/renaissance0721/vps-panel/panel/internal/diagnostic"
)

const unsupportedManagedConfigMessage = "managed proxy configuration is not supported by this Agent version"

var (
	errUnsupportedManagedConfig = errors.New(unsupportedManagedConfigMessage)
	errManagedRuntimePurge      = errors.New("managed runtime purge failed")
	errAgentSelfUninstallLaunch = errors.New("Agent self-uninstall launch failed")
	errProbeInheritedResources  = errors.New("probe Agent cannot verify cleanup of existing managed resources; use a standard Agent")
)

const (
	configRequestTimeout = 10 * time.Second
	configApplyTimeout   = 8 * time.Minute
)

type desiredState struct {
	Version                    int64                             `json:"version"`
	ComponentResults           bool                              `json:"component_results"`
	Hysteria2HoppingControl    bool                              `json:"hysteria2_hopping_control"`
	Decommission               bool                              `json:"decommission"`
	BlockChinaInbound          bool                              `json:"block_china_inbound"`
	ChinaInboundWhitelist      []string                          `json:"china_inbound_whitelist"`
	Xray                       desiredXrayState                  `json:"xray"`
	Singbox                    *desiredSingboxState              `json:"singbox,omitempty"`
	Realm                      desiredRealmState                 `json:"realm"`
	Hysteria2Migrations        []agentcontrol.Hysteria2Migration `json:"hysteria2_migrations,omitempty"`
	InactiveHysteria2          []agentcontrol.InactiveHysteria2  `json:"inactive_hysteria2,omitempty"`
	Hysteria2InventoryComplete bool                              `json:"hysteria2_inventory_complete,omitempty"`
}

type desiredSingboxState struct {
	Enabled bool           `json:"enabled"`
	Purge   bool           `json:"purge"`
	Proxies []desiredProxy `json:"proxies"`
}

type desiredXrayState struct {
	Enabled            bool           `json:"enabled"`
	Purge              bool           `json:"purge"`
	OutboundPreference string         `json:"outbound_preference"`
	Proxies            []desiredProxy `json:"proxies"`
}

type desiredProxy struct {
	ID          int64               `json:"id"`
	Listen      string              `json:"listen"`
	Port        int                 `json:"port"`
	Protocol    string              `json:"protocol"`
	Transport   string              `json:"transport,omitempty"`
	Security    string              `json:"security,omitempty"`
	ServerFlow  string              `json:"server_flow,omitempty"`
	ServerName  string              `json:"server_name,omitempty"`
	TLS         *desiredTLS         `json:"tls,omitempty"`
	Reality     *desiredReality     `json:"reality,omitempty"`
	Shadowsocks *desiredShadowsocks `json:"shadowsocks,omitempty"`
	Hysteria2   *desiredHysteria2   `json:"hysteria2,omitempty"`
	Clients     []desiredClient     `json:"clients"`
}

type desiredHysteria2 struct {
	UpMbps             int    `json:"up_mbps,omitempty"`
	DownMbps           int    `json:"down_mbps,omitempty"`
	ObfsPassword       string `json:"obfs_password,omitempty"`
	PortHoppingEnabled bool   `json:"port_hopping_enabled,omitempty"`
	PortHoppingStart   int    `json:"port_hopping_start,omitempty"`
	PortHoppingEnd     int    `json:"port_hopping_end,omitempty"`
}

type desiredShadowsocks struct {
	Method   string `json:"method"`
	Network  string `json:"network"`
	Password string `json:"password"`
}

type desiredTLS struct {
	Mode        string `json:"mode"`
	Certificate string `json:"certificate,omitempty"`
	PrivateKey  string `json:"private_key,omitempty"`
}

type desiredReality struct {
	Target     string `json:"target"`
	PrivateKey string `json:"private_key"`
	ShortID    string `json:"short_id"`
}

type desiredClient struct {
	ID       int64  `json:"id"`
	StatsID  string `json:"stats_id"`
	UUID     string `json:"uuid,omitempty"`
	Password string `json:"password,omitempty"`
}

type desiredRealmState struct {
	Enabled bool           `json:"enabled"`
	Purge   bool           `json:"purge"`
	Relays  []desiredRelay `json:"relays"`
}

type desiredRelay struct {
	ID            int64  `json:"id"`
	ListenAddress string `json:"listen_address"`
	ListenPort    int    `json:"listen_port"`
	TargetHost    string `json:"target_host"`
	TargetPort    int    `json:"target_port"`
	Network       string `json:"network"`
}

type configResult struct {
	Version             int64                                   `json:"version"`
	Status              string                                  `json:"status"`
	Message             string                                  `json:"message"`
	Components          map[string]string                       `json:"components,omitempty"`
	Hysteria2Migrations []agentcontrol.Hysteria2MigrationResult `json:"hysteria2_migrations,omitempty"`
}

type configSynchronizer struct {
	config                config
	client                *http.Client
	applyState            func(context.Context, desiredState) error
	applyDecommission     func(context.Context, desiredState) error
	prepareSelfUninstall  func() (*preparedSelfUninstall, error)
	renewCertificates     func(context.Context) error
	refreshHopping        func(context.Context, desiredState) error
	diagnoseState         func(context.Context, desiredState) []diagnostic.Check
	chinaFirewall         *chinaInboundFirewall
	now                   func() time.Time
	mu                    sync.Mutex
	lastSuccessfulVersion int64
	lastSuccessfulState   desiredState
	hasSuccessfulState    bool
	firewallRetryVersion  int64
	firewallRetryAt       time.Time
	firewallRetryDelay    time.Duration
	components            map[string]string
	hy2Results            []agentcontrol.Hysteria2MigrationResult
}

func newConfigSynchronizer(value config, client *http.Client) *configSynchronizer {
	xray := newXrayManager()
	realm := newRealmManager()
	chinaFirewall := newChinaInboundFirewall()
	acme := xray.acme
	singboxACME := newACMEManager()
	singboxACME.certDir = managedSingboxACMECertDir
	singboxACME.homeDir = "/var/lib/vps-panel/acme-singbox"
	singbox := newSingboxManager(singboxACME)
	hopping := newHY2HoppingManager()
	hy2 := newHY2Runtime(singbox, xray, hopping)
	runner := newAgentDiagnosticRunner(xray, realm)
	runner.hy2 = hy2
	var synchronizer *configSynchronizer
	pendingCertificates := map[string]map[string]bool{"xray": {}, "sing-box": {}}
	synchronizer = &configSynchronizer{config: value, client: client, renewCertificates: func(ctx context.Context) error {
		if !synchronizer.hasSuccessfulState {
			return nil
		}
		return renewManagedCertificates(ctx, synchronizer.lastSuccessfulState, xray, singbox, hy2, pendingCertificates)
	}, refreshHopping: func(ctx context.Context, state desiredState) error {
		rules, err := hysteriaHoppingRulesForState(state)
		if err != nil {
			return err
		}
		return hopping.apply(ctx, rules)
	}, diagnoseState: runner.run, chinaFirewall: chinaFirewall, now: time.Now, prepareSelfUninstall: prepareAgentSelfUninstall, applyState: func(ctx context.Context, state desiredState) error {
		isolated, err := hy2.needed(ctx, state)
		if err != nil {
			return err
		}
		if isolated {
			values, err := isolatedHY2Proxies(state)
			if err != nil {
				return err
			}
			// Upgrade and validate shared binaries before the shared Xray
			// manager can replace them independently of isolated instances.
			synchronizer.components = nil
			if err := hy2.prepareBinaries(ctx, state, values); err != nil {
				return err
			}
			shared := state
			shared.Xray.Proxies = nil
			keepXrayBinary := false
			for _, proxy := range state.Xray.Proxies {
				if proxy.Protocol == "hysteria2" {
					keepXrayBinary = true
				} else {
					shared.Xray.Proxies = append(shared.Xray.Proxies, proxy)
				}
			}
			for _, migration := range state.Hysteria2Migrations {
				keepXrayBinary = keepXrayBinary || migration.TargetKernel == "xray" || migration.SourceKernel == "xray"
			}
			instances, err := hy2.instances()
			if err != nil {
				return err
			}
			for _, instance := range instances {
				keepXrayBinary = keepXrayBinary || instance.kernel == "xray"
			}
			shared.Xray.Enabled = len(shared.Xray.Proxies) != 0
			if keepXrayBinary {
				shared.Xray.Purge = false
			}
			applyXray := func(ctx context.Context, _ desiredState) error { return xray.apply(ctx, shared) }
			applyRealm := realm.apply
			deferMigration := false
			{
				var xrayCandidate, realmCandidate []byte
				if shared.Xray.Enabled {
					xrayCandidate, err = renderManagedXrayConfig(shared.Xray.Proxies, shared.Xray.OutboundPreference)
					if err != nil {
						return err
					}
				}
				if state.Realm.Enabled {
					realmCandidate, err = renderManagedRealmConfig(state.Realm.Relays)
					if err != nil {
						return err
					}
				}
				xrayMatches, err := managedConfigurationMatches(ctx, xray.configPath, shared.Xray.Enabled, shared.Xray.Purge, xrayCandidate, xray.serviceManager())
				if err != nil {
					return err
				}
				realmMatches, err := managedConfigurationMatches(ctx, realm.configPath, state.Realm.Enabled, state.Realm.Purge, realmCandidate, realm.serviceManager())
				if err != nil {
					return err
				}
				if xrayMatches {
					applyXray = func(ctx context.Context, _ desiredState) error {
						return xray.reconcileFirewall(ctx, expectedProxyFirewallRules(shared.Xray.Proxies))
					}
					xray.acmeDomains = nil
					for _, proxy := range shared.Xray.Proxies {
						if proxy.Security == "tls" && desiredTLSMode(proxy.TLS) == "acme" {
							xray.acmeDomains = append(xray.acmeDomains, proxy.ServerName)
						}
					}
				} else if len(state.Hysteria2Migrations) != 0 && !shared.Xray.Purge {
					deferMigration = true
				}
				if realmMatches {
					applyRealm = func(ctx context.Context, _ desiredRealmState) error {
						return realm.reconcileFirewall(ctx, expectedRealmFirewallRules(state.Realm.Relays))
					}
				} else if len(state.Hysteria2Migrations) != 0 && !state.Realm.Purge {
					deferMigration = true
				}
			}
			synchronizer.components, err = applyManagedComponents(ctx, state, applyXray, applyRealm, chinaFirewall)
			if err != nil {
				synchronizer.components["singbox"] = "unknown"
				synchronizer.components["hy2_instances"] = "unknown"
				synchronizer.components["hy2_port_hopping"] = "unknown"
				return err
			}
			if deferMigration {
				synchronizer.components["singbox"] = "unknown"
				synchronizer.components["hy2_instances"] = "unknown"
				synchronizer.components["hy2_port_hopping"] = "unknown"
				return errors.New("other managed configuration changed; Hysteria2 migration will retry after synchronization")
			}
			synchronizer.hy2Results, err = hy2.apply(ctx, state, func(ctx context.Context) error { return synchronizer.refreshHopping(ctx, state) })
			if err != nil {
				synchronizer.components["singbox"] = "failed"
				synchronizer.components["hy2_instances"] = "failed"
				synchronizer.components["hy2_port_hopping"] = "failed"
				return err
			}
			synchronizer.components["singbox"] = "success"
			synchronizer.components["hy2_instances"] = "success"
			synchronizer.components["hy2_port_hopping"] = "success"
			if keepXrayBinary && state.Xray.Purge && !state.Xray.Enabled && len(state.Hysteria2Migrations) == 0 {
				remaining, err := hy2.instances()
				if err != nil {
					return err
				}
				used := false
				for _, instance := range remaining {
					used = used || instance.kernel == "xray"
				}
				if !used {
					if err := xray.purge(ctx); err != nil {
						synchronizer.components["xray"] = "failed"
						return err
					}
				}
			}
			return nil
		}
		synchronizer.components, err = applyManagedComponents(ctx, state, xray.apply, realm.apply, chinaFirewall)
		return errors.Join(err, applySingboxAndHopping(ctx, state, singbox, synchronizer.refreshHopping, synchronizer.components))
	}, applyDecommission: func(ctx context.Context, state desiredState) error {
		if state.BlockChinaInbound || state.Xray.Enabled || !state.Xray.Purge || len(state.Xray.Proxies) != 0 ||
			state.Realm.Enabled || !state.Realm.Purge || len(state.Realm.Relays) != 0 {
			return errUnsupportedManagedConfig
		}
		if err := chinaFirewall.cleanupChecked(ctx, true, true); err != nil {
			return err
		}
		if err := hopping.purgeChecked(ctx, true); err != nil {
			return err
		}
		firewalls := []*proxyFirewall{newProxyFirewall(), newRealmFirewall(), newSingboxFirewall()}
		for _, firewall := range firewalls {
			if err := firewall.purgeNFTChecked(ctx, true); err != nil {
				return err
			}
		}
		if err := hy2.purge(ctx); err != nil {
			return err
		}
		if err := xray.purge(ctx); err != nil {
			return err
		}
		if err := realm.purge(ctx); err != nil {
			return err
		}
		if err := hopping.purgeChecked(ctx, false); err != nil {
			return err
		}
		if err := singbox.purge(ctx); err != nil {
			return err
		}
		for _, firewall := range firewalls {
			if err := firewall.purgeNFTChecked(ctx, false); err != nil {
				return err
			}
		}
		if err := chinaFirewall.purge(ctx); err != nil {
			return err
		}
		if acme != nil {
			if err := acme.purge(ctx); err != nil {
				return err
			}
		}
		if err := singboxACME.purge(ctx); err != nil {
			return err
		}
		log.Print("Managed firewall cleanup complete")
		return nil
	}}
	return synchronizer
}

func newLiteConfigSynchronizer(value config, client *http.Client) *configSynchronizer {
	xray := newXrayManager()
	xray.acme = nil
	realm := newRealmManager()
	return &configSynchronizer{
		config: value,
		client: client,
		now:    time.Now,
		applyState: func(ctx context.Context, state desiredState) error {
			if err := validateLiteDesiredState(state); err != nil {
				return err
			}
			return errors.Join(xray.apply(ctx, state), realm.apply(ctx, state.Realm))
		},
		applyDecommission: func(context.Context, desiredState) error {
			return errUnsupportedManagedConfig
		},
	}
}

func validateLiteDesiredState(state desiredState) error {
	if state.BlockChinaInbound || state.Singbox != nil || len(state.Hysteria2Migrations) != 0 {
		return errUnsupportedManagedConfig
	}
	for _, proxy := range state.Xray.Proxies {
		if proxy.Protocol == "hysteria2" {
			return errUnsupportedManagedConfig
		}
		if proxy.Security == "tls" && desiredTLSMode(proxy.TLS) == "acme" {
			return errUnsupportedManagedConfig
		}
	}
	return nil
}

func newProbeConfigSynchronizer(value config, client *http.Client) *configSynchronizer {
	return &configSynchronizer{
		config:               value,
		client:               client,
		now:                  time.Now,
		prepareSelfUninstall: prepareAgentSelfUninstall,
		applyState: func(_ context.Context, state desiredState) error {
			return validateProbeDesiredState(state)
		},
		applyDecommission: func(ctx context.Context, state desiredState) error {
			if err := validateProbeDesiredState(state); err != nil {
				return err
			}
			return verifyProbeCleanup(ctx, "/", inspectOwnedNFTNative)
		},
	}
}

func validateProbeDesiredState(state desiredState) error {
	if state.BlockChinaInbound ||
		state.Xray.Enabled || len(state.Xray.Proxies) != 0 ||
		state.Singbox != nil || len(state.Hysteria2Migrations) != 0 ||
		state.Realm.Enabled || len(state.Realm.Relays) != 0 {
		return errUnsupportedManagedConfig
	}
	return nil
}

func hysteriaHoppingRulesForState(state desiredState) ([]hy2HoppingRule, error) {
	var proxies []desiredProxy
	if state.Singbox != nil {
		proxies = append(proxies, state.Singbox.Proxies...)
	}
	for _, proxy := range state.Xray.Proxies {
		if proxy.Protocol == "hysteria2" {
			proxies = append(proxies, proxy)
		}
	}
	seen := make(map[int64]bool, len(proxies))
	for _, proxy := range proxies {
		if seen[proxy.ID] {
			return nil, errUnsupportedManagedConfig
		}
		seen[proxy.ID] = true
	}
	rules, err := hy2HoppingRules(proxies)
	if err != nil {
		return nil, err
	}
	if err = checkHoppingManagedListeners(rules, state); err != nil {
		return nil, err
	}
	return rules, nil
}

// During a Hy2 migration, avoid restarting unrelated shared services merely
// because their listener health checks are transient. Changed shared configs
// are synchronized first and the migration is retried on the next poll.
func managedConfigurationMatches(ctx context.Context, path string, enabled, purge bool, candidate []byte, service serviceManager) (bool, error) {
	if purge {
		return false, nil
	}
	current, exists, err := readOptionalFile(path)
	if err != nil {
		return false, err
	}
	if enabled && (!exists || !bytes.Equal(current, candidate)) || !enabled && exists {
		return false, nil
	}
	unitExists, err := pathExists(service.Path())
	if err != nil {
		return false, err
	}
	if !unitExists {
		return !enabled, nil
	}
	active, err := (&hy2Instance{service: service}).isActive(ctx)
	if err != nil {
		return false, err
	}
	return active == enabled, nil
}

func checkHoppingManagedListeners(rules []hy2HoppingRule, state desiredState) error {
	for _, rule := range rules {
		for _, proxy := range state.Xray.Proxies {
			if proxy.Protocol != "vless" && proxy.Port >= rule.start && proxy.Port <= rule.end {
				return errHoppingConflict
			}
		}
		for _, relay := range state.Realm.Relays {
			if relay.Network != "tcp" && relay.ListenPort >= rule.start && relay.ListenPort <= rule.end {
				return errHoppingConflict
			}
		}
	}
	return nil
}

func applySingboxAndHopping(ctx context.Context, state desiredState, singbox *singboxManager, refresh func(context.Context, desiredState) error, components map[string]string) error {
	var previous []byte
	var hadPrevious bool
	var previousDomains []string
	if state.Hysteria2HoppingControl && state.Singbox != nil {
		var err error
		previous, hadPrevious, err = readOptionalFile(singbox.configPath)
		if err != nil {
			components["singbox"], components["hy2_port_hopping"] = "failed", "unknown"
			return fmt.Errorf("%w: read previous configuration", errSingboxConfigWrite)
		}
		previousDomains = append([]string(nil), singbox.domains...)
	}
	if state.Singbox != nil {
		if err := singbox.apply(ctx, *state.Singbox); err != nil {
			components["singbox"] = "failed"
			if state.Hysteria2HoppingControl {
				components["hy2_port_hopping"] = "unknown"
			}
			return err
		}
		components["singbox"] = "success"
	}
	if !state.Hysteria2HoppingControl {
		return nil
	}
	if err := refresh(ctx, state); err != nil {
		components["hy2_port_hopping"] = "failed"
		if errors.Is(err, errHoppingUnsupported) {
			components["hy2_port_hopping"] = "unsupported"
		}
		if state.Singbox != nil {
			current, exists, readErr := readOptionalFile(singbox.configPath)
			if readErr != nil {
				components["singbox"] = "failed"
				return errors.Join(err, errSingboxConfigWrite)
			}
			if exists != hadPrevious || !bytes.Equal(previous, current) {
				err = singbox.rollback(ctx, previous, hadPrevious, err)
				singbox.domains = previousDomains
				components["singbox"] = "failed"
			}
		}
		return err
	}
	components["hy2_port_hopping"] = "success"
	return nil
}

func applyManagedComponents(ctx context.Context, state desiredState, applyXray func(context.Context, desiredState) error, applyRealm func(context.Context, desiredRealmState) error, firewall *chinaInboundFirewall) (map[string]string, error) {
	xrayErr := applyXray(ctx, state)
	realmErr := applyRealm(ctx, state.Realm)
	firewallErr := firewall.apply(ctx, state)
	status := func(err error) string {
		if err == nil {
			return "success"
		}
		return "failed"
	}
	chinaStatus := status(firewallErr)
	if firewall.legacyUnverified {
		chinaStatus = "unknown"
	}
	if state.BlockChinaInbound && (errors.Is(firewallErr, errChinaNFTPrivileges) || errors.Is(firewallErr, errChinaNFTKernel) || errors.Is(firewallErr, errManagedChinaInboundRequiresNFT)) {
		chinaStatus = "unsupported"
	}
	environment := probeChinaFirewall(ctx, firewall)
	return map[string]string{"xray": status(xrayErr), "realm": status(realmErr), "china_firewall": chinaStatus, "firewall_environment": environment}, errors.Join(xrayErr, realmErr, firewallErr)
}

func (s *configSynchronizer) diagnose(ctx context.Context, requestID string) diagnostic.Result {
	startedAt := s.now()
	state, err := s.fetch(ctx)
	checks := make([]diagnostic.Check, 0)
	if err != nil {
		checks = append(checks,
			diagnostic.Check{Code: "config.desired_state", Status: diagnostic.StatusFail, Detail: "无法读取当前 desired state：" + err.Error()},
			diagnostic.Check{Code: "xray.service", Status: diagnostic.StatusSkipped, Detail: "无法读取当前 desired state，未执行 Xray 检查"},
			diagnostic.Check{Code: "xray.config", Status: diagnostic.StatusSkipped, Detail: "无法读取当前 desired state，未执行 Xray 配置检查"},
			diagnostic.Check{Code: "realm.service", Status: diagnostic.StatusSkipped, Detail: "无法读取当前 desired state，未执行 Realm 检查"},
		)
	} else {
		checks = s.diagnoseState(ctx, state)
	}
	return diagnostic.Result{
		Type: "diagnostic_result", RequestID: requestID, StartedAt: startedAt.Unix(),
		DurationMS: time.Since(startedAt).Milliseconds(), Checks: checks,
	}
}

func (s *configSynchronizer) sync(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	fetchContext, cancelFetch := context.WithTimeout(ctx, configRequestTimeout)
	state, err := s.fetch(fetchContext)
	cancelFetch()
	if err != nil {
		return err
	}
	if state.Version == s.lastSuccessfulVersion {
		if !state.Hysteria2HoppingControl || s.refreshHopping == nil {
			return nil
		}
		refreshCtx, cancelRefresh := context.WithTimeout(ctx, configRequestTimeout)
		refreshErr := s.refreshHopping(refreshCtx, state)
		cancelRefresh()
		if refreshErr == nil {
			return nil
		}
		s.lastSuccessfulVersion = 0
	}
	if state.Version == s.firewallRetryVersion && s.now().Before(s.firewallRetryAt) {
		return nil
	}

	applyContext, cancelApply := context.WithTimeout(ctx, configApplyTimeout)
	var applyErr error
	var prepared *preparedSelfUninstall
	if state.Decommission {
		prepared, applyErr = s.prepareSelfUninstall()
		if applyErr != nil {
			applyErr = fmt.Errorf("%w: %v", errAgentSelfUninstallLaunch, applyErr)
		} else {
			applyErr = s.applyDecommission(applyContext, state)
			if applyErr != nil {
				prepared.cleanup()
				prepared = nil
			}
		}
	} else {
		s.components = nil
		s.hy2Results = nil
		applyErr = s.applyState(applyContext, state)
	}
	cancelApply()
	result := configResult{Version: state.Version, Status: "success"}
	result.Hysteria2Migrations = s.hy2Results
	if state.ComponentResults && !state.Decommission {
		result.Components = s.components
	}
	if applyErr != nil {
		result.Status = "failed"
		result.Message = desiredStateErrorMessage(applyErr)
	} else if !state.Decommission {
		s.lastSuccessfulState = state
		s.hasSuccessfulState = true
	}
	reportContext, cancelReport := context.WithTimeout(ctx, configRequestTimeout)
	err = s.report(reportContext, result)
	cancelReport()
	if err != nil {
		if prepared != nil {
			prepared.cleanup()
		}
		return err
	}
	if applyErr != nil {
		joined, multiple := applyErr.(interface{ Unwrap() []error })
		firewallOnly := !multiple || len(joined.Unwrap()) == 1
		if firewallOnly && (errors.Is(applyErr, errManagedChinaInboundFirewall) || errors.Is(applyErr, errManagedChinaInboundRequiresNFT) || errors.Is(applyErr, errChinaNFTPrivileges) || errors.Is(applyErr, errChinaNFTKernel)) {
			if state.Version != s.firewallRetryVersion {
				s.firewallRetryDelay = 0
			}
			minimum := 30 * time.Second
			if errors.Is(applyErr, errChinaNFTPrivileges) || errors.Is(applyErr, errChinaNFTKernel) || errors.Is(applyErr, errManagedChinaInboundRequiresNFT) {
				minimum = 5 * time.Minute
			}
			s.firewallRetryDelay = min(max(minimum, s.firewallRetryDelay*2), 30*time.Minute)
			s.firewallRetryVersion = state.Version
			s.firewallRetryAt = s.now().Add(s.firewallRetryDelay)
		}
		return applyErr
	}
	s.firewallRetryVersion = 0
	s.firewallRetryAt = time.Time{}
	s.firewallRetryDelay = 0
	if prepared != nil {
		if err := prepared.activate(); err != nil {
			prepared.cleanup()
			return fmt.Errorf("%w: %v", errAgentSelfUninstallLaunch, err)
		}
		log.Print("Agent self-uninstall scheduled")
	}
	if len(result.Hysteria2Migrations) != 0 {
		// Fetch once more so that the Panel's confirmed kernel is observed
		// before the coordinator discards its rollback journal.
		s.lastSuccessfulVersion = 0
	} else {
		s.lastSuccessfulVersion = state.Version
	}
	return nil
}

func (s *configSynchronizer) capabilitiesChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSuccessfulVersion = 0
	s.firewallRetryVersion = 0
	s.firewallRetryAt = time.Time{}
	s.firewallRetryDelay = 0
}

func (s *configSynchronizer) renew(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.renewCertificates == nil {
		return nil
	}
	return s.renewCertificates(ctx)
}

func (s *configSynchronizer) refreshChinaPrefixes(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chinaFirewall == nil || !s.hasSuccessfulState || !s.lastSuccessfulState.BlockChinaInbound {
		return nil
	}
	return s.chinaFirewall.refresh(ctx, s.lastSuccessfulState)
}

func (s *configSynchronizer) fetch(ctx context.Context) (desiredState, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.config.PanelURL+"/api/agent/config", nil)
	if err != nil {
		return desiredState{}, fmt.Errorf("create Agent config request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+s.config.AgentToken)
	response, err := s.client.Do(request)
	if err != nil {
		return desiredState{}, fmt.Errorf("fetch Agent config: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return desiredState{}, panelConfigResponseError(response, s.config.AgentToken)
	}
	var state desiredState
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&state); err != nil {
		return desiredState{}, fmt.Errorf("decode Agent config: %w", err)
	}
	if state.Version <= 0 {
		return desiredState{}, errors.New("Panel returned an invalid Agent config version")
	}
	return state, nil
}

func panelConfigResponseError(response *http.Response, agentToken string) error {
	const maxBodyBytes = 4 << 10
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes+1))
	if readErr != nil {
		return fmt.Errorf("Panel rejected Agent config request: %s", response.Status)
	}
	truncated := len(body) > maxBodyBytes
	if truncated {
		body = body[:maxBodyBytes]
	}
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil {
		if detail := safePanelErrorDetail(payload.Error, agentToken); detail != "" {
			return fmt.Errorf("Panel rejected Agent config request: %s: %s", response.Status, detail)
		}
	}
	contentType := strings.ToLower(response.Header.Get("Content-Type"))
	if !truncated && len(body) <= 512 && strings.HasPrefix(contentType, "text/plain") && utf8.Valid(body) {
		detail := strings.Join(strings.Fields(string(body)), " ")
		if !strings.ContainsAny(detail, "<>") {
			if detail = safePanelErrorDetail(detail, agentToken); detail != "" {
				return fmt.Errorf("Panel rejected Agent config request: %s: %s", response.Status, detail)
			}
		}
	}
	return fmt.Errorf("Panel rejected Agent config request: %s", response.Status)
}

func safePanelErrorDetail(value, agentToken string) string {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" || (agentToken != "" && strings.Contains(value, agentToken)) {
		return ""
	}
	runes := []rune(value)
	if len(runes) > 512 {
		value = string(runes[:512]) + "…"
	}
	return value
}

func (s *configSynchronizer) report(ctx context.Context, result configResult) error {
	body, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode Agent config result: %w", err)
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, s.config.PanelURL+"/api/agent/config/result", bytes.NewReader(body),
	)
	if err != nil {
		return fmt.Errorf("create Agent config result request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+s.config.AgentToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("report Agent config result: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("Panel rejected Agent config result: %s", response.Status)
	}
	return nil
}

func desiredStateErrorMessage(err error) string {
	for _, publicError := range []error{
		errUnsupportedInitSystem,
		errUnsupportedManagedConfig,
		errManagedXrayDownload,
		errManagedXrayChecksum,
		errManagedXrayValidation,
		errManagedXrayStart,
		errManagedXrayHealth,
		errManagedXrayStop,
		errManagedXrayConflict,
		errManagedXrayArch,
		errManagedProxyFirewall,
		errManagedACME,
		errManagedRealmDownload,
		errManagedRealmChecksum,
		errManagedRealmValidation,
		errManagedRealmStart,
		errManagedRealmHealth,
		errManagedRealmStop,
		errManagedRealmConflict,
		errManagedRealmArch,
		errManagedRealmFirewall,
		errSingboxDownload,
		errSingboxChecksum,
		errSingboxValidation,
		errSingboxStart,
		errSingboxHealth,
		errSingboxTLS,
		errSingboxArchitecture,
		errSingboxConflict,
		errSingboxBinary,
		errSingboxInstall,
		errSingboxConfigWrite,
		errSingboxTLSSetup,
		errSingboxServiceSetup,
		errHoppingUnsupported,
		errHoppingLegacyInspect,
		errHoppingLegacyConflict,
		errHoppingNATInspect,
		errHoppingNATConflict,
		errHoppingConnected,
		errHoppingConflict,
		errHoppingApply,
		errManagedChinaInboundRequiresNFT,
		errChinaNFTCleanup,
		errChinaNFTTooLarge,
		errChinaNFTInterval,
		errChinaNFTPrivileges,
		errChinaNFTKernel,
		errChinaNFTLoad,
		errChinaNFTActivation,
		errChinaNFTInspect,
		errChinaNFTApply,
		errManagedChinaInboundFirewall,
		errManagedRuntimePurge,
		errAgentSelfUninstallLaunch,
		errProbeInheritedResources,
	} {
		if err.Error() == publicError.Error() || errors.Is(err, publicError) {
			return publicError.Error()
		}
	}
	return "managed runtime apply failed"
}

func attemptConfigSync(ctx context.Context, synchronizer *configSynchronizer) {
	if err := synchronizer.sync(ctx); err != nil && ctx.Err() == nil {
		log.Printf("Agent config sync failed: %v", err)
	}
}

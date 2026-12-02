package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
	"github.com/renaissance0721/vps-panel/panel/internal/diagnostic"
	"github.com/renaissance0721/vps-panel/panel/internal/monitor"
)

const defaultConfigPath = "/etc/vps-panel-agent/config.json"

var agentVersion = "dev"

var (
	agentHeartbeatInterval     = 10 * time.Second
	agentMetricsInterval       = 5 * time.Second
	agentConfigPollInterval    = 30 * time.Second
	agentClientTrafficInterval = 15 * time.Second
	publicIPv4RefreshInterval  = 45 * time.Minute
	dialAgentWebSocket         = websocket.Dial
	writeAgentHeartbeat        = sendHeartbeat
	writeAgentMetrics          = sendMetrics
	newAgentMetrics                 = newMetricsCollector
	newAgentConfigSynchronizer      = newConfigSynchronizer
	newAgentLiteConfigSynchronizer  = newLiteConfigSynchronizer
	newAgentProbeConfigSynchronizer = newProbeConfigSynchronizer
	collectAgentMetrics            = func(collector *metricsCollector) (metricsMessage, bool) {
		return collector.collect()
	}
	waitAgentReconnect = waitForReconnect
)

const (
	initialReconnectDelay = time.Second
	maximumReconnectDelay = 30 * time.Second
)

var agentCapabilities = []string{
	monitor.CapabilityTCP,
	monitor.CapabilityICMP,
	agentcontrol.CapabilityProxyVLESSACME,
	agentcontrol.CapabilityProxyVLESSManual,
	agentcontrol.CapabilityProxyVLESSReality,
	agentcontrol.CapabilityProxyShadowsocks,
	agentcontrol.CapabilityProxyHysteria2,
	agentcontrol.CapabilityRelayRealm,
	agentcontrol.CapabilityOutboundPreference,
	agentcontrol.CapabilityMetrics,
	agentcontrol.CapabilityClientTraffic,
	agentcontrol.CapabilityDiagnosticsV1,
	agentcontrol.CapabilitySelfUpgrade,
	agentcontrol.CapabilityFirewallCNBlock,
	agentcontrol.CapabilityFirewallCNWhitelist,
	agentcontrol.CapabilityComponentResults,
	agentcontrol.CapabilityManagedRuntimePurge,
	agentcontrol.CapabilitySelfDecommission,
}

type agentMode int

const (
	agentModeStandard agentMode = iota
	agentModeLite
	agentModeProbe
)

var agentLiteCapabilities = []string{
	agentcontrol.CapabilityProxyVLESSManual,
	agentcontrol.CapabilityProxyVLESSReality,
	agentcontrol.CapabilityProxyShadowsocks,
	agentcontrol.CapabilityRelayRealm,
	agentcontrol.CapabilityOutboundPreference,
	agentcontrol.CapabilityMetrics,
	agentcontrol.CapabilitySelfUpgrade,
	agentcontrol.CapabilityManagedRuntimePurge,
}

var agentProbeCapabilities = []string{
	monitor.CapabilityTCP,
	monitor.CapabilityICMP,
	agentcontrol.CapabilityMetrics,
	agentcontrol.CapabilitySelfUpgrade,
	agentcontrol.CapabilityManagedRuntimePurge,
	agentcontrol.CapabilitySelfDecommission,
}

func detectedAgentCapabilities(ctx context.Context) []string {
	capabilities := capabilitiesWithHopping(agentCapabilitiesForFirewallEnvironment(probeChinaFirewall(ctx, newChinaInboundFirewall())), newHY2HoppingManager().probe(ctx))
	return capabilitiesWithHY2Runtime(capabilities, probeHY2Runtime(ctx))
}

func capabilitiesWithHopping(capabilities []string, families [2]bool) []string {
	if families[0] || families[1] {
		capabilities = append(capabilities, agentcontrol.CapabilityHysteria2PortHopping)
	}
	if families[0] {
		capabilities = append(capabilities, agentcontrol.CapabilityHysteria2HoppingIPv4)
	}
	if families[1] {
		capabilities = append(capabilities, agentcontrol.CapabilityHysteria2HoppingIPv6)
	}
	return capabilities
}

func agentCapabilitiesForFirewallEnvironment(environment string) []string {
	if environment == "supported" {
		return append([]string(nil), agentCapabilities...)
	}
	capabilities := make([]string, 0, len(agentCapabilities))
	for _, capability := range agentCapabilities {
		if capability != agentcontrol.CapabilityFirewallCNBlock && capability != agentcontrol.CapabilityFirewallCNWhitelist {
			capabilities = append(capabilities, capability)
		}
	}
	return capabilities
}

type registrationRequest struct {
	EnrollmentToken     string   `json:"enrollment_token"`
	AgentVersion        string   `json:"agent_version"`
	ExistingConfig      bool     `json:"existing_config"`
	AgentImplementation string   `json:"agent_implementation"`
	AgentAPIVersion     int      `json:"agent_api_version"`
	AgentCapabilities   []string `json:"agent_capabilities"`
}

type registrationResponse struct {
	AgentID    int64  `json:"agent_id"`
	ServerID   int64  `json:"server_id"`
	AgentToken string `json:"agent_token"`
}

type config struct {
	PanelURL   string `json:"panel_url"`
	ServerID   int64  `json:"server_id"`
	AgentID    int64  `json:"agent_id"`
	AgentToken string `json:"agent_token"`
}

type publicIPState struct {
	detect    func(context.Context) string
	value     string
	checkedAt time.Time
}

func main() {
	log.SetFlags(0)
	if err := run(os.Args[1:]); err != nil {
		log.Printf("vps-panel-agent: %v", err)
		os.Exit(1)
	}
}

func run(arguments []string) error {
	if len(arguments) == 1 && (arguments[0] == "version" || arguments[0] == "--version") {
		fmt.Printf("vps-panel-agent %s\n", agentVersion)
		return nil
	}
	if len(arguments) > 0 && arguments[0] == "register" {
		return runRegistration(arguments[1:])
	}
	if len(arguments) > 0 && arguments[0] == "_apply-upgrade" {
		return runApplyUpgrade(arguments[1:])
	}
	if len(arguments) == 1 && arguments[0] == "_self-uninstall" {
		return runAgentSelfUninstall()
	}
	mode := agentModeStandard
	if len(arguments) == 1 && arguments[0] == "--lite" {
		mode = agentModeLite
	} else if len(arguments) == 1 && arguments[0] == "--probe" {
		mode = agentModeProbe
	} else if len(arguments) != 0 {
		return errors.New("usage: vps-panel-agent [--lite | --probe | version | register [--lite | --probe] --server URL --token TOKEN]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	publicIPv4Client := newPublicIPv4HTTPClient()
	publicIPv6Client := newPublicIPv6HTTPClient()
	return connectAgentForMode(ctx, defaultConfigPath, mode, func(ctx context.Context) string {
		return detectPublicIPv4(ctx, publicIPv4Client, publicIPv4Endpoint)
	}, func(ctx context.Context) string {
		return detectPublicIPv6(ctx, publicIPv6Client, publicIPv6Endpoint)
	})
}

func runApplyUpgrade(arguments []string) error {
	flags := flag.NewFlagSet("_apply-upgrade", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	stagedPath := flags.String("staged", "", "staged Agent binary")
	targetVersion := flags.String("target", "", "target Agent version")
	if err := flags.Parse(arguments); err != nil || flags.NArg() != 0 {
		return errors.New("invalid Agent upgrade helper arguments")
	}
	value, configErr := readAgentConfig(defaultConfigPath)
	err := applyStagedAgentUpgrade(*stagedPath, *targetVersion)
	if err != nil && configErr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		reportAgentUpgradeFailure(ctx, &http.Client{Timeout: 10 * time.Second}, value, *targetVersion, err)
		cancel()
	}
	return err
}

func runRegistration(arguments []string) error {
	flags := flag.NewFlagSet("register", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	serverURL := flags.String("server", "", "Panel URL")
	enrollmentToken := flags.String("token", "", "one-time enrollment token")
	lite := flags.Bool("lite", false, "register as VPS Panel Agent Lite")
	probe := flags.Bool("probe", false, "register as VPS Panel Agent Probe")
	if err := flags.Parse(arguments); err != nil {
		return fmt.Errorf("parse registration arguments: %w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected registration argument")
	}
	if *lite && *probe {
		return errors.New("--lite and --probe cannot be combined")
	}
	mode := agentModeStandard
	if *lite {
		mode = agentModeLite
	} else if *probe {
		mode = agentModeProbe
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := registerAgentForMode(
		ctx,
		&http.Client{Timeout: 30 * time.Second},
		*serverURL,
		*enrollmentToken,
		defaultConfigPath,
		mode,
	)
	if err != nil {
		return err
	}
	fmt.Println("Agent registered successfully.")
	return nil
}

func registerAgent(
	ctx context.Context,
	client *http.Client,
	panelURL string,
	enrollmentToken string,
	configPath string,
) (config, error) {
	return registerAgentForMode(ctx, client, panelURL, enrollmentToken, configPath, agentModeStandard)
}

func registerAgentWithMode(
	ctx context.Context,
	client *http.Client,
	panelURL string,
	enrollmentToken string,
	configPath string,
	lite bool,
) (config, error) {
	mode := agentModeStandard
	if lite {
		mode = agentModeLite
	}
	return registerAgentForMode(ctx, client, panelURL, enrollmentToken, configPath, mode)
}

func registerAgentForMode(
	ctx context.Context,
	client *http.Client,
	panelURL string,
	enrollmentToken string,
	configPath string,
	mode agentMode,
) (config, error) {
	panelURL, err := normalizePanelURL(panelURL)
	if err != nil {
		return config{}, err
	}
	if strings.TrimSpace(enrollmentToken) == "" {
		return config{}, errors.New("enrollment token is required")
	}
	existingConfig, err := prepareConfigTarget(configPath)
	if err != nil {
		return config{}, err
	}

	implementation := agentcontrol.OfficialImplementation
	var capabilities []string
	switch mode {
	case agentModeLite:
		implementation = agentcontrol.OfficialLiteImplementation
		capabilities = append([]string(nil), agentLiteCapabilities...)
	case agentModeProbe:
		implementation = agentcontrol.OfficialProbeImplementation
		capabilities = append([]string(nil), agentProbeCapabilities...)
	default:
		capabilities = detectedAgentCapabilities(ctx)
	}

	body, err := json.Marshal(registrationRequest{
		EnrollmentToken:     enrollmentToken,
		AgentVersion:        agentVersion,
		ExistingConfig:      existingConfig,
		AgentImplementation: implementation,
		AgentAPIVersion:     agentcontrol.CurrentAPIVersion,
		AgentCapabilities:   capabilities,
	})
	if err != nil {
		return config{}, fmt.Errorf("encode registration request: %w", err)
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, panelURL+"/api/agent/register", bytes.NewReader(body),
	)
	if err != nil {
		return config{}, fmt.Errorf("create registration request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return config{}, fmt.Errorf("register with Panel: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		var responseError struct {
			Error string `json:"error"`
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if readErr == nil && json.Unmarshal(body, &responseError) == nil {
			message := strings.TrimSpace(responseError.Error)
			if message != "" && !strings.Contains(message, enrollmentToken) {
				return config{}, fmt.Errorf("Panel rejected registration: %s (%s)", message, response.Status)
			}
		}
		return config{}, fmt.Errorf("Panel rejected registration: %s", response.Status)
	}

	var registered registrationResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&registered); err != nil {
		return config{}, fmt.Errorf("decode registration response: %w", err)
	}
	if registered.AgentID <= 0 || registered.ServerID <= 0 || registered.AgentToken == "" {
		return config{}, errors.New("Panel returned an invalid registration response")
	}

	value := config{
		PanelURL:   panelURL,
		ServerID:   registered.ServerID,
		AgentID:    registered.AgentID,
		AgentToken: registered.AgentToken,
	}
	if err := saveConfig(configPath, value); err != nil {
		return config{}, err
	}
	return value, nil
}

func normalizePanelURL(value string) (string, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("server must be a valid HTTP or HTTPS URL")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("server URL must not contain a query or fragment")
	}
	return value, nil
}

func prepareConfigTarget(path string) (bool, error) {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return false, fmt.Errorf("create config directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return false, fmt.Errorf("secure config directory: %w", err)
	}
	if _, err := os.Stat(path); err == nil {
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("check Agent config: %w", err)
	}
	return false, nil
}

func saveConfig(path string, value config) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode Agent config: %w", err)
	}
	data = append(data, '\n')

	temporary, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return fmt.Errorf("create temporary Agent config: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)

	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return fmt.Errorf("secure temporary Agent config: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("write Agent config: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("sync Agent config: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close Agent config: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("install Agent config: %w", err)
	}
	return nil
}

func connectAgent(ctx context.Context, configPath string) error {
	return connectAgentWithPublicIPv4(ctx, configPath, func(context.Context) string { return "" })
}

func connectAgentWithPublicIPv4(ctx context.Context, configPath string, detect func(context.Context) string) error {
	return connectAgentWithPublicIPs(ctx, configPath, detect, func(context.Context) string { return "" })
}

func connectAgentWithPublicIPs(ctx context.Context, configPath string, detectIPv4, detectIPv6 func(context.Context) string) error {
	return connectAgentWithOptions(ctx, configPath, false, detectIPv4, detectIPv6)
}

func connectAgentWithOptions(ctx context.Context, configPath string, lite bool, detectIPv4, detectIPv6 func(context.Context) string) error {
	mode := agentModeStandard
	if lite {
		mode = agentModeLite
	}
	return connectAgentForMode(ctx, configPath, mode, detectIPv4, detectIPv6)
}

func connectAgentForMode(ctx context.Context, configPath string, mode agentMode, detectIPv4, detectIPv6 func(context.Context) string) error {
	value, err := readAgentConfig(configPath)
	if err != nil {
		return err
	}
	var configSync *configSynchronizer
	switch mode {
	case agentModeLite:
		configSync = newAgentLiteConfigSynchronizer(value, &http.Client{Timeout: 10 * time.Second})
	case agentModeProbe:
		configSync = newAgentProbeConfigSynchronizer(value, &http.Client{Timeout: 10 * time.Second})
	default:
		configSync = newAgentConfigSynchronizer(value, &http.Client{Timeout: 10 * time.Second})
	}
	publicIPv4 := &publicIPState{detect: detectIPv4}
	publicIPv6 := &publicIPState{detect: detectIPv6}
	detectionContext, cancelDetection := context.WithTimeout(ctx, publicIPv4RequestTimeout)
	publicIPv4.current(detectionContext)
	cancelDetection()
	detectionContext, cancelDetection = context.WithTimeout(ctx, publicIPv4RequestTimeout)
	publicIPv6.current(detectionContext)
	cancelDetection()

	reconnectDelay := initialReconnectDelay
	for {
		connected, authenticationRejected := connectAgentOnceForMode(ctx, value, configSync, publicIPv4, publicIPv6, mode)
		if ctx.Err() != nil {
			return nil
		}
		if !connected {
			attemptConfigSync(ctx, configSync)
		}
		if authenticationRejected {
			log.Print("Agent authentication rejected by Panel; will retry")
			reconnectDelay = maximumReconnectDelay
		} else if connected {
			log.Print("Panel connection lost; will reconnect")
			reconnectDelay = initialReconnectDelay
		} else {
			log.Print("Panel connection unavailable; will retry")
		}
		log.Printf("reconnecting in %s", reconnectDelay)
		if !waitAgentReconnect(ctx, reconnectDelay) {
			return nil
		}
		if !connected && !authenticationRejected {
			reconnectDelay = nextReconnectDelay(reconnectDelay)
		}
	}
}

func readAgentConfig(configPath string) (config, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return config{}, fmt.Errorf("read Agent config: %w", err)
	}
	var value config
	if err := json.Unmarshal(data, &value); err != nil {
		return config{}, fmt.Errorf("decode Agent config: %w", err)
	}
	if value.PanelURL == "" || value.ServerID <= 0 || value.AgentID <= 0 || value.AgentToken == "" {
		return config{}, errors.New("Agent config is incomplete")
	}
	return value, nil
}

func connectAgentOnce(ctx context.Context, value config, configSync *configSynchronizer, publicIPv4, publicIPv6 *publicIPState) (bool, bool) {
	return connectAgentOnceForMode(ctx, value, configSync, publicIPv4, publicIPv6, agentModeStandard)
}

func connectAgentOnceWithMode(ctx context.Context, value config, configSync *configSynchronizer, publicIPv4, publicIPv6 *publicIPState, lite bool) (bool, bool) {
	mode := agentModeStandard
	if lite {
		mode = agentModeLite
	}
	return connectAgentOnceForMode(ctx, value, configSync, publicIPv4, publicIPv6, mode)
}

func connectAgentOnceForMode(ctx context.Context, value config, configSync *configSynchronizer, publicIPv4, publicIPv6 *publicIPState, mode agentMode) (bool, bool) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+value.AgentToken)
	header.Set("X-VPS-Panel-Agent-Version", agentVersion)
	header.Set("X-VPS-Panel-Agent-API", fmt.Sprintf("%d", agentcontrol.CurrentAPIVersion))
	implementation := agentcontrol.OfficialImplementation
	var (
		firewallEnvironment string
		hoppingCapabilities [2]bool
		hy2RuntimeSupported bool
		capabilities        string
	)
	switch mode {
	case agentModeLite:
		implementation = agentcontrol.OfficialLiteImplementation
		capabilities = strings.Join(agentLiteCapabilities, ",")
	case agentModeProbe:
		implementation = agentcontrol.OfficialProbeImplementation
		capabilities = strings.Join(agentProbeCapabilities, ",")
	default:
		firewallEnvironment = probeChinaFirewall(ctx, newChinaInboundFirewall())
		hoppingCapabilities = newHY2HoppingManager().probe(ctx)
		hy2RuntimeSupported = probeHY2Runtime(ctx)
		capabilities = strings.Join(capabilitiesWithHY2Runtime(capabilitiesWithHopping(agentCapabilitiesForFirewallEnvironment(firewallEnvironment), hoppingCapabilities), hy2RuntimeSupported), ",")
	}
	header.Set("X-VPS-Panel-Agent-Implementation", implementation)
	header.Set("X-VPS-Panel-Agent-Capabilities", capabilities)
	connection, response, err := dialAgentWebSocket(
		ctx,
		value.PanelURL+"/api/agent/ws",
		&websocket.DialOptions{HTTPHeader: header},
	)
	if err != nil {
		if response != nil {
			response.Body.Close()
			return false, response.StatusCode == http.StatusUnauthorized
		}
		return false, false
	}
	defer connection.CloseNow()
	connection.SetReadLimit(64 << 10)

	log.Printf("%s %s connected for server %d", implementation, agentVersion, value.ServerID)
	message := collectSystemInfo()
	detectionContext, cancelDetection := context.WithTimeout(ctx, publicIPv4RequestTimeout)
	message.PublicIPv4 = publicIPv4.current(detectionContext)
	cancelDetection()
	detectionContext, cancelDetection = context.WithTimeout(ctx, publicIPv4RequestTimeout)
	message.PublicIPv6 = publicIPv6.current(detectionContext)
	cancelDetection()
	systemInfoContext, cancelSystemInfo := context.WithTimeout(ctx, 5*time.Second)
	err = sendSystemInfo(systemInfoContext, connection, message)
	cancelSystemInfo()
	if err != nil {
		return true, false
	}
	metricsCollector := newAgentMetrics()
	connectionContext, cancelConnection := context.WithCancel(ctx)
	defer cancelConnection()
	var (
		trafficReporter      *clientTrafficReporter
		probes               *probeManager
		probeResults         <-chan completedProbe
		probeTasks           chan monitor.DesiredTasks
		diagnosticRequested  chan string
		capabilityTick       <-chan time.Time
		certificateTick      <-chan time.Time
		chinaPrefixesTick    <-chan time.Time
		clientTrafficTick    <-chan time.Time
	)
	if mode == agentModeStandard || mode == agentModeProbe {
		probes = newProbeManager(connectionContext)
		defer probes.close()
		probeResults = probes.results
		probeTasks = make(chan monitor.DesiredTasks, 1)
	}
	if mode == agentModeStandard {
		trafficReporter = newClientTrafficReporter(value, &http.Client{Timeout: 10 * time.Second})
		diagnosticRequested = make(chan string, 1)
		capabilityTicker := time.NewTicker(5 * time.Minute)
		defer capabilityTicker.Stop()
		capabilityTick = capabilityTicker.C
		certificateTicker := time.NewTicker(12 * time.Hour)
		defer certificateTicker.Stop()
		certificateTick = certificateTicker.C
		chinaPrefixesTicker := time.NewTicker(12 * time.Hour)
		defer chinaPrefixesTicker.Stop()
		chinaPrefixesTick = chinaPrefixesTicker.C
		clientTrafficTicker := time.NewTicker(agentClientTrafficInterval)
		defer clientTrafficTicker.Stop()
		clientTrafficTick = clientTrafficTicker.C
	}
	configChanged := make(chan struct{}, 1)
	upgradeRequested := make(chan string, 1)
	diagnosticFinished := make(chan diagnostic.Result, 1)
	diagnosticInProgress := false
	upgradeFinished := make(chan error, 1)
	upgradeInProgress := false
	certificateRenewed := make(chan error, 1)
	renewalInProgress := false
	chinaPrefixesRefreshed := make(chan error, 1)
	chinaRefreshInProgress := false
	disconnected := make(chan error, 1)
	go func() {
		disconnected <- readPanelMessages(connectionContext, connection, configChanged, upgradeRequested, diagnosticRequested, probeTasks)
	}()
	configSyncFinished := make(chan struct{}, 1)
	configSyncInProgress := false
	configSyncPending := false
	startConfigSync := func() {
		if configSyncInProgress {
			configSyncPending = true
			return
		}
		configSyncInProgress = true
		go func() {
			attemptConfigSync(connectionContext, configSync)
			configSyncFinished <- struct{}{}
		}()
	}
	startConfigSync()
	heartbeatTicker := time.NewTicker(agentHeartbeatInterval)
	defer heartbeatTicker.Stop()
	metricsTicker := time.NewTicker(agentMetricsInterval)
	defer metricsTicker.Stop()
	configTicker := time.NewTicker(agentConfigPollInterval)
	defer configTicker.Stop()
	publicIPv4Ticker := time.NewTicker(publicIPv4RefreshInterval)
	defer publicIPv4Ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = connection.Close(websocket.StatusNormalClosure, "Agent stopped")
			return true, false
		case <-disconnected:
			return true, false
		case <-capabilityTick:
			if probeChinaFirewall(connectionContext, newChinaInboundFirewall()) != firewallEnvironment || newHY2HoppingManager().probe(connectionContext) != hoppingCapabilities || probeHY2Runtime(connectionContext) != hy2RuntimeSupported {
				configSync.capabilitiesChanged()
				log.Print("Agent capability changed; reconnecting to report the current environment")
				return true, false
			}
		case tasks := <-probeTasks:
			if err := probes.apply(tasks); err != nil {
				log.Printf("reject probe task list: %v", err)
				return true, false
			}
		case completed := <-probeResults:
			if !probes.current(completed) {
				continue
			}
			payload, err := json.Marshal(completed.result)
			if err != nil {
				return true, false
			}
			writeContext, cancel := context.WithTimeout(connectionContext, 5*time.Second)
			err = connection.Write(writeContext, websocket.MessageText, payload)
			cancel()
			if err != nil {
				return true, false
			}
		case <-configChanged:
			startConfigSync()
		case <-configSyncFinished:
			configSyncInProgress = false
			if configSyncPending {
				configSyncPending = false
				startConfigSync()
			}
		case version := <-upgradeRequested:
			if upgradeInProgress {
				continue
			}
			upgradeInProgress = true
			go func() {
				upgradeContext, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				err := prepareAgentUpgrade(
					upgradeContext, &http.Client{Timeout: 30 * time.Second}, value, version,
				)
				if err != nil {
					reportAgentUpgradeFailure(upgradeContext, &http.Client{Timeout: 10 * time.Second}, value, version, err)
				}
				cancel()
				upgradeFinished <- err
			}()
		case upgradeErr := <-upgradeFinished:
			upgradeInProgress = false
			if upgradeErr != nil {
				log.Printf("upgrade Agent: %v", upgradeErr)
			}
		case requestID := <-diagnosticRequested:
			if diagnosticInProgress {
				continue
			}
			diagnosticInProgress = true
			go func() {
				diagnosticContext, cancel := context.WithTimeout(connectionContext, agentDiagnosticTimeout)
				diagnosticFinished <- configSync.diagnose(diagnosticContext, requestID)
				cancel()
			}()
		case result := <-diagnosticFinished:
			diagnosticInProgress = false
			diagnosticContext, cancel := context.WithTimeout(connectionContext, 5*time.Second)
			err := sendDiagnosticResult(diagnosticContext, connection, result)
			cancel()
			if err != nil {
				return true, false
			}
		case <-configTicker.C:
			startConfigSync()
		case <-certificateTick:
			if renewalInProgress {
				continue
			}
			renewalInProgress = true
			go func() {
				renewContext, cancel := context.WithTimeout(connectionContext, configApplyTimeout)
				certificateRenewed <- configSync.renew(renewContext)
				cancel()
			}()
		case err := <-certificateRenewed:
			renewalInProgress = false
			if err != nil && ctx.Err() == nil {
				log.Printf("renew managed certificates: %v", err)
			}
		case <-chinaPrefixesTick:
			if chinaRefreshInProgress {
				continue
			}
			chinaRefreshInProgress = true
			go func() {
				refreshContext, cancel := context.WithTimeout(connectionContext, configApplyTimeout)
				chinaPrefixesRefreshed <- configSync.refreshChinaPrefixes(refreshContext)
				cancel()
			}()
		case err := <-chinaPrefixesRefreshed:
			chinaRefreshInProgress = false
			if err != nil && ctx.Err() == nil {
				log.Printf("refresh China inbound prefixes: %v", err)
			}
		case <-clientTrafficTick:
			trafficContext, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := reportClientTrafficIfIdle(trafficContext, configSync, trafficReporter)
			cancel()
			if err != nil {
				log.Printf("report client traffic: %v", err)
			}
		case <-publicIPv4Ticker.C:
			message := collectSystemInfo()
			detectionContext, cancelDetection := context.WithTimeout(ctx, publicIPv4RequestTimeout)
			message.PublicIPv4 = publicIPv4.current(detectionContext)
			cancelDetection()
			detectionContext, cancelDetection = context.WithTimeout(ctx, publicIPv4RequestTimeout)
			message.PublicIPv6 = publicIPv6.current(detectionContext)
			cancelDetection()
			systemInfoContext, cancelSystemInfo := context.WithTimeout(ctx, 5*time.Second)
			err := sendSystemInfo(systemInfoContext, connection, message)
			cancelSystemInfo()
			if err != nil {
				return true, false
			}
		case <-heartbeatTicker.C:
			heartbeatContext, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := writeAgentHeartbeat(heartbeatContext, connection)
			cancel()
			if err != nil {
				return true, false
			}
		case <-metricsTicker.C:
			metrics, ok := collectAgentMetrics(metricsCollector)
			if !ok {
				continue
			}
			metricsContext, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := writeAgentMetrics(metricsContext, connection, metrics)
			cancel()
			if err != nil {
				return true, false
			}
		}
	}
}

func reportClientTrafficIfIdle(ctx context.Context, synchronizer *configSynchronizer, reporter *clientTrafficReporter) error {
	if !synchronizer.mu.TryLock() {
		return nil
	}
	defer synchronizer.mu.Unlock()
	return reporter.report(ctx)
}

func (state *publicIPState) current(ctx context.Context) string {
	now := time.Now()
	if !state.checkedAt.IsZero() && now.Sub(state.checkedAt) < publicIPv4RefreshInterval {
		return state.value
	}
	state.value = state.detect(ctx)
	state.checkedAt = now
	return state.value
}

func readPanelMessages(
	ctx context.Context,
	connection *websocket.Conn,
	configChanged chan<- struct{},
	upgradeRequested chan<- string,
	diagnosticRequested chan<- string,
	probeTasks chan<- monitor.DesiredTasks,
) error {
	for {
		messageType, message, err := connection.Read(ctx)
		if err != nil {
			return err
		}
		var notification struct {
			Type    string          `json:"type"`
			Version json.RawMessage `json:"version"`
		}
		if messageType != websocket.MessageText || json.Unmarshal(message, &notification) != nil || strings.TrimSpace(notification.Type) == "" {
			return errors.New("Panel sent an invalid WebSocket message")
		}
		switch notification.Type {
		case "probe_tasks":
			if probeTasks == nil {
				continue
			}
			var tasks monitor.DesiredTasks
			if json.Unmarshal(message, &tasks) != nil {
				return errors.New("Panel sent an invalid probe list")
			}
			select {
			case probeTasks <- tasks:
			case <-ctx.Done():
				return ctx.Err()
			}
		case "config_changed":
			var version int64
			if json.Unmarshal(notification.Version, &version) != nil || version <= 0 {
				return errors.New("Panel sent an invalid WebSocket message")
			}
			select {
			case configChanged <- struct{}{}:
			default:
			}
		case "agent_upgrade":
			var version string
			if json.Unmarshal(notification.Version, &version) != nil || !isFormalAgentVersion(version) {
				return errors.New("Panel sent an invalid WebSocket message")
			}
			select {
			case upgradeRequested <- version:
			default:
			}
		case "diagnostic_request":
			if diagnosticRequested == nil {
				continue
			}
			var request diagnostic.Request
			if json.Unmarshal(message, &request) != nil || !diagnostic.ValidRequestID(request.RequestID) {
				return errors.New("Panel sent an invalid WebSocket message")
			}
			select {
			case diagnosticRequested <- request.RequestID:
			default:
			}
		default:
			continue
		}
	}
}

func sendDiagnosticResult(ctx context.Context, connection *websocket.Conn, result diagnostic.Result) error {
	payload, err := diagnostic.EncodeResult(result)
	if err != nil {
		return fmt.Errorf("encode diagnostic result: %w", err)
	}
	return connection.Write(ctx, websocket.MessageText, payload)
}

func sendHeartbeat(ctx context.Context, connection *websocket.Conn) error {
	return connection.Write(ctx, websocket.MessageText, []byte(`{"type":"heartbeat"}`))
}

func nextReconnectDelay(current time.Duration) time.Duration {
	if current >= maximumReconnectDelay {
		return maximumReconnectDelay
	}
	next := current * 2
	if next > maximumReconnectDelay {
		return maximumReconnectDelay
	}
	return next
}

func waitForReconnect(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

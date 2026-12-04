package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestMigrationChecksSharedConfigurationWithoutRestartingIt(t *testing.T) {
	dir := t.TempDir()
	configPath, unitPath := filepath.Join(dir, "config.json"), filepath.Join(dir, "shared.service")
	if err := os.WriteFile(configPath, []byte("expected"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte("unit"), 0600); err != nil {
		t.Fatal(err)
	}
	service := &testSingboxService{path: unitPath, active: true}
	match, err := managedConfigurationMatches(t.Context(), configPath, true, false, []byte("expected"), service)
	if err != nil || !match || !service.active || service.restarts != 0 {
		t.Fatalf("matching shared service was changed: %v", err)
	}
	match, err = managedConfigurationMatches(t.Context(), configPath, true, false, []byte("different"), service)
	if err != nil || match || !service.active || service.restarts != 0 {
		t.Fatalf("changed shared configuration was not detected: %v", err)
	}
}

func TestManagedConfigurationPurgeNeverSkipped(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	service := &testSingboxService{path: filepath.Join(dir, "service")}
	for _, active := range []bool{false, true} {
		service.active = active
		for _, exists := range []bool{false, true} {
			if exists {
				if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				_ = os.Remove(path)
			}
			match, err := managedConfigurationMatches(t.Context(), path, false, true, nil, service)
			if err != nil || match {
				t.Fatalf("purge skipped: active=%v config=%v err=%v", active, exists, err)
			}
		}
	}
}

func TestConfigSynchronizerReportsSuccessOnceAndRetriesFailure(t *testing.T) {
	var mu sync.Mutex
	state := desiredState{Version: 1}
	getCount := 0
	results := make([]configResult, 0)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer config-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent/config":
			mu.Lock()
			getCount++
			current := state
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(current)
		case r.Method == http.MethodPost && r.URL.Path == "/api/agent/config/result":
			var result configResult
			if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
				t.Errorf("decode config result: %v", err)
				return
			}
			mu.Lock()
			results = append(results, result)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()

	synchronizer := newConfigSynchronizer(config{PanelURL: panel.URL, AgentToken: "config-secret"}, panel.Client())
	synchronizer.applyState = func(_ context.Context, state desiredState) error {
		if state.Xray.Enabled {
			return errors.New(unsupportedManagedConfigMessage)
		}
		return nil
	}
	if err := synchronizer.sync(t.Context()); err != nil {
		t.Fatalf("initial config sync: %v", err)
	}
	if err := synchronizer.sync(t.Context()); err != nil {
		t.Fatalf("duplicate config sync: %v", err)
	}
	mu.Lock()
	if getCount != 2 || len(results) != 1 || results[0].Version != 1 ||
		results[0].Status != "success" || results[0].Message != "" {
		t.Fatalf("initial sync = (GET %d, results %+v)", getCount, results)
	}
	state = desiredState{
		Version: 2,
		Xray: desiredXrayState{
			Enabled: true,
		},
	}
	mu.Unlock()

	for attempt := 0; attempt < 2; attempt++ {
		if err := synchronizer.sync(t.Context()); err == nil {
			t.Fatal("unsupported desired state was reported as successful")
		}
	}
	mu.Lock()
	if synchronizer.lastSuccessfulVersion != 1 || len(results) != 3 {
		t.Fatalf("failed sync state = (last %d, results %+v)", synchronizer.lastSuccessfulVersion, results)
	}
	for _, result := range results[1:] {
		if result.Version != 2 || result.Status != "failed" || result.Message != unsupportedManagedConfigMessage {
			t.Fatalf("failed config result = %+v", result)
		}
	}
	state = desiredState{Version: 2}
	mu.Unlock()
	if err := synchronizer.sync(t.Context()); err != nil {
		t.Fatalf("retry supported desired state: %v", err)
	}
	if synchronizer.lastSuccessfulVersion != 2 {
		t.Fatalf("last successful version = %d, want 2", synchronizer.lastSuccessfulVersion)
	}
}

func TestConfigSynchronizerBacksOffFirewallPermissionErrors(t *testing.T) {
	state := desiredState{Version: 1, BlockChinaInbound: true}
	var attempts, reports int
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(state)
			return
		}
		reports++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer panel.Close()
	s := newConfigSynchronizer(config{PanelURL: panel.URL, AgentToken: "fixture"}, panel.Client())
	now := time.Now()
	s.now = func() time.Time { return now }
	s.applyState = func(context.Context, desiredState) error { attempts++; return errChinaNFTPrivileges }
	if err := s.sync(t.Context()); !errors.Is(err, errChinaNFTPrivileges) {
		t.Fatalf("first attempt: %v", err)
	}
	if err := s.sync(t.Context()); err != nil || attempts != 1 || reports != 1 {
		t.Fatalf("backoff: %v, attempts %d, reports %d", err, attempts, reports)
	}
	state.Version = 2
	if err := s.sync(t.Context()); !errors.Is(err, errChinaNFTPrivileges) || attempts != 2 {
		t.Fatalf("new version: %v, attempts %d", err, attempts)
	}
	now = now.Add(5 * time.Minute)
	if err := s.sync(t.Context()); !errors.Is(err, errChinaNFTPrivileges) || attempts != 3 {
		t.Fatalf("retry: %v, attempts %d", err, attempts)
	}
}

func TestRestrictedContainerFreshEmptyConfiguration(t *testing.T) {
	xray, _ := newTestXrayManager(t)
	realm, _ := newTestRealmManager(t)
	china, _ := newTestChinaInboundFirewall(t)
	china.hasNetAdmin = func() (bool, error) { return false, nil }
	china.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("restricted container attempted nftables access")
		return nil, nil
	}
	xray.purgeFirewall = func(context.Context) error { t.Fatal("markerless Xray firewall purge"); return nil }
	realm.purgeFirewall = func(context.Context) error { t.Fatal("markerless Realm firewall purge"); return nil }
	state := desiredState{Version: 1, Xray: desiredXrayState{Purge: true}, Realm: desiredRealmState{Purge: true}}
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(state)
			return
		}
		var result configResult
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil || result.Status != "success" {
			t.Errorf("result = %+v, error = %v", result, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer panel.Close()
	s := newConfigSynchronizer(config{PanelURL: panel.URL, AgentToken: "fixture"}, panel.Client())
	s.applyState = func(ctx context.Context, state desiredState) error {
		return errors.Join(xray.apply(ctx, state), realm.apply(ctx, state.Realm), china.apply(ctx, state))
	}
	if err := s.sync(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestManagedComponentsRemainIndependentWithoutFirewallPrivileges(t *testing.T) {
	china, _ := newTestChinaInboundFirewall(t)
	china.hasNetAdmin = func() (bool, error) { return false, nil }
	china.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("nft should not run without CAP_NET_ADMIN")
		return nil, nil
	}
	var xray, realm int
	applyXray := func(context.Context, desiredState) error { xray++; return nil }
	applyRealm := func(context.Context, desiredRealmState) error { realm++; return nil }
	statuses, err := applyManagedComponents(t.Context(), desiredState{}, applyXray, applyRealm, china)
	if err != nil || xray != 1 || realm != 1 || statuses["china_firewall"] != "unknown" {
		t.Fatalf("disabled: %v, statuses=%v, xray=%d, realm=%d", err, statuses, xray, realm)
	}
	statuses, err = applyManagedComponents(t.Context(), desiredState{BlockChinaInbound: true}, applyXray, applyRealm, china)
	if !errors.Is(err, errChinaNFTPrivileges) || xray != 2 || realm != 2 || statuses["xray"] != "success" || statuses["realm"] != "success" || statuses["china_firewall"] != "unsupported" {
		t.Fatalf("enabled: %v, statuses=%v, xray=%d, realm=%d", err, statuses, xray, realm)
	}
	if err := china.writeJournal("active"); err != nil {
		t.Fatal(err)
	}
	china.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("operation not permitted"), errors.New("denied")
	}
	statuses, err = applyManagedComponents(t.Context(), desiredState{}, applyXray, applyRealm, china)
	if !errors.Is(err, errChinaNFTPrivileges) || statuses["china_firewall"] != "failed" || statuses["xray"] != "success" || statuses["realm"] != "success" {
		t.Fatalf("incomplete cleanup: %v, statuses=%v", err, statuses)
	}
}

func TestCapabilityChangeClearsFirewallBackoff(t *testing.T) {
	s := &configSynchronizer{lastSuccessfulVersion: 2, firewallRetryVersion: 3, firewallRetryAt: time.Now().Add(time.Hour), firewallRetryDelay: time.Hour}
	s.capabilitiesChanged()
	if s.lastSuccessfulVersion != 0 || s.firewallRetryVersion != 0 || !s.firewallRetryAt.IsZero() || s.firewallRetryDelay != 0 {
		t.Fatalf("capability change did not invalidate sync state: %+v", s)
	}
}

func TestDecommissionReportsSuccessBeforeStartingSelfUninstall(t *testing.T) {
	var events []string
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent/config":
			_ = json.NewEncoder(w).Encode(desiredState{
				Version: 9, Decommission: true,
				Xray: desiredXrayState{Purge: true}, Realm: desiredRealmState{Purge: true},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/agent/config/result":
			var result configResult
			_ = json.NewDecoder(r.Body).Decode(&result)
			if result.Status != "success" || result.Version != 9 {
				t.Errorf("decommission result = %+v", result)
			}
			events = append(events, "report")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	helper := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(helper, []byte("helper"), 0o700); err != nil {
		t.Fatal(err)
	}
	previousStart := startOpenRCSelfUninstallProcess
	startOpenRCSelfUninstallProcess = func(path string, arguments ...string) error {
		if path != helper || len(arguments) != 1 || arguments[0] != "_self-uninstall" {
			t.Fatalf("self-uninstall activation = %q %v", path, arguments)
		}
		events = append(events, "activate")
		return nil
	}
	defer func() { startOpenRCSelfUninstallProcess = previousStart }()

	synchronizer := newConfigSynchronizer(config{PanelURL: panel.URL, AgentToken: "token"}, panel.Client())
	synchronizer.applyDecommission = func(_ context.Context, _ desiredState) error {
		events = append(events, "purge")
		return nil
	}
	synchronizer.prepareSelfUninstall = func() (*preparedSelfUninstall, error) {
		events = append(events, "prepare")
		return &preparedSelfUninstall{helperPath: helper, environment: hostEnvironment{InitSystem: initSystemOpenRC}}, nil
	}
	if err := synchronizer.sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"prepare", "purge", "report", "activate"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("decommission order = %v, want %v", events, want)
	}
}

func TestDecommissionFailureReportsFailedAndRemovesPreparedHelper(t *testing.T) {
	results := make(chan configResult, 1)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(desiredState{
				Version: 4, Decommission: true,
				Xray: desiredXrayState{Purge: true}, Realm: desiredRealmState{Purge: true},
			})
			return
		}
		var result configResult
		_ = json.NewDecoder(r.Body).Decode(&result)
		results <- result
		w.WriteHeader(http.StatusNoContent)
	}))
	defer panel.Close()
	synchronizer := newConfigSynchronizer(config{PanelURL: panel.URL}, panel.Client())
	synchronizer.applyDecommission = func(context.Context, desiredState) error {
		return fmt.Errorf("%w: private path and command output", errManagedRuntimePurge)
	}
	helper := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(helper, []byte("helper"), 0o700); err != nil {
		t.Fatal(err)
	}
	synchronizer.prepareSelfUninstall = func() (*preparedSelfUninstall, error) {
		return &preparedSelfUninstall{helperPath: helper}, nil
	}
	if err := synchronizer.sync(t.Context()); !errors.Is(err, errManagedRuntimePurge) {
		t.Fatalf("sync error = %v", err)
	}
	result := <-results
	if result.Status != "failed" || result.Message != errManagedRuntimePurge.Error() {
		t.Fatalf("failed decommission result = %+v", result)
	}
	if _, err := os.Stat(helper); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepared helper remains after failed cleanup: %v", err)
	}
}

func TestDecommissionDoesNotPurgeIfSelfUninstallCannotBePrepared(t *testing.T) {
	results := make(chan configResult, 1)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(desiredState{Version: 4, Decommission: true})
			return
		}
		var result configResult
		_ = json.NewDecoder(r.Body).Decode(&result)
		results <- result
		w.WriteHeader(http.StatusNoContent)
	}))
	defer panel.Close()
	synchronizer := newConfigSynchronizer(config{PanelURL: panel.URL}, panel.Client())
	synchronizer.prepareSelfUninstall = func() (*preparedSelfUninstall, error) {
		return nil, errors.New("private diagnostic")
	}
	synchronizer.applyDecommission = func(context.Context, desiredState) error {
		t.Fatal("purge ran without a prepared uninstall helper")
		return nil
	}
	if err := synchronizer.sync(t.Context()); !errors.Is(err, errAgentSelfUninstallLaunch) {
		t.Fatalf("sync error = %v", err)
	}
	if result := <-results; result.Status != "failed" || result.Message != errAgentSelfUninstallLaunch.Error() {
		t.Fatalf("result = %+v", result)
	}
}

func TestDesiredStateErrorMessageDoesNotExposeDiagnostics(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: private diagnostic", errManagedXrayDownload), errManagedXrayDownload.Error()},
		{fmt.Errorf("%w: candidate details", errManagedXrayValidation), errManagedXrayValidation.Error()},
		{fmt.Errorf("%w: systemctl details", errManagedXrayStart), errManagedXrayStart.Error()},
		{fmt.Errorf("%w: missing port", errManagedXrayHealth), errManagedXrayHealth.Error()},
		{fmt.Errorf("%w: iptables details", errManagedProxyFirewall), errManagedProxyFirewall.Error()},
		{fmt.Errorf("%w: certificate private diagnostic", errManagedACME), errManagedACME.Error()},
		{fmt.Errorf("%w: secret", errSingboxInstall), errSingboxInstall.Error()},
		{fmt.Errorf("%w: secret", errSingboxConfigWrite), errSingboxConfigWrite.Error()},
		{fmt.Errorf("%w: secret", errSingboxTLSSetup), errSingboxTLSSetup.Error()},
		{fmt.Errorf("%w: secret", errSingboxServiceSetup), errSingboxServiceSetup.Error()},
		{fmt.Errorf("%w: %w", errSingboxInstall, errSingboxChecksum), errSingboxChecksum.Error()},
		{fmt.Errorf("%w: nft exit status", errManagedChinaInboundFirewall), errManagedChinaInboundFirewall.Error()},
		{errManagedChinaInboundRequiresNFT, errManagedChinaInboundRequiresNFT.Error()},
		{chinaNFTCommandError("list tables", []byte("Operation not permitted secret"), errors.New("exit status")), errChinaNFTPrivileges.Error()},
		{chinaNFTCommandError("list tables", []byte("Operation not supported secret"), errors.New("exit status")), errChinaNFTKernel.Error()},
		{chinaNFTCommandError("list tables", []byte("secret"), errors.New("exit status")), errChinaNFTInspect.Error()},
		{chinaNFTCommandError("apply nftables batch", []byte("secret"), errors.New("exit status")), errChinaNFTApply.Error()},
		{fmt.Errorf("%w: private diagnostic", errUnsupportedInitSystem), errUnsupportedInitSystem.Error()},
		{errors.New("internal path detail"), "managed runtime apply failed"},
	}
	for _, test := range tests {
		if got := desiredStateErrorMessage(test.err); got != test.want {
			t.Fatalf("desired state message = %q, want %q", got, test.want)
		}
	}
}

func TestConfigFetchIncludesBoundedSafePanelErrorDetail(t *testing.T) {
	for _, test := range []struct {
		name        string
		contentType string
		body        string
		wantDetail  string
		forbid      string
	}{
		{name: "json", contentType: "application/json", body: `{"error":"中转目标地址不可用"}`, wantDetail: "中转目标地址不可用"},
		{name: "plain", contentType: "text/plain", body: "temporary configuration failure\n", wantDetail: "temporary configuration failure"},
		{name: "html", contentType: "text/html", body: "<html>upstream error</html>", forbid: "upstream error"},
		{name: "token", contentType: "application/json", body: `{"error":"token config-secret rejected"}`, forbid: "config-secret"},
		{name: "large plain", contentType: "text/plain", body: strings.Repeat("x", 5000), forbid: strings.Repeat("x", 20)},
	} {
		t.Run(test.name, func(t *testing.T) {
			panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(test.body))
			}))
			defer panel.Close()
			synchronizer := newConfigSynchronizer(config{PanelURL: panel.URL, AgentToken: "config-secret"}, panel.Client())
			_, err := synchronizer.fetch(t.Context())
			if err == nil || !strings.Contains(err.Error(), "409 Conflict") || (test.wantDetail != "" && !strings.Contains(err.Error(), test.wantDetail)) || (test.forbid != "" && strings.Contains(err.Error(), test.forbid)) {
				t.Fatalf("fetch error = %q", err)
			}
		})
	}
}

func TestDiagnosticShowsSpecificDesiredStateFetchError(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"中转目标地址不可用"}`))
	}))
	defer panel.Close()
	synchronizer := newConfigSynchronizer(config{PanelURL: panel.URL, AgentToken: "token"}, panel.Client())
	result := synchronizer.diagnose(t.Context(), "request-1")
	if len(result.Checks) == 0 || result.Checks[0].Code != "config.desired_state" || result.Checks[0].Status != "fail" ||
		!strings.Contains(result.Checks[0].Detail, "中转目标地址不可用") {
		t.Fatalf("diagnostic result = %+v", result)
	}
}

// Connection tests verify polling and result reporting, not host firewall or services.
func isolateAgentConfigApplication(t *testing.T) <-chan *configSynchronizer {
	t.Helper()
	original := newAgentConfigSynchronizer
	created := make(chan *configSynchronizer, 1)
	newAgentConfigSynchronizer = func(value config, client *http.Client) *configSynchronizer {
		synchronizer := newConfigSynchronizer(value, client)
		synchronizer.applyState = func(context.Context, desiredState) error { return nil }
		created <- synchronizer
		return synchronizer
	}
	t.Cleanup(func() { newAgentConfigSynchronizer = original })
	return created
}

func TestConfigChangedFetchesCurrentDesiredStateAndPollsWithoutDuplicateResult(t *testing.T) {
	isolateAgentConfigApplication(t)
	originalHeartbeatInterval := agentHeartbeatInterval
	originalMetricsInterval := agentMetricsInterval
	originalConfigInterval := agentConfigPollInterval
	originalMetricsFactory := newAgentMetrics
	t.Cleanup(func() {
		agentHeartbeatInterval = originalHeartbeatInterval
		agentMetricsInterval = originalMetricsInterval
		agentConfigPollInterval = originalConfigInterval
		newAgentMetrics = originalMetricsFactory
	})
	agentHeartbeatInterval = time.Hour
	agentMetricsInterval = time.Hour
	agentConfigPollInterval = 20 * time.Millisecond
	newAgentMetrics = func() *metricsCollector { return &metricsCollector{} }

	var desiredVersion atomic.Int64
	desiredVersion.Store(1)
	var getCount atomic.Int32
	results := make(chan configResult, 8)
	sendNotifications := make(chan struct{})
	handlerErrors := make(chan error, 1)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent/config":
			getCount.Add(1)
			_ = json.NewEncoder(w).Encode(desiredState{Version: desiredVersion.Load()})
		case r.Method == http.MethodPost && r.URL.Path == "/api/agent/config/result":
			var result configResult
			if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
				handlerErrors <- err
				return
			}
			results <- result
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/agent/ws":
			connection, err := websocket.Accept(w, r, nil)
			if err != nil {
				handlerErrors <- err
				return
			}
			defer connection.CloseNow()
			if _, _, err := connection.Read(context.Background()); err != nil {
				handlerErrors <- err
				return
			}
			<-sendNotifications
			for _, version := range []int64{2, 3, 999} {
				message, _ := json.Marshal(struct {
					Type    string `json:"type"`
					Version int64  `json:"version"`
				}{Type: "config_changed", Version: version})
				if err := connection.Write(context.Background(), websocket.MessageText, message); err != nil {
					handlerErrors <- err
					return
				}
			}
			<-connection.CloseRead(context.Background()).Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()

	configPath := writeAgentConfig(t, config{
		PanelURL: panel.URL, ServerID: 31, AgentID: 32, AgentToken: "notification-secret",
	})
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- connectAgent(ctx, configPath) }()
	first := waitForConfigResult(t, results, handlerErrors)
	if first.Version != 1 || first.Status != "success" {
		t.Fatalf("initial config result = %+v", first)
	}
	desiredVersion.Store(4)
	close(sendNotifications)
	second := waitForConfigResult(t, results, handlerErrors)
	if second.Version != 4 || second.Status != "success" {
		t.Fatalf("notification config result = %+v, want current REST version 4", second)
	}

	deadline := time.Now().Add(time.Second)
	for getCount.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if getCount.Load() < 3 {
		t.Fatal("connected Agent did not perform fallback config polling")
	}
	select {
	case duplicate := <-results:
		t.Fatalf("same successful version produced duplicate result %+v", duplicate)
	case err := <-handlerErrors:
		t.Fatalf("Panel handler error: %v", err)
	case <-time.After(80 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("connectAgent() cancellation error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("connectAgent() did not stop after cancellation")
	}
}

func TestWebSocketUnavailableStillPerformsRESTConfigSync(t *testing.T) {
	isolateAgentConfigApplication(t)
	originalDial := dialAgentWebSocket
	originalWait := waitAgentReconnect
	t.Cleanup(func() {
		dialAgentWebSocket = originalDial
		waitAgentReconnect = originalWait
	})
	dialAgentWebSocket = func(context.Context, string, *websocket.DialOptions) (*websocket.Conn, *http.Response, error) {
		return nil, nil, errors.New("WebSocket unavailable")
	}
	waitAgentReconnect = func(context.Context, time.Duration) bool { return false }
	reported := make(chan configResult, 1)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agent/config":
			_ = json.NewEncoder(w).Encode(desiredState{Version: 1})
		case "/api/agent/config/result":
			var result configResult
			_ = json.NewDecoder(r.Body).Decode(&result)
			reported <- result
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	configPath := filepath.Join(t.TempDir(), "agent", "config.json")
	if _, err := prepareConfigTarget(configPath); err != nil {
		t.Fatalf("prepare config: %v", err)
	}
	if err := saveConfig(configPath, config{
		PanelURL: panel.URL, ServerID: 41, AgentID: 42, AgentToken: "fallback-secret",
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := connectAgent(context.Background(), configPath); err != nil {
		t.Fatalf("connectAgent() error = %v", err)
	}
	select {
	case result := <-reported:
		if result.Version != 1 || result.Status != "success" {
			t.Fatalf("fallback config result = %+v", result)
		}
	default:
		t.Fatal("WebSocket failure did not trigger REST config sync")
	}
}

func TestAgentReconnectRechecksDesiredState(t *testing.T) {
	created := isolateAgentConfigApplication(t)
	originalHeartbeatInterval := agentHeartbeatInterval
	originalMetricsInterval := agentMetricsInterval
	originalWait := waitAgentReconnect
	t.Cleanup(func() {
		agentHeartbeatInterval = originalHeartbeatInterval
		agentMetricsInterval = originalMetricsInterval
		waitAgentReconnect = originalWait
	})
	agentHeartbeatInterval = time.Hour
	agentMetricsInterval = time.Hour
	waitAgentReconnect = func(ctx context.Context, _ time.Duration) bool { return ctx.Err() == nil }

	var getCount atomic.Int32
	var connectionCount atomic.Int32
	firstReported := make(chan struct{})
	reportAcknowledged := make(chan struct{})
	secondConnected := make(chan struct{})
	results := make(chan configResult, 2)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agent/config":
			getCount.Add(1)
			_ = json.NewEncoder(w).Encode(desiredState{Version: 1})
		case "/api/agent/config/result":
			var result configResult
			_ = json.NewDecoder(r.Body).Decode(&result)
			results <- result
			select {
			case <-firstReported:
			default:
				close(firstReported)
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/agent/ws":
			connection, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer connection.CloseNow()
			if _, _, err := connection.Read(context.Background()); err != nil {
				return
			}
			if connectionCount.Add(1) == 1 {
				select {
				case <-reportAcknowledged:
				case <-r.Context().Done():
					return
				}
				_ = connection.Close(websocket.StatusNormalClosure, "reconnect test")
				return
			}
			close(secondConnected)
			<-connection.CloseRead(context.Background()).Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	configPath := writeAgentConfig(t, config{
		PanelURL: panel.URL, ServerID: 51, AgentID: 52, AgentToken: "reconnect-config-secret",
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- connectAgent(ctx, configPath) }()
	synchronizer := <-created
	select {
	case <-firstReported:
	case <-time.After(time.Second):
		t.Fatal("Agent did not report initial configuration")
	}
	// Closing the websocket cancels its in-flight HTTP report. Wait until the
	// Agent has received the response before testing deduplication on reconnect.
	synchronizer.mu.Lock()
	version := synchronizer.lastSuccessfulVersion
	synchronizer.mu.Unlock()
	if version != 1 {
		t.Fatal("Agent did not acknowledge initial configuration report")
	}
	close(reportAcknowledged)
	select {
	case <-secondConnected:
	case <-time.After(time.Second):
		t.Fatal("Agent did not reconnect")
	}
	deadline := time.Now().Add(time.Second)
	for getCount.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if getCount.Load() < 2 {
		t.Fatalf("config GET count after reconnect = %d, want at least 2", getCount.Load())
	}
	select {
	case duplicate := <-results:
		first := duplicate
		select {
		case duplicate = <-results:
			t.Fatalf("reconnect repeated successful config result: first %+v, duplicate %+v", first, duplicate)
		default:
		}
	default:
		t.Fatal("initial config result was not reported")
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("connectAgent() cancellation error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("connectAgent() did not stop after cancellation")
	}
}

func waitForConfigResult(t *testing.T, results <-chan configResult, handlerErrors <-chan error) configResult {
	t.Helper()
	select {
	case result := <-results:
		return result
	case err := <-handlerErrors:
		t.Fatalf("Panel handler error: %v", err)
	case <-time.After(time.Second):
		t.Fatal("Agent did not report config result")
	}
	return configResult{}
}

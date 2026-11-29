package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	managedXrayVersion          = "v26.3.27"
	managedXrayReleaseBaseURL   = "https://github.com/XTLS/Xray-core/releases/download"
	managedXrayServiceName      = "vps-panel-xray"
	managedXrayBinaryPath       = "/opt/vps-panel/xray/xray"
	managedXrayConfigPath       = "/etc/vps-panel/xray/config.json"
	managedXrayStatsAPIAddress  = "127.0.0.1:10085"
	managedXrayMaxDownloadBytes = 128 << 20
	managedXrayMaxBinaryBytes   = 128 << 20
	managedXrayCommandOutputMax = 4 << 10
	managedXrayRollbackTimeout  = 15 * time.Second
)

var (
	errManagedXrayDownload   = errors.New("managed Xray download failed")
	errManagedXrayChecksum   = errors.New("managed Xray checksum verification failed")
	errManagedXrayValidation = errors.New("managed Xray configuration validation failed")
	errManagedXrayStart      = errors.New("managed Xray service failed to start")
	errManagedXrayHealth     = errors.New("managed Xray listener health check failed")
	errManagedXrayStop       = errors.New("managed Xray service failed to stop")
	errManagedXrayConflict   = errors.New("existing unmanaged Xray installation detected")
	errManagedXrayArch       = errors.New("managed Xray is unsupported on this architecture")
)

type managedXrayAsset struct {
	name   string
	sha256 string
}

var managedXrayAssets = map[string]managedXrayAsset{
	"amd64": {
		name:   "Xray-linux-64.zip",
		sha256: "23cd9af937744d97776ee35ecad4972cf4b2109d1e0fe6be9930467608f7c8ae",
	},
	"arm64": {
		name:   "Xray-linux-arm64-v8a.zip",
		sha256: "4d30283ae614e3057f730f67cd088a42be6fdf91f8639d82cb69e48cde80413c",
	},
}

type xrayManager struct {
	installDir        string
	binaryPath        string
	markerPath        string
	configDir         string
	configPath        string
	previousPath      string
	unitPath          string
	service           serviceManager
	unmanagedUnits    []string
	goos              string
	goarch            string
	releaseBaseURL    string
	assets            map[string]managedXrayAsset
	client            *http.Client
	runCommand        func(context.Context, string, ...string) ([]byte, error)
	validateUpgrade   func(context.Context, string) error
	probeListener     func(context.Context, string, int) error
	probeUDP          func(string, int) error
	reconcileFirewall func(context.Context, []firewallRule) error
	purgeFirewall     func(context.Context) error
	removePath        func(string) error
	wait              func(context.Context, time.Duration) error
	healthAttempts    int
	healthCheckDelay  time.Duration
	acme              *acmeManager
	acmeDomains       []string
}

func newXrayManager() *xrayManager {
	firewall := newProxyFirewall()
	service := newHostServiceManager(xrayServiceDefinition(), runXrayCommand)
	return &xrayManager{
		installDir:        "/opt/vps-panel/xray",
		binaryPath:        managedXrayBinaryPath,
		markerPath:        "/opt/vps-panel/xray/.managed-by-vps-panel",
		configDir:         "/etc/vps-panel/xray",
		configPath:        managedXrayConfigPath,
		previousPath:      "/etc/vps-panel/xray/config.previous.json",
		unitPath:          service.Path(),
		service:           service,
		unmanagedUnits:    []string{"/etc/systemd/system/xray.service", "/lib/systemd/system/xray.service", "/usr/lib/systemd/system/xray.service", "/etc/init.d/xray"},
		goos:              runtime.GOOS,
		goarch:            runtime.GOARCH,
		releaseBaseURL:    managedXrayReleaseBaseURL,
		assets:            managedXrayAssets,
		client:            &http.Client{},
		runCommand:        runXrayCommand,
		probeListener:     probeXrayListener,
		probeUDP:          probeSingboxUDPListener,
		reconcileFirewall: firewall.reconcileRules,
		purgeFirewall:     firewall.purge,
		removePath:        os.Remove,
		wait:              waitForXray,
		healthAttempts:    6,
		healthCheckDelay:  500 * time.Millisecond,
		acme:              newACMEManager(),
	}
}

func (m *xrayManager) apply(ctx context.Context, state desiredState) error {
	if state.Xray.Purge && state.Xray.Enabled {
		return errUnsupportedManagedConfig
	}
	if state.Xray.Purge {
		return m.purge(ctx)
	}
	if !state.Xray.Enabled && len(state.Xray.Proxies) != 0 {
		return errUnsupportedManagedConfig
	}
	if !state.Xray.Enabled {
		if _, err := renderManagedXrayConfig(nil, state.Xray.OutboundPreference); err != nil {
			return err
		}
		return m.disable(ctx)
	}
	return m.enable(ctx, state.Xray.Proxies, state.Xray.OutboundPreference)
}

func (m *xrayManager) purge(ctx context.Context) error {
	managed, err := regularFileExists(m.markerPath)
	if err != nil {
		return fmt.Errorf("%w: inspect managed Xray marker: %v", errManagedRuntimePurge, err)
	}
	if !managed {
		m.acmeDomains = nil
		return nil
	}
	if m.unitPath == "" {
		return fmt.Errorf("%w: %v", errManagedRuntimePurge, errUnsupportedInitSystem)
	}
	unitExists, err := pathExists(m.unitPath)
	if err != nil {
		return fmt.Errorf("%w: inspect managed Xray service: %v", errManagedRuntimePurge, err)
	}
	if unitExists {
		if err := m.serviceManager().Stop(ctx); err != nil {
			return fmt.Errorf("%w: stop managed Xray: %v", errManagedRuntimePurge, err)
		}
		if err := m.serviceManager().Disable(ctx); err != nil {
			return fmt.Errorf("%w: disable managed Xray: %v", errManagedRuntimePurge, err)
		}
	}
	if err := m.purgeManagedFirewall(ctx); err != nil {
		return fmt.Errorf("%w: clear managed Xray firewall: %v", errManagedRuntimePurge, err)
	}
	if unitExists {
		if err := m.remove(m.unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: remove managed Xray service: %v", errManagedRuntimePurge, err)
		}
		if err := m.serviceManager().DaemonReload(ctx); err != nil {
			return fmt.Errorf("%w: reload services after Xray purge: %v", errManagedRuntimePurge, err)
		}
	}
	if err := removeDirectoryContents(m.configDir); err != nil {
		return fmt.Errorf("%w: remove managed Xray config: %v", errManagedRuntimePurge, err)
	}
	if err := removeDirectoryContentsExcept(m.installDir, filepath.Base(m.markerPath)); err != nil {
		return fmt.Errorf("%w: remove managed Xray runtime: %v", errManagedRuntimePurge, err)
	}
	if err := m.remove(m.markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove managed Xray ownership marker: %v", errManagedRuntimePurge, err)
	}
	m.acmeDomains = nil
	log.Print("Managed Xray purge complete")
	return nil
}

func (m *xrayManager) purgeManagedFirewall(ctx context.Context) error {
	if m.purgeFirewall != nil {
		return m.purgeFirewall(ctx)
	}
	if m.reconcileFirewall != nil {
		return m.reconcileFirewall(ctx, nil)
	}
	return nil
}

func (m *xrayManager) remove(path string) error {
	if m.removePath != nil {
		return m.removePath(path)
	}
	return os.Remove(path)
}

func (m *xrayManager) disable(ctx context.Context) error {
	managed, err := regularFileExists(m.markerPath)
	if err != nil {
		return fmt.Errorf("inspect managed Xray marker: %w", err)
	}
	if !managed {
		m.acmeDomains = nil
		return nil
	}
	unitExists, err := pathExists(m.unitPath)
	if err != nil {
		return fmt.Errorf("inspect managed Xray service: %w", err)
	}
	if unitExists {
		if err := m.serviceManager().Stop(ctx); err != nil {
			return fmt.Errorf("%w: %v", errManagedXrayStop, err)
		}
		if err := m.serviceManager().Disable(ctx); err != nil {
			return fmt.Errorf("%w: %v", errManagedXrayStop, err)
		}
	}
	for _, path := range []string{m.configPath, m.previousPath} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove managed Xray config: %w", err)
		}
	}
	if err := m.reconcileFirewall(ctx, nil); err != nil {
		return err
	}
	m.acmeDomains = nil
	return nil
}

func (m *xrayManager) enable(ctx context.Context, proxies []desiredProxy, outboundPreference string) (applyErr error) {
	expectedListeners := expectedProxyListeners(proxies)
	expectedRules := expectedProxyFirewallRules(proxies)
	domains := make([]string, 0)
	seenDomains := map[string]bool{}
	for _, proxy := range proxies {
		if proxy.Security == "tls" && desiredTLSMode(proxy.TLS) == "acme" && !seenDomains[proxy.ServerName] {
			seenDomains[proxy.ServerName] = true
			domains = append(domains, proxy.ServerName)
		}
	}
	candidate, err := renderManagedXrayConfig(proxies, outboundPreference)
	if err != nil {
		return err
	}
	if err := m.ensureManagedXray(ctx); err != nil {
		return err
	}
	for _, domain := range domains {
		if m.acme == nil {
			return errManagedACME
		}
		if _, err := m.acme.ensureCertificate(ctx, domain); err != nil {
			return err
		}
	}
	defer func() {
		if applyErr == nil {
			m.acmeDomains = domains
		}
	}()
	if err := ensureSecureDirectory(m.configDir, 0o700); err != nil {
		return fmt.Errorf("prepare managed Xray config directory: %w", err)
	}

	candidatePath, err := writeTemporaryFile(m.configDir, ".config-candidate-*.json", candidate, 0o600)
	if err != nil {
		return fmt.Errorf("write managed Xray candidate: %w", err)
	}
	defer os.Remove(candidatePath)

	if err := m.validateConfig(ctx, candidatePath); err != nil {
		return err
	}
	unitChanged, err := m.ensureUnit()
	if err != nil {
		return err
	}
	if unitChanged {
		if err := m.serviceManager().DaemonReload(ctx); err != nil {
			return fmt.Errorf("install managed Xray service: %w", err)
		}
	}
	if err := m.serviceManager().Enable(ctx); err != nil {
		return fmt.Errorf("%w: %v", errManagedXrayStart, err)
	}

	current, exists, err := readOptionalFile(m.configPath)
	if err != nil {
		return fmt.Errorf("read managed Xray config: %w", err)
	}
	if exists && bytes.Equal(current, candidate) {
		if err := os.Chmod(m.configPath, 0o600); err != nil {
			return fmt.Errorf("secure managed Xray config: %w", err)
		}
		active, err := m.isActive(ctx)
		if err != nil {
			return err
		}
		if active && m.listenersHealthy(ctx, expectedListeners) {
			return m.reconcileFirewall(ctx, expectedRules)
		}
		var startErr error
		if active {
			startErr = m.serviceManager().Restart(ctx)
		} else {
			startErr = m.serviceManager().Start(ctx)
		}
		if startErr != nil {
			return fmt.Errorf("%w: %v", errManagedXrayStart, startErr)
		}
		if err := m.waitUntilHealthy(ctx, expectedListeners); err != nil {
			return err
		}
		return m.reconcileFirewall(ctx, expectedRules)
	}

	previousListeners, previousRules, previousStateKnown := renderedConfigState(current)
	if exists {
		if err := writeFileAtomically(m.previousPath, current, 0o600); err != nil {
			return fmt.Errorf("save previous managed Xray config: %w", err)
		}
	}
	if err := replaceFile(candidatePath, m.configPath, 0o600); err != nil {
		return fmt.Errorf("install managed Xray config: %w", err)
	}

	if err := m.serviceManager().Restart(ctx); err != nil {
		return m.rollbackFailedApply(ctx, exists, previousListeners, previousRules, previousStateKnown, fmt.Errorf("%w: %v", errManagedXrayStart, err))
	}
	if err := m.waitUntilHealthy(ctx, expectedListeners); err != nil {
		return m.rollbackFailedApply(ctx, exists, previousListeners, previousRules, previousStateKnown, err)
	}
	if err := m.reconcileFirewall(ctx, expectedRules); err != nil {
		return m.rollbackFailedApply(ctx, exists, previousListeners, previousRules, previousStateKnown, err)
	}
	return nil
}

func (m *xrayManager) renewCertificates(ctx context.Context) error {
	if m.acme == nil {
		return nil
	}
	for _, domain := range m.acmeDomains {
		if _, err := m.acme.ensureCertificate(ctx, domain); err != nil {
			return err
		}
	}
	return nil
}

func (m *xrayManager) rollbackFailedApply(ctx context.Context, hasPrevious bool, previousListeners []xrayListener, previousRules []firewallRule, previousStateKnown bool, applyErr error) error {
	log.Printf("new config apply failed: %v", applyErr)
	rollbackContext, cancelRollback := context.WithTimeout(context.WithoutCancel(ctx), managedXrayRollbackTimeout)
	defer cancelRollback()
	if !hasPrevious {
		if err := m.serviceManager().Stop(rollbackContext); err != nil {
			log.Printf("rollback failed: stop managed Xray service: %v", err)
		}
		if err := m.serviceManager().Disable(rollbackContext); err != nil {
			log.Printf("rollback failed: disable managed Xray service: %v", err)
		}
		if err := os.Remove(m.configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("remove failed managed Xray config: %v", err)
		}
		return applyErr
	}

	previous, exists, err := readOptionalFile(m.previousPath)
	if err != nil {
		log.Printf("rollback failed: read previous managed Xray config: %v", err)
		return applyErr
	}
	if !exists {
		log.Print("rollback failed: previous managed Xray config is missing")
		return applyErr
	}
	if err := writeFileAtomically(m.configPath, previous, 0o600); err != nil {
		log.Printf("rollback failed: restore previous managed Xray config: %v", err)
		return applyErr
	}
	if err := m.serviceManager().Restart(rollbackContext); err != nil {
		log.Printf("rollback failed: restart previous managed Xray config: %v", err)
		return applyErr
	}
	if err := m.waitUntilHealthy(rollbackContext, previousListeners); err != nil {
		log.Printf("rollback failed: %v", err)
	}
	if previousStateKnown {
		if err := m.reconcileFirewall(rollbackContext, previousRules); err != nil {
			log.Printf("rollback failed: restore managed firewall rules: %v", err)
		}
	}
	return applyErr
}

func (m *xrayManager) ensureManagedXray(ctx context.Context) error {
	if m.goos != "linux" {
		return fmt.Errorf("%w: %s/%s", errManagedXrayArch, m.goos, m.goarch)
	}
	asset, ok := m.assets[m.goarch]
	if !ok {
		return fmt.Errorf("%w: %s/%s", errManagedXrayArch, m.goos, m.goarch)
	}
	if err := m.checkConflicts(); err != nil {
		return err
	}

	managed, err := regularFileExists(m.markerPath)
	if err != nil {
		return fmt.Errorf("inspect managed Xray marker: %w", err)
	}
	if managed {
		binaryExists, err := regularFileExists(m.binaryPath)
		if err != nil {
			return fmt.Errorf("inspect managed Xray binary: %w", err)
		}
		if binaryExists && m.verifyBinary(ctx, m.binaryPath) == nil {
			if err := os.Chmod(m.binaryPath, 0o755); err != nil {
				return fmt.Errorf("secure managed Xray binary: %w", err)
			}
			return nil
		}
	}

	if err := ensureSecureDirectory(m.installDir, 0o755); err != nil {
		return fmt.Errorf("prepare managed Xray install directory: %w", err)
	}
	archivePath, err := m.download(ctx, asset)
	if err != nil {
		return err
	}
	defer os.Remove(archivePath)

	stagedBinary, cleanupExtract, err := m.extractBinary(archivePath)
	if err != nil {
		return fmt.Errorf("%w: %v", errManagedXrayDownload, err)
	}
	defer cleanupExtract()
	if err := m.verifyBinary(ctx, stagedBinary); err != nil {
		return fmt.Errorf("install managed Xray binary: %w", err)
	}
	if m.validateUpgrade != nil {
		if err := m.validateUpgrade(ctx, stagedBinary); err != nil {
			return err
		}
	}
	if err := writeFileAtomically(m.markerPath, []byte("managed by vps-panel\n"), 0o644); err != nil {
		return fmt.Errorf("write managed Xray marker: %w", err)
	}
	if err := replaceFile(stagedBinary, m.binaryPath, 0o755); err != nil {
		return fmt.Errorf("install managed Xray binary: %w", err)
	}
	return nil
}

func (m *xrayManager) checkConflicts() error {
	for _, unit := range m.unmanagedUnits {
		exists, err := pathExists(unit)
		if err != nil {
			return fmt.Errorf("inspect unmanaged Xray unit: %w", err)
		}
		if exists {
			return errManagedXrayConflict
		}
	}

	managed, err := regularFileExists(m.markerPath)
	if err != nil {
		return fmt.Errorf("inspect managed Xray marker: %w", err)
	}
	if managed {
		return nil
	}
	for _, directory := range []string{m.installDir, m.configDir} {
		hasEntries, err := directoryHasEntries(directory)
		if err != nil {
			return fmt.Errorf("inspect managed Xray directory: %w", err)
		}
		if hasEntries {
			return errManagedXrayConflict
		}
	}
	for _, managedPath := range []string{m.binaryPath, m.configPath, m.previousPath, m.unitPath} {
		if managedPath == "" {
			continue
		}
		exists, err := pathExists(managedPath)
		if err != nil {
			return fmt.Errorf("inspect managed Xray path: %w", err)
		}
		if exists {
			return errManagedXrayConflict
		}
	}
	return nil
}

func (m *xrayManager) download(ctx context.Context, asset managedXrayAsset) (string, error) {
	requestURL := strings.TrimRight(m.releaseBaseURL, "/") + "/" + managedXrayVersion + "/" + asset.name
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return "", fmt.Errorf("%w: create request: %v", errManagedXrayDownload, err)
	}
	response, err := m.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errManagedXrayDownload, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: unexpected HTTP status %s", errManagedXrayDownload, response.Status)
	}
	if response.ContentLength > managedXrayMaxDownloadBytes {
		return "", fmt.Errorf("%w: response is too large", errManagedXrayDownload)
	}

	temporary, err := os.CreateTemp(m.installDir, ".xray-download-*")
	if err != nil {
		return "", fmt.Errorf("%w: create temporary archive: %v", errManagedXrayDownload, err)
	}
	temporaryPath := temporary.Name()
	remove := true
	defer func() {
		temporary.Close()
		if remove {
			os.Remove(temporaryPath)
		}
	}()

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(temporary, hash), io.LimitReader(response.Body, managedXrayMaxDownloadBytes+1))
	if err != nil {
		return "", fmt.Errorf("%w: read response: %v", errManagedXrayDownload, err)
	}
	if written > managedXrayMaxDownloadBytes {
		return "", fmt.Errorf("%w: response is too large", errManagedXrayDownload)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, asset.sha256) {
		return "", fmt.Errorf("%w: got %s", errManagedXrayChecksum, got)
	}
	if err := temporary.Sync(); err != nil {
		return "", fmt.Errorf("%w: sync archive: %v", errManagedXrayDownload, err)
	}
	if err := temporary.Close(); err != nil {
		return "", fmt.Errorf("%w: close archive: %v", errManagedXrayDownload, err)
	}
	remove = false
	return temporaryPath, nil
}

func (m *xrayManager) extractBinary(archivePath string) (string, func(), error) {
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", nil, fmt.Errorf("open archive: %w", err)
	}
	defer archive.Close()

	var binary *zip.File
	for _, entry := range archive.File {
		if filepath.ToSlash(entry.Name) == "xray" {
			binary = entry
			break
		}
	}
	if binary == nil || binary.FileInfo().IsDir() || binary.UncompressedSize64 > managedXrayMaxBinaryBytes {
		return "", nil, errors.New("archive does not contain a valid xray binary")
	}

	input, err := binary.Open()
	if err != nil {
		return "", nil, fmt.Errorf("open archived binary: %w", err)
	}
	defer input.Close()
	extractionDir, err := os.MkdirTemp(m.installDir, ".xray-extract-*")
	if err != nil {
		return "", nil, fmt.Errorf("create extraction directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(extractionDir) }
	outputPath := filepath.Join(extractionDir, "xray")
	output, err := os.OpenFile(outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("create staged binary: %w", err)
	}
	success := false
	defer func() {
		output.Close()
		if !success {
			cleanup()
		}
	}()

	written, err := io.Copy(output, io.LimitReader(input, managedXrayMaxBinaryBytes+1))
	if err != nil {
		return "", nil, fmt.Errorf("extract binary: %w", err)
	}
	if written > managedXrayMaxBinaryBytes {
		return "", nil, errors.New("archived xray binary is too large")
	}
	if err := output.Chmod(0o755); err != nil {
		return "", nil, fmt.Errorf("secure staged binary: %w", err)
	}
	if err := output.Sync(); err != nil {
		return "", nil, fmt.Errorf("sync staged binary: %w", err)
	}
	if err := output.Close(); err != nil {
		return "", nil, fmt.Errorf("close staged binary: %w", err)
	}
	success = true
	return outputPath, cleanup, nil
}

func (m *xrayManager) verifyBinary(ctx context.Context, binaryPath string) error {
	info, err := os.Stat(binaryPath)
	if err != nil {
		return fmt.Errorf("inspect binary: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("binary is not a regular file")
	}
	output, err := m.runCommand(ctx, binaryPath, "version")
	if err != nil {
		return fmt.Errorf("run version check: %w", err)
	}
	fields := strings.Fields(string(output))
	wantVersion := strings.TrimPrefix(managedXrayVersion, "v")
	if len(fields) < 2 || fields[0] != "Xray" || fields[1] != wantVersion {
		return fmt.Errorf("unexpected version output: %s", truncateDiagnostic(output))
	}
	return nil
}

func (m *xrayManager) validateConfig(ctx context.Context, candidatePath string) error {
	output, err := m.runCommand(ctx, m.binaryPath, "run", "-test", "-config", candidatePath)
	if err != nil {
		return fmt.Errorf("%w: %s", errManagedXrayValidation, truncateDiagnostic(output))
	}
	return nil
}

func (m *xrayManager) ensureUnit() (bool, error) {
	changed, err := m.serviceManager().Install()
	if err != nil {
		return false, fmt.Errorf("write managed Xray service: %w", err)
	}
	return changed, nil
}

func (m *xrayManager) isActive(ctx context.Context) (bool, error) {
	return m.serviceManager().IsActive(ctx)
}

func xrayServiceDefinition() serviceDefinition {
	return serviceDefinition{
		Name:        managedXrayServiceName,
		Description: "VPS Panel Managed Xray",
		Command:     managedXrayBinaryPath,
		Arguments:   []string{"run", "-config", managedXrayConfigPath},
	}
}

func (m *xrayManager) serviceManager() serviceManager {
	if m.service != nil {
		return m.service
	}
	return &systemdServiceManager{
		definition: xrayServiceDefinition(),
		path:       m.unitPath,
		runCommand: m.runCommand,
	}
}

func (m *xrayManager) waitUntilHealthy(ctx context.Context, listeners []xrayListener) error {
	consecutiveHealthy := 0
	wasActive := false
	for attempt := 0; attempt < m.healthAttempts; attempt++ {
		active, err := m.isActive(ctx)
		if err != nil {
			return err
		}
		if active {
			wasActive = true
			if m.listenersHealthy(ctx, listeners) {
				consecutiveHealthy++
				if consecutiveHealthy == 2 || m.healthAttempts == 1 {
					return nil
				}
			} else {
				consecutiveHealthy = 0
			}
		} else {
			consecutiveHealthy = 0
		}
		if attempt+1 < m.healthAttempts {
			if err := m.wait(ctx, m.healthCheckDelay); err != nil {
				return fmt.Errorf("%w: %v", errManagedXrayStart, err)
			}
		}
	}
	if wasActive {
		return errManagedXrayHealth
	}
	return errManagedXrayStart
}

func (m *xrayManager) listenersHealthy(ctx context.Context, listeners []xrayListener) bool {
	for _, listener := range listeners {
		if listener.Network == "udp" {
			probe := m.probeUDP
			if probe == nil {
				probe = probeSingboxUDPListener
			}
			if err := probe(listener.Address, listener.Port); err != nil {
				return false
			}
			continue
		}
		if err := m.probeListener(ctx, listener.Address, listener.Port); err != nil {
			return false
		}
	}
	return true
}

func probeXrayListener(ctx context.Context, address string, port int) error {
	connection, err := (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(
		ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(port)),
	)
	if err != nil {
		return err
	}
	return connection.Close()
}

type xrayListener struct {
	Address string
	Port    int
	Network string
}

func expectedProxyListeners(proxies []desiredProxy) []xrayListener {
	listeners := make([]xrayListener, 0, len(proxies))
	seen := make(map[string]struct{}, len(proxies))
	for _, proxy := range proxies {
		if proxy.Protocol == "shadowsocks" && len(proxy.Clients) == 0 {
			continue
		}
		network := ""
		if proxy.Protocol == "hysteria2" {
			network = "udp"
		}
		key := fmt.Sprintf("%s:%d", network, proxy.Port)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		listeners = append(listeners, xrayListener{Address: xrayHealthAddress(proxy.Listen), Port: proxy.Port, Network: network})
	}
	sort.Slice(listeners, func(i, j int) bool { return listeners[i].Port < listeners[j].Port })
	return listeners
}

func xrayHealthAddress(listen string) string {
	if listen == "::" {
		return "::1"
	}
	return "127.0.0.1"
}

func expectedProxyFirewallRules(proxies []desiredProxy) []firewallRule {
	rules := make([]firewallRule, 0, len(proxies)*2)
	for _, proxy := range proxies {
		if proxy.Protocol == "shadowsocks" && len(proxy.Clients) == 0 {
			continue
		}
		if proxy.Protocol != "hysteria2" {
			rules = append(rules, firewallRule{port: proxy.Port, protocol: "tcp"})
		}
		if proxy.Protocol == "shadowsocks" || proxy.Protocol == "hysteria2" {
			rules = append(rules, firewallRule{port: proxy.Port, protocol: "udp"})
		}
	}
	return rules
}

func renderedConfigPorts(value []byte) ([]int, bool) {
	listeners, _, ok := renderedConfigState(value)
	ports := make([]int, 0, len(listeners))
	for _, listener := range listeners {
		ports = append(ports, listener.Port)
	}
	return ports, ok
}

func renderedConfigState(value []byte) ([]xrayListener, []firewallRule, bool) {
	var config renderedXrayConfig
	if len(value) == 0 || json.Unmarshal(value, &config) != nil {
		return nil, nil, false
	}
	listeners := make([]xrayListener, 0, len(config.Inbounds))
	rules := make([]firewallRule, 0, len(config.Inbounds)*2)
	for _, inbound := range config.Inbounds {
		network := ""
		if inbound.Protocol == "hysteria" {
			network = "udp"
		}
		listeners = append(listeners, xrayListener{Address: xrayHealthAddress(inbound.Listen), Port: inbound.Port, Network: network})
		if inbound.Protocol != "hysteria" {
			rules = append(rules, firewallRule{port: inbound.Port, protocol: "tcp"})
		}
		if inbound.Protocol == "shadowsocks" || inbound.Protocol == "hysteria" {
			rules = append(rules, firewallRule{port: inbound.Port, protocol: "udp"})
		}
	}
	return listeners, rules, true
}

func renderManagedXrayBaseConfig() []byte {
	value, _ := renderManagedXrayConfig(nil, "auto")
	return value
}

func writeTemporaryFile(directory, pattern string, data []byte, mode os.FileMode) (string, error) {
	temporary, err := os.CreateTemp(directory, pattern)
	if err != nil {
		return "", err
	}
	temporaryPath := temporary.Name()
	remove := true
	defer func() {
		temporary.Close()
		if remove {
			os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(mode); err != nil {
		return "", err
	}
	if _, err := temporary.Write(data); err != nil {
		return "", err
	}
	if err := temporary.Sync(); err != nil {
		return "", err
	}
	if err := temporary.Close(); err != nil {
		return "", err
	}
	remove = false
	return temporaryPath, nil
}

func writeFileAtomically(path string, data []byte, mode os.FileMode) error {
	if err := ensureParentDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	temporaryPath, err := writeTemporaryFile(filepath.Dir(path), ".vps-panel-xray-*", data, mode)
	if err != nil {
		return err
	}
	defer os.Remove(temporaryPath)
	return replaceFile(temporaryPath, path, mode)
}

func ensureParentDirectory(path string) error {
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("parent path exists and is not a directory")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.MkdirAll(path, 0o755)
}

func replaceFile(source, destination string, mode os.FileMode) error {
	if err := os.Rename(source, destination); err != nil {
		return err
	}
	return os.Chmod(destination, mode)
}

func ensureSecureDirectory(path string, mode os.FileMode) error {
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("path exists and is not a directory")
		}
		return os.Chmod(path, mode)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(path, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func readOptionalFile(path string) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, false, errors.New("path is not a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func regularFileExists(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func directoryHasEntries(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return true, nil
	}
	directory, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer directory.Close()
	_, err = directory.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	return err == nil, err
}

func removeDirectoryContents(path string) error {
	return removeDirectoryContentsExcept(path, "")
}

func removeDirectoryContentsExcept(path, preservedEntry string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("path is not a directory")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == preservedEntry {
			continue
		}
		if err := os.RemoveAll(filepath.Join(path, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func runXrayCommand(ctx context.Context, name string, arguments ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, arguments...)
	output := &cappedBuffer{limit: managedXrayCommandOutputMax}
	command.Stdout = output
	command.Stderr = output
	err := command.Run()
	return output.Bytes(), err
}

type cappedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *cappedBuffer) Write(value []byte) (int, error) {
	written := len(value)
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(value) > remaining {
			value = value[:remaining]
		}
		_, _ = b.buffer.Write(value)
	}
	return written, nil
}

func (b *cappedBuffer) Bytes() []byte {
	return b.buffer.Bytes()
}

func truncateDiagnostic(value []byte) string {
	value = bytes.TrimSpace(value)
	if len(value) > managedXrayCommandOutputMax {
		value = value[:managedXrayCommandOutputMax]
	}
	if len(value) == 0 {
		return "command failed"
	}
	return string(value)
}

func waitForXray(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

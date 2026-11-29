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
	"runtime"
	"strconv"
	"strings"
	"time"
)

// An isolated instance owns only its service and its private configuration.
// The shared binaries and the global port-hopping table remain separately owned.
type hy2Instance struct {
	id                                                   int64
	kernel                                               string
	dir, configPath, journalPath, markerPath, binaryPath string
	service                                              serviceManager
	runCommand                                           func(context.Context, string, ...string) ([]byte, error)
	probeOwned                                           func(context.Context, serviceManager, string, int) error
	serviceEnabled                                       func(context.Context, serviceManager) (bool, error)
	outboundPreference                                   string
	restored                                             bool
}

type hy2InstanceJournal struct {
	Version            int    `json:"version"`
	Previous           []byte `json:"previous,omitempty"`
	HadConfig          bool   `json:"had_config"`
	WasActive          bool   `json:"was_active"`
	RestoreEnabled     bool   `json:"restore_enabled,omitempty"`
	EnablementRecorded bool   `json:"enablement_recorded,omitempty"`
	WasEnabled         bool   `json:"was_enabled,omitempty"`
}

var errHY2InstanceOwnership = errors.New("refusing to modify an unowned Hysteria2 instance")

func newHY2Instance(root string, system initSystem, id int64, kernel string, run func(context.Context, string, ...string) ([]byte, error)) (*hy2Instance, error) {
	if id <= 0 || (kernel != "xray" && kernel != "sing-box") {
		return nil, errUnsupportedManagedConfig
	}
	dir := rootedPath(root, fmt.Sprintf("/etc/vps-panel/hy2/%d/%s", id, kernel))
	binary := managedSingboxBinary
	args := []string{"run", "-c", filepath.Join(dir, "config.json")}
	if kernel == "xray" {
		binary = managedXrayBinaryPath
		args = []string{"run", "-config", filepath.Join(dir, "config.json")}
	}
	definition := serviceDefinition{Name: fmt.Sprintf("vps-panel-hy2-%d-%s", id, kernel), Description: fmt.Sprintf("VPS Panel Hysteria2 %d (%s)", id, kernel), Command: binary, Arguments: args}
	if system != initSystemSystemd {
		return nil, errUnsupportedInitSystem
	}
	return &hy2Instance{id: id, kernel: kernel, dir: dir, configPath: filepath.Join(dir, "config.json"), journalPath: filepath.Join(dir, "transaction.json"), markerPath: filepath.Join(dir, ".managed-by-vps-panel"), binaryPath: binary, service: newServiceManager(system, definition, root, run), runCommand: run, probeOwned: probeSystemdOwnedUDPListener, serviceEnabled: systemdServiceEnabled}, nil
}

func systemdServiceEnabled(ctx context.Context, service serviceManager) (bool, error) {
	m, ok := service.(*systemdServiceManager)
	if !ok {
		return false, errUnsupportedInitSystem
	}
	output, err := m.runCommand(ctx, "systemctl", "show", "--property=UnitFileState", "--value", m.definition.Name+".service")
	if err != nil {
		return false, errors.New("could not determine Hysteria2 service enablement")
	}
	switch strings.TrimSpace(string(output)) {
	case "enabled":
		return true, nil
	case "disabled":
		return false, nil
	default:
		return false, errors.New("Hysteria2 service has an unsupported enablement state")
	}
}

func (m *hy2Instance) isActive(ctx context.Context) (bool, error) {
	systemd, ok := m.service.(*systemdServiceManager)
	if !ok {
		return m.service.IsActive(ctx)
	}
	output, err := systemd.runCommand(ctx, "systemctl", "show", "--property=ActiveState", "--value", systemd.definition.Name+".service")
	if err != nil {
		return false, errors.New("could not determine Hysteria2 service state")
	}
	switch strings.TrimSpace(string(output)) {
	case "active":
		return true, nil
	case "inactive", "failed":
		return false, nil
	default:
		return false, errors.New("Hysteria2 service state is unknown or changing")
	}
}

func (m *hy2Instance) marker() string { return fmt.Sprintf("vps-panel-hy2 %d %s\n", m.id, m.kernel) }

func (m *hy2Instance) claim() error {
	if err := checkHY2PathAncestors(m.dir); err != nil {
		return err
	}
	marker, exists, err := readOptionalFile(m.markerPath)
	if err != nil {
		return err
	}
	if exists {
		if string(marker) != m.marker() {
			return errHY2InstanceOwnership
		}
		if unit, present, err := readOptionalFile(m.service.Path()); err != nil {
			return err
		} else if present {
			definition, ok := m.service.(*systemdServiceManager)
			if !ok || !bytes.Equal(unit, renderSystemdService(definition.definition)) {
				return errHY2InstanceOwnership
			}
		}
		return nil
	}
	occupied, err := directoryHasEntries(m.dir)
	if err != nil {
		return err
	}
	if occupied {
		return errHY2InstanceOwnership
	}
	unitExists, err := pathExists(m.service.Path())
	if err != nil {
		return err
	}
	if unitExists {
		return errHY2InstanceOwnership
	}
	if err := ensureSecureDirectory(m.dir, 0700); err != nil {
		return err
	}
	return writeFileAtomically(m.markerPath, []byte(m.marker()), 0600)
}

// candidate validates the entire managed configuration before any service is stopped.
func (m *hy2Instance) candidate(proxy desiredProxy, statsAddress string) ([]byte, error) {
	if proxy.ID != m.id || proxy.Protocol != "hysteria2" {
		return nil, errUnsupportedManagedConfig
	}
	if m.kernel == "sing-box" {
		return renderManagedSingboxConfig([]desiredProxy{proxy})
	}
	if !validHY2StatsAddress(statsAddress) {
		return nil, errUnsupportedManagedConfig
	}
	data, err := renderManagedXrayConfig([]desiredProxy{proxy}, m.outboundPreference)
	if err != nil {
		return nil, err
	}
	var config renderedXrayConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	config.API.Listen = statsAddress
	return json.MarshalIndent(config, "", "  ")
}

// prepare verifies the target without stopping either the source or target.
func (m *hy2Instance) prepare(ctx context.Context, proxy desiredProxy, statsAddress string) ([]byte, error) {
	if err := m.claim(); err != nil {
		return nil, err
	}
	if pending, err := pathExists(m.journalPath); err != nil {
		return nil, err
	} else if pending {
		return nil, errors.New("Hysteria2 instance has an unresolved transaction")
	}
	return m.validateCandidate(ctx, proxy, statsAddress)
}

func (m *hy2Instance) validateCandidate(ctx context.Context, proxy desiredProxy, statsAddress string) ([]byte, error) {
	candidate, err := m.candidate(proxy, statsAddress)
	if err != nil {
		return nil, err
	}
	file, err := writeTemporaryFile(m.dir, ".candidate-*.json", candidate, 0600)
	if err != nil {
		return nil, err
	}
	defer os.Remove(file)
	args := []string{"check", "-c", file}
	if m.kernel == "xray" {
		args = []string{"run", "-test", "-config", file}
	}
	if _, err := m.runCommand(ctx, m.binaryPath, args...); err != nil {
		return nil, errors.New("Hysteria2 instance configuration validation failed")
	}
	return candidate, nil
}

// replacePending updates a switched target without discarding the original
// rollback record. The coordinator must first persist rollback intent.
func (m *hy2Instance) replacePending(ctx context.Context, proxy desiredProxy, statsAddress string) error {
	if err := m.requireOwned(); err != nil {
		return err
	}
	if pending, err := pathExists(m.journalPath); err != nil {
		return err
	} else if !pending {
		return errors.New("Hysteria2 target has no pending transaction")
	}
	candidate, err := m.validateCandidate(ctx, proxy, statsAddress)
	if err != nil {
		return err
	}
	current, exists, err := readOptionalFile(m.configPath)
	if err != nil || !exists {
		return errors.New("Hysteria2 target configuration is unavailable")
	}
	if bytes.Equal(current, candidate) {
		return m.waitHealthy(ctx, proxy.Listen, proxy.Port)
	}
	if err := writeHY2DurableFile(m.configPath, candidate); err != nil {
		return err
	}
	if err := m.service.Restart(ctx); err != nil {
		return err
	}
	return m.waitHealthy(ctx, proxy.Listen, proxy.Port)
}

// apply keeps the rollback journal until commit is called by the coordinator,
// after it has also confirmed the shared port-hopping rules.
func (m *hy2Instance) apply(ctx context.Context, proxy desiredProxy, statsAddress string) error {
	candidate, err := m.prepare(ctx, proxy, statsAddress)
	if err != nil {
		return err
	}
	old, exists, err := readOptionalFile(m.configPath)
	if err != nil {
		return err
	}
	active, err := m.isActive(ctx)
	if err != nil {
		return err
	}
	if exists && active && bytes.Equal(old, candidate) && m.probeOwned != nil && m.probeOwned(ctx, m.service, proxy.Listen, proxy.Port) == nil {
		return nil
	}
	unitExists, err := pathExists(m.service.Path())
	if err != nil {
		return err
	}
	wasEnabled := false
	if unitExists {
		if m.serviceEnabled == nil {
			return errors.New("Hysteria2 service enablement check unavailable")
		}
		wasEnabled, err = m.serviceEnabled(ctx, m.service)
		if err != nil {
			return err
		}
	}
	journal := hy2InstanceJournal{Version: 1, Previous: old, HadConfig: exists, WasActive: active, EnablementRecorded: true, WasEnabled: wasEnabled}
	encoded, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if err = m.writeJournal(encoded); err != nil {
		return err
	}
	if err = writeHY2DurableFile(m.configPath, candidate); err != nil {
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return errors.Join(err, m.recover(rollbackCtx))
	}
	changed, err := m.service.Install()
	if err == nil && changed {
		err = m.service.DaemonReload(ctx)
	}
	if err == nil {
		err = m.service.Enable(ctx)
	}
	if err == nil {
		if active {
			err = m.service.Restart(ctx)
		} else {
			err = m.service.Start(ctx)
		}
	}
	if err == nil {
		err = m.waitHealthy(ctx, proxy.Listen, proxy.Port)
	}
	if err != nil {
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return errors.Join(err, m.recover(rollbackCtx))
	}
	return nil
}

func (m *hy2Instance) waitHealthy(ctx context.Context, address string, port int) error {
	if m.probeOwned == nil {
		return errors.New("Hysteria2 instance ownership health check unavailable")
	}
	var err error
	for i := 0; i < 8; i++ {
		active, activeErr := m.isActive(ctx)
		if activeErr != nil {
			return activeErr
		}
		if active {
			err = m.probeOwned(ctx, m.service, address, port)
			if err == nil {
				return nil
			}
		} else {
			err = errors.New("Hysteria2 instance service is inactive")
		}
		if i < 7 {
			if waitErr := waitForXray(ctx, 500*time.Millisecond); waitErr != nil {
				return waitErr
			}
		}
	}
	return err
}

// stopForMigration persists recovery information before releasing the source
// port. Only previously enabled managed instances can be migration sources.
func (m *hy2Instance) stopForMigration(ctx context.Context) error {
	return m.stopForMigrationWithRecovery(ctx, true)
}

func (m *hy2Instance) stopForMigrationWithRecovery(ctx context.Context, recoverOnError bool) error {
	if err := m.requireOwned(); err != nil {
		return err
	}
	if exists, err := pathExists(m.journalPath); err != nil {
		return err
	} else if exists {
		return errors.New("Hysteria2 instance has an unresolved transaction")
	}
	previous, exists, err := readOptionalFile(m.configPath)
	if err != nil || !exists {
		return errors.New("Hysteria2 source configuration is unavailable")
	}
	address, port, err := m.previousEndpoint(previous)
	if err != nil {
		return err
	}
	if err := m.waitHealthy(ctx, address, port); err != nil {
		return fmt.Errorf("Hysteria2 source is not healthy: %w", err)
	}
	if m.serviceEnabled == nil {
		return errors.New("Hysteria2 source enablement check unavailable")
	}
	enabled, err := m.serviceEnabled(ctx, m.service)
	if err != nil {
		return err
	}
	if !enabled {
		return errors.New("Hysteria2 source service is not enabled")
	}
	journal := hy2InstanceJournal{Version: 1, Previous: previous, HadConfig: true, WasActive: true, RestoreEnabled: true}
	encoded, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if err = m.writeJournal(encoded); err != nil {
		return err
	}
	if err = m.service.Disable(ctx); err == nil {
		err = m.service.Stop(ctx)
	}
	if err != nil {
		if !recoverOnError {
			return err
		}
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return errors.Join(err, m.recover(rollbackCtx))
	}
	return nil
}

func probeSystemdOwnedUDPListener(ctx context.Context, service serviceManager, address string, port int) error {
	m, ok := service.(*systemdServiceManager)
	if !ok {
		return errUnsupportedInitSystem
	}
	readPID := func() (int, error) {
		out, err := m.runCommand(ctx, "systemctl", "show", "--property=MainPID", "--value", m.definition.Name+".service")
		if err != nil {
			return 0, err
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || pid <= 0 {
			return 0, errors.New("Hysteria2 instance has no main process")
		}
		return pid, nil
	}
	pid, err := readPID()
	if err != nil {
		return err
	}
	proc := filepath.Join("/proc", strconv.Itoa(pid))
	if err := ownedUDPListener(proc, address, port, os.ReadFile, func(dir string) ([]string, error) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names, nil
	}, os.Readlink, func(inode uint64, ip net.IP, port int) (bool, error) {
		selfNS, err := os.Readlink("/proc/self/ns/net")
		if err != nil {
			return false, err
		}
		targetNS, err := os.Readlink(filepath.Join(proc, "ns", "net"))
		if err != nil || selfNS != targetNS {
			return false, errors.New("Hysteria2 instance network namespace differs from Agent")
		}
		return systemUDP6Only(inode, ip, port)
	}); err != nil {
		return err
	}
	current, err := readPID()
	if err != nil || current != pid {
		return errors.New("Hysteria2 instance changed during health check")
	}
	return nil
}

func ownedUDPListener(proc, address string, port int, read func(string) ([]byte, error), list func(string) ([]string, error), readlink func(string) (string, error), v6only udp6OnlyLookup) error {
	allRows, err := readUDPListenerRows(func(name string) ([]byte, error) { return read(filepath.Join(proc, "net", filepath.Base(name))) })
	if err != nil {
		return err
	}
	rows, err := filterUDPListenerRows(allRows, address, port, v6only)
	if err != nil {
		return err
	}
	inodes := map[string]bool{}
	for _, row := range rows {
		if row.inode != 0 {
			inodes[strconv.FormatUint(row.inode, 10)] = true
		}
	}
	if len(inodes) == 0 {
		return errors.New("Hysteria2 instance UDP listener was not found")
	}
	fds, err := list(filepath.Join(proc, "fd"))
	if err != nil {
		return errors.New("Hysteria2 instance socket ownership unavailable")
	}
	owned := map[string]bool{}
	for _, fd := range fds {
		target, err := readlink(filepath.Join(proc, "fd", fd))
		if err == nil && strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
			owned[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")] = true
		}
	}
	for inode := range inodes {
		if !owned[inode] {
			return errors.New("Hysteria2 UDP listener is owned by another process")
		}
	}
	// Inspect both families: a dual-stack or SO_REUSEPORT socket may share
	// traffic even when the configured address uses only one family.
	for _, row := range allRows {
		if row.port == port && (row.inode == 0 || !owned[strconv.FormatUint(row.inode, 10)]) {
			return errors.New("Hysteria2 UDP port is shared with another process")
		}
	}
	// Refuse a result assembled from different socket-table snapshots.
	latest, err := readUDPListenerRows(func(name string) ([]byte, error) { return read(filepath.Join(proc, "net", filepath.Base(name))) })
	if err != nil {
		return err
	}
	portRows := func(rows []udpSocketRow) map[string]int {
		result := make(map[string]int)
		for _, row := range rows {
			if row.port == port {
				result[fmt.Sprintf("%t/%s/%s/%d/%s/%d", row.ipv6, row.address.String(), row.state, row.inode, row.remote, row.remotePort)]++
			}
		}
		return result
	}
	before, after := portRows(allRows), portRows(latest)
	if len(before) != len(after) {
		return errors.New("Hysteria2 UDP listeners changed during health check")
	}
	for key, count := range before {
		if after[key] != count {
			return errors.New("Hysteria2 UDP listeners changed during health check")
		}
	}
	return nil
}

func (m *hy2Instance) recover(ctx context.Context) error {
	if err := m.requireOwned(); err != nil {
		return err
	}
	data, exists, err := readOptionalFile(m.journalPath)
	if err != nil || !exists {
		return err
	}
	var journal hy2InstanceJournal
	if json.Unmarshal(data, &journal) != nil || journal.Version != 1 {
		return errors.New("invalid Hysteria2 instance transaction journal")
	}
	var oldAddress string
	var oldPort int
	if journal.WasActive {
		if !journal.HadConfig {
			return errors.New("invalid Hysteria2 instance transaction journal")
		}
		var err error
		oldAddress, oldPort, err = m.previousEndpoint(journal.Previous)
		if err != nil {
			return err
		}
	}
	active, err := m.isActive(ctx)
	if err != nil {
		return err
	}
	if active {
		if err = m.service.Stop(ctx); err != nil {
			return err
		}
	}
	if journal.HadConfig {
		if err = writeHY2DurableFile(m.configPath, journal.Previous); err != nil {
			return err
		}
	} else if err = os.Remove(m.configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if journal.WasActive {
		if journal.RestoreEnabled {
			if err = m.service.Enable(ctx); err != nil {
				return err
			}
		}
		if err = m.service.Start(ctx); err != nil {
			return err
		}
		m.restored = true
		if err = m.waitHealthy(ctx, oldAddress, oldPort); err != nil {
			return err
		}
	}
	if journal.EnablementRecorded {
		unitExists, err := pathExists(m.service.Path())
		if err != nil {
			return err
		}
		if unitExists {
			if journal.WasEnabled {
				err = m.service.Enable(ctx)
			} else {
				err = m.service.Disable(ctx)
			}
			if err != nil {
				return err
			}
		}
	}
	return m.commit()
}

func (m *hy2Instance) requireOwned() error {
	if err := checkHY2PathAncestors(m.dir); err != nil {
		return err
	}
	marker, exists, err := readOptionalFile(m.markerPath)
	if err != nil {
		return err
	}
	if !exists || string(marker) != m.marker() {
		return errHY2InstanceOwnership
	}
	if unit, present, err := readOptionalFile(m.service.Path()); err != nil {
		return err
	} else if present {
		definition, ok := m.service.(*systemdServiceManager)
		if !ok || !bytes.Equal(unit, renderSystemdService(definition.definition)) {
			return errHY2InstanceOwnership
		}
	}
	return nil
}

func checkHY2PathAncestors(path string) error {
	current, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for {
		info, err := os.Lstat(current)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.IsDir()) {
			return errHY2InstanceOwnership
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
	}
}

func (m *hy2Instance) previousEndpoint(data []byte) (string, int, error) {
	if m.kernel == "sing-box" {
		var config singboxConfig
		if json.Unmarshal(data, &config) != nil || len(config.Inbounds) != 1 || config.Inbounds[0].Tag != fmt.Sprintf("proxy-%d", m.id) || config.Inbounds[0].Type != "hysteria2" {
			return "", 0, errHY2InstanceOwnership
		}
		return config.Inbounds[0].Listen, config.Inbounds[0].ListenPort, nil
	}
	var config renderedXrayConfig
	if json.Unmarshal(data, &config) != nil || len(config.Inbounds) != 1 || config.Inbounds[0].Tag != fmt.Sprintf("proxy-%d", m.id) || config.Inbounds[0].Protocol != "hysteria" {
		return "", 0, errHY2InstanceOwnership
	}
	return config.Inbounds[0].Listen, config.Inbounds[0].Port, nil
}

func (m *hy2Instance) commit() error {
	if err := m.requireOwned(); err != nil {
		return err
	}
	if err := os.Remove(m.journalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncHY2Directory(m.dir)
}

// Persist the rollback record before changing a running service. Syncing the
// directory makes the atomic rename durable across a host crash on Linux.
func (m *hy2Instance) writeJournal(data []byte) error {
	return writeHY2DurableFile(m.journalPath, data)
}

func writeHY2DurableFile(path string, data []byte) error {
	if err := writeFileAtomically(path, data, 0600); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = file.Sync()
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return syncHY2Directory(filepath.Dir(path))
}

func syncHY2Directory(path string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func validHY2StatsAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	n, err := strconv.Atoi(port)
	return err == nil && ip != nil && ip.IsLoopback() && n > 0 && n <= 65535
}

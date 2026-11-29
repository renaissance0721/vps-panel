package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type hy2KernelUpgradeJournal struct {
	Version int    `json:"version"`
	Kernel  string `json:"kernel"`
	Backup  string `json:"backup"`
	SHA256  string `json:"sha256"`
}

// A durable backup is kept before replacing a managed binary. Recovery does
// not restart existing processes: Linux keeps their old executable mapped.
func recoverHY2KernelUpgrade(journalPath, binaryPath, kernel string) error {
	if err := checkHY2PathAncestors(filepath.Dir(journalPath)); err != nil {
		return err
	}
	if err := checkHY2PathAncestors(filepath.Dir(binaryPath)); err != nil {
		return err
	}
	data, exists, err := readOptionalFile(journalPath)
	if err != nil || !exists {
		return err
	}
	var record hy2KernelUpgradeJournal
	if json.Unmarshal(data, &record) != nil || record.Version != 1 || record.Kernel != kernel ||
		!strings.HasPrefix(record.Backup, ".hy2-"+kernel+"-backup-") || filepath.Base(record.Backup) != record.Backup {
		return errors.New("invalid Hysteria2 kernel upgrade journal")
	}
	backup := filepath.Join(filepath.Dir(journalPath), record.Backup)
	previous, present, err := readOptionalFile(backup)
	if err != nil || !present {
		return errors.New("Hysteria2 kernel upgrade backup is unavailable")
	}
	digest := sha256.Sum256(previous)
	if hex.EncodeToString(digest[:]) != record.SHA256 {
		return errors.New("Hysteria2 kernel upgrade backup checksum mismatch")
	}
	current, exists, err := readOptionalFile(binaryPath)
	if err != nil {
		return err
	}
	if exists {
		currentDigest := sha256.Sum256(current)
		if hex.EncodeToString(currentDigest[:]) == record.SHA256 {
			return finishHY2KernelUpgrade(journalPath, backup)
		}
	}
	if err := writeFileAtomically(binaryPath, previous, 0755); err != nil {
		return fmt.Errorf("restore Hysteria2 kernel binary: %w", err)
	}
	// writeFileAtomically synchronizes its temporary file before rename.
	if err := syncHY2Directory(filepath.Dir(binaryPath)); err != nil {
		return err
	}
	return finishHY2KernelUpgrade(journalPath, backup)
}

func finishHY2KernelUpgrade(journalPath, backup string) error {
	if err := os.Remove(journalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := syncHY2Directory(filepath.Dir(journalPath)); err != nil {
		return err
	}
	if err := os.Remove(backup); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncHY2Directory(filepath.Dir(journalPath))
}

func upgradeHY2Kernel(ctx context.Context, kernel, binaryPath, journalPath string, verify func(context.Context, string) error, install func(context.Context) error) error {
	if err := recoverHY2KernelUpgrade(journalPath, binaryPath, kernel); err != nil {
		return err
	}
	previous, exists, err := readOptionalFile(binaryPath)
	if err != nil {
		return err
	}
	if exists && verify(ctx, binaryPath) == nil {
		return nil
	}
	if !exists {
		return install(ctx)
	}
	if err := checkHY2PathAncestors(filepath.Dir(journalPath)); err != nil {
		return err
	}
	if err := ensureSecureDirectory(filepath.Dir(journalPath), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(journalPath), ".hy2-"+kernel+"-backup-*")
	if err != nil {
		return err
	}
	backup := file.Name()
	if _, err = file.Write(previous); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(backup)
		return err
	}
	if err := syncHY2Directory(filepath.Dir(backup)); err != nil {
		os.Remove(backup)
		return err
	}
	digest := sha256.Sum256(previous)
	encoded, err := json.Marshal(hy2KernelUpgradeJournal{Version: 1, Kernel: kernel, Backup: filepath.Base(backup), SHA256: hex.EncodeToString(digest[:])})
	if err != nil {
		_ = os.Remove(backup)
		return err
	}
	if err := writeHY2DurableFile(journalPath, encoded); err != nil {
		// The durable write may fail after rename; preserve its backup if
		// the journal was installed so recovery remains possible.
		_, exists, readErr := readOptionalFile(journalPath)
		if readErr == nil && !exists {
			_ = os.Remove(backup)
		}
		return err
	}
	if err := install(ctx); err != nil {
		return errors.Join(err, recoverHY2KernelUpgrade(journalPath, binaryPath, kernel))
	}
	if err := verify(ctx, binaryPath); err != nil {
		return errors.Join(err, recoverHY2KernelUpgrade(journalPath, binaryPath, kernel))
	}
	return finishHY2KernelUpgrade(journalPath, backup)
}

func (m *hy2Runtime) prepareBinaries(ctx context.Context, state desiredState, values map[int64]hy2RuntimeProxy) error {
	needSingbox, needXray := false, state.Xray.Enabled
	for _, value := range values {
		needSingbox = needSingbox || value.kernel == "sing-box"
		needXray = needXray || value.kernel == "xray"
	}
	for _, migration := range state.Hysteria2Migrations {
		needSingbox = needSingbox || migration.SourceKernel == "sing-box" || migration.TargetKernel == "sing-box"
		needXray = needXray || migration.SourceKernel == "xray" || migration.TargetKernel == "xray"
	}
	needSingbox = needSingbox || len(values) != 0 || len(state.Hysteria2Migrations) != 0 // authenticated Hysteria2 probe
	instances, err := m.instances()
	if err != nil {
		return err
	}
	validate := func(ctx context.Context, kernel, binary string) error {
		paths := []string{}
		if kernel == "xray" {
			paths = append(paths, m.xray.configPath)
		} else {
			paths = append(paths, m.legacy.configPath)
		}
		for _, instance := range instances {
			if instance.kernel == kernel || (kernel == "singbox" && instance.kernel == "sing-box") {
				if err := instance.requireOwned(); err != nil {
					return err
				}
				paths = append(paths, instance.configPath)
			}
		}
		for _, path := range paths {
			_, exists, err := readOptionalFile(path)
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			args := []string{"check", "-c", path}
			run := m.legacy.runCommand
			if kernel == "xray" {
				args, run = []string{"run", "-test", "-config", path}, m.xray.runCommand
			}
			if _, err := run(ctx, binary, args...); err != nil {
				return fmt.Errorf("%s upgrade cannot validate an existing managed configuration", kernel)
			}
		}
		return nil
	}
	journal := func(kernel string) string {
		return rootedPath(m.root, "/var/lib/vps-panel/agent/hy2-kernel-upgrade-"+kernel+".json")
	}
	for _, item := range []struct{ kernel, binary, marker string }{{"singbox", m.legacy.binaryPath, m.legacy.markerPath}, {"xray", m.xray.binaryPath, m.xray.markerPath}} {
		pending, err := pathExists(journal(item.kernel))
		if err != nil {
			return err
		}
		if pending {
			managed, err := regularFileExists(item.marker)
			if err != nil || !managed {
				return errors.New("Hysteria2 upgrade recovery lacks managed kernel ownership")
			}
			if err := recoverHY2KernelUpgrade(journal(item.kernel), item.binary, item.kernel); err != nil {
				return err
			}
		}
	}
	if needSingbox {
		binaryExists, err := regularFileExists(m.legacy.binaryPath)
		if err != nil {
			return err
		}
		if binaryExists {
			managed, err := regularFileExists(m.legacy.markerPath)
			if err != nil {
				return err
			}
			if !managed {
				return errSingboxConflict
			}
		}
		m.legacy.validateUpgrade = func(ctx context.Context, path string) error { return validate(ctx, "singbox", path) }
		defer func() { m.legacy.validateUpgrade = nil }()
		if err := upgradeHY2Kernel(ctx, "singbox", m.legacy.binaryPath, journal("singbox"), m.legacy.verifyBinary, func(ctx context.Context) error { _, _, err := m.legacy.ensureBinary(ctx); return err }); err != nil {
			return err
		}
	}
	if needXray {
		if err := m.xray.checkConflicts(); err != nil {
			return err
		}
		m.xray.validateUpgrade = func(ctx context.Context, path string) error { return validate(ctx, "xray", path) }
		defer func() { m.xray.validateUpgrade = nil }()
		if err := upgradeHY2Kernel(ctx, "xray", m.xray.binaryPath, journal("xray"), m.xray.verifyBinary, m.xray.ensureManagedXray); err != nil {
			return err
		}
	}
	return nil
}

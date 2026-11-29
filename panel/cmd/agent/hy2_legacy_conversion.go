package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type hy2LegacyConversionJournal struct {
	Version  int     `json:"version"`
	Phase    string  `json:"phase"`
	Previous []byte  `json:"previous"`
	Targets  []int64 `json:"targets"`
}

type hy2LegacyTarget struct {
	instance *hy2Instance
	proxy    desiredProxy
}

// hy2LegacyConversion moves all listeners out of the old shared sing-box
// service in one transaction. The old config and firewall are retained until
// the new instances and the port-hopping rules have been verified.
type hy2LegacyConversion struct {
	legacy            *singboxManager
	targets           []hy2LegacyTarget
	journalPath       string
	legacyActive      func(context.Context) (bool, error)
	legacyEnabled     func(context.Context) (bool, error)
	checkHopping      func(context.Context) error
	applyHopping      func(context.Context) error
	verifyTarget      func(context.Context, *hy2Instance, desiredProxy) error
	inactiveIDs       map[int64]bool
	activeIDs         map[int64]bool
	inventoryComplete bool
}

func (m *hy2LegacyConversion) validate() error {
	if m.legacy == nil || m.legacy.service == nil || m.journalPath == "" || len(m.targets) == 0 ||
		m.legacyActive == nil || m.legacyEnabled == nil || m.checkHopping == nil || m.applyHopping == nil || m.verifyTarget == nil {
		return errUnsupportedManagedConfig
	}
	seen := make(map[int64]bool, len(m.targets))
	for _, target := range m.targets {
		if target.instance == nil || target.instance.kernel != "sing-box" || target.proxy.ID != target.instance.id || seen[target.proxy.ID] {
			return errUnsupportedManagedConfig
		}
		seen[target.proxy.ID] = true
	}
	return nil
}

func (m *hy2LegacyConversion) save(journal hy2LegacyConversionJournal) error {
	data, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if err := ensureSecureDirectory(filepath.Dir(m.journalPath), 0700); err != nil {
		return err
	}
	return writeHY2DurableFile(m.journalPath, data)
}

func (m *hy2LegacyConversion) read() (*hy2LegacyConversionJournal, error) {
	data, exists, err := readOptionalFile(m.journalPath)
	if err != nil || !exists {
		return nil, err
	}
	var journal hy2LegacyConversionJournal
	if json.Unmarshal(data, &journal) != nil || journal.Version != 1 || (journal.Phase != "rollback" && journal.Phase != "converted") || len(journal.Targets) != len(m.targets) {
		return nil, errors.New("invalid legacy Hysteria2 conversion journal")
	}
	for i, id := range journal.Targets {
		if id != m.targets[i].instance.id {
			return nil, errors.New("legacy Hysteria2 conversion targets do not match journal")
		}
	}
	var old singboxConfig
	if json.Unmarshal(journal.Previous, &old) != nil || len(old.Inbounds) == 0 {
		return nil, errors.New("invalid previous shared Hysteria2 configuration")
	}
	for _, inbound := range old.Inbounds {
		if inbound.Type != "hysteria2" || inbound.ListenPort < 1 || inbound.ListenPort > 65535 {
			return nil, errors.New("invalid previous shared Hysteria2 listener")
		}
	}
	return &journal, nil
}

func (m *hy2LegacyConversion) start(ctx context.Context) error {
	if err := m.validate(); err != nil {
		return err
	}
	if journal, err := m.read(); err != nil {
		return err
	} else if journal != nil {
		return errors.New("legacy Hysteria2 conversion is already pending")
	}
	managed, err := regularFileExists(m.legacy.markerPath)
	if err != nil || !managed {
		return errors.New("shared sing-box ownership cannot be verified")
	}
	previous, exists, err := readOptionalFile(m.legacy.configPath)
	if err != nil || !exists {
		return errors.New("shared sing-box configuration is unavailable")
	}
	var old singboxConfig
	if json.Unmarshal(previous, &old) != nil || len(old.Inbounds) == 0 {
		return errors.New("shared sing-box configuration is invalid")
	}
	listeners := make([]desiredProxy, 0, len(old.Inbounds))
	for _, inbound := range old.Inbounds {
		if inbound.Type != "hysteria2" || inbound.ListenPort < 1 || inbound.ListenPort > 65535 {
			return errors.New("shared sing-box configuration has an unsupported listener")
		}
		found := false
		for _, target := range m.targets {
			if inbound.Tag == fmt.Sprintf("proxy-%d", target.instance.id) {
				found = true
				break
			}
		}
		if !found {
			text, ok := strings.CutPrefix(inbound.Tag, "proxy-")
			id, err := strconv.ParseInt(text, 10, 64)
			if !ok || err != nil || id <= 0 || (!m.inactiveIDs[id] && (!m.inventoryComplete || m.activeIDs[id])) {
				return errors.New("shared sing-box listener is absent from the conversion")
			}
		}
		listeners = append(listeners, desiredProxy{Listen: inbound.Listen, Port: inbound.ListenPort})
	}
	active, err := m.legacyActive(ctx)
	if err != nil || !active {
		return errors.New("shared sing-box service is not active")
	}
	enabled, err := m.legacyEnabled(ctx)
	if err != nil || !enabled {
		return errors.New("shared sing-box service enablement is unavailable")
	}
	if err := m.legacy.checkHealthy(ctx, listeners); err != nil {
		return fmt.Errorf("shared sing-box service is not healthy: %w", err)
	}
	journal := hy2LegacyConversionJournal{Version: 1, Phase: "rollback", Previous: previous}
	for _, target := range m.targets {
		if _, err := target.instance.prepare(ctx, target.proxy, ""); err != nil {
			return err
		}
		active, err := target.instance.isActive(ctx)
		if err != nil || active {
			return errors.New("isolated Hysteria2 target is already active or unavailable")
		}
		journal.Targets = append(journal.Targets, target.instance.id)
	}
	if err := m.checkHopping(ctx); err != nil {
		return fmt.Errorf("Hysteria2 port hopping preflight: %w", err)
	}
	if err := m.save(journal); err != nil {
		return err
	}
	if err := m.legacy.service.Disable(ctx); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	if err := m.legacy.service.Stop(ctx); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	for _, target := range m.targets {
		if err := target.instance.apply(ctx, target.proxy, ""); err != nil {
			return m.rollbackAfterError(ctx, err)
		}
		if err := m.verifyTarget(ctx, target.instance, target.proxy); err != nil {
			return m.rollbackAfterError(ctx, err)
		}
	}
	if err := m.applyHopping(ctx); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	journal.Phase = "converted"
	if err := m.save(journal); err != nil {
		journal.Phase = "rollback"
		if recordErr := m.save(journal); recordErr != nil {
			return errors.Join(err, errors.New("legacy Hysteria2 conversion outcome is uncertain"), recordErr)
		}
		return m.rollbackAfterError(ctx, err)
	}
	return nil
}

func (m *hy2LegacyConversion) rollbackAfterError(ctx context.Context, cause error) error {
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return errors.Join(cause, m.rollback(rollbackCtx))
}

func (m *hy2LegacyConversion) rollback(ctx context.Context) error {
	journal, err := m.read()
	if err != nil || journal == nil {
		return err
	}
	for i := len(m.targets) - 1; i >= 0; i-- {
		target := m.targets[i].instance
		pending, err := pathExists(target.journalPath)
		if err != nil {
			return err
		}
		if pending {
			if err := target.recover(ctx); err != nil {
				return fmt.Errorf("restore isolated Hysteria2 target: %w", err)
			}
		}
		active, err := target.isActive(ctx)
		if err != nil || active {
			return errors.New("cannot restore shared sing-box while an isolated target may be active")
		}
	}
	if err := writeHY2DurableFile(m.legacy.configPath, journal.Previous); err != nil {
		return err
	}
	if err := m.legacy.service.Enable(ctx); err != nil {
		return err
	}
	if err := m.legacy.service.Start(ctx); err != nil {
		return err
	}
	var old singboxConfig
	if err := json.Unmarshal(journal.Previous, &old); err != nil {
		return err
	}
	listeners := make([]desiredProxy, 0, len(old.Inbounds))
	for _, inbound := range old.Inbounds {
		listeners = append(listeners, desiredProxy{Listen: inbound.Listen, Port: inbound.ListenPort})
	}
	if err := m.legacy.checkHealthy(ctx, listeners); err != nil {
		return err
	}
	return m.removeJournal()
}

// recover restores the shared process for an interrupted conversion, or
// recovers every isolated process after a completed conversion.
func (m *hy2LegacyConversion) recover(ctx context.Context) (bool, error) {
	if err := m.validate(); err != nil {
		return false, err
	}
	journal, err := m.read()
	if err != nil || journal == nil {
		return false, err
	}
	if journal.Phase == "rollback" {
		return false, m.rollback(ctx)
	}
	active, err := m.legacyActive(ctx)
	if err != nil || active {
		return false, errors.New("shared sing-box state does not match completed conversion")
	}
	for _, target := range m.targets {
		instance := target.instance
		if err := instance.requireOwned(); err != nil {
			return false, err
		}
		config, exists, err := readOptionalFile(instance.configPath)
		if err != nil || !exists {
			return false, errors.New("isolated Hysteria2 configuration is unavailable")
		}
		address, port, err := instance.previousEndpoint(config)
		if err != nil {
			return false, err
		}
		active, err := instance.isActive(ctx)
		if err != nil {
			return false, err
		}
		if !active {
			if err := instance.service.Enable(ctx); err != nil {
				return false, err
			}
			if err := instance.service.Start(ctx); err != nil {
				return false, err
			}
		}
		if err := instance.waitHealthy(ctx, address, port); err != nil {
			return false, err
		}
	}
	if err := m.applyHopping(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (m *hy2LegacyConversion) commit(ctx context.Context) error {
	converted, err := m.recover(ctx)
	if err != nil {
		return err
	}
	if !converted {
		return errors.New("legacy Hysteria2 conversion has not completed")
	}
	for _, target := range m.targets {
		if err := target.instance.commit(); err != nil {
			return err
		}
	}
	return m.removeJournal()
}

func (m *hy2LegacyConversion) removeJournal() error {
	if err := os.Remove(m.journalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncHY2Directory(filepath.Dir(m.journalPath))
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
)

// The coordinator record survives Agent restarts and remains until the Panel
// acknowledges the result. Per-instance journals hold the prior configurations.
type hy2MigrationJournal struct {
	Version          int                                  `json:"version"`
	ID               int64                                `json:"id"`
	Source           string                               `json:"source"`
	Target           string                               `json:"target"`
	Phase            string                               `json:"phase"`
	RequestedVersion int64                                `json:"requested_version"`
	FinalTraffic     []agentcontrol.Hysteria2FinalTraffic `json:"final_traffic,omitempty"`
	SourceRestarted  bool                                 `json:"source_restarted,omitempty"`
}

type hy2Migration struct {
	source, target   *hy2Instance
	journalPath      string
	requestedVersion int64
	// Both functions operate on the same unchanged set of hopping rules. A
	// change of kernel and a change of hopping configuration are separate
	// transactions, allowing the previous rules to remain intact on rollback.
	checkHopping    func(context.Context) error
	applyHopping    func(context.Context) error
	verifyTarget    func(context.Context, *hy2Instance, desiredProxy) error
	snapshotTraffic func(context.Context, *hy2Instance) ([]agentcontrol.Hysteria2FinalTraffic, error)
	finalTraffic    []agentcontrol.Hysteria2FinalTraffic
	sourceRestarted bool
}

func (m *hy2Migration) validate() error {
	if m.source == nil || m.target == nil || m.source.id <= 0 || m.source.id != m.target.id ||
		m.source.kernel == m.target.kernel || m.journalPath == "" || m.requestedVersion <= 0 || m.checkHopping == nil || m.applyHopping == nil || m.verifyTarget == nil {
		return errUnsupportedManagedConfig
	}
	return nil
}

func (m *hy2Migration) save(phase string) error {
	journal := hy2MigrationJournal{Version: 1, ID: m.source.id, Source: m.source.kernel, Target: m.target.kernel, Phase: phase, RequestedVersion: m.requestedVersion, FinalTraffic: m.finalTraffic, SourceRestarted: m.sourceRestarted}
	encoded, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	if err := ensureSecureDirectory(filepath.Dir(m.journalPath), 0700); err != nil {
		return err
	}
	return writeHY2DurableFile(m.journalPath, encoded)
}

func (m *hy2Migration) read() (*hy2MigrationJournal, error) {
	data, exists, err := readOptionalFile(m.journalPath)
	if err != nil || !exists {
		return nil, err
	}
	var journal hy2MigrationJournal
	if json.Unmarshal(data, &journal) != nil || journal.Version != 1 || journal.ID != m.source.id ||
		journal.Source != m.source.kernel || journal.Target != m.target.kernel || journal.RequestedVersion != m.requestedVersion ||
		(journal.Phase != "rollback" && journal.Phase != "rolled_back" && journal.Phase != "switched") {
		return nil, errors.New("invalid Hysteria2 migration journal")
	}
	m.finalTraffic = append([]agentcontrol.Hysteria2FinalTraffic(nil), journal.FinalTraffic...)
	m.sourceRestarted = journal.SourceRestarted
	return &journal, nil
}

func (m *hy2Migration) start(ctx context.Context, proxy desiredProxy, statsAddress string) error {
	if err := m.validate(); err != nil {
		return err
	}
	if pending, err := m.read(); err != nil {
		return err
	} else if pending != nil {
		return errors.New("Hysteria2 migration is already pending")
	}
	if _, err := m.target.prepare(ctx, proxy, statsAddress); err != nil {
		return err
	}
	active, err := m.target.isActive(ctx)
	if err != nil {
		return err
	}
	if active {
		return errors.New("Hysteria2 target instance is already active")
	}
	if err := m.checkHopping(ctx); err != nil {
		return fmt.Errorf("Hysteria2 port hopping preflight: %w", err)
	}
	if m.source.kernel == "xray" {
		if m.snapshotTraffic == nil {
			return errors.New("Hysteria2 source traffic snapshot is unavailable")
		}
		m.finalTraffic, err = m.snapshotTraffic(ctx, m.source)
		if err != nil {
			return err
		}
	}
	if err := m.save("rollback"); err != nil {
		return err
	}
	if err := m.source.stopForMigrationWithRecovery(ctx, false); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	if err := m.target.apply(ctx, proxy, statsAddress); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	if err := m.verifyTarget(ctx, m.target, proxy); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	if err := m.applyHopping(ctx); err != nil {
		return m.rollbackAfterError(ctx, fmt.Errorf("Hysteria2 port hopping: %w", err))
	}
	if err := m.save("switched"); err != nil {
		// An fsync failure can leave either phase on disk. Do not start a
		// rollback until its intent is durably recorded again.
		if recordErr := m.save("rollback"); recordErr != nil {
			return errors.Join(err, errors.New("Hysteria2 migration outcome is uncertain"), recordErr)
		}
		return m.rollbackAfterError(ctx, err)
	}
	return nil
}

func (m *hy2Migration) rollbackAfterError(ctx context.Context, cause error) error {
	recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return errors.Join(cause, m.rollback(recoveryCtx))
}

// updateSwitched handles a newer desired state while the Panel receipt is
// pending, such as a client being disabled during the migration.
func (m *hy2Migration) updateSwitched(ctx context.Context, proxy desiredProxy, statsAddress string) error {
	current, exists, err := readOptionalFile(m.target.configPath)
	if err != nil || !exists {
		return m.failSwitched(ctx, errors.New("Hysteria2 target configuration is unavailable"))
	}
	address, port, err := m.target.previousEndpoint(current)
	if err != nil || address != proxy.Listen || port != proxy.Port {
		return m.failSwitched(ctx, errors.New("Hysteria2 endpoint changed while migration was pending"))
	}
	candidate, err := m.target.validateCandidate(ctx, proxy, statsAddress)
	if err != nil {
		return m.failSwitched(ctx, err)
	}
	if bytes.Equal(current, candidate) {
		if err := m.verifyTarget(ctx, m.target, proxy); err != nil {
			return m.failSwitched(ctx, err)
		}
		return nil
	}
	if err := m.checkHopping(ctx); err != nil {
		return m.failSwitched(ctx, err)
	}
	if err := m.save("rollback"); err != nil {
		return err
	}
	if err := m.target.replacePending(ctx, proxy, statsAddress); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	if err := m.verifyTarget(ctx, m.target, proxy); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	if err := m.applyHopping(ctx); err != nil {
		return m.rollbackAfterError(ctx, err)
	}
	if err := m.save("switched"); err != nil {
		if recordErr := m.save("rollback"); recordErr != nil {
			return errors.Join(err, errors.New("Hysteria2 migration outcome is uncertain"), recordErr)
		}
		return m.rollbackAfterError(ctx, err)
	}
	return nil
}

func (m *hy2Migration) failSwitched(ctx context.Context, cause error) error {
	if err := m.save("rollback"); err != nil {
		return errors.Join(cause, errors.New("Hysteria2 migration outcome is uncertain"), err)
	}
	return m.rollbackAfterError(ctx, cause)
}

// recover returns true only when the target was committed and the result
// still needs to be acknowledged by the Panel.
func (m *hy2Migration) recover(ctx context.Context) (bool, error) {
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
	if journal.Phase == "rolled_back" {
		return false, nil
	}
	sourceActive, err := m.source.isActive(ctx)
	if err != nil || sourceActive {
		return false, errors.New("Hysteria2 source state does not match completed migration")
	}
	targetActive, err := m.target.isActive(ctx)
	if err != nil {
		return false, errors.New("Hysteria2 target state does not match completed migration")
	}
	if err := m.target.requireOwned(); err != nil {
		return false, err
	}
	config, exists, err := readOptionalFile(m.target.configPath)
	if err != nil || !exists {
		return false, errors.New("completed Hysteria2 target configuration is unavailable")
	}
	address, port, err := m.target.previousEndpoint(config)
	if err != nil {
		return false, err
	}
	if !targetActive {
		if err := m.target.service.Enable(ctx); err != nil {
			return false, err
		}
		if err := m.target.service.Start(ctx); err != nil {
			return false, err
		}
	}
	if err := m.target.waitHealthy(ctx, address, port); err != nil {
		return false, err
	}
	return true, nil
}

func (m *hy2Migration) rollback(ctx context.Context) error {
	targetJournal, err := pathExists(m.target.journalPath)
	if err != nil {
		return err
	}
	if targetJournal {
		if err := m.target.recover(ctx); err != nil {
			return fmt.Errorf("restore Hysteria2 target: %w", err)
		}
	}
	active, err := m.target.isActive(ctx)
	if err != nil || active {
		return errors.New("cannot restore source while Hysteria2 target may be active")
	}
	sourceJournal, err := pathExists(m.source.journalPath)
	if err != nil {
		return err
	}
	if sourceJournal {
		if m.source.kernel == "xray" {
			// Persist the counter reset intent before restoring the process.
			m.sourceRestarted = true
			if err := m.save("rollback"); err != nil {
				return err
			}
		}
		if err := m.source.recover(ctx); err != nil {
			return fmt.Errorf("restore Hysteria2 source: %w", err)
		}
	}
	if m.source.kernel == "xray" && m.source.restored {
		m.sourceRestarted = true
	}
	// Keep the original traffic snapshot until the Panel acknowledges failure.
	return m.save("rolled_back")
}

// acknowledge must only be called after the Panel records this migration's
// successful result. Removing either instance journal is safe to retry.
func (m *hy2Migration) acknowledge(ctx context.Context) error {
	switched, err := m.recover(ctx)
	if err != nil {
		return err
	}
	if !switched {
		return errors.New("Hysteria2 migration has not completed")
	}
	if err := m.target.commit(); err != nil {
		return err
	}
	if err := m.source.commit(); err != nil {
		return err
	}
	return m.removeJournal()
}

// Once the Panel confirms the target kernel, an inactive or deleted node must
// be cleaned up without starting it merely to acknowledge its journal.
func (m *hy2Migration) acknowledgeInactive(ctx context.Context) error {
	if err := m.validate(); err != nil {
		return err
	}
	journal, err := m.read()
	if err != nil || journal == nil || journal.Phase != "switched" {
		return errors.New("Hysteria2 migration cannot be acknowledged as inactive")
	}
	for _, instance := range []*hy2Instance{m.source, m.target} {
		if err := instance.requireOwned(); err != nil {
			return err
		}
		active, err := instance.isActive(ctx)
		if err != nil {
			return err
		}
		if active {
			if instance == m.source {
				return errors.New("Hysteria2 source is unexpectedly active after migration")
			}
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
		}
	}
	if err := m.target.commit(); err != nil {
		return err
	}
	if err := m.source.commit(); err != nil {
		return err
	}
	return m.removeJournal()
}

func (m *hy2Migration) removeJournal() error {
	if err := os.Remove(m.journalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncHY2Directory(filepath.Dir(m.journalPath))
}

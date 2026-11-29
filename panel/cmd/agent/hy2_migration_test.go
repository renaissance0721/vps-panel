package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
)

type failingStopService struct{ *testSingboxService }

func (f *failingStopService) Stop(context.Context) error { return errors.New("stop failed") }

func migrationInstance(t *testing.T, root string, id int64, kernel string) (*hy2Instance, *testSingboxService) {
	t.Helper()
	m, err := newHY2Instance(root, initSystemSystemd, id, kernel, func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	service := &testSingboxService{path: filepath.Join(root, fmt.Sprintf("service-%d-%s", id, kernel))}
	m.service = service
	m.probeOwned = func(context.Context, serviceManager, string, int) error { return nil }
	m.serviceEnabled = func(context.Context, serviceManager) (bool, error) { return true, nil }
	return m, service
}

func migrationFixture(t *testing.T, sourceKernel, targetKernel string) (*hy2Migration, desiredProxy, *testSingboxService, *testSingboxService) {
	t.Helper()
	root := t.TempDir()
	source, sourceService := migrationInstance(t, root, 1, sourceKernel)
	target, targetService := migrationInstance(t, root, 1, targetKernel)
	proxy := testSingboxProxy(t, 1, 443)
	for i := range proxy.Clients {
		proxy.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", proxy.Clients[i].ID)
	}
	if err := source.apply(t.Context(), proxy, "127.0.0.1:10086"); err != nil {
		t.Fatal(err)
	}
	if err := source.commit(); err != nil {
		t.Fatal(err)
	}
	noChange := func(context.Context) error { return nil }
	migration := &hy2Migration{source: source, target: target, journalPath: filepath.Join(root, "journal", "1.json"), requestedVersion: 7, checkHopping: noChange, applyHopping: noChange,
		verifyTarget: func(context.Context, *hy2Instance, desiredProxy) error { return nil }, snapshotTraffic: func(context.Context, *hy2Instance) ([]agentcontrol.Hysteria2FinalTraffic, error) { return nil, nil }}
	return migration, proxy, sourceService, targetService
}

func TestHY2MigrationBothDirectionsAndAcknowledgement(t *testing.T) {
	for _, direction := range [][2]string{{"sing-box", "xray"}, {"xray", "sing-box"}} {
		t.Run(direction[0]+"-to-"+direction[1], func(t *testing.T) {
			m, proxy, source, target := migrationFixture(t, direction[0], direction[1])
			other, otherService := migrationInstance(t, t.TempDir(), 2, "sing-box")
			otherProxy := testSingboxProxy(t, 2, 8443)
			if err := other.apply(t.Context(), otherProxy, ""); err != nil {
				t.Fatal(err)
			}
			if err := other.commit(); err != nil {
				t.Fatal(err)
			}
			if err := m.start(t.Context(), proxy, "127.0.0.1:10087"); err != nil {
				t.Fatal(err)
			}
			if source.active || !target.active || !otherService.active || otherService.restarts != 0 {
				t.Fatal("migration did not isolate source and target")
			}
			if switched, err := m.recover(t.Context()); err != nil || !switched {
				t.Fatalf("completed migration not recoverable: %v", err)
			}
			if err := m.acknowledge(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(m.journalPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("acknowledged migration still has a coordinator journal")
			}
		})
	}
}

func TestHY2MigrationFailureRestoresSource(t *testing.T) {
	for _, failure := range []string{"target", "hopping", "authentication"} {
		t.Run(failure, func(t *testing.T) {
			m, proxy, source, target := migrationFixture(t, "sing-box", "xray")
			if failure == "target" {
				m.target.probeOwned = func(context.Context, serviceManager, string, int) error { return errors.New("no listener") }
			} else if failure == "hopping" {
				m.applyHopping = func(context.Context) error { return errors.New("firewall failed") }
			} else {
				m.verifyTarget = func(context.Context, *hy2Instance, desiredProxy) error { return errors.New("authentication failed") }
			}
			if err := m.start(t.Context(), proxy, "127.0.0.1:10087"); err == nil {
				t.Fatal("migration failure was accepted")
			}
			if !source.active || target.active {
				t.Fatal("source was not restored or target was left running")
			}
			journal, err := m.read()
			if err != nil || journal == nil || journal.Phase != "rolled_back" {
				t.Fatal("rollback receipt was not retained")
			}
		})
	}
}

func TestHY2MigrationRecoversInterruptedSwitch(t *testing.T) {
	m, proxy, source, target := migrationFixture(t, "sing-box", "xray")
	if err := m.target.claim(); err != nil {
		t.Fatal(err)
	}
	if err := m.save("rollback"); err != nil {
		t.Fatal(err)
	}
	if err := m.source.stopForMigration(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := m.target.apply(t.Context(), proxy, "127.0.0.1:10087"); err != nil {
		t.Fatal(err)
	}
	if switched, err := m.recover(t.Context()); err != nil || switched {
		t.Fatalf("interrupted switch recovery: %v", err)
	}
	if !source.active || target.active {
		t.Fatal("interrupted switch did not restore source")
	}
}

func TestHY2MigrationRestartsCompletedTarget(t *testing.T) {
	m, proxy, source, target := migrationFixture(t, "sing-box", "xray")
	if err := m.start(t.Context(), proxy, "127.0.0.1:10087"); err != nil {
		t.Fatal(err)
	}
	target.active = false // Simulate a host or service restart before the receipt.
	if switched, err := m.recover(t.Context()); err != nil || !switched {
		t.Fatalf("completed migration recovery: %v", err)
	}
	if !target.active || source.active {
		t.Fatal("completed migration did not recover the target in isolation")
	}
}

func TestHY2MigrationReconcilesClientChangeBeforeReceipt(t *testing.T) {
	m, proxy, source, target := migrationFixture(t, "sing-box", "xray")
	if err := m.start(t.Context(), proxy, "127.0.0.1:10087"); err != nil {
		t.Fatal(err)
	}
	proxy.Clients[0].Password = "changed-client-password"
	if err := m.updateSwitched(t.Context(), proxy, "127.0.0.1:10087"); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(m.target.configPath)
	if err != nil || !bytes.Contains(config, []byte("changed-client-password")) || source.active || !target.active {
		t.Fatal("updated client was not applied to the isolated target")
	}
	m.verifyTarget = func(context.Context, *hy2Instance, desiredProxy) error { return errors.New("authentication failed") }
	if err := m.updateSwitched(t.Context(), proxy, "127.0.0.1:10087"); err == nil {
		t.Fatal("failed authentication was accepted")
	}
	if !source.active || target.active {
		t.Fatal("authentication failure did not restore the source")
	}
}

func TestHY2MigrationPersistsFinalXrayTraffic(t *testing.T) {
	m, proxy, _, _ := migrationFixture(t, "xray", "sing-box")
	m.snapshotTraffic = func(context.Context, *hy2Instance) ([]agentcontrol.Hysteria2FinalTraffic, error) {
		return []agentcontrol.Hysteria2FinalTraffic{{ClientID: 1, UplinkBytes: 42, DownlinkBytes: 84}}, nil
	}
	if err := m.start(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	m.finalTraffic = nil
	if switched, err := m.recover(t.Context()); err != nil || !switched || len(m.finalTraffic) != 1 || m.finalTraffic[0].UplinkBytes != 42 {
		t.Fatal("migration restart lost the final Xray traffic snapshot")
	}
}

func TestHY2MigrationPreflightLeavesSourceRunning(t *testing.T) {
	m, proxy, source, target := migrationFixture(t, "sing-box", "xray")
	m.checkHopping = func(context.Context) error { return errors.New("NAT conflict") }
	if err := m.start(t.Context(), proxy, "127.0.0.1:10087"); err == nil {
		t.Fatal("firewall preflight failure was accepted")
	}
	if !source.active || target.active {
		t.Fatal("preflight failure affected service state")
	}
}

func TestHY2MigrationNeverRestartsSourceIfTargetCannotStop(t *testing.T) {
	m, proxy, source, target := migrationFixture(t, "sing-box", "xray")
	m.target.service = &failingStopService{target}
	m.applyHopping = func(context.Context) error { return errors.New("firewall failed") }
	if err := m.start(t.Context(), proxy, "127.0.0.1:10087"); err == nil {
		t.Fatal("migration with an un-stoppable target was accepted")
	}
	if source.active || !target.active {
		t.Fatal("source was restarted while the target still owned its port")
	}
	if _, err := os.Stat(m.journalPath); err != nil {
		t.Fatalf("recovery journal was discarded: %v", err)
	}
}

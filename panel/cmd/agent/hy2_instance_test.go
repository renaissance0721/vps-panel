package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func testHY2Instance(t *testing.T, root string, id int64) (*hy2Instance, *testSingboxService) {
	t.Helper()
	m, err := newHY2Instance(root, initSystemSystemd, id, "sing-box", func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	s := &testSingboxService{path: filepath.Join(root, "service-"+m.kernel+"-"+string(rune('0'+id)))}
	m.service = s
	m.probeOwned = func(context.Context, serviceManager, string, int) error { return nil }
	m.serviceEnabled = func(context.Context, serviceManager) (bool, error) { return true, nil }
	return m, s
}

func TestHY2MigrationSourceRecoversAfterInterruptedStop(t *testing.T) {
	m, service := testHY2Instance(t, t.TempDir(), 1)
	proxy := testSingboxProxy(t, 1, 443)
	if err := m.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.commit(); err != nil {
		t.Fatal(err)
	}
	if err := m.stopForMigration(t.Context()); err != nil {
		t.Fatal(err)
	}
	if service.active {
		t.Fatal("source was not stopped")
	}
	if err := m.recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !service.active {
		t.Fatal("source was not restarted")
	}
}

func TestHY2MigrationPreparationDoesNotStopSource(t *testing.T) {
	source, service := testHY2Instance(t, t.TempDir(), 1)
	proxy := testSingboxProxy(t, 1, 443)
	if err := source.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := source.commit(); err != nil {
		t.Fatal(err)
	}
	target, _ := testHY2Instance(t, t.TempDir(), 1)
	target.runCommand = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("invalid configuration")
	}
	if _, err := target.prepare(t.Context(), proxy, ""); err == nil {
		t.Fatal("invalid target was accepted")
	}
	if !service.active {
		t.Fatal("target preparation stopped the source")
	}
}

func TestHY2MigrationRejectsUnknownSourceEnablement(t *testing.T) {
	m, service := testHY2Instance(t, t.TempDir(), 1)
	proxy := testSingboxProxy(t, 1, 443)
	if err := m.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.commit(); err != nil {
		t.Fatal(err)
	}
	m.serviceEnabled = func(context.Context, serviceManager) (bool, error) {
		return false, errors.New("systemctl unavailable")
	}
	if err := m.stopForMigration(t.Context()); err == nil {
		t.Fatal("unknown enablement was accepted")
	}
	if !service.active {
		t.Fatal("source stopped although enablement could not be verified")
	}
	if _, err := os.Stat(m.journalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("journal created before preflight completed")
	}
}

func TestHY2InstanceRejectsUnknownSystemdState(t *testing.T) {
	m, err := newHY2Instance(t.TempDir(), initSystemSystemd, 1, "sing-box", func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("permission denied")
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.isActive(t.Context()); err == nil {
		t.Fatal("systemctl failure was treated as inactive")
	}
}

func TestHY2InstanceRollbackAndIsolation(t *testing.T) {
	root := t.TempDir()
	a, svcA := testHY2Instance(t, root, 1)
	b, svcB := testHY2Instance(t, root, 2)
	pa, pb := testSingboxProxy(t, 1, 443), testSingboxProxy(t, 2, 8443)
	if err := a.apply(t.Context(), pa, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.commit(); err != nil {
		t.Fatal(err)
	}
	if err := b.apply(t.Context(), pb, ""); err != nil {
		t.Fatal(err)
	}
	if err := b.commit(); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(a.configPath)
	if err != nil {
		t.Fatal(err)
	}
	pa.Hysteria2.UpMbps++
	svcA.failRestart = true
	if err := a.apply(t.Context(), pa, ""); err == nil {
		t.Fatal("failed restart was accepted")
	}
	restored, err := os.ReadFile(a.configPath)
	if err != nil || !bytes.Equal(restored, old) || !svcA.active {
		t.Fatalf("old instance not restored: %v", err)
	}
	if !svcB.active || svcB.restarts != 0 {
		t.Fatal("another instance was restarted or stopped")
	}
}

func TestHY2InstanceRecoversPendingTransaction(t *testing.T) {
	root := t.TempDir()
	m, service := testHY2Instance(t, root, 1)
	p := testSingboxProxy(t, 1, 443)
	if err := m.apply(t.Context(), p, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.commit(); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(m.configPath)
	if err != nil {
		t.Fatal(err)
	}
	p.Hysteria2.UpMbps++
	if err := m.apply(t.Context(), p, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.journalPath); err != nil {
		t.Fatalf("pending transaction missing: %v", err)
	}
	if err := m.recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(m.configPath)
	if err != nil || !bytes.Equal(restored, old) || !service.active {
		t.Fatalf("restart recovery failed: %v", err)
	}
	if _, err = os.Stat(m.journalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("completed journal still present")
	}
}

func TestHY2InstanceRefusesUnownedFiles(t *testing.T) {
	root := t.TempDir()
	m, _ := testHY2Instance(t, root, 1)
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(m.dir, "foreign")
	if err := os.WriteFile(foreign, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.apply(t.Context(), testSingboxProxy(t, 1, 443), ""); !errors.Is(err, errHY2InstanceOwnership) {
		t.Fatalf("unowned instance = %v", err)
	}
	data, err := os.ReadFile(foreign)
	if err != nil || string(data) != "keep" {
		t.Fatal("unowned file changed")
	}
}

func TestHY2InstanceRefusesSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "etc", "vps-panel")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	foreign := t.TempDir()
	if err := os.Symlink(foreign, filepath.Join(parent, "hy2")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	m, _ := testHY2Instance(t, root, 1)
	if err := m.claim(); !errors.Is(err, errHY2InstanceOwnership) {
		t.Fatalf("symlinked Hysteria2 directory accepted: %v", err)
	}
	entries, err := os.ReadDir(foreign)
	if err != nil || len(entries) != 0 {
		t.Fatal("symlink target was modified")
	}
}

func TestOwnedUDPListenerRejectsAnotherProcess(t *testing.T) {
	read := func(string) ([]byte, error) {
		return []byte("  1: 00000000:01BB 00000000:0000 07 00000000:00000000 00:00000000 00000000 0 0 12345\n"), nil
	}
	list := func(string) ([]string, error) { return []string{"4"}, nil }
	wrong := func(string) (string, error) { return "socket:[67890]", nil }
	if err := ownedUDPListener("/fake/proc", "0.0.0.0", 443, read, list, wrong); err == nil {
		t.Fatal("another process socket accepted")
	}
	right := func(string) (string, error) { return "socket:[12345]", nil }
	if err := ownedUDPListener("/fake/proc", "0.0.0.0", 443, read, list, right); err != nil {
		t.Fatalf("owned socket rejected: %v", err)
	}
	shared := func(string) ([]byte, error) {
		return []byte("  1: 00000000:01BB 00000000:0000 07 00000000:00000000 00:00000000 00000000 0 0 12345\n  2: 0100007F:01BB 00000000:0000 07 00000000:00000000 00:00000000 00000000 0 0 67890\n"), nil
	}
	if err := ownedUDPListener("/fake/proc", "0.0.0.0", 443, shared, list, right); err == nil {
		t.Fatal("port shared with another process was accepted")
	}
}

func TestHY2InstanceCandidateUsesIsolatedStatsEndpoint(t *testing.T) {
	m, err := newHY2Instance(t.TempDir(), initSystemSystemd, 7, "xray", func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	p := testSingboxProxy(t, 7, 443)
	for i := range p.Clients {
		p.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", p.Clients[i].ID)
	}
	data, err := m.candidate(p, "127.0.0.1:12345")
	if err != nil {
		t.Fatal(err)
	}
	var config renderedXrayConfig
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	if config.API.Listen != "127.0.0.1:12345" || len(config.Inbounds) != 1 || config.Inbounds[0].Tag != "proxy-7" {
		t.Fatal("incorrect isolated Xray candidate")
	}
	if _, err = m.candidate(p, "0.0.0.0:12345"); !errors.Is(err, errUnsupportedManagedConfig) {
		t.Fatalf("non-loopback statistics API accepted: %v", err)
	}
}

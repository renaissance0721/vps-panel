package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type failingStartService struct{ *testSingboxService }

func (f *failingStartService) Start(context.Context) error { return errors.New("start failed") }

func legacyConversionFixture(t *testing.T) (*hy2LegacyConversion, *testSingboxService, []*testSingboxService) {
	t.Helper()
	root := t.TempDir()
	p1, p2 := testSingboxProxy(t, 1, 443), testSingboxProxy(t, 2, 8443)
	config, err := renderManagedSingboxConfig([]desiredProxy{p1, p2})
	if err != nil {
		t.Fatal(err)
	}
	marker, configPath := filepath.Join(root, "legacy.marker"), filepath.Join(root, "legacy.json")
	if err := os.WriteFile(marker, []byte("managed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	legacyService := &testSingboxService{active: true, path: filepath.Join(root, "legacy.service")}
	legacy := &singboxManager{markerPath: marker, configPath: configPath, service: legacyService, probeUDP: func(string, int) error { return nil }, wait: func(context.Context, time.Duration) error { return nil }}
	t1, s1 := migrationInstance(t, root, 1, "sing-box")
	t2, s2 := migrationInstance(t, root, 2, "sing-box")
	noChange := func(context.Context) error { return nil }
	m := &hy2LegacyConversion{
		legacy: legacy, targets: []hy2LegacyTarget{{t1, p1}, {t2, p2}}, journalPath: filepath.Join(root, "conversion", "journal.json"),
		legacyActive:  func(context.Context) (bool, error) { return legacyService.active, nil },
		legacyEnabled: func(context.Context) (bool, error) { return true, nil }, checkHopping: noChange, applyHopping: noChange,
		verifyTarget: func(context.Context, *hy2Instance, desiredProxy) error { return nil },
	}
	return m, legacyService, []*testSingboxService{s1, s2}
}

func TestLegacyHY2ConversionRecoversAllNodes(t *testing.T) {
	m, legacy, targets := legacyConversionFixture(t)
	if err := m.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if legacy.active || !targets[0].active || !targets[1].active {
		t.Fatal("legacy conversion did not start both isolated nodes")
	}
	targets[1].active = false
	if converted, err := m.recover(t.Context()); err != nil || !converted || !targets[1].active {
		t.Fatalf("completed conversion did not recover target: %v", err)
	}
	if err := m.commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyHY2ConversionRollsBackAllNodes(t *testing.T) {
	m, legacy, targets := legacyConversionFixture(t)
	m.targets[1].instance.service = &failingStartService{targets[1]}
	if err := m.start(t.Context()); err == nil {
		t.Fatal("failed isolated target was accepted")
	}
	if !legacy.active || targets[0].active || targets[1].active {
		t.Fatal("conversion did not restore shared service and stop targets")
	}
}

func TestLegacyHY2ConversionRejectsMissingLegacyListener(t *testing.T) {
	m, legacy, targets := legacyConversionFixture(t)
	m.targets = m.targets[:1]
	if err := m.start(t.Context()); err == nil {
		t.Fatal("conversion silently omitted a legacy node")
	}
	if !legacy.active || targets[0].active || targets[1].active {
		t.Fatal("rejected conversion changed service state")
	}
}

func TestLegacyHY2ConversionAllowsExplicitlyInactiveNode(t *testing.T) {
	m, legacy, targets := legacyConversionFixture(t)
	m.targets = m.targets[:1]
	m.inactiveIDs = map[int64]bool{2: true}
	if err := m.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if legacy.active || !targets[0].active || targets[1].active {
		t.Fatal("conversion did not respect inactive node state")
	}
}

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
)

func TestHY2RuntimeMigrationAndPanelAcknowledgement(t *testing.T) {
	root := t.TempDir()
	services := make(map[string]*testSingboxService)
	instances := make(map[string]*hy2Instance)
	legacy := &singboxManager{service: &testSingboxService{path: filepath.Join(root, "legacy-service")}}
	m := &hy2Runtime{root: root, legacy: legacy, modePath: filepath.Join(root, "state", "mode"), conversionPath: filepath.Join(root, "state", "conversion.json"), migrationDir: filepath.Join(root, "state", "migrations")}
	m.instance = func(id int64, kernel string) (*hy2Instance, error) {
		key := fmt.Sprintf("%d-%s", id, kernel)
		if instance := instances[key]; instance != nil {
			return instance, nil
		}
		instance, service := migrationInstance(t, root, id, kernel)
		instances[key], services[key] = instance, service
		return instance, nil
	}
	m.prepare = func(context.Context, desiredState, map[int64]hy2RuntimeProxy) error { return nil }
	m.reconcileFirewall = func(context.Context, []firewallRule) error { return nil }
	m.verify = func(context.Context, *hy2Instance, desiredProxy) error { return nil }
	if err := m.writeMode(); err != nil {
		t.Fatal(err)
	}
	a, b, c := testSingboxProxy(t, 1, 443), testSingboxProxy(t, 2, 8443), testSingboxProxy(t, 3, 9443)
	for _, proxy := range []*desiredProxy{&a, &b, &c} {
		for i := range proxy.Clients {
			proxy.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", proxy.Clients[i].ID)
		}
	}
	for _, setup := range []struct {
		proxy         desiredProxy
		kernel, stats string
	}{{a, "sing-box", ""}, {b, "sing-box", ""}, {c, "xray", "127.0.0.1:10088"}} {
		instance, err := m.instance(setup.proxy.ID, setup.kernel)
		if err != nil {
			t.Fatal(err)
		}
		if err := instance.apply(t.Context(), setup.proxy, setup.stats); err != nil {
			t.Fatal(err)
		}
		if err := instance.commit(); err != nil {
			t.Fatal(err)
		}
	}
	// A client may change while the migration is queued. The target receives
	// the new credential without restarting the still-running source first.
	a.Clients[0].Password = "updated-client-password"
	state := desiredState{Singbox: &desiredSingboxState{Enabled: true, Proxies: []desiredProxy{a, b}}, Xray: desiredXrayState{Enabled: true, Proxies: []desiredProxy{c}},
		Hysteria2Migrations: []agentcontrol.Hysteria2Migration{{ProxyID: 1, SourceKernel: "sing-box", TargetKernel: "xray", RequestedVersion: 7, Enabled: true}}}
	refresh := func(context.Context) error { return nil }
	reports, err := m.apply(t.Context(), state, refresh)
	if err != nil || len(reports) != 1 || reports[0].Status != "success" {
		t.Fatalf("migration result = %+v, %v", reports, err)
	}
	if services["1-sing-box"].active || services["1-sing-box"].restarts != 0 || !services["1-xray"].active || !services["2-sing-box"].active || !services["3-xray"].active ||
		services["2-sing-box"].restarts != 0 || services["3-xray"].restarts != 0 {
		t.Fatal("migration affected another Hysteria2 instance")
	}
	state.Hysteria2Migrations = nil
	state.Singbox.Proxies = []desiredProxy{b}
	state.Xray.Proxies = []desiredProxy{a, c}
	if _, err := m.apply(t.Context(), state, refresh); err != nil {
		t.Fatalf("reconciling Panel confirmation: %v", err)
	}
	if services["2-sing-box"].restarts != 0 || services["3-xray"].restarts != 0 {
		t.Fatal("confirmation restarted an unrelated instance")
	}
	state.Xray.Proxies = []desiredProxy{c}
	state.Hysteria2Migrations = []agentcontrol.Hysteria2Migration{{ProxyID: 1, SourceKernel: "xray", TargetKernel: "sing-box", RequestedVersion: 8}}
	reports, err = m.apply(t.Context(), state, refresh)
	if err != nil || len(reports) != 1 || reports[0].Status != "success" || services["1-xray"].active {
		t.Fatalf("idle migration result = %+v, %v", reports, err)
	}
	if !services["2-sing-box"].active || !services["3-xray"].active {
		t.Fatal("idle migration affected another instance")
	}
}

func TestHY2RuntimeInterruptedXrayMigrationRetainsTrafficUntilReceipt(t *testing.T) {
	migration, proxy, source, _ := migrationFixture(t, "xray", "sing-box")
	migration.finalTraffic = []agentcontrol.Hysteria2FinalTraffic{{ClientID: proxy.Clients[0].ID, UplinkBytes: 123, DownlinkBytes: 456}}
	if err := migration.save("rollback"); err != nil {
		t.Fatal(err)
	}
	if err := migration.source.stopForMigration(t.Context()); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(migration.journalPath))
	m := &hy2Runtime{root: root, migrationDir: filepath.Dir(migration.journalPath), verify: func(context.Context, *hy2Instance, desiredProxy) error { return nil }}
	m.instance = func(_ int64, kernel string) (*hy2Instance, error) {
		if kernel == "xray" {
			return migration.source, nil
		}
		return migration.target, nil
	}
	snapshots := 0
	m.snapshotTraffic = func(context.Context, *hy2Instance) ([]agentcontrol.Hysteria2FinalTraffic, error) {
		snapshots++
		return nil, nil
	}
	request := agentcontrol.Hysteria2Migration{ProxyID: proxy.ID, SourceKernel: "xray", TargetKernel: "sing-box", RequestedVersion: 7, Enabled: true}
	state := desiredState{Hysteria2Migrations: []agentcontrol.Hysteria2Migration{request}}
	values := map[int64]hy2RuntimeProxy{proxy.ID: {proxy: proxy, kernel: "xray"}}
	for attempt := 0; attempt < 2; attempt++ {
		reports, err := m.applyMigrations(t.Context(), state, values, func(context.Context) error { return nil })
		if err == nil || len(reports) != 1 || reports[0].Status != "failed" || !reports[0].SourceRestarted || len(reports[0].FinalTraffic) != 1 || reports[0].FinalTraffic[0].UplinkBytes != 123 || snapshots != 0 || !source.active {
			t.Fatalf("recovery report %+v, snapshots=%d, error=%v", reports, snapshots, err)
		}
	}
	if err := m.reconcileMigrationJournals(t.Context(), desiredState{}, values, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(migration.journalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("acknowledged rollback journal remains")
	}
}

func TestHY2RuntimeDetectsActiveInstanceWithoutModeMarker(t *testing.T) {
	root := t.TempDir()
	instance, service := migrationInstance(t, root, 1, "sing-box")
	if err := instance.apply(t.Context(), testSingboxProxy(t, 1, 443), ""); err != nil {
		t.Fatal(err)
	}
	if err := instance.commit(); err != nil {
		t.Fatal(err)
	}
	m := &hy2Runtime{root: root, modePath: filepath.Join(root, "state", "mode"), conversionPath: filepath.Join(root, "state", "conversion.json"), migrationDir: filepath.Join(root, "state", "migrations")}
	m.instance = func(id int64, kernel string) (*hy2Instance, error) {
		if id == 1 && kernel == "sing-box" {
			return instance, nil
		}
		other, _ := migrationInstance(t, root, id, kernel)
		return other, nil
	}
	if needed, err := m.needed(t.Context(), desiredState{}); err != nil || !needed {
		t.Fatalf("active instance should enable isolated mode: %v, %v", needed, err)
	}
	service.active = false
	if needed, err := m.needed(t.Context(), desiredState{}); err != nil || needed {
		t.Fatalf("inactive instance should not require isolated mode: %v, %v", needed, err)
	}
}

func TestHY2RuntimePurgeRefusesUnownedFiles(t *testing.T) {
	root := t.TempDir()
	instance, service := migrationInstance(t, root, 1, "sing-box")
	proxy := testSingboxProxy(t, 1, 443)
	if err := instance.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := instance.commit(); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(instance.dir, "user-file")
	if err := os.WriteFile(foreign, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &hy2Runtime{root: root, modePath: filepath.Join(root, "state", "mode"), conversionPath: filepath.Join(root, "state", "conversion.json"), migrationDir: filepath.Join(root, "state", "migrations")}
	m.instance = func(id int64, kernel string) (*hy2Instance, error) {
		if id == 1 && kernel == "sing-box" {
			return instance, nil
		}
		other, _ := migrationInstance(t, root, id, kernel)
		return other, nil
	}
	if err := m.purge(t.Context()); err == nil {
		t.Fatal("purge accepted an unowned file")
	}
	if !service.active {
		t.Fatal("purge stopped a service before verifying ownership")
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "keep" {
		t.Fatal("purge changed the unowned file")
	}
}

func TestHY2RuntimeRemovesOnlyInactiveOwnedInstance(t *testing.T) {
	root := t.TempDir()
	instance, service := migrationInstance(t, root, 1, "sing-box")
	proxy := testSingboxProxy(t, 1, 443)
	if err := instance.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := instance.commit(); err != nil {
		t.Fatal(err)
	}
	if err := removeInactiveHY2Instance(t.Context(), instance); err == nil {
		t.Fatal("active instance was removed")
	}
	service.active = false
	if err := removeInactiveHY2Instance(t.Context(), instance); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(instance.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("inactive owned instance directory remains")
	}
}

func TestHY2RuntimeRemovesOldKernelAfterConfirmedMigration(t *testing.T) {
	root := t.TempDir()
	source, sourceService := migrationInstance(t, root, 1, "sing-box")
	target, targetService := migrationInstance(t, root, 1, "xray")
	proxy := testSingboxProxy(t, 1, 443)
	for i := range proxy.Clients {
		proxy.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", proxy.Clients[i].ID)
	}
	if err := source.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := source.commit(); err != nil {
		t.Fatal(err)
	}
	sourceService.active = false
	if err := target.apply(t.Context(), proxy, "127.0.0.1:10088"); err != nil {
		t.Fatal(err)
	}
	if err := target.commit(); err != nil {
		t.Fatal(err)
	}
	m := &hy2Runtime{root: root, modePath: filepath.Join(root, "state", "mode"), conversionPath: filepath.Join(root, "state", "conversion.json"), migrationDir: filepath.Join(root, "state", "migrations")}
	m.instance = func(_ int64, kernel string) (*hy2Instance, error) {
		if kernel == "xray" {
			return target, nil
		}
		return source, nil
	}
	m.prepare = func(context.Context, desiredState, map[int64]hy2RuntimeProxy) error { return nil }
	m.reconcileFirewall = func(context.Context, []firewallRule) error { return nil }
	m.verify = func(context.Context, *hy2Instance, desiredProxy) error { return nil }
	if err := m.writeMode(); err != nil {
		t.Fatal(err)
	}
	state := desiredState{Hysteria2InventoryComplete: true, Xray: desiredXrayState{Enabled: true, Proxies: []desiredProxy{proxy}}}
	if _, err := m.apply(t.Context(), state, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old kernel instance was retained")
	}
	if !targetService.active || targetService.restarts != 0 {
		t.Fatal("active instance was disrupted")
	}
}

func TestHY2RuntimeConfirmsAlreadyRunningTarget(t *testing.T) {
	root := t.TempDir()
	instances := make(map[string]*hy2Instance)
	m := &hy2Runtime{root: root, migrationDir: filepath.Join(root, "migrations"), verify: func(context.Context, *hy2Instance, desiredProxy) error { return nil }}
	m.instance = func(id int64, kernel string) (*hy2Instance, error) {
		key := fmt.Sprintf("%d-%s", id, kernel)
		if instance := instances[key]; instance != nil {
			return instance, nil
		}
		instance, _ := migrationInstance(t, root, id, kernel)
		instances[key] = instance
		return instance, nil
	}
	proxy := testSingboxProxy(t, 1, 443)
	target, _ := m.instance(1, "sing-box")
	if err := target.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := target.commit(); err != nil {
		t.Fatal(err)
	}
	request := agentcontrol.Hysteria2Migration{ProxyID: 1, SourceKernel: "xray", TargetKernel: "sing-box", RequestedVersion: 7}
	state := desiredState{Hysteria2Migrations: []agentcontrol.Hysteria2Migration{request}}
	reports, err := m.applyMigrations(t.Context(), state, map[int64]hy2RuntimeProxy{1: {proxy: proxy, kernel: "xray"}}, func(context.Context) error { return nil })
	if err != nil || len(reports) != 1 || reports[0].Status != "success" {
		t.Fatalf("already-running target result = %+v, %v", reports, err)
	}
}

func TestHY2RuntimeAcknowledgesInactiveOrDeletedTarget(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		t.Run(fmt.Sprint("deleted=", deleted), func(t *testing.T) {
			migration, proxy, source, target := migrationFixture(t, "sing-box", "xray")
			if err := migration.start(t.Context(), proxy, "127.0.0.1:10087"); err != nil {
				t.Fatal(err)
			}
			m := &hy2Runtime{migrationDir: filepath.Dir(migration.journalPath), verify: func(context.Context, *hy2Instance, desiredProxy) error { return nil }}
			m.instance = func(_ int64, kernel string) (*hy2Instance, error) {
				if kernel == "sing-box" {
					return migration.source, nil
				}
				return migration.target, nil
			}
			state := desiredState{Hysteria2InventoryComplete: true}
			if !deleted {
				state.InactiveHysteria2 = []agentcontrol.InactiveHysteria2{{ID: 1, Kernel: "xray"}}
			}
			if err := m.reconcileMigrationJournals(t.Context(), state, nil, func(context.Context) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if source.active || target.active {
				t.Fatal("inactive target or source is still running")
			}
			if _, err := os.Stat(migration.journalPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("acknowledged inactive migration retained its journal")
			}
		})
	}
}

func TestHY2RuntimeDoesNotAcknowledgeWrongInactiveKernel(t *testing.T) {
	migration, proxy, _, target := migrationFixture(t, "sing-box", "xray")
	if err := migration.start(t.Context(), proxy, "127.0.0.1:10087"); err != nil {
		t.Fatal(err)
	}
	m := &hy2Runtime{migrationDir: filepath.Dir(migration.journalPath), verify: func(context.Context, *hy2Instance, desiredProxy) error { return nil }}
	m.instance = func(_ int64, kernel string) (*hy2Instance, error) {
		if kernel == "sing-box" {
			return migration.source, nil
		}
		return migration.target, nil
	}
	state := desiredState{Hysteria2InventoryComplete: true, InactiveHysteria2: []agentcontrol.InactiveHysteria2{{ID: 1, Kernel: "sing-box"}}}
	if err := m.reconcileMigrationJournals(t.Context(), state, nil, func(context.Context) error { return nil }); err == nil {
		t.Fatal("journal was acknowledged despite a mismatched Panel kernel")
	}
	if !target.active {
		t.Fatal("mismatched state stopped the target before safe reconciliation")
	}
}

func TestHY2RuntimeClearsOldRollbackBeforeNewMigration(t *testing.T) {
	migration, proxy, _, _ := migrationFixture(t, "sing-box", "xray")
	if err := migration.save("rolled_back"); err != nil {
		t.Fatal(err)
	}
	m := &hy2Runtime{migrationDir: filepath.Dir(migration.journalPath), verify: func(context.Context, *hy2Instance, desiredProxy) error { return nil }}
	m.instance = func(_ int64, kernel string) (*hy2Instance, error) {
		if kernel == "sing-box" {
			return migration.source, nil
		}
		return migration.target, nil
	}
	state := desiredState{Hysteria2Migrations: []agentcontrol.Hysteria2Migration{{ProxyID: 1, SourceKernel: "sing-box", TargetKernel: "xray", RequestedVersion: 8}}}
	values := map[int64]hy2RuntimeProxy{1: {proxy: proxy, kernel: "sing-box"}}
	if err := m.reconcileMigrationJournals(t.Context(), state, values, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(migration.journalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old rollback journal remains")
	}
}

func TestHY2RuntimeConvertsSharedServiceBeforeMigration(t *testing.T) {
	conversion, shared, targets := legacyConversionFixture(t)
	root := filepath.Dir(filepath.Dir(conversion.journalPath))
	if err := os.WriteFile(shared.path, []byte("legacy unit"), 0600); err != nil {
		t.Fatal(err)
	}
	instances := map[string]*hy2Instance{
		"1-sing-box": conversion.targets[0].instance,
		"2-sing-box": conversion.targets[1].instance,
	}
	services := map[string]*testSingboxService{"1-sing-box": targets[0], "2-sing-box": targets[1]}
	m := &hy2Runtime{root: root, legacy: conversion.legacy, modePath: filepath.Join(root, "state", "mode"), conversionPath: conversion.journalPath, migrationDir: filepath.Join(root, "migrations"),
		prepare:           func(context.Context, desiredState, map[int64]hy2RuntimeProxy) error { return nil },
		reconcileFirewall: func(context.Context, []firewallRule) error { return nil },
		verify:            func(context.Context, *hy2Instance, desiredProxy) error { return nil },
		legacyEnabled:     func(context.Context) (bool, error) { return true, nil }}
	m.instance = func(id int64, kernel string) (*hy2Instance, error) {
		key := fmt.Sprintf("%d-%s", id, kernel)
		if instance := instances[key]; instance != nil {
			return instance, nil
		}
		instance, service := migrationInstance(t, root, id, kernel)
		instances[key], services[key] = instance, service
		return instance, nil
	}
	a, b := conversion.targets[0].proxy, conversion.targets[1].proxy
	for _, proxy := range []*desiredProxy{&a, &b} {
		for i := range proxy.Clients {
			proxy.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", proxy.Clients[i].ID)
		}
	}
	state := desiredState{Hysteria2InventoryComplete: true, Singbox: &desiredSingboxState{Enabled: true, Proxies: []desiredProxy{a, b}},
		Hysteria2Migrations: []agentcontrol.Hysteria2Migration{{ProxyID: 1, SourceKernel: "sing-box", TargetKernel: "xray", RequestedVersion: 7, Enabled: true}}}
	reports, err := m.apply(t.Context(), state, func(context.Context) error { return nil })
	if err != nil || len(reports) != 1 || reports[0].Status != "success" {
		t.Fatalf("legacy conversion and migration: %+v, %v", reports, err)
	}
	if shared.active || services["1-sing-box"].active || !services["1-xray"].active || !services["2-sing-box"].active {
		t.Fatal("shared conversion did not preserve the unrelated node")
	}
}

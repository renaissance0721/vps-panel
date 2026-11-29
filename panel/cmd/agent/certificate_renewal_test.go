package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenewCertificatesRestartsOnlyAffectedHY2Instance(t *testing.T) {
	root := t.TempDir()
	instances := map[int64]*hy2Instance{}
	services := map[int64]*testSingboxService{}
	proxies := []desiredProxy{testSingboxProxy(t, 1, 443), testSingboxProxy(t, 2, 8443)}
	for _, proxy := range proxies {
		instance, service := migrationInstance(t, root, proxy.ID, "sing-box")
		if err := instance.apply(t.Context(), proxy, ""); err != nil {
			t.Fatal(err)
		}
		if err := instance.commit(); err != nil {
			t.Fatal(err)
		}
		instances[proxy.ID], services[proxy.ID] = instance, service
	}
	proxies[0].TLS = &desiredTLS{Mode: "acme"}
	proxies[1].TLS = &desiredTLS{Mode: "acme"}
	proxies[1].ServerName = "other.example.com"
	m := &hy2Runtime{root: root, modePath: filepath.Join(root, "state", "mode"), migrationDir: filepath.Join(root, "state", "migrations"), conversionPath: filepath.Join(root, "state", "conversion")}
	if err := m.writeMode(); err != nil {
		t.Fatal(err)
	}
	m.instance = func(id int64, _ string) (*hy2Instance, error) {
		if value := instances[id]; value != nil {
			return value, nil
		}
		return nil, fmt.Errorf("unknown instance")
	}
	m.verify = func(context.Context, *hy2Instance, desiredProxy) error { return nil }
	state := desiredState{Singbox: &desiredSingboxState{Enabled: true, Proxies: proxies}}
	pending := map[string]map[string]bool{"xray": {}, "sing-box": {"hy2.example.com": true}}
	if err := renewManagedCertificates(t.Context(), state, &xrayManager{}, &singboxManager{}, m, pending); err != nil {
		t.Fatal(err)
	}
	if services[1].restarts != 1 || services[2].restarts != 0 || len(pending["sing-box"]) != 0 {
		t.Fatal("certificate reload affected the wrong instance")
	}
}

func TestRenewCertificatesDetectsChangedACMECertificate(t *testing.T) {
	root := t.TempDir()
	instance, service := migrationInstance(t, root, 1, "sing-box")
	proxy := testSingboxProxy(t, 1, 443)
	if err := instance.apply(t.Context(), proxy, ""); err != nil {
		t.Fatal(err)
	}
	if err := instance.commit(); err != nil {
		t.Fatal(err)
	}
	proxy.TLS = &desiredTLS{Mode: "acme"}
	acme := newTestACMEManager(t)
	paths := managedACMECertificatePaths(acme.certDir, proxy.ServerName)
	writeTestACMECertificate(t, paths, proxy.ServerName, time.Now().Add(10*24*time.Hour))
	cert, key := testACMECertificate(t, proxy.ServerName, time.Now().Add(90*24*time.Hour))
	acme.reconcileFirewall = func(context.Context, []firewallRule) error { return nil }
	acme.runCommand = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "--install-cert") {
			for i, arg := range args {
				if arg == "--fullchain-file" {
					if err := os.WriteFile(args[i+1], cert, 0644); err != nil {
						t.Fatal(err)
					}
				}
				if arg == "--key-file" {
					if err := os.WriteFile(args[i+1], key, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		return nil, nil
	}
	m := &hy2Runtime{root: root, modePath: filepath.Join(root, "state", "mode")}
	if err := m.writeMode(); err != nil {
		t.Fatal(err)
	}
	m.instance = func(int64, string) (*hy2Instance, error) { return instance, nil }
	m.verify = func(context.Context, *hy2Instance, desiredProxy) error { return nil }
	state := desiredState{Singbox: &desiredSingboxState{Enabled: true, Proxies: []desiredProxy{proxy}}}
	pending := map[string]map[string]bool{"xray": {}, "sing-box": {}}
	if err := renewManagedCertificates(t.Context(), state, &xrayManager{}, &singboxManager{acme: acme, domains: []string{proxy.ServerName}}, m, pending); err != nil {
		t.Fatal(err)
	}
	if service.restarts != 1 {
		t.Fatal("renewed certificate did not reload instance")
	}
	if err := renewManagedCertificates(t.Context(), state, &xrayManager{}, &singboxManager{acme: acme, domains: []string{proxy.ServerName}}, m, pending); err != nil {
		t.Fatal(err)
	}
	if service.restarts != 1 {
		t.Fatal("unchanged certificate restarted instance")
	}
}

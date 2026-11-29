package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHY2KernelUpgradeValidatesSharedXrayBeforeReplacement(t *testing.T) {
	manager, commands := newTestXrayManager(t)
	root := filepath.Dir(filepath.Dir(filepath.Dir(manager.installDir)))
	if err := os.MkdirAll(manager.installDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(manager.configDir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{manager.markerPath: "managed", manager.binaryPath: "old binary", manager.configPath: "shared config"} {
		if err := os.WriteFile(path, []byte(contents), 0755); err != nil {
			t.Fatal(err)
		}
	}
	archive := makeXrayArchive(t, []byte("new binary"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive) }))
	defer server.Close()
	manager.releaseBaseURL, manager.client = server.URL, server.Client()
	manager.assets = map[string]managedXrayAsset{"amd64": {name: "xray.zip", sha256: checksum(archive)}}
	instance, instanceService := migrationInstance(t, root, 7, "xray")
	proxy := testSingboxProxy(t, 7, 443)
	for i := range proxy.Clients {
		proxy.Clients[i].StatsID = fmt.Sprintf("vp-client-%d", proxy.Clients[i].ID)
	}
	if err := instance.apply(t.Context(), proxy, "127.0.0.1:10088"); err != nil {
		t.Fatal(err)
	}
	if err := instance.commit(); err != nil {
		t.Fatal(err)
	}
	reject := true
	seen := map[string]bool{}
	manager.runCommand = func(_ context.Context, path string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "version" {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			if string(data) == "old binary" {
				return []byte("Xray 26.3.26"), nil
			}
			return []byte("Xray " + strings.TrimPrefix(managedXrayVersion, "v")), nil
		}
		if len(args) == 4 {
			seen[args[3]] = true
			if args[3] == instance.configPath && reject {
				return nil, errors.New("incompatible isolated config")
			}
		}
		return nil, nil
	}
	runtime := &hy2Runtime{root: root, xray: manager, legacy: &singboxManager{}}
	runtime.instance = func(id int64, kernel string) (*hy2Instance, error) {
		if id == 7 && kernel == "xray" {
			return instance, nil
		}
		other, _ := migrationInstance(t, root, id, kernel)
		return other, nil
	}
	state := desiredState{Xray: desiredXrayState{Enabled: true}}
	if err := runtime.prepareBinaries(t.Context(), state, nil); err == nil {
		t.Fatal("incompatible shared configuration accepted")
	}
	if data, err := os.ReadFile(manager.binaryPath); err != nil || string(data) != "old binary" {
		t.Fatal("failed validation changed shared Xray binary")
	}
	if commands.count("systemctl", "restart") != 0 {
		t.Fatal("upgrade restarted shared Xray")
	}
	if !seen[manager.configPath] || !seen[instance.configPath] || !instanceService.active || instanceService.restarts != 0 {
		t.Fatal("upgrade failed to validate isolated and shared configs without interruption")
	}
	reject = false
	if err := runtime.prepareBinaries(t.Context(), state, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(manager.binaryPath); err != nil || string(data) != "new binary" {
		t.Fatal("compatible upgrade was not installed")
	}
	if commands.count("systemctl", "restart") != 0 {
		t.Fatal("upgrade restarted shared Xray")
	}
}

func TestHY2KernelUpgradeRestoresOnFailureAndInterruptedInstall(t *testing.T) {
	for _, kernel := range []string{"xray", "singbox"} {
		t.Run(kernel, func(t *testing.T) {
			root := t.TempDir()
			binary := filepath.Join(root, "binary")
			journal := filepath.Join(root, "state", "upgrade.json")
			if err := os.WriteFile(binary, []byte("old working binary"), 0755); err != nil {
				t.Fatal(err)
			}
			verify := func(_ context.Context, path string) error {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if string(data) != "new binary" {
					return errors.New("old version")
				}
				return nil
			}
			failure := errors.New("candidate failed")
			err := upgradeHY2Kernel(t.Context(), kernel, binary, journal, verify, func(context.Context) error {
				if _, err := os.Stat(journal); err != nil {
					t.Fatal("rollback journal missing before replacement")
				}
				if err := os.WriteFile(binary, []byte("failed candidate"), 0755); err != nil {
					t.Fatal(err)
				}
				return failure
			})
			if !errors.Is(err, failure) {
				t.Fatalf("upgrade error: %v", err)
			}
			if data, err := os.ReadFile(binary); err != nil || string(data) != "old working binary" {
				t.Fatal("failed upgrade did not restore the old binary")
			}
			if _, err := os.Stat(journal); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("recovered journal remains")
			}
			if err := upgradeHY2Kernel(t.Context(), kernel, binary, journal, verify, func(context.Context) error { return os.WriteFile(binary, []byte("new binary"), 0755) }); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(binary); err != nil || string(data) != "new binary" {
				t.Fatal("verified upgrade did not install")
			}
			backup := ".hy2-" + kernel + "-backup-crash"
			old := []byte("previous before crash")
			if err := os.WriteFile(filepath.Join(filepath.Dir(journal), backup), old, 0600); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(old)
			record, _ := json.Marshal(hy2KernelUpgradeJournal{Version: 1, Kernel: kernel, Backup: backup, SHA256: hex.EncodeToString(digest[:])})
			if err := os.WriteFile(journal, record, 0600); err != nil {
				t.Fatal(err)
			}
			if err := recoverHY2KernelUpgrade(journal, binary, kernel); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(binary); err != nil || string(data) != string(old) {
				t.Fatal("interrupted upgrade was not restored")
			}
		})
	}
}

func TestHY2KernelUpgradeRejectsCorruptRecovery(t *testing.T) {
	root := t.TempDir()
	binary, journal := filepath.Join(root, "binary"), filepath.Join(root, "upgrade.json")
	if err := os.WriteFile(binary, []byte("current"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".hy2-xray-backup-test"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, []byte(`{"version":1,"kernel":"xray","backup":".hy2-xray-backup-test","sha256":"wrong"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := recoverHY2KernelUpgrade(journal, binary, "xray"); err == nil {
		t.Fatal("corrupt backup accepted")
	}
	if data, _ := os.ReadFile(binary); string(data) != "current" {
		t.Fatal("corrupt recovery modified the binary")
	}
}

func TestHY2CapabilityAcceptsSupportedInstalledVersions(t *testing.T) {
	for _, tc := range []struct {
		kernel, output string
		accepted       bool
	}{
		{"xray", "Xray 26.3.27", true}, {"xray", "Xray 26.3.26", true},
		{"singbox", "sing-box version 1.14.4", true}, {"singbox", "sing-box version 1.13.0", true},
		{"xray", "Xray 0.0.0", false},
		{"singbox", "unrecognized", false},
	} {
		err := verifyHY2InstalledVersion(t.Context(), "binary", tc.kernel, func(context.Context, string, ...string) ([]byte, error) { return []byte(tc.output), nil })
		if (err == nil) != tc.accepted {
			t.Fatalf("%s %q: %v", tc.kernel, tc.output, err)
		}
	}
}

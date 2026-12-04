package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProbeCleanupRequiresNoInheritedManagedState(t *testing.T) {
	root := t.TempDir()
	var inspected int
	clean := func(_ context.Context, _, _, _ string, remove bool) (bool, error) {
		if remove {
			t.Fatal("probe attempted to delete a firewall table")
		}
		inspected++
		return false, nil
	}
	if err := verifyProbeCleanup(t.Context(), root, clean); err != nil || inspected != 5 {
		t.Fatalf("clean probe = %v, inspected %d tables", err, inspected)
	}
	for _, inspect := range []func(context.Context, string, string, string, bool) (bool, error){
		func(context.Context, string, string, string, bool) (bool, error) { return true, nil },
		func(context.Context, string, string, string, bool) (bool, error) { return false, errors.New("denied") },
	} {
		if err := verifyProbeCleanup(t.Context(), root, inspect); !errors.Is(err, errProbeInheritedResources) {
			t.Fatalf("unverified firewall accepted: %v", err)
		}
	}
	path := rootedPath(root, "/var/lib/vps-panel/agent/hy2-hopping-owned")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("owned"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyProbeCleanup(t.Context(), root, clean); !errors.Is(err, errProbeInheritedResources) {
		t.Fatalf("inherited journal accepted: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("inherited journal removed: %v", err)
	}
}

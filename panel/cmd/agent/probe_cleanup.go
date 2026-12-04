package main

import (
	"context"
	"errors"
	"os"
)

// Probe cannot safely remove resources inherited from a different Agent variant.
func verifyProbeCleanup(ctx context.Context, root string, inspect func(context.Context, string, string, string, bool) (bool, error)) error {
	for _, path := range []string{
		"/opt/vps-panel/xray", "/opt/vps-panel/realm", "/opt/vps-panel/sing-box", "/opt/vps-panel/acme",
		"/etc/vps-panel/xray", "/etc/vps-panel/realm", "/etc/vps-panel/sing-box", "/etc/vps-panel/hy2", "/etc/vps-panel/acme/sing-box",
		"/var/lib/vps-panel/acme", "/var/lib/vps-panel/acme-singbox",
		"/var/lib/vps-panel/agent/firewall/cn-firewall-state.json", "/var/lib/vps-panel/agent/hy2-hopping-owned",
		"/var/lib/vps-panel/agent/hy2-isolated", "/var/lib/vps-panel/agent/hy2-conversion.json", "/var/lib/vps-panel/agent/hy2-migrations",
	} {
		_, err := os.Lstat(rootedPath(root, path))
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return errProbeInheritedResources
		}
	}
	for _, table := range []struct{ name, chain, marker string }{
		{chinaFirewallTable, "input", chinaFirewallOwnerMarker},
		{hy2HoppingTable, "prerouting", hy2HoppingMarker},
		{"vps_panel_proxy", "input", "vps-panel-proxy-owner"},
		{"vps_panel_realm", "input", "vps-panel-realm-owner"},
		{"vps_panel_singbox", "input", "vps-panel-singbox-owner"},
	} {
		exists, err := inspect(ctx, table.name, table.chain, table.marker, false)
		if err != nil || exists {
			return errProbeInheritedResources
		}
	}
	return nil
}

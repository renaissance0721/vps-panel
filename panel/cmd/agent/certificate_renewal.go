package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
)

// Keep failed reloads pending: a certificate can be renewed on disk while a
// service still serves the old certificate in memory.
func renewManagedCertificates(ctx context.Context, state desiredState, xray *xrayManager, singbox *singboxManager, hy2 *hy2Runtime, pending map[string]map[string]bool) error {
	var failures []error
	unavailable := map[string]map[string]bool{"xray": {}, "sing-box": {}}
	for _, item := range []struct {
		kernel  string
		acme    *acmeManager
		domains []string
	}{
		{"xray", xray.acme, xray.acmeDomains}, {"sing-box", singbox.acme, singbox.domains},
	} {
		if item.acme == nil {
			continue
		}
		for _, domain := range item.domains {
			paths := managedACMECertificatePaths(item.acme.certDir, domain)
			before, existed, err := readOptionalFile(paths.Fullchain)
			if err != nil {
				unavailable[item.kernel][domain] = true
				failures = append(failures, err)
				continue
			}
			_, renewErr := item.acme.ensureCertificate(ctx, domain)
			after, exists, readErr := readOptionalFile(paths.Fullchain)
			if readErr != nil {
				unavailable[item.kernel][domain] = true
				failures = append(failures, readErr)
			} else if !exists {
				unavailable[item.kernel][domain] = true
				failures = append(failures, errors.New("renewed certificate is unavailable"))
			} else if !existed || !bytes.Equal(before, after) {
				pending[item.kernel][domain] = true
			}
			if renewErr != nil {
				unavailable[item.kernel][domain] = true
				failures = append(failures, renewErr)
			}
		}
	}
	isolate, err := hy2.needed(ctx, state)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	usesChanged := func(proxy desiredProxy, kernel string) bool {
		return proxy.Security == "tls" && desiredTLSMode(proxy.TLS) == "acme" && pending[kernel][proxy.ServerName] && !unavailable[kernel][proxy.ServerName]
	}
	var xrayShared []desiredProxy
	xrayChanged := false
	for _, proxy := range state.Xray.Proxies {
		if isolate && proxy.Protocol == "hysteria2" {
			continue
		}
		xrayShared = append(xrayShared, proxy)
		xrayChanged = xrayChanged || usesChanged(proxy, "xray")
	}
	if xrayChanged {
		owned, err := regularFileExists(xray.markerPath)
		if err != nil || !owned {
			failures = append(failures, errors.New("cannot confirm managed Xray ownership for certificate reload"))
		} else if err := xray.serviceManager().Restart(ctx); err != nil {
			failures = append(failures, fmt.Errorf("reload Xray certificate: %w", err))
		} else if err := xray.waitUntilHealthy(ctx, expectedProxyListeners(xrayShared)); err != nil {
			failures = append(failures, err)
		}
	}
	if !isolate && state.Singbox != nil {
		changed := false
		for _, proxy := range state.Singbox.Proxies {
			changed = changed || usesChanged(proxy, "sing-box")
		}
		if changed {
			owned, err := regularFileExists(singbox.markerPath)
			if err != nil || !owned {
				failures = append(failures, errors.New("cannot confirm managed Sing-box ownership for certificate reload"))
			} else if err := singbox.service.Restart(ctx); err != nil {
				failures = append(failures, fmt.Errorf("reload Sing-box certificate: %w", err))
			} else if err := singbox.checkHealthy(ctx, state.Singbox.Proxies); err != nil {
				failures = append(failures, err)
			}
		}
	}
	if isolate {
		values, err := isolatedHY2Proxies(state)
		if err != nil {
			failures = append(failures, err)
		} else {
			for _, value := range values {
				if !usesChanged(value.proxy, value.kernel) {
					continue
				}
				instance, err := hy2.instance(value.proxy.ID, value.kernel)
				if err == nil {
					err = instance.requireOwned()
				}
				if err == nil {
					err = instance.service.Restart(ctx)
				}
				if err == nil {
					err = instance.waitHealthy(ctx, value.proxy.Listen, value.proxy.Port)
				}
				if err == nil && hy2.verify != nil {
					err = hy2.verify(ctx, instance, value.proxy)
				}
				if err != nil {
					failures = append(failures, fmt.Errorf("reload Hysteria2 instance %d certificate: %w", value.proxy.ID, err))
				}
			}
		}
	}
	if len(failures) == 0 {
		clear(pending["xray"])
		clear(pending["sing-box"])
	}
	return errors.Join(failures...)
}

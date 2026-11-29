package api

import (
	"testing"

	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
)

func TestHysteria2ClientMetricsFollowKernel(t *testing.T) {
	metrics := &proxystore.ClientMetrics{CycleUplinkBytes: 123, CycleDownlinkBytes: 456}
	for _, tc := range []struct {
		protocol, kernel string
		visible          bool
	}{
		{proxystore.ProtocolHysteria2, proxystore.KernelXray, true},
		{proxystore.ProtocolHysteria2, proxystore.KernelSingbox, false},
		{proxystore.ProtocolVLESS, proxystore.KernelXray, true},
		{proxystore.ProtocolShadowsocks, proxystore.KernelXray, true},
	} {
		client := toClientResponse(proxystore.Client{Protocol: tc.protocol, Kernel: tc.kernel, Metrics: metrics})
		summary := toClientSummaryResponse(proxystore.ClientSummary{Protocol: tc.protocol, Kernel: tc.kernel, Metrics: metrics})
		if (client.Metrics != nil) != tc.visible || (summary.Metrics != nil) != tc.visible {
			t.Fatalf("%s/%s metrics visibility", tc.protocol, tc.kernel)
		}
		if tc.visible && (client.Metrics.CycleUplinkBytes != 123 || client.Metrics.CycleDownlinkBytes != 456 || client.Metrics.UsedBytes != 579) {
			t.Fatal("traffic values changed")
		}
	}
}

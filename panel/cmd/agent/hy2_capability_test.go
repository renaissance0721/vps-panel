package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
)

func TestHY2RuntimeCapabilityRequiresUsableSystemdAndBinaries(t *testing.T) {
	base := hy2RuntimeProbe{goos: "linux", goarch: "amd64", uid: 0,
		environment:   func() (hostEnvironment, error) { return hostEnvironment{InitSystem: initSystemSystemd}, nil },
		run:           func(context.Context, string, ...string) ([]byte, error) { return []byte("255"), nil },
		checkBinaries: func(context.Context) error { return nil }, checkProc: func() error { return nil }}
	if !base.available(t.Context()) {
		t.Fatal("supported runtime was rejected")
	}
	for _, mutate := range []func(*hy2RuntimeProbe){
		func(p *hy2RuntimeProbe) { p.goos = "windows" },
		func(p *hy2RuntimeProbe) { p.goarch = "386" },
		func(p *hy2RuntimeProbe) { p.uid = 1000 },
		func(p *hy2RuntimeProbe) {
			p.environment = func() (hostEnvironment, error) { return hostEnvironment{InitSystem: initSystemOpenRC}, nil }
		},
		func(p *hy2RuntimeProbe) {
			p.run = func(context.Context, string, ...string) ([]byte, error) {
				return nil, errors.New("systemctl unavailable")
			}
		},
		func(p *hy2RuntimeProbe) {
			p.checkBinaries = func(context.Context) error { return errors.New("incompatible binary") }
		},
		func(p *hy2RuntimeProbe) { p.checkProc = func() error { return errors.New("proc unavailable") } },
	} {
		candidate := base
		mutate(&candidate)
		if candidate.available(t.Context()) {
			t.Fatal("unsupported runtime was accepted")
		}
	}
	for _, available := range []bool{false, true} {
		capabilities := capabilitiesWithHY2Runtime([]string{"existing"}, available)
		if slices.Contains(capabilities, agentcontrol.CapabilityProxyHysteria2Xray) != available ||
			slices.Contains(capabilities, agentcontrol.CapabilityHysteria2Isolated) != available || capabilities[0] != "existing" {
			t.Fatal("Hysteria2 capabilities do not match the runtime probe")
		}
	}
}

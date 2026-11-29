package main

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/renaissance0721/vps-panel/panel/internal/agentcontrol"
	"github.com/renaissance0721/vps-panel/panel/internal/version"
)

type hy2RuntimeProbe struct {
	goos, goarch  string
	uid           int
	environment   func() (hostEnvironment, error)
	run           func(context.Context, string, ...string) ([]byte, error)
	checkBinaries func(context.Context) error
	checkProc     func() error
}

func probeHY2Runtime(ctx context.Context) bool {
	xray := newXrayManager()
	singbox := newSingboxManager(nil)
	probe := hy2RuntimeProbe{goos: runtime.GOOS, goarch: runtime.GOARCH, uid: os.Geteuid(), environment: detectHostEnvironment, run: runXrayCommand,
		checkProc: func() error {
			if _, err := os.ReadFile("/proc/net/udp"); err != nil {
				return err
			}
			if _, err := os.ReadDir("/proc/self/fd"); err != nil {
				return err
			}
			for _, dir := range []string{"/etc/vps-panel/hy2", "/var/lib/vps-panel/agent"} {
				if err := checkHY2PathAncestors(dir); err != nil {
					return err
				}
				file, err := os.CreateTemp(dir, ".hy2-capability-*")
				if err != nil {
					return err
				}
				name := file.Name()
				closeErr := file.Close()
				removeErr := os.Remove(name)
				if closeErr != nil {
					return closeErr
				}
				if removeErr != nil {
					return removeErr
				}
			}
			return nil
		},
		checkBinaries: func(ctx context.Context) error {
			if err := xray.checkConflicts(); err != nil {
				return err
			}
			if exists, err := regularFileExists(xray.binaryPath); err != nil {
				return err
			} else if exists {
				if err := verifyHY2InstalledVersion(ctx, xray.binaryPath, "xray", xray.runCommand); err != nil {
					return err
				}
			}
			managed, err := regularFileExists(singbox.markerPath)
			if err != nil {
				return err
			}
			if !managed {
				for _, dir := range []string{singbox.installDir, singbox.configDir} {
					occupied, err := directoryHasEntries(dir)
					if err != nil {
						return err
					}
					if occupied {
						return errSingboxConflict
					}
				}
				if exists, err := pathExists(singbox.service.Path()); err != nil {
					return err
				} else if exists {
					return errSingboxConflict
				}
			}
			if exists, err := regularFileExists(singbox.binaryPath); err != nil {
				return err
			} else if exists {
				if !managed {
					return errSingboxConflict
				}
				if err := verifyHY2InstalledVersion(ctx, singbox.binaryPath, "singbox", singbox.runCommand); err != nil {
					return err
				}
			}
			return nil
		}}
	return probe.available(ctx)
}

func verifyHY2InstalledVersion(ctx context.Context, path, kernel string, run func(context.Context, string, ...string) ([]byte, error)) error {
	output, err := run(ctx, path, "version")
	if err != nil {
		return err
	}
	fields := strings.Fields(string(output))
	var installed, minimum string
	switch {
	case kernel == "xray" && len(fields) >= 2 && fields[0] == "Xray":
		installed, minimum = "v"+strings.TrimPrefix(fields[1], "v"), "v1.0.0"
	case kernel == "singbox" && len(fields) >= 3 && fields[0] == "sing-box" && fields[1] == "version":
		installed, minimum = "v"+strings.TrimPrefix(fields[2], "v"), "v1.0.0"
	default:
		return errors.New("unrecognized managed kernel version")
	}
	comparison, valid := version.Compare(installed, minimum)
	if !valid || comparison < 0 {
		return errors.New("managed kernel version is invalid")
	}
	return nil
}

func (p hy2RuntimeProbe) available(ctx context.Context) bool {
	if p.goos != "linux" || (p.goarch != "amd64" && p.goarch != "arm64") || p.uid != 0 || p.environment == nil || p.run == nil || p.checkBinaries == nil || p.checkProc == nil {
		return false
	}
	environment, err := p.environment()
	if err != nil || environment.InitSystem != initSystemSystemd {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := p.run(probeCtx, "systemctl", "show", "--property=Version", "--value")
	if err != nil || strings.TrimSpace(string(output)) == "" {
		return false
	}
	return p.checkProc() == nil && p.checkBinaries(probeCtx) == nil
}

func capabilitiesWithHY2Runtime(capabilities []string, available bool) []string {
	if available {
		capabilities = append(capabilities, agentcontrol.CapabilityProxyHysteria2Xray, agentcontrol.CapabilityHysteria2Isolated)
	}
	return capabilities
}

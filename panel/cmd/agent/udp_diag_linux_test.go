package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Exercise real kernel socket diagnostics without modifying the firewall.
func TestLinuxUDP6DiagnosticDualStackAndOwnership(t *testing.T) {
	for _, only := range []bool{false, true} {
		t.Run(fmt.Sprintf("v6only=%v", only), func(t *testing.T) {
			config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
				var setErr error
				err := raw.Control(func(fd uintptr) {
					value := 0
					if only {
						value = 1
					}
					setErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, value)
				})
				if err != nil {
					return err
				}
				return setErr
			}}
			conn, err := config.ListenPacket(context.Background(), "udp6", "[::]:0")
			if err != nil {
				t.Skipf("IPv6 UDP unavailable: %v", err)
			}
			defer conn.Close()
			udp := conn.(*net.UDPConn)
			port := udp.LocalAddr().(*net.UDPAddr).Port
			raw, err := udp.SyscallConn()
			if err != nil {
				t.Fatal(err)
			}
			var inode uint64
			var linkErr error
			if err := raw.Control(func(fd uintptr) {
				var target string
				target, linkErr = os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
				if linkErr == nil {
					inode, linkErr = strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]"), 10, 64)
				}
			}); err != nil {
				t.Fatal(err)
			}
			if linkErr != nil {
				t.Fatal(linkErr)
			}
			got, err := systemUDP6Only(inode, net.IPv6zero, port)
			if err != nil || got != only {
				t.Fatalf("socket diagnostic = %v, %v; want %v", got, err, only)
			}
			list := func(dir string) ([]string, error) {
				entries, err := os.ReadDir(dir)
				if err != nil {
					return nil, err
				}
				var names []string
				for _, entry := range entries {
					names = append(names, entry.Name())
				}
				return names, nil
			}
			err = ownedUDPListener(filepath.Join("/proc", strconv.Itoa(os.Getpid())), "0.0.0.0", port, os.ReadFile, list, os.Readlink, systemUDP6Only)
			if (err == nil) == only {
				t.Fatalf("IPv4 ownership check = %v; v6only=%v", err, only)
			}
		})
	}
}

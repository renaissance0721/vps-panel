package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

const udpProcHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n"

// Real /proc/net/udp rows combine each queue and timer pair into one field.
func udpProcRow(address string, port int, inode uint64, state string) string {
	remote := "00000000"
	if len(address) == 32 {
		remote = "00000000000000000000000000000000"
	}
	return fmt.Sprintf("  123: %s:%04X %s:0000 %s 00000000:00000000 00:00000000 00000000  1000        0 %d 2 0000000000000000 0\n", address, port, remote, state, inode)
}

func udpTestRead(v4, v6 string) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		switch filepath.Base(path) {
		case "udp":
			return []byte(udpProcHeader + v4), nil
		case "udp6":
			return []byte(udpProcHeader + v6), nil
		default:
			return nil, errors.New("missing table")
		}
	}
}

func TestUDPListenerFamiliesAndDualStack(t *testing.T) {
	const v6any = "00000000000000000000000000000000"
	const v6loop = "00000000000000000000000001000000"
	const mappedLoop = "0000000000000000FFFF00000100007F"
	for _, tc := range []struct {
		name, address, v4, v6 string
		only                  bool
		lookupErr             bool
		want                  bool
	}{
		{"IPv4 wildcard", "0.0.0.0", udpProcRow("00000000", 443, 101, "07"), "", false, false, true},
		{"IPv4 concrete covered by wildcard", "127.0.0.1", udpProcRow("00000000", 443, 101, "07"), "", false, false, true},
		{"IPv4 concrete", "127.0.0.1", udpProcRow("0100007F", 443, 101, "07"), "", false, false, true},
		{"concrete does not cover IPv4 wildcard", "0.0.0.0", udpProcRow("0100007F", 443, 101, "07"), "", false, false, false},
		{"IPv6 wildcard", "::", "", udpProcRow(v6any, 443, 102, "07"), true, false, true},
		{"IPv6 concrete", "::1", "", udpProcRow(v6loop, 443, 102, "07"), true, false, true},
		{"IPv6 multibyte address", "2001:db8::1", "", udpProcRow("B80D0120000000000000000001000000", 443, 102, "07"), true, false, true},
		{"IPv6 wildcard covers concrete", "::1", "", udpProcRow(v6any, 443, 102, "07"), true, false, true},
		{"IPv6 concrete does not cover wildcard", "::", "", udpProcRow(v6loop, 443, 102, "07"), false, false, false},
		{"mapped IPv4", "127.0.0.1", "", udpProcRow(mappedLoop, 443, 102, "07"), false, false, true},
		{"mapped IPv4 configuration", "::ffff:127.0.0.1", "", udpProcRow(mappedLoop, 443, 102, "07"), false, false, true},
		{"mapped IPv4 requires dual stack", "127.0.0.1", "", udpProcRow(mappedLoop, 443, 102, "07"), true, false, false},
		{"mapped IPv4 not IPv6", "::1", "", udpProcRow(mappedLoop, 443, 102, "07"), false, false, false},
		{"dual stack wildcard covers IPv4", "0.0.0.0", "", udpProcRow(v6any, 443, 102, "07"), false, false, true},
		{"IPv6 only is not IPv4", "0.0.0.0", "", udpProcRow(v6any, 443, 102, "07"), true, false, false},
		{"unknown dual stack fails closed", "0.0.0.0", "", udpProcRow(v6any, 443, 102, "07"), false, true, false},
		{"connected UDP is not listener", "0.0.0.0", udpProcRow("00000000", 443, 101, "01"), "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(inode uint64, address net.IP, port int) (bool, error) {
				if inode != 102 || port != 443 {
					t.Fatalf("unexpected socket identity %d %s:%d", inode, address, port)
				}
				if tc.lookupErr {
					return false, errors.New("unavailable")
				}
				return tc.only, nil
			}
			err := probeUDPListenerTable(tc.address, 443, udpTestRead(tc.v4, tc.v6), lookup)
			if (err == nil) != tc.want {
				t.Fatalf("probe = %v, want success %v", err, tc.want)
			}
		})
	}
}

func TestOwnedUDPListenerBothFamilies(t *testing.T) {
	const v6any = "00000000000000000000000000000000"
	dual := func(uint64, net.IP, int) (bool, error) { return false, nil }
	for _, tc := range []struct {
		name, address, v4, v6 string
		fds                   map[string]string
		want                  bool
	}{
		{"IPv4 owned", "0.0.0.0", udpProcRow("00000000", 443, 101, "07"), "", map[string]string{"3": "socket:[101]"}, true},
		{"dual stack owned", "0.0.0.0", "", udpProcRow(v6any, 443, 102, "07"), map[string]string{"3": "socket:[102]"}, true},
		{"inode mismatch", "0.0.0.0", "", udpProcRow(v6any, 443, 102, "07"), map[string]string{"3": "socket:[999]"}, false},
		{"same family foreign", "0.0.0.0", udpProcRow("00000000", 443, 101, "07") + udpProcRow("0100007F", 443, 103, "07"), "", map[string]string{"3": "socket:[101]"}, false},
		{"other family foreign", "0.0.0.0", udpProcRow("00000000", 443, 101, "07"), udpProcRow(v6any, 443, 102, "07"), map[string]string{"3": "socket:[101]"}, false},
		{"both families owned", "0.0.0.0", udpProcRow("00000000", 443, 101, "07"), udpProcRow(v6any, 443, 102, "07"), map[string]string{"3": "socket:[101]", "4": "socket:[102]"}, true},
		{"unknown inode", "0.0.0.0", udpProcRow("00000000", 443, 0, "07"), "", map[string]string{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := func(string) ([]string, error) {
				var names []string
				for name := range tc.fds {
					names = append(names, name)
				}
				return names, nil
			}
			link := func(path string) (string, error) {
				if value, ok := tc.fds[filepath.Base(path)]; ok {
					return value, nil
				}
				return "", errors.New("missing")
			}
			err := ownedUDPListener("/fake/proc", tc.address, 443, udpTestRead(tc.v4, tc.v6), list, link, dual)
			if (err == nil) != tc.want {
				t.Fatalf("ownership = %v, want success %v", err, tc.want)
			}
		})
	}
}

func TestUDPListenerFailsClosedOnMalformedOrMissingTable(t *testing.T) {
	if _, err := readUDPListenerRows(udpTestRead(" 123: invalid\n", "")); err == nil {
		t.Fatal("malformed table accepted")
	}
	if _, err := readUDPListenerRows(func(string) ([]byte, error) { return nil, errors.New("denied") }); err == nil {
		t.Fatal("missing table accepted")
	}
}

func TestUDPListenerIPv4OnlyKernel(t *testing.T) {
	read := func(path string) ([]byte, error) {
		switch path {
		case "/proc/net/udp":
			return []byte(udpProcHeader + udpProcRow("00000000", 443, 101, "07")), nil
		case "/proc/net/udp6", "/proc/net/if_inet6":
			return nil, os.ErrNotExist
		default:
			return nil, errors.New("unexpected path")
		}
	}
	if err := probeUDPListenerTable("0.0.0.0", 443, read, nil); err != nil {
		t.Fatalf("IPv4-only listener: %v", err)
	}
	if err := probeUDPListenerTable("::", 443, read, nil); err == nil {
		t.Fatal("absent IPv6 listener accepted")
	}
	denied := func(path string) ([]byte, error) {
		if path == "/proc/net/udp6" {
			return nil, os.ErrPermission
		}
		return read(path)
	}
	if err := probeUDPListenerTable("0.0.0.0", 443, denied, nil); err == nil {
		t.Fatal("permission failure accepted")
	}
	uncertain := func(path string) ([]byte, error) {
		if path == "/proc/net/if_inet6" {
			return []byte("IPv6 exists"), nil
		}
		return read(path)
	}
	if err := probeUDPListenerTable("0.0.0.0", 443, uncertain, nil); err == nil {
		t.Fatal("missing IPv6 table on IPv6-enabled kernel accepted")
	}
}

func TestHoppingProtectsBoundAndConnectedUDPSockets(t *testing.T) {
	rules := []hy2HoppingRule{{start: 32768, end: 42767}}
	connected := func(local, remote string, port, remotePort int, inode uint64) string {
		return fmt.Sprintf("  123: %s:%04X %s:%04X 01 00000000:00000000 00:00000000 00000000  1000        0 %d 2 0000000000000000 0\n", local, port, remote, remotePort, inode)
	}
	for _, tc := range []struct{ name, v4, v6 string }{
		{"connected DNS or server", connected("0100007F", "08080808", 40000, 53, 21), ""},
		{"connected IPv6", "", connected("00000000000000000000000001000000", "B80D0120000000000000000001000000", 40001, 443, 22)},
		{"bound IPv4", udpProcRow("00000000", 40000, 23, "07"), ""},
		{"bound IPv6", "", udpProcRow("00000000000000000000000000000000", 40001, 24, "07")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkHY2HoppingUDPListenersWithRead(rules, udpTestRead(tc.v4, tc.v6)); !errors.Is(err, errHoppingConflict) {
				t.Fatalf("occupied socket accepted: %v", err)
			}
		})
	}
	if desiredStateErrorMessage(errHoppingConnected) != errHoppingConnected.Error() {
		t.Fatal("connected UDP ambiguity was hidden from the Panel")
	}
}
func TestOwnedUDPListenerRejectsChangingSocketTable(t *testing.T) {
	reads := 0
	read := func(path string) ([]byte, error) {
		if filepath.Base(path) == "udp6" {
			return []byte(udpProcHeader), nil
		}
		reads++
		inode := uint64(101)
		if reads > 1 {
			inode = 102
		}
		return []byte(udpProcHeader + udpProcRow("00000000", 443, inode, "07")), nil
	}
	list := func(string) ([]string, error) { return []string{"3"}, nil }
	link := func(string) (string, error) { return "socket:[101]", nil }
	if err := ownedUDPListener("/fake/proc", "0.0.0.0", 443, read, list, link, nil); err == nil {
		t.Fatal("changing socket table accepted")
	}
}

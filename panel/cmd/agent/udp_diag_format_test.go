package main

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestUDP6DiagnosticFlagAndSocketIdentity(t *testing.T) {
	makeRecord := func(flag byte) []byte {
		data := make([]byte, 80)
		data[0], data[1] = 10, 7 // AF_INET6, TCP_CLOSE
		binary.BigEndian.PutUint16(data[4:6], 443)
		copy(data[8:24], net.IPv6zero.To16())
		binary.NativeEndian.PutUint32(data[68:72], 698555)
		binary.NativeEndian.PutUint16(data[72:74], 5)
		binary.NativeEndian.PutUint16(data[74:76], 11) // INET_DIAG_SKV6ONLY
		data[76] = flag
		return data
	}
	for _, only := range []bool{false, true} {
		flag := byte(0)
		if only {
			flag = 1
		}
		matched, result, err := parseUDP6Diagnostic(makeRecord(flag), 698555, net.IPv6zero, 443)
		if err != nil || !matched || result != only {
			t.Fatalf("flag %d: matched=%v result=%v error=%v", flag, matched, result, err)
		}
	}
	if matched, _, err := parseUDP6Diagnostic(makeRecord(0), 698556, net.IPv6zero, 443); err != nil || matched {
		t.Fatalf("other inode matched: %v %v", matched, err)
	}
	if _, _, err := parseUDP6Diagnostic(makeRecord(0), 698555, net.IPv6zero, 444); err == nil {
		t.Fatal("changed endpoint accepted")
	}
	if _, _, err := parseUDP6Diagnostic(makeRecord(2), 698555, net.IPv6zero, 443); err == nil {
		t.Fatal("unknown IPv6-only flag accepted")
	}
	missing := makeRecord(0)
	binary.NativeEndian.PutUint16(missing[74:76], 12)
	if _, _, err := parseUDP6Diagnostic(missing, 698555, net.IPv6zero, 443); err == nil {
		t.Fatal("missing IPv6-only flag accepted")
	}
	if _, _, err := parseUDP6Diagnostic(makeRecord(0)[:75], 698555, net.IPv6zero, 443); err == nil {
		t.Fatal("truncated attribute accepted")
	}
}

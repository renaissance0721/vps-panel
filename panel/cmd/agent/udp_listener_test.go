package main

import (
	"errors"
	"testing"
)

func TestProbeUDPListenerChecksFamilyAddressAndState(t *testing.T) {
	tables := map[string][]byte{
		"/proc/net/udp":  []byte("  sl local_address rem_address st\n  1: 00000000:4E20 00000000:0000 07\n  2: 0100007F:4E21 0100007F:0035 01\n"),
		"/proc/net/udp6": []byte("  sl local_address rem_address st\n  1: 00000000000000000000000000000000:55F0 00000000000000000000000000000000:0000 07\n"),
	}
	read := func(path string) ([]byte, error) {
		data, ok := tables[path]
		if !ok {
			return nil, errors.New("missing")
		}
		return data, nil
	}
	for _, tc := range []struct {
		address string
		port    int
		want    bool
	}{
		{"0.0.0.0", 20000, true}, {"127.0.0.1", 20000, true}, {"::", 20000, false}, {"::", 22000, true}, {"::1", 22000, true}, {"0.0.0.0", 22000, false}, {"0.0.0.0", 20001, false}, {"invalid", 20000, false},
	} {
		err := probeUDPListenerTable(tc.address, tc.port, read)
		if (err == nil) != tc.want {
			t.Errorf("probe %s:%d = %v", tc.address, tc.port, err)
		}
	}
	if err := probeUDPListenerTable("::", 20000, func(string) ([]byte, error) { return nil, errors.New("denied") }); err == nil {
		t.Fatal("missing listener table accepted")
	}
}

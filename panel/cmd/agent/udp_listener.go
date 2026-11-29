package main

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// A socket diagnostic lookup must identify the exact inode and endpoint.
type udp6OnlyLookup func(inode uint64, address net.IP, port int) (bool, error)

type udpSocketRow struct {
	address    net.IP
	remote     net.IP
	port       int
	remotePort int
	inode      uint64
	state      string
	ipv6       bool
}

// /proc prints each network-order address word as a native-endian integer.
func readUDPListenerRows(read func(string) ([]byte, error)) ([]udpSocketRow, error) {
	var rows []udpSocketRow
	for _, table := range []struct {
		path string
		ipv6 bool
	}{{"/proc/net/udp", false}, {"/proc/net/udp6", true}} {
		data, err := read(table.path)
		if err != nil {
			if table.ipv6 && errors.Is(err, os.ErrNotExist) {
				// An absent udp6 table is safe to ignore only if the IPv6
				// kernel interface is absent as well; other failures remain fatal.
				if _, probeErr := read("/proc/net/if_inet6"); errors.Is(probeErr, os.ErrNotExist) {
					continue
				}
			}
			return nil, fmt.Errorf("UDP listener table %s unavailable: %w", table.path, err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 || fields[0] == "sl" {
				continue
			}
			if len(fields) < 10 {
				return nil, errors.New("invalid UDP listener table row")
			}
			wantLen := net.IPv4len
			if table.ipv6 {
				wantLen = net.IPv6len
			}
			parseEndpoint := func(field string) (net.IP, int, error) {
				encoded, portText, ok := strings.Cut(field, ":")
				raw, decodeErr := hex.DecodeString(encoded)
				value, portErr := strconv.ParseUint(portText, 16, 16)
				if !ok || decodeErr != nil || len(raw) != wantLen || len(portText) != 4 || portErr != nil {
					return nil, 0, errors.New("invalid UDP endpoint")
				}
				for i := 0; i < len(raw); i += 4 {
					binary.BigEndian.PutUint32(raw[i:i+4], binary.NativeEndian.Uint32(raw[i:i+4]))
				}
				return net.IP(raw), int(value), nil
			}
			address, port, localErr := parseEndpoint(fields[1])
			remote, remotePort, remoteErr := parseEndpoint(fields[2])
			inode, inodeErr := strconv.ParseUint(fields[9], 10, 64)
			if localErr != nil || remoteErr != nil || inodeErr != nil {
				return nil, errors.New("invalid UDP listener table row")
			}
			rows = append(rows, udpSocketRow{address: address, port: port, remote: remote, remotePort: remotePort, inode: inode, state: fields[3], ipv6: table.ipv6})
		}
	}
	return rows, nil
}

func udpRowMatches(row udpSocketRow, requested net.IP, v6only udp6OnlyLookup) (bool, error) {
	if requested.To4() != nil {
		if !row.ipv6 {
			return row.address.Equal(requested) || (!requested.IsUnspecified() && row.address.IsUnspecified()), nil
		}
		// An IPv6 wildcard or mapped IPv4 address may cover IPv4, but its
		// per-socket IPV6_V6ONLY flag must be read from the kernel.
		if !row.address.IsUnspecified() && (row.address.To4() == nil || !row.address.Equal(requested)) {
			return false, nil
		}
		if v6only == nil || row.inode == 0 {
			return false, errors.New("IPv6 UDP socket dual-stack status unavailable")
		}
		only, err := v6only(row.inode, row.address, row.port)
		if err != nil {
			return false, fmt.Errorf("IPv6 UDP socket dual-stack status unavailable: %w", err)
		}
		return !only, nil
	}
	if !row.ipv6 || row.address.To4() != nil {
		return false, nil
	}
	return row.address.Equal(requested) || (!requested.IsUnspecified() && row.address.IsUnspecified()), nil
}

func matchingUDPListenerRows(address string, port int, read func(string) ([]byte, error), v6only udp6OnlyLookup) ([]udpSocketRow, error) {
	rows, err := readUDPListenerRows(read)
	if err != nil {
		return nil, err
	}
	return filterUDPListenerRows(rows, address, port, v6only)
}

func filterUDPListenerRows(rows []udpSocketRow, address string, port int, v6only udp6OnlyLookup) ([]udpSocketRow, error) {
	ip := net.ParseIP(address)
	if ip == nil || port < 1 || port > 65535 {
		return nil, errors.New("invalid UDP listener address")
	}
	var matches []udpSocketRow
	for _, row := range rows {
		if row.port != port || row.state != "07" {
			continue
		}
		match, err := udpRowMatches(row, ip, v6only)
		if err != nil {
			return nil, err
		}
		if match {
			matches = append(matches, row)
		}
	}
	return matches, nil
}

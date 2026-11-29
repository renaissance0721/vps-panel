package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
)

func parseUDP6Diagnostic(data []byte, inode uint64, address net.IP, port int) (bool, bool, error) {
	if len(data) < 72 {
		return false, false, errors.New("invalid UDP socket diagnostic entry")
	}
	if uint64(binary.NativeEndian.Uint32(data[68:72])) != inode {
		return false, false, nil
	}
	if data[0] != 10 || data[1] != 7 || int(binary.BigEndian.Uint16(data[4:6])) != port || !net.IP(data[8:24]).Equal(address) {
		return false, false, errors.New("IPv6 UDP socket changed during diagnostic")
	}
	found, only := false, false
	for attrs := data[72:]; len(attrs) > 0; {
		if len(attrs) < 4 {
			return false, false, errors.New("invalid UDP socket diagnostic attribute")
		}
		length := int(binary.NativeEndian.Uint16(attrs[:2]))
		typ := binary.NativeEndian.Uint16(attrs[2:4]) & 0x3fff
		if length < 4 || length > len(attrs) {
			return false, false, errors.New("invalid UDP socket diagnostic attribute")
		}
		if typ == 11 { // INET_DIAG_SKV6ONLY
			if found || length != 5 || attrs[4] > 1 {
				return false, false, errors.New("invalid IPv6-only socket flag")
			}
			found, only = true, attrs[4] == 1
		}
		aligned := (length + 3) &^ 3
		if aligned > len(attrs) {
			return false, false, errors.New("truncated UDP socket diagnostic attribute")
		}
		attrs = attrs[aligned:]
	}
	if !found {
		return false, false, fmt.Errorf("IPv6-only flag unavailable for socket %d", inode)
	}
	return true, only, nil
}

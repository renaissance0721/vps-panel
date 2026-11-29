//go:build !linux

package main

import (
	"errors"
	"net"
)

func systemUDP6Only(uint64, net.IP, int) (bool, error) {
	return false, errors.New("IPv6 UDP socket diagnostic requires Linux")
}

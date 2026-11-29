package main

import (
	"encoding/binary"
	"errors"
	"net"
	"syscall"
	"time"
)

const (
	netlinkSockDiag        = 4
	netlinkDumpInterrupted = 0x10
)

// Query the kernel for the per-socket IPV6_V6ONLY value. /proc/net/udp6
// contains neither this flag nor enough information to infer its value.
func systemUDP6Only(inode uint64, address net.IP, port int) (bool, error) {
	if inode == 0 || inode > 0xffffffff || address.To16() == nil || port < 1 || port > 65535 {
		return false, errors.New("invalid IPv6 UDP socket identity")
	}
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, netlinkSockDiag)
	if err != nil {
		return false, err
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return false, err
	}
	// nlmsghdr followed by inet_diag_req_v2; ask for IPv6 UDP sockets in
	// TCP_CLOSE (the kernel's state for unconnected UDP sockets).
	request := make([]byte, 16+56)
	binary.NativeEndian.PutUint32(request[0:4], uint32(len(request)))
	binary.NativeEndian.PutUint16(request[4:6], 20) // SOCK_DIAG_BY_FAMILY
	binary.NativeEndian.PutUint16(request[6:8], syscall.NLM_F_REQUEST|syscall.NLM_F_DUMP)
	binary.NativeEndian.PutUint32(request[8:12], 1)
	request[16], request[17], request[18] = syscall.AF_INET6, syscall.IPPROTO_UDP, 1<<5 // INET_DIAG_TCLASS
	binary.NativeEndian.PutUint32(request[20:24], 1<<7)
	binary.BigEndian.PutUint16(request[24:26], uint16(port))
	if err := syscall.Sendto(fd, request, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return false, err
	}
	deadline := time.Now().Add(3 * time.Second)
	buf := make([]byte, 1<<20)
	var found, result bool
	for packets := 0; packets < 4096 && time.Now().Before(deadline); {
		n, _, flags, from, err := syscall.Recvmsg(fd, buf, nil, 0)
		if err == syscall.EAGAIN || err == syscall.EINTR {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if err != nil {
			return false, err
		}
		packets++
		peer, ok := from.(*syscall.SockaddrNetlink)
		if !ok || peer.Pid != 0 || flags&syscall.MSG_TRUNC != 0 {
			return false, errors.New("invalid UDP socket diagnostic response")
		}
		messages, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return false, err
		}
		for _, message := range messages {
			if message.Header.Seq != 1 || message.Header.Flags&netlinkDumpInterrupted != 0 {
				return false, errors.New("incomplete UDP socket diagnostic response")
			}
			switch message.Header.Type {
			case syscall.NLMSG_DONE:
				if len(message.Data) >= 4 && int32(binary.NativeEndian.Uint32(message.Data[:4])) != 0 {
					return false, errors.New("UDP socket diagnostic dump failed")
				}
				if !found {
					return false, errors.New("IPv6 UDP socket diagnostic entry unavailable")
				}
				return result, nil
			case syscall.NLMSG_ERROR:
				return false, errors.New("UDP socket diagnostic request failed")
			case 20:
				matched, only, err := parseUDP6Diagnostic(message.Data, inode, address, port)
				if err != nil {
					return false, err
				}
				if matched {
					if found {
						return false, errors.New("duplicate IPv6 UDP socket diagnostic entry")
					}
					found, result = true, only
				}
			default:
				return false, errors.New("unexpected UDP socket diagnostic response")
			}
		}
	}
	return false, errors.New("UDP socket diagnostic timed out or exceeded response limit")
}

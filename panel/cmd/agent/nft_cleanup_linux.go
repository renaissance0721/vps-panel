//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"

	"github.com/google/nftables"
)

// inspectOwnedNFTNative uses netlink when the nft executable is unavailable.
// Only the exact table with our ownership comment can be removed.
func inspectOwnedNFTNative(ctx context.Context, name, chain, marker string, remove bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	conn := &nftables.Conn{}
	tables, err := conn.ListTables()
	if err != nil {
		return false, err
	}
	var table *nftables.Table
	for _, candidate := range tables {
		if candidate.Family == nftables.TableFamilyINet && candidate.Name == name {
			table = candidate
			break
		}
	}
	if table == nil {
		return false, nil
	}
	rules, err := conn.GetRules(table, &nftables.Chain{Table: table, Name: chain})
	if err != nil {
		return false, err
	}
	owned := false
	for _, rule := range rules {
		if rule.Table != nil && rule.Table.Family == nftables.TableFamilyINet && rule.Table.Name == name &&
			rule.Chain != nil && rule.Chain.Name == chain && nftUserDataHasComment(rule.UserData, marker) {
			owned = true
			break
		}
	}
	if !owned {
		return false, errors.New("refuse unmanaged nftables table")
	}
	if !remove {
		return true, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	conn.DelTable(table)
	if err := conn.Flush(); err != nil {
		return false, err
	}
	tables, err = conn.ListTables()
	if err != nil {
		return false, err
	}
	for _, candidate := range tables {
		if candidate.Family == nftables.TableFamilyINet && candidate.Name == name {
			return false, errors.New("managed nftables table remains after cleanup")
		}
	}
	return true, nil
}

// Comments use libnftnl's type-length-value format; malformed data is untrusted.
func nftUserDataHasComment(data []byte, marker string) bool {
	for len(data) >= 2 {
		typ, length := data[0], int(data[1])
		data = data[2:]
		if length > len(data) {
			return false
		}
		if typ == 0 && string(bytes.TrimSuffix(data[:length], []byte{0})) == marker {
			return true
		}
		data = data[length:]
	}
	return false
}

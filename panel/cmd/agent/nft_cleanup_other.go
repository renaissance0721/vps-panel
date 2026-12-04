//go:build !linux

package main

import (
	"context"
	"errors"
)

func inspectOwnedNFTNative(context.Context, string, string, string, bool) (bool, error) {
	return false, errors.New("native nftables inspection is only available on Linux")
}

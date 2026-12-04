//go:build linux

package main

import "testing"

func TestNFTUserDataRequiresExactWellFormedComment(t *testing.T) {
	marker := "vps-panel-cn-block-owner"
	valid := append([]byte{0, byte(len(marker) + 1)}, []byte(marker+"\x00")...)
	if !nftUserDataHasComment(valid, marker) {
		t.Fatal("valid ownership comment was not recognized")
	}
	for _, data := range [][]byte{nil, {0, 100, 1}, {1, 1, 0}, append([]byte{0, 3}, []byte("bad")...)} {
		if nftUserDataHasComment(data, marker) {
			t.Fatalf("untrusted data accepted as ownership marker: %v", data)
		}
	}
}

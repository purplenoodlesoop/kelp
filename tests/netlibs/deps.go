// Package netlibs keeps the Go modules of the network wrappers in go.mod for
// the program beside it, which the checks run against a real kernel.
package netlibs

import (
	_ "github.com/google/nftables"
	_ "github.com/vishvananda/netlink"
	_ "golang.org/x/crypto/hkdf"
	_ "golang.zx2c4.com/wireguard/wgctrl"
)

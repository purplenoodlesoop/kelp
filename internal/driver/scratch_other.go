//go:build !linux

package driver

// scratchBase is as on Linux; no other system has a place in memory that is
// there without being set up.
func scratchBase() string { return "" }

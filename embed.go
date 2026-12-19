// Package kelp embeds the files the compiler ships inside its binary: the
// runtime sources written next to emitted code, and the standard library.
// It lives at the module root because go:embed cannot reach parent
// directories.
package kelp

import "embed"

// RuntimeFS holds rt/*.go. emit.Runtime copies the non-test files to
// <out>/gen/rt/.
//
//go:embed rt/*.go
var RuntimeFS embed.FS

// StdFS holds std/, the source root of the Std.* modules: module Std.Map is
// the file std/Std/Map.kelp.
//
//go:embed std
var StdFS embed.FS

// Package kelp embeds the files the compiler ships inside its binary: the
// runtime sources written next to emitted code, the standard library and the
// wrapper libraries.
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

// LibFS holds lib/, the source root of the Lib.* modules: the official
// wrapper libraries (SPEC.md section 17). What lies beside lib/Lib, such as the
// APIs of wrappers still to be written, does not ship.
//
//go:embed lib/Lib
var LibFS embed.FS

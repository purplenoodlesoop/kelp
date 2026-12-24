// Command kelp is the Kelp compiler (SPEC.md "CLI"):
//
//	kelp check [--json] <file-or-dir>...
//	kelp build [-o binary] <Main.kelp>
//	kelp run <Main.kelp> [-- args]
//	kelp test [--json] <file-or-dir>...
//	kelp emit --out <dir> <Main.kelp>
package main

import (
	"fmt"
	"os"

	"kelp/internal/driver"
)

// goDir is where the go command of this kelp is; nix/go.nix sets it.
var goDir string

func main() {
	if err := driver.UseGo(goDir); err != nil {
		fmt.Fprintln(os.Stderr, "kelp:", err)
		os.Exit(1)
	}
	os.Exit(driver.Main(os.Args[1:], os.Stdout, os.Stderr))
}

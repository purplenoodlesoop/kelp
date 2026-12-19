// Command kelp is the Kelp compiler (SPEC.md "CLI"):
//
//	kelp check [--json] <file-or-dir>...
//	kelp build [-o binary] <Main.kelp>
//	kelp run <Main.kelp> [-- args]
//	kelp test [--json] <file-or-dir>...
//	kelp emit --out <dir> <Main.kelp>
package main

import (
	"os"

	"kelp/internal/driver"
)

func main() {
	os.Exit(driver.Main(os.Args[1:], os.Stdout, os.Stderr))
}

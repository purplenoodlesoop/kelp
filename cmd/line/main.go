// Command line is the Line compiler (SPEC.md "CLI"):
//
//	line check [--json] <file-or-dir>...
//	line build [-o binary] <Main.ln>
//	line run <Main.ln> [-- args]
//	line test [--json] <file-or-dir>...
//	line emit --out <dir> <Main.ln>
package main

import (
	"os"

	"line/internal/driver"
)

func main() {
	os.Exit(driver.Main(os.Args[1:], os.Stdout, os.Stderr))
}

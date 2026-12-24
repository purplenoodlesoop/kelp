// Command kelp is the Kelp compiler (SPEC.md "CLI"). People use it through Nix,
// which runs its steps; by itself it formats and colours files.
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

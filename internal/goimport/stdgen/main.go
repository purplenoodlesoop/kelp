// Command stdgen writes internal/goimport/stdcache/std.zip, what a release of
// the compiler carries about Go's standard library. Run it from the root of
// the repository, with the toolchain the compiler is built with.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"kelp/internal/goimport"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "stdgen:", err)
		os.Exit(1)
	}
}

func run() error {
	cmd := exec.Command("go", "list", "std")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("go list std: %w", err)
	}
	var b bytes.Buffer
	if err := goimport.ShipStd(&b, ".", goimport.StdPackages(strings.Fields(string(out)))); err != nil {
		return err
	}
	return os.WriteFile("internal/goimport/stdcache/std.zip", b.Bytes(), 0o644)
}

// Command describe prints everything Line sees in Go packages: each
// exported member's Line type, Go type and conversion plan (or why it is
// unavailable), and the fields and methods of each type. It is a debugging
// aid for Go imports:
//
//	nix develop -c go run ./internal/goimport/describe [-dir project] [-nocache] net/http ...
//
// -dir is the project whose go.mod resolves the packages (default: the
// current directory).
package main

import (
	"flag"
	"fmt"
	"os"

	"line/internal/goimport"
)

func main() {
	dir := flag.String("dir", ".", "project directory (holding go.mod)")
	noCache := flag.Bool("nocache", false, "do not use the on-disk cache")
	flag.Parse()
	imp := goimport.NewReal(goimport.Config{Dir: *dir, NoCache: *noCache})
	status := 0
	for _, err := range imp.Load(flag.Args()) {
		fmt.Fprintln(os.Stderr, err)
		status = 1
	}
	for _, p := range flag.Args() {
		if err := goimport.Describe(os.Stdout, imp, p); err != nil {
			continue
		}
		fmt.Println()
	}
	os.Exit(status)
}

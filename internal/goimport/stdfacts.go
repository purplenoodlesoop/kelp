package goimport

import (
	_ "embed"
	"fmt"
	"sync"
)

// stdFactsText holds Kelp's facts about Go's standard library, in the format
// of kelp.facts (facts.go). TestStdFacts checks that every entry still names
// a member with the listed signature in the pinned toolchain.
//
//go:embed std.facts
var stdFactsText string

var stdFactList = sync.OnceValue(func() []factEntry {
	es, diags := parseFacts("$std/kelp.facts", []byte(stdFactsText))
	if len(diags) > 0 {
		panic(fmt.Sprintf("goimport: malformed facts of the standard library: %s: %s", diags[0].Span, diags[0].Message))
	}
	return es
})

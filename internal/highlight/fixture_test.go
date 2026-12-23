package highlight

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var (
	update = flag.Bool("update", false, "rewrite the fixtures of the highlighters without the compiler")
	cuts   = flag.String("cuts", "", "write every file and every piece to this file too")
)

// sample is a file, or a piece cut out of one, with what the reference says
// of it there: kinds and texts by turns.
type sample struct {
	What string   `json:"what"`
	From string   `json:"from"`
	Runs []string `json:"runs"`
}

// runs are the kinds and texts of src[from:to].
func runs(src []byte, pieces []Piece, from, to int) []string {
	var out []string
	for _, p := range pieces {
		if a, b := max(p.Start, from), min(p.End, to); a < b {
			out = append(out, string(p.Kind), string(src[a:b]))
		}
	}
	return out
}

// TestFixtures keeps the files that the TypeScript highlighter of the website
// is tested with (doc/highlighting.md, "Without the compiler"): a hash for
// every Kelp file here, and some files and pieces of files in full.
func TestFixtures(t *testing.T) {
	whole := []string{
		"internal/syntax/testdata/parse/match.kelp",
		"internal/syntax/testdata/parse/types.kelp", "internal/syntax/testdata/parse/with.kelp", "website/samples/Reading.kelp",
	}
	var hashes, chosen, all bytes.Buffer
	write := func(b *bytes.Buffer, s sample) {
		enc := json.NewEncoder(b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(s); err != nil {
			t.Fatal(err)
		}
	}
	files := kelpFiles(t)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		src := files[name]
		pieces := File(name, src)
		file := sample{"file", name, runs(src, pieces, 0, len(src))}
		sum := sha256.New()
		for _, s := range file.Runs {
			fmt.Fprintf(sum, "%s\x00", s)
		}
		fmt.Fprintf(&hashes, "%x %s\n", sum.Sum(nil)[:8], name)
		write(&all, file)
		if slices.Contains(whole, name) {
			write(&chosen, file)
		}
		stable := strings.HasPrefix(name, "examples/") || strings.HasPrefix(name, "internal/emit/testdata/corpus/")
		for _, c := range cutsOf(name, src) {
			s := sample{c.what, name, runs(src, pieces, c.at[0], c.at[1])}
			if len(c.at) > 2 {
				s.Runs = append(append(s.Runs, "", "\n  ", "operator", "...", "", "\n  "), runs(src, pieces, c.at[2], c.at[3])...)
			}
			write(&all, s)
			h := fnv.New32a()
			fmt.Fprint(h, s)
			if n := uint32(80); stable && len(s.Runs) < 300 {
				if c.what != "expression" {
					n = 20
				}
				if h.Sum32()%n == 0 {
					write(&chosen, s)
				}
			}
		}
	}
	if *cuts != "" {
		if err := os.WriteFile(*cuts, all.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string][]byte{"files.txt": hashes.Bytes(), "samples.jsonl": chosen.Bytes()} {
		name = filepath.Join("..", "..", "website", "test", name)
		if *update {
			if err := os.WriteFile(name, want, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s does not say what the reference says now; go test ./internal/highlight -update writes it", name)
		}
	}
}

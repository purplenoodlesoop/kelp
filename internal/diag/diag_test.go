package diag

import (
	"bytes"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

func sample() []Diagnostic {
	ix := NewLineIndex("Main.kelp", []byte("x = 1\n\tanswer = \"one\"\n"))
	primary := ix.Span(16, 21)
	first := ix.Span(0, 1)
	return []Diagnostic{
		Errorf("E0300", primary, "type mismatch: expected %s, found %s", "Int", "String").
			WithNote("the signature says Int").
			WithRelated(first, "declared here").
			WithFix("use a number", TextEdit{Span: primary, NewText: "1"}),
		{Code: "E0201", Severity: Warning, Span: Span{File: "Other.kelp"}, Message: "unused import"},
	}
}

// The --json format is a wire protocol, so one encoding is pinned exactly.
func TestJSONFormat(t *testing.T) {
	var b bytes.Buffer
	if err := WriteJSON(&b, sample()); err != nil {
		t.Fatal(err)
	}
	want := `{"code":"E0300","severity":"error","message":"type mismatch: expected Int, found String","span":{"file":"Main.kelp","start":{"offset":16,"line":2,"col":11},"end":{"offset":21,"line":2,"col":16}},"notes":["the signature says Int"],"related":[{"span":{"file":"Main.kelp","start":{"offset":0,"line":1,"col":1},"end":{"offset":1,"line":1,"col":2}},"message":"declared here"}],"fix":{"message":"use a number","edits":[{"span":{"file":"Main.kelp","start":{"offset":16,"line":2,"col":11},"end":{"offset":21,"line":2,"col":16}},"newText":"1"}]}}
{"code":"E0201","severity":"warning","message":"unused import","span":{"file":"Other.kelp","start":{"offset":0,"line":0,"col":0},"end":{"offset":0,"line":0,"col":0}}}
`
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
	back, err := ReadJSON(&b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, sample()) {
		t.Fatalf("round trip changed diagnostics:\n%#v", back)
	}
}

// The human first line is fixed by SPEC.md.
func TestHumanFormat(t *testing.T) {
	src := []byte("x = 1\n\tanswer = \"one\"\n")
	var b bytes.Buffer
	err := WriteHuman(&b, sample(), HumanOptions{Source: func(f string) []byte {
		if f == "Main.kelp" {
			return src
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := "Main.kelp:2:11: error[E0300]: type mismatch: expected Int, found String\n" +
		"2 | \tanswer = \"one\"\n" +
		"  | \t         ^~~~~\n" +
		"Main.kelp:1:1: note: declared here\n" +
		"    note: the signature says Int\n" +
		"    fix: use a number\n" +
		"Other.kelp: warning[E0201]: unused import\n"
	if b.String() != want {
		t.Fatalf("got\n%q\nwant\n%q", b.String(), want)
	}
}

func TestSortIsPermutationInvariant(t *testing.T) {
	var ds []Diagnostic
	for _, f := range []string{"B.kelp", "A.kelp"} {
		for off := 5; off >= 0; off-- {
			sp := Span{File: f, Start: Pos{Offset: off, Line: 1, Col: off + 1}, End: Pos{Offset: off + 1, Line: 1, Col: off + 2}}
			ds = append(ds, Errorf("E0300", sp, "m%d", off), Errorf("E0100", sp, "m%d", off))
		}
	}
	want := slices.Clone(ds)
	Sort(want)
	r := rand.New(rand.NewSource(1))
	for range 20 {
		got := slices.Clone(ds)
		r.Shuffle(len(got), func(i, j int) { got[i], got[j] = got[j], got[i] })
		Sort(got)
		if !reflect.DeepEqual(got, want) {
			t.Fatal("sort result depends on input order")
		}
	}
	if want[0].Span.File != "A.kelp" || want[0].Code != "E0100" || want[0].Span.Start.Offset != 0 {
		t.Fatalf("unexpected first diagnostic %v", want[0])
	}
}

func TestLineIndex(t *testing.T) {
	ix := NewLineIndex("f", []byte("ab\ncd\n"))
	for off, want := range []Pos{{0, 1, 1}, {1, 1, 2}, {2, 1, 3}, {3, 2, 1}, {4, 2, 2}, {5, 2, 3}, {6, 3, 1}} {
		if got := ix.Pos(off); got != want {
			t.Errorf("Pos(%d) = %v, want %v", off, got, want)
		}
	}
}

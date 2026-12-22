package emit

import (
	"slices"
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/derive"
	"kelp/internal/types"
)

// derivedPrograms are the programs of the corpus about derivation.
func derivedPrograms(t *testing.T) map[string]map[string]string {
	out := map[string]map[string]string{}
	for name, files := range corpusPrograms(t) {
		if strings.HasPrefix(name, "derive") || name == "each" {
			out[name] = files
		}
	}
	if len(out) < 4 {
		t.Fatal("the programs about derivation are missing")
	}
	return out
}

// TestDerivedThroughViews runs the programs about derivation with instances
// that are not written out; TestCorpus runs them written out.
func TestDerivedThroughViews(t *testing.T) {
	goTool(t)
	for name, files := range derivedPrograms(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			mods, _ := compileViews(t, files, goImporter(t))
			res, stderr := runKelpTests(t, mods)
			if len(res) == 0 {
				t.Fatalf("no results\n%s", stderr)
			}
			for _, r := range res {
				if r.Status != "pass" {
					t.Errorf("%s: %s", r.Test, r.Message)
				}
			}
		})
	}
}

// TestDerivedFromViews compares the code a module gets when the modules it
// takes instances from were checked with what it gets when they were not
// (check.Views).
func TestDerivedFromViews(t *testing.T) {
	for name, files := range derivedPrograms(t) {
		mods, views := compileViews(t, files, goImporter(t))
		for i, m := range expand(mods) {
			other, used := derive.Expand(mods[i], func(name string) *core.Module { return views[name]() })
			a, err := Module(m, opts())
			if err != nil {
				t.Fatal(err)
			}
			b, err := Module(other, opts())
			if err != nil {
				t.Fatalf("%s: %s: %v", name, m.Name, err)
			}
			if string(a[0].Content) != string(b[0].Content) {
				t.Errorf("%s: %s differs", name, m.Name)
			}
			if m.Name == "Main" && !slices.Contains(used, types.PreludeModule) && name != "each" {
				t.Errorf("%s: Main uses %v", name, used)
			}
		}
	}
}

// TestDerivedWrittenOut lists the methods that go through the views at run
// time, with the reason.
func TestDerivedWrittenOut(t *testing.T) {
	want := map[string]bool{
		// Arrays of generators and of simpler values of the views.
		"generator": true, "shrink": true,
	}
	for name, files := range derivedPrograms(t) {
		mods, _ := compileViews(t, files, goImporter(t))
		var got []string
		derive.Trace = func(id types.InstanceID, method, why string) {
			if !(name == "derivearbitrary" && want[method] || name == "derived" && method == "twice") {
				got = append(got, id.String()+" "+method+": "+why)
			}
		}
		expand(mods)
		derive.Trace = nil
		if len(got) > 0 {
			t.Errorf("%s: not written out:\n%s", name, strings.Join(got, "\n"))
		}
	}
}

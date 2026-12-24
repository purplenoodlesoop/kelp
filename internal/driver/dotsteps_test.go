package driver

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"kelp/internal/check"
)

// dotProjects use modules, classes and functions that a call with a dot reaches
// and the source does not name. What Nix gives a step is worked out from the
// words of the source, so each of these fails when a step gets too little.
var dotProjects = map[string]map[string]string{
	"the type's module is not imported": {
		"Item.kelp": `type Item(String name, Int cents)

Int doubled(Item item) {
  item.cents * 2
}

a given[r](Item item, a fn[r](Int) action) {
  action(item.cents)
}
`,
		"Store.kelp": `import Item (Item)

Item best() {
  Item(name = "tea", cents = 3)
}
`,
		"Main.kelp": `import Std.Process
import Store

main[Go]() {
  Process.print("${Store.best().doubled()} ${Store.best().given((cents) -> cents + 1)}")
}
`,
	},
	"a generic body calls into a module that it does not name": {
		"Item.kelp": `type Item(Int cents)

b through[r](Item item, b fn[r](Int) action) {
  action(item.cents)
}
`,
		"Store.kelp": "import Item (Item)\n\nItem best() {\n  Item(cents = 3)\n}\n",
		"Either.kelp": `import Store

a either(a one, a two) {
  if Store.best().through((cents) -> cents > 2) { one } else { two }
}
`,
		"Main.kelp": "import Either\nimport Std.Process\n\nmain[Go]() {\n  Process.print(Either.either(\"one\", \"two\"))\n}\n",
	},
	"a kept body calls the method of a listed class": {
		"Item.kelp":  "type Item(Int cents)\n",
		"Store.kelp": "import Item (Item)\n\nItem best() {\n  Item(cents = 3)\n}\n",
		"Prices.kelp": `import Item (Item)

class Priced<a> {
  Int price(a value)
}

instance Priced<Item> {
  price(item) { item.cents }
}
`,
		"Either.kelp": `import Prices (Priced)
import Store

a either(a one, a two) {
  if Store.best().price() > 2 { one } else { two }
}
`,
		"Main.kelp": "import Either\nimport Std.Process\n\nmain[Go]() {\n  Process.print(Either.either(\"one\", \"two\"))\n}\n",
	},
	"a function and a method call each other last": {
		"Walk.kelp": `class Walk<a> {
  Int walk(a value, Int left)
}

type Road(Int length)

instance Walk<Road> {
  walk(road, left) { _on(road, left) }
}

Int _on(Road road, Int left) {
  if left == 0 { road.length } else { road.walk(left - 1) }
}

Road road = Road(length = 7)
`,
		"Main.kelp": "import Std.Process\nimport Walk\n\nmain[Go]() {\n  Process.print(\"${Walk.road.walk(50_000_000)}\")\n}\n",
	},
	"a function folds itself last": {
		"Tree.kelp": `type Tree(Int own, Array<Tree> below)

Int sum(Tree tree, Int before) {
  tree.below.fold(before + tree.own, (so, one) -> one.sum(so))
}

instance Eq<Tree> {
  eq(left, right) { left.sum(0) == right.sum(0) }
}
`,
		"Main.kelp": `import Std.Process
import Tree (Tree)

main[Go]() {
  tree = Tree(own = 1, below = [Tree(own = 2, below = [])])
  Process.print("${tree.sum(0)} ${tree == tree}")
}
`,
	},
	"functions of Std.Go without an import": {
		"Digits.kelp": "import go \"encoding/hex\" as Hex\n\nInt count(String digits) {\n  match Hex.DecodeString(digits).toBytes() {\n    Fail.raise(_) -> abort 0,\n    else bytes -> bytes.length()\n  }\n}\n",
		"Main.kelp":   "import Digits\nimport Std.Process\n\nmain[Go]() {\n  Process.print(\"${Digits.count(\"6869\")}\")\n}\n",
	},
	"functions of built-in types without an import": {
		"Words.kelp": "Int count(String text) {\n  text.trim().split(\" \").filter((word) -> !word.isEmpty()).length()\n}\n",
		"Main.kelp":  "import Std.Process\nimport Words\n\nmain[Go]() {\n  Process.print(Words.count(\" a b \").show())\n}\n",
	},
}

// nix/steps.nix has the modules of the built-in types too.
func TestDotStepsKnowTheTypeModules(t *testing.T) {
	text, err := os.ReadFile("../../nix/steps.nix")
	if os.IsNotExist(err) {
		t.Skip("there is no nix/ here")
	} else if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)typeModules = map \(n: "Std\.\$\{n\}"\) \[(.*?)\]`).FindSubmatch(text)
	if list == nil {
		t.Fatal("nix/steps.nix has no typeModules")
	}
	var got []string
	for _, m := range regexp.MustCompile(`"(\w+)"`).FindAllSubmatch(list[1], -1) {
		got = append(got, "Std."+string(m[1]))
	}
	slices.Sort(got)
	if want := check.TypeModules(); !slices.Equal(got, want) {
		t.Errorf("nix/steps.nix has %v, and the compiler %v", got, want)
	}
}

// The steps that Nix runs build what kelp build does.
func TestDotStepsAreGivenEnough(t *testing.T) {
	names := make([]string, 0, len(dotProjects))
	for name := range dotProjects {
		names = append(names, name)
	}
	prints := func(t *testing.T, bin string) string {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, bin).CombinedOutput()
		if err != nil {
			t.Errorf("%v\n%s", err, out)
		}
		return string(out)
	}
	wants := map[string]string{}
	for _, name := range names {
		files := dotProjects[name]
		formatted := map[string]string{}
		for n, src := range files {
			formatted[n] = src
		}
		formatAll(formatted)
		for n, src := range files {
			if formatted[n] != src {
				t.Errorf("%s: %s is not in the canonical layout, by which Nix reads it:\n%s", name, n, formatted[n])
			}
		}
		dir := t.TempDir()
		writeProject(t, dir, files)
		bin := filepath.Join(dir, "whole")
		var log bytes.Buffer
		if code := Main([]string{"-C", dir, "build", "-o", bin, "Main.kelp"}, &log, &log); code != 0 {
			t.Fatalf("%s: kelp build: exit %d\n%s", name, code, log.String())
		}
		wants[name] = prints(t, bin)
	}
	needNix(t)
	var versions []map[string]string
	for _, name := range names {
		versions = append(versions, dotProjects[name])
	}
	for i, p := range plans(t, versions) {
		t.Run(names[i], func(t *testing.T) {
			if p == nil {
				t.Fatal("Nix refuses the modules")
			}
			goDir := t.TempDir()
			writeProject(t, goDir, nil)
			got := buildPlanned(t, p, versions[i], goDir)
			for module, f := range got.failed {
				t.Errorf("a step of %s fails:\n%s", module, f.text)
			}
			if got.binary != "" {
				if out := prints(t, got.binary); out != wants[names[i]] {
					t.Errorf("built in steps the program prints %q, and built as a whole %q", out, wants[names[i]])
				}
			}
		})
	}
}

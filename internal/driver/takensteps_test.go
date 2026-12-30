package driver

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"kelp/internal/randprog"
)

// takenProjects are programs whose Main takes code of others that leads on to what its own
// source does not mention. The middle module takes a function, so its code becomes that of
// Main.
var takenProjects = map[string]map[string]string{
	"a function that stays generic, one module on": {
		"Deep.kelp":   deep,
		"Middle.kelp": "import Deep\n\nInt inside(Int fn(Int) change) {\n  change(Deep.deeper(1, 3))\n}\n",
		"Main.kelp":   insideMain,
	},
	"a function that stays generic, two modules on": {
		"Deep.kelp":   deep,
		"Lower.kelp":  "import Deep\n\nInt through(Int fn(Int) change) {\n  change(Deep.deeper(\"a\", 4))\n}\n",
		"Middle.kelp": "import Lower\n\nInt inside(Int fn(Int) change) {\n  Lower.through((n) -> change(n + 1))\n}\n",
		"Main.kelp":   insideMain,
	},
	"a function that stays generic behind plain ones": {
		"Deep.kelp":   deep,
		"Lower.kelp":  "import Deep\n\nInt four() {\n  Deep.deeper(True, 4)\n}\n",
		"Middle.kelp": "import Lower\n\nInt inside(Int fn(Int) change) {\n  change(Lower.four())\n}\n",
		"Main.kelp":   insideMain,
	},
	"a function that stays generic behind a private one": {
		"Deep.kelp": deep,
		"Middle.kelp": `import Deep

Int inside(Int fn(Int) change) {
  change(_helped(2) + _again(3))
}

Int _helped(Int n) {
  Deep.deeper((n, n), n)
}

Int _again(a value) {
  Deep.deeper(value, 2)
}
`,
		"Main.kelp": insideMain,
	},
	"a private function that stays generic": {
		"Middle.kelp": "Int inside(Int fn(Int) change) {\n  change(_deeper(1, 3))\n}\n\n" + strings.ReplaceAll(deep, "deeper", "_deeper"),
		"Main.kelp":   insideMain,
	},
	"a function that stays generic and is called with a dot": {
		"Deep.kelp": `type Seed(Int number)

Int grown(Seed seed, a value, Int depth) {
  if depth == 0 { seed.number } else { 1 + seed.grown((value, value), depth - 1) }
}
`,
		"Store.kelp":  "import Deep (Seed)\n\nSeed best() {\n  Seed(number = 5)\n}\n",
		"Middle.kelp": "import Store\n\nInt inside(Int fn(Int) change) {\n  change(Store.best().grown(\"x\", 3))\n}\n",
		"Main.kelp":   insideMain,
	},
	"a function that stays generic, through a re-export": {
		"Deep.kelp":   deep,
		"Shown.kelp":  "export import Deep (deeper)\n",
		"Middle.kelp": "import Shown\n\nInt inside(Int fn(Int) change) {\n  change(Shown.deeper(1, 3))\n}\n",
		"Main.kelp":   insideMain,
	},
	"a function that stays generic, with a handler and a function": {
		"Deep.kelp": `effect Ask {
  Int ask()
}

Int deeper[r](a value, Int depth, Int fn[Ask, r](Int) action) {
  match _asks(depth, action) {
    Ask.ask() -> depth
  } +
    if depth == 0 { 0 } else { deeper((value, value), depth - 1, action) }
}

Int _asks[Ask, r](Int depth, Int fn[Ask, r](Int) action) {
  action(depth) + Ask.ask()
}
`,
		"Middle.kelp": "import Deep (Ask)\n\nInt inside[r](Int fn[r](Int) change) {\n  Deep.deeper(1, 3, (n) -> change(n) + Ask.ask())\n}\n",
		"Main.kelp":   insideMain,
	},
	"a method that stays generic": {
		"Deep.kelp": `class Deep<a> {
  Int deep(a value, Int depth)
}

type Both<a>(a left, a right)

instance Deep<Int> {
  deep(value, depth) { value + depth }
}

instance Deep<Both<a>>[Deep<a>] {
  deep(both, depth) {
    Both(left, right) = both
    Deep.deep(left, depth) + Deep.deep(right, depth)
  }
}

Int deeper[Deep<a>](a value, Int depth) {
  if depth == 0 {
    Deep.deep(value, 1)
  } else {
    deeper(Both(left = value, right = value), depth - 1)
  }
}
`,
		"Middle.kelp": "import Deep\n\nInt inside(Int fn(Int) change) {\n  change(Deep.deeper(1, 3))\n}\n",
		"Main.kelp":   insideMain,
	},
	"a Go package": {
		"Middle.kelp": "import go \"strings\" as Strings\n\nInt inside[r](Int fn[r](Int) change) {\n  change(Strings.Count(\"banana\", \"a\"))\n}\n",
		"Main.kelp":   insideMain,
	},
	"a Go package, two modules on": {
		"Lower.kelp":  "import go \"strings\" as Strings\n\nInt through[r](String text, Int fn[r](Int) change) {\n  change(Strings.Count(text, \"a\"))\n}\n",
		"Middle.kelp": "import Lower\n\nInt inside[r](Int fn[r](Int) change) {\n  Lower.through(\"banana\", change)\n}\n",
		"Main.kelp":   insideMain,
	},
	"a value of Go's": {
		"Lower.kelp":  "import Std.Go\nimport go \"strings\" as Strings\n\nGo.Ptr<Strings.Reader> reader[Go]() {\n  Strings.NewReader(\"banana\")\n}\n",
		"Middle.kelp": "import Lower\n\nInt inside[Go, r](Int fn[r](Int) change) {\n  change(Lower.reader().Len())\n}\n",
		"Main.kelp":   insideMain,
	},
	"a Go package of the project": {
		"Lower.kelp":  "import go \"example.org/p/other\" as Other\nimport go \"example.org/p/unit\" as Unit\n\nUnit.Unit made(Int n) {\n  Unit.Unit(N = n)\n}\n\nInt touched[Go]() {\n  Other.Touch()\n}\n",
		"Middle.kelp": "import Lower\n\nInt inside[Go, r](Int fn[r](Int) change) {\n  change(Lower.made(2).Size() + Lower.touched())\n}\n",
		"Main.kelp":   insideMain,
	},
	"an instance for a type of Go's": {
		"Names.kelp":  "class Named<a> {\n  String nameOf(a value)\n}\n",
		"Marks.kelp":  "import Names (Named)\nimport go \"example.org/p/unit\" as Unit\n\ninstance Named<Unit.Unit> {\n  nameOf(_) { \"a unit\" }\n}\n",
		"Lower.kelp":  "import Marks\nimport go \"example.org/p/unit\" as Unit\n\nUnit.Unit made(Int n) {\n  Unit.Unit(N = n)\n}\n",
		"Middle.kelp": "import Lower\nimport Names (Named)\n\nInt inside(Int fn(Int) change) {\n  change(Named.nameOf(Lower.made(2)).length())\n}\n",
		"Main.kelp":   insideMain,
	},
	"a wrapper library": {
		"Middle.kelp": "import Lib.Hex\nimport Std.Bytes\n\nInt inside[r](Int fn[r](Int) change) {\n  change(Hex.encode(Bytes.fromString(\"banana\")).length())\n}\n",
		"Main.kelp":   insideMain,
	},
	"a type and its derived instances": {
		"Deep.kelp":   "type Kept(Int number, Option<String> name)\n",
		"Lower.kelp":  "import Deep (Kept)\n\nArray<Kept> kept() {\n  [Kept(number = 1, name = None), Kept(number = 2, name = Some(\"b\"))]\n}\n",
		"Middle.kelp": "import Lower\nimport Std.Json\nimport Std.Set\n\nInt inside(Int fn(Int) change) {\n  change(Set.fromArray(Lower.kept()).length() + Json.encode(Lower.kept()).length())\n}\n",
		"Main.kelp":   insideMain,
	},
}

const (
	// deep calls itself at ever larger types, so no copies are made of it for them.
	deep = `Int deeper(a value, Int depth) {
  if depth == 0 { 0 } else { 1 + deeper((value, value), depth - 1) }
}
`
	insideMain = `import Middle
import Std.Process

main[Go]() {
  Process.print("${Middle.inside((n) -> n * 2)}")
}
`
)

// So do those of random programs, in which Main takes code that leads to functions of modules
// that it does not mention.
func TestNixStepsBuildRandomModules(t *testing.T) {
	needNix(t)
	programs := 12
	if s := os.Getenv("KELP_FUZZ_MODULES"); s != "" {
		fmt.Sscan(s, &programs)
	}
	var versions []map[string]string
	for seed := range programs {
		files := map[string]string{}
		for name, src := range randprog.Modules(int64(seed), 8) {
			if name == "Main" {
				if strings.Contains(src, "Depths") {
					t.Fatal("Main mentions what it is to reach through others")
				}
				src = "import Std.Process\n" + src + "main[Go]() {\n  Process.print(\"made\")\n}\n"
			}
			files[name+".kelp"] = src
		}
		formatAll(files)
		versions = append(versions, files)
	}
	goDir := t.TempDir()
	writeProject(t, goDir, nil)
	for seed, p := range plans(t, versions) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			if p == nil {
				t.Fatal("Nix refuses the modules")
			}
			for module, f := range buildPlanned(t, p, versions[seed], goDir).failed {
				t.Errorf("a step of %s fails:\n%s", module, f.text)
			}
		})
	}
}

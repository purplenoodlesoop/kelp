package check

import (
	"strings"
	"testing"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/iface"
	"kelp/internal/syntax"
)

// dotHeader is above every expression of TestDotIsTheCall.
const dotHeader = `import Shop (Item, Priced)
import Std.Array
import Std.Json (FromJson, ToJson)
import Std.Map (Map)
import Std.String

type User(String name, Int age, String fn(Int) label)

opaque type Pin(Int code)

type Users = Array<User>

effect Store {
  Option<User> find(String name)
}

Int _twice(User user, Int by) {
  user.age * by
}

a opened[r](User user, a fn[r](String) action) {
  action(user.name)
}

Int code(Pin pin) {
  pin.code
}

User kept[Store, Fail<String>](User user) {
  orFail(Store.find(user.name), "gone")
}

`

const dotModule = `type Item(String name, Int cents)

class Priced<a> {
  Int price(a value)
}

instance Priced<Item> {
  price(item) { item.cents }
}

Item doubled(Item item) {
  Item(...item, cents = item.cents * 2)
}

Array<Item> all() {
  []
}
`

// TestDotIsTheCall compares calls with a dot with the calls that they stand
// for: the checker gives the same for both, so they run alike and cost the
// same.
func TestDotIsTheCall(t *testing.T) {
	loadStd()
	deps := copyDeps(stdIface)
	ast, ds := syntax.Parse("Shop.kelp", []byte(dotModule))
	shop, more := Check(&Config{Module: "Shop", Deps: iface.Of(copyDeps(deps))}, ast)
	if ds = append(ds, more...); len(ds) > 0 {
		t.Fatal(ds)
	}
	deps["Shop"] = shop.Interface
	dump := func(body string) (string, []diag.Diagnostic) {
		m, ds := syntax.Parse("Main.kelp", []byte(dotHeader+body+"\n"))
		// The header has imports that not every case uses.
		res, more := Check(&Config{Module: "Main", Deps: iface.Of(copyDeps(deps)), Go: fakeGo(), Reduced: true}, m)
		if ds = append(ds, more...); len(ds) > 0 {
			return "", ds
		}
		var b strings.Builder
		if err := core.Dump(&b, res.Core, core.DumpOptions{Types: true}); err != nil {
			t.Fatal(err)
		}
		return b.String(), nil
	}
	for _, c := range []struct{ name, head, dot, call string }{
		{"own function", "Int f(User user)", "user._twice(2)", "_twice(user, 2)"},
		{"field", "String f(User user)", "user.label(2)", "(user.label)(2)"},
		{"method of a class", "Array<Int> f(Array<Int> xs)", "xs.map((x) -> x + 1)", "Functor.map(xs, (x) -> x + 1)"},
		{"function of another module", "Int f(Array<Int> xs)", "xs.length()", "Array.length(xs)"},
		{"text", "String f()", "\" a\".trim()", "String.trim(\" a\")"},
		{"number", "Int f()", "5.abs()", "Num.abs(5)"},
		{"known later", "Int f()", "{\n  size = (x) -> x.length()\n  size(\"a\")\n}", "{\n  size = (x) -> String.length(x)\n  size(\"a\")\n}"},
		{"prelude", "Int f(Option<Int> x)", "x.getOr(0)", "getOr(x, 0)"},
		{"alias", "Int f(Users users)", "users.length()", "Array.length(users)"},
		{"opaque", "Int f(Pin pin)", "pin.code()", "code(pin)"},
		{"variable with a class", "String f[Show<a>](a x)", "x.show()", "Show.show(x)"},
		{"variable with a superclass", "Bool f[Ord<a>](a x, a y)", "x.eq(y)", "Eq.eq(x, y)"},
		{"container that varies", "Int f[Foldable<g>](g<Int> xs)", "xs.fold(0, (sum, x) -> sum + x)", "Foldable.fold(xs, 0, (sum, x) -> sum + x)"},
		{"effects", "Array<User> f[Store, Fail<String>](Array<User> users)", "users.map((user) -> user.kept())", "Functor.map(users, (user) -> kept(user))"},
		{"function and method beside the type", "Int f(Item item)", "item.doubled().price()", "Priced.price(Shop.doubled(item))"},
		{"chain", "Array<String> f(Array<User> users)",
			"users.filter((user) -> user.age > 1).map((user) -> user.name.trim())",
			"Functor.map(Array.filter(users, (user) -> user.age > 1), (user) -> String.trim(user.name))"},
		{"with", "Int f(User user)", "{\n  with name = user.opened()\n  name.length()\n}", "{\n  with name = opened(user)\n  String.length(name)\n}"},
		{"derived instance", "Array<String> f(Array<(Int, Int)> xs)", "xs.map((pair) -> pair.show())", "Functor.map(xs, (pair) -> Show.show(pair))"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dot, ds := dump(c.head + " {\n  " + c.dot + "\n}")
			call, more := dump(c.head + " {\n  " + c.call + "\n}")
			if ds = append(ds, more...); len(ds) > 0 {
				t.Fatal(ds)
			}
			if dot != call {
				t.Errorf("%s\ngives\n%s\nand %s\n%s", c.dot, dot, c.call, call)
			}
		})
	}
}

// TestLongChain checks that a chain is looked at once: a step twice as often as
// the one after it would never end.
func TestLongChain(t *testing.T) {
	loadStd()
	src := "Array<Int> f(Array<Int> xs) {\n  xs" + strings.Repeat(".map((x) -> x.abs())", 300) + "\n}\n"
	m, ds := syntax.Parse("Main.kelp", []byte(src))
	_, more := Check(&Config{Module: "Main", Deps: iface.Of(copyDeps(stdIface)), Go: fakeGo()}, m)
	if ds = append(ds, more...); len(ds) > 0 {
		t.Fatal(ds)
	}
}

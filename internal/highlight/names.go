package highlight

import "slices"

// home gives, for the effects and classes of the libraries that ship with
// the compiler, the module that declares them. One file does not say whether
// an imported name is a type, an effect or a class, so these are known by
// name; TestKnownNames compares them with the libraries.
var effectHome = map[string]string{
	"Go": "Std.Prelude", "Async": "Std.Prelude", "Fail": "Std.Prelude", "State": "Std.Prelude",
	"Test": "Std.Prelude", "Bench": "Std.Prelude",
	"Clock": "Std.Time", "Log": "Std.Log", "Random": "Std.Random",
	"Calls": "Lib.Rpc.Client", "CallStreams": "Lib.Rpc.Client", "Commands": "Lib.Command", "DBus": "Lib.DBus", "Firewall": "Lib.Firewall", "Http": "Lib.Http",
	"HttpStreams": "Lib.Http", "Network": "Lib.Network", "Sqlite": "Lib.Sqlite", "WireGuard": "Lib.WireGuard",
}

var classHome = map[string][]string{
	"Eq": {"Std.Prelude"}, "Ord": {"Std.Prelude"}, "Show": {"Std.Prelude"}, "Textual": {"Std.Prelude"}, "Hash": {"Std.Prelude"},
	"Num": {"Std.Prelude"}, "Integral": {"Std.Prelude"}, "Fractional": {"Std.Prelude"}, "Bounded": {"Std.Prelude"},
	"Append": {"Std.Prelude"}, "Empty": {"Std.Prelude"}, "Functor": {"Std.Prelude"}, "Applicative": {"Std.Prelude"},
	"Monad": {"Std.Prelude"}, "Foldable": {"Std.Prelude"}, "Traversable": {"Std.Prelude"}, "Known": {"Std.Prelude"},
	"Arbitrary": {"Std.Test"}, "Binary": {"Std.Bytes"}, "Bits": {"Std.Bits"}, "FromJson": {"Std.Json"}, "Sink": {"Std.Chan"},
	"Source": {"Std.Chan"}, "ToJson": {"Std.Json"},
	"Columns": {"Lib.Sqlite"}, "Described": {"Lib.Flags", "Lib.Protobuf"}, "Details": {"Lib.Flags"},
	"FromFlag": {"Lib.Flags"}, "Insertable": {"Lib.Sqlite"}, "Interface": {"Lib.DBus"},
	"IsColumn": {"Lib.Sqlite"}, "KeyOnBus": {"Lib.DBus"}, "Keyed": {"Lib.Sqlite"}, "LikeItsText": {"Lib.Sqlite"},
	"Message": {"Lib.Http", "Lib.Protobuf"}, "MethodOrSignal": {"Lib.DBus"},
	"Number": {"Lib.Sqlite"}, "OnBus": {"Lib.DBus"}, "OneField": {"Lib.Sqlite"}, "OneRowEach": {"Lib.Sqlite"},
	"OneTable": {"Lib.Sqlite"}, "Ordered": {"Lib.Sqlite"}, "OwnHeader": {"Lib.Http"}, "OwnHeaders": {"Lib.Http"}, "Packed": {"Lib.Packed"},
	"Queried": {"Lib.Query"}, "QueryValue": {"Lib.Query"}, "Row": {"Lib.Sqlite"}, "Storable": {"Lib.Sqlite"},
	"Tables": {"Lib.Sqlite"}, "Uploaded": {"Lib.Http"}, "UploadedValue": {"Lib.Http"},
	"UsualValue": {"Lib.Flags"}, "Value": {"Lib.Protobuf"}, "Values": {"Lib.DBus"}, "Whole": {"Lib.Sqlite"},
	"WithoutFields": {"Lib.Sqlite"}, "Worded": {"Lib.Sqlite"},
}

// members lists the operations and methods of the effects and classes named
// like a module, whose functions are written the same way: Random.between is
// the effect's and Random.shuffle the module's.
var members = map[string][]string{
	"Bits":      {"and", "or", "xor", "not", "shiftLeft", "shiftRight", "countOnes"},
	"DBus":      {"ask"},
	"Empty":     {"empty"},
	"Firewall":  {"replace", "remove"},
	"Go":        {},
	"Hash":      {"hash"},
	"Http":      {"send"},
	"Log":       {"write"},
	"Network":   {"interfaces", "addWireGuard", "remove", "bringUp", "setAddresses", "setRoutes", "addRoute", "resolve"},
	"Packed":    {"width", "write", "read", "writeAll", "readAll"},
	"Random":    {"between", "fraction", "bytes"},
	"Sqlite":    {"read", "write", "begin", "commit", "rollback"},
	"Test":      {"assert", "assertEqual", "assertNotEqual"},
	"WireGuard": {"read", "change"},
}

// preludeFunctions are written without a module everywhere.
var preludeFunctions = []string{
	"expose", "fail", "finally", "force", "getOr", "lazy", "mapError", "orEnd", "orFail", "orRaise", "require", "runState", "secret",
	"toOption", "try", "unreachable", "using",
}

// names is what one file tells about its top-level and imported names.
type names struct {
	declared map[string]Kind   // Type, Effect or Class; Function or Constant
	from     map[string]string // imported names, and the module they come from
	modules  map[string]bool   // qualifiers of imported Kelp modules
	goes     map[string]bool   // qualifiers of imported Go packages
	seen     map[string]sight  // Effect or Class, from how a name is used
	called   map[string]bool   // names that nothing binds and that are called somewhere
}

// sight is what one use of a name says, and how surely.
type sight struct {
	kind Kind
	sure int
}

const (
	oneVariable = iota + 1 // Name<a>, or Name<Each<f, a>>, among a function's requirements: a class, by its look
	otherwise              // any other name there: an effect
	certain                // a place where only the one can stand
)

func (n *names) see(name string, k Kind, sure int) {
	if n.seen[name].sure < sure {
		n.seen[name] = sight{k, sure}
	}
}

// of says what an upper-case name that stands for a type, an effect or a
// class is, or Plain when the file does not tell and it can only be guessed.
func (n *names) of(name string) Kind {
	if k, ok := n.declared[name]; ok {
		return k
	}
	module, imported := n.from[name]
	if home, ok := effectHome[name]; ok && (!imported || module == home) {
		return Effect
	}
	if homes, ok := classHome[name]; ok && (!imported || slices.Contains(homes, module)) {
		return Class
	}
	return n.seen[name].kind
}

func (n *names) alone(name string) Kind {
	if k := n.of(name); k != Plain {
		return k
	}
	return Type
}

// qualifier is the kind of the name before a point; member is what follows
// it, or "" when that begins with a capital.
func (n *names) qualifier(name, member string) Kind {
	if n.goes[name] || member == "" {
		return Module
	}
	k := n.of(name)
	if k != Effect && k != Class {
		return Module
	}
	if ms, ok := members[name]; ok && n.declared[name] == Plain && !slices.Contains(ms, member) {
		return Module
	}
	if _, imported := n.from[name]; n.modules[name] && !imported && n.declared[name] == Plain && members[name] == nil {
		return Module
	}
	return k
}

// bare is the kind of a lower-case name that is bound nowhere around it, or
// Plain when the file does not say where it comes from.
func (n *names) bare(name string) Kind {
	if k, ok := n.declared[name]; ok {
		return k
	}
	if slices.Contains(preludeFunctions, name) {
		return Function
	}
	return Plain
}

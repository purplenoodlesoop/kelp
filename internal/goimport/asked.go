package goimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"sync"

	"kelp/internal/types"
)

// Asked is the Importer that one module is checked with. It keeps every
// question and a digest of the answer. The check of a module whose source and
// dependencies are the same runs the same when Go answers the same, so its
// result holds as long as the answers do (Answers.Hold). What a module
// depends on is thereby known from what it asked and not guessed from its
// imports: a verdict on a method, for one, is asked for without any import.
type Asked struct {
	importer func() Importer

	mu      sync.Mutex
	answers Answers
}

// Answers are questions with the digests of their answers.
type Answers struct {
	Digests map[string]string `json:"digests,omitempty"`
	// Unwritten is set when a question could not be written down, so that
	// nobody can ask it again.
	Unwritten bool `json:"unwritten,omitempty"`
}

// question is one call of an Importer.
type question struct {
	Ask    string        `json:"ask"`
	Path   string        `json:"path,omitempty"`
	Name   string        `json:"name,omitempty"`
	Type   *types.GoType `json:"type,omitempty"`
	Target *types.GoType `json:"target,omitempty"`
	ToKelp bool          `json:"toKelp,omitempty"`
}

// NewAsked returns a recorder in front of what importer returns, which is called
// at the first question. It records what depends on Go packages.
func NewAsked(importer func() Importer) *Asked { return &Asked{importer: importer} }

// Answers returns what was asked so far.
func (a *Asked) Answers() Answers {
	if a == nil {
		return Answers{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return Answers{Digests: maps.Clone(a.answers.Digests), Unwritten: a.answers.Unwritten}
}

// Add adds the questions of b.
func (a *Answers) Add(b Answers) {
	if a.Digests == nil && len(b.Digests) > 0 {
		a.Digests = map[string]string{}
	}
	maps.Copy(a.Digests, b.Digests)
	a.Unwritten = a.Unwritten || b.Unwritten
}

// Digest identifies the answers; it is "" when nothing was asked.
func (a Answers) Digest() string {
	if a.None() {
		return ""
	}
	var h hasher
	h.add(strconv.FormatBool(a.Unwritten))
	for _, text := range slices.Sorted(maps.Keys(a.Digests)) {
		h.add(text, a.Digests[text])
	}
	return h.sum()
}

// None reports whether nothing was asked.
func (a Answers) None() bool { return len(a.Digests) == 0 && !a.Unwritten }

// Hold reports whether imp gives every answer again.
func (a Answers) Hold(imp Importer) bool {
	if a.Unwritten {
		return false
	}
	for text, digest := range a.Digests {
		var q question
		if json.Unmarshal([]byte(text), &q) != nil || digestOf(q.answer(imp)...) != digest {
			return false
		}
	}
	return true
}

// answer asks imp. A question that this compiler does not know has no answer,
// and nothing recorded has the digest of that.
func (q question) answer(imp Importer) []any {
	t := func(t *types.GoType) types.GoType {
		if t == nil {
			return types.GoType{}
		}
		return *t
	}
	switch q.Ask {
	case "package":
		p, err := imp.Package(q.Path)
		return []any{p, err}
	case "member":
		o, err := imp.Member(q.Path, q.Name)
		return []any{o, err}
	case "selector":
		o, err := imp.Selector(t(q.Type), q.Name)
		return []any{o, err}
	case "selectors":
		return []any{imp.ListSelectors(t(q.Type))}
	case "assignable":
		return []any{imp.AssignableTo(t(q.Type), t(q.Target))}
	case "number":
		return []any{imp.Number(t(q.Type))}
	case "underlying":
		u, noCopy := imp.Underlying(t(q.Type))
		return []any{u, noCopy}
	case "plan":
		p, err := imp.Plan(t(q.Type), q.ToKelp)
		return []any{p, err}
	case "interface":
		return []any{imp.IsInterface(t(q.Type))}
	}
	return nil
}

// ofForm reports whether the answer lies in the form of the type that q is about,
// so that no Go package has a say in it. Kelp's own channels are Go types too,
// and a module that uses them does not depend on Go for that.
func (q question) ofForm() bool {
	if q.Type == nil || q.Type.Kind == types.GoNamedType && q.Type.Pkg != "" {
		return false
	}
	switch q.Ask {
	case "interface", "underlying", "number":
		return true
	case "selector", "selectors":
		return q.Type.Kind == types.GoChanType // which has no members
	}
	return false
}

func (a *Asked) ask(q question) []any {
	answer := q.answer(a.importer())
	if q.ofForm() {
		return answer
	}
	written := true
	for _, t := range []*types.GoType{q.Type, q.Target} {
		if t != nil {
			t.Map(func(x types.GoType) (types.GoType, bool) {
				written = written && x.Kind != types.GoKelpType
				return x, false
			})
		}
	}
	text, err := json.Marshal(q)
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case !written || err != nil:
		a.answers.Unwritten = true
	case a.answers.Digests[string(text)] == "":
		if a.answers.Digests == nil {
			a.answers.Digests = map[string]string{}
		}
		a.answers.Digests[string(text)] = digestOf(answer...)
	}
	return answer
}

func as[A any](x any) A {
	v, _ := x.(A)
	return v
}

// Load implements Importer. It is not a question: it says nothing about Go.
func (a *Asked) Load(paths []string) map[string]error { return a.importer().Load(paths) }

// Package implements Importer.
func (a *Asked) Package(path string) (*Package, error) {
	r := a.ask(question{Ask: "package", Path: path})
	return as[*Package](r[0]), as[error](r[1])
}

// Member implements Importer.
func (a *Asked) Member(pkgPath, name string) (*types.GoObject, error) {
	r := a.ask(question{Ask: "member", Path: pkgPath, Name: name})
	return as[*types.GoObject](r[0]), as[error](r[1])
}

// Selector implements Importer.
func (a *Asked) Selector(recv types.GoType, name string) (*types.GoObject, error) {
	r := a.ask(question{Ask: "selector", Type: &recv, Name: name})
	return as[*types.GoObject](r[0]), as[error](r[1])
}

// ListSelectors implements Importer.
func (a *Asked) ListSelectors(recv types.GoType) []*types.GoObject {
	return as[[]*types.GoObject](a.ask(question{Ask: "selectors", Type: &recv})[0])
}

// AssignableTo implements Importer.
func (a *Asked) AssignableTo(value, target types.GoType) bool {
	return as[bool](a.ask(question{Ask: "assignable", Type: &value, Target: &target})[0])
}

// Number implements Importer.
func (a *Asked) Number(t types.GoType) string {
	return as[string](a.ask(question{Ask: "number", Type: &t})[0])
}

// Underlying implements Importer.
func (a *Asked) Underlying(t types.GoType) (types.GoType, bool) {
	r := a.ask(question{Ask: "underlying", Type: &t})
	return as[types.GoType](r[0]), as[bool](r[1])
}

// Plan implements Importer.
func (a *Asked) Plan(t types.GoType, toKelp bool) (types.GoValue, error) {
	r := a.ask(question{Ask: "plan", Type: &t, ToKelp: toKelp})
	return as[types.GoValue](r[0]), as[error](r[1])
}

// IsInterface implements Importer.
func (a *Asked) IsInterface(t types.GoType) bool {
	return as[bool](a.ask(question{Ask: "interface", Type: &t})[0])
}

// digestOf is a hash of everything in an answer: of every field, so that one
// that is added later counts too.
func digestOf(answer ...any) string {
	d := digester{h: sha256.New(), vars: map[*types.Var]int{}}
	for _, x := range answer {
		d.add(reflect.ValueOf(x))
	}
	return hex.EncodeToString(d.h.Sum(nil)[:16])
}

type digester struct {
	h    hash.Hash
	vars map[*types.Var]int
}

func (d *digester) add(v reflect.Value) {
	if !v.IsValid() {
		io.WriteString(d.h, "nil;")
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			io.WriteString(d.h, "nil;")
			return
		}
		d.add(v.Elem())
	case reflect.Pointer:
		fmt.Fprintf(d.h, "%s*", v.Type())
		if v.IsNil() {
			io.WriteString(d.h, "nil;")
			return
		}
		switch x := v.Interface().(type) {
		case *types.Var:
			// A variable is what it is by identity, and its number differs from
			// run to run. So it counts as the first, the second and so on.
			n, ok := d.vars[x]
			if !ok {
				n = len(d.vars)
				d.vars[x] = n
			}
			fmt.Fprintf(d.h, "%d %q %v;", n, x.Name, x.Kind)
			return
		case *types.Meta:
			d.add(reflect.ValueOf(x.Ref))
			return
		}
		d.add(v.Elem())
	case reflect.Struct:
		fmt.Fprintf(d.h, "%s{", v.Type())
		for i := range v.NumField() {
			d.add(v.Field(i))
		}
		io.WriteString(d.h, "}")
	case reflect.Slice, reflect.Array:
		fmt.Fprintf(d.h, "%d[", v.Len())
		for i := range v.Len() {
			d.add(v.Index(i))
		}
		io.WriteString(d.h, "]")
	case reflect.String:
		fmt.Fprintf(d.h, "%q;", v.String())
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		fmt.Fprintf(d.h, "%v;", v)
	default:
		panic("goimport: an answer holds a " + v.Type().String())
	}
}

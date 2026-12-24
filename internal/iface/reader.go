package iface

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"

	"kelp/internal/types"
)

// What a module is checked against is read through a Reader, which remembers
// every question and what the answer was. The checker is deterministic, so a
// module whose questions still have the same answers would be checked with the
// same result, and need not be: the build cache relies on this (Unchanged).
//
// The questions are small, a name of a module or an instance, so that a module
// is checked again only when something changed that it asked for. An answer that
// there is no such thing counts like any other.

// Index is an interface with its declarations found by name.
type Index struct {
	*Interface
	types     map[string]*Decl
	values    map[string]*Decl
	instances map[types.InstanceID]*types.InstanceInfo
	// foreign are the instances that lie neither with their class nor with
	// their type. Only Go types have them, which no module declares.
	foreign []*types.InstanceInfo

	mu     sync.Mutex
	hashes map[any]string
}

// Decl is a declaration of an interface: one of its fields is set, or Data and
// Ctor for a variant.
type Decl struct {
	Module string
	Alias  *types.AliasInfo
	Data   *types.DataInfo
	Ctor   *types.CtorInfo
	Effect *types.EffectInfo
	Class  *types.ClassInfo
	Value  *Value
	each   onceBool // HasEach
}

// NewIndex indexes an interface, which must not change afterwards.
func NewIndex(i *Interface) *Index {
	x := &Index{Interface: i, types: map[string]*Decl{}, values: map[string]*Decl{},
		instances: map[types.InstanceID]*types.InstanceInfo{}, hashes: map[any]string{}}
	for _, a := range i.Aliases {
		x.types[a.Name.Name] = &Decl{Module: i.Module, Alias: a}
	}
	for _, d := range i.Data {
		x.types[d.Name.Name] = &Decl{Module: i.Module, Data: d}
		if !Hidden(d.Name.Name) {
			for _, c := range d.Ctors {
				x.values[c.Name] = &Decl{Module: i.Module, Data: d, Ctor: c}
			}
		}
	}
	for _, e := range i.Effects {
		x.types[e.Name.Name] = &Decl{Module: i.Module, Effect: e}
	}
	for _, c := range i.Classes {
		x.types[c.Name.Name] = &Decl{Module: i.Module, Class: c}
	}
	for _, v := range i.Values {
		x.values[v.Name] = &Decl{Module: i.Module, Value: v}
	}
	for _, in := range i.Instances {
		x.instances[in.ID] = in
		if IsForeign(in) {
			x.foreign = append(x.foreign, in)
		}
	}
	return x
}

// IsForeign reports whether an instance lies neither with its class nor with its
// type.
func IsForeign(in *types.InstanceInfo) bool {
	return in.Module != in.ID.Class.Module && in.Module != in.ID.Head.Module
}

// Foreign lists the instances that lie neither with their class nor with their
// type.
func (x *Index) Foreign() []*types.InstanceInfo { return x.foreign }

// memo returns the hash of a part of the interface, which make serializes.
func (x *Index) memo(key any, make func(*encoder) any) string {
	x.mu.Lock()
	defer x.mu.Unlock()
	h, ok := x.hashes[key]
	if !ok {
		e := &encoder{}
		data, err := json.Marshal(make(e))
		if err != nil || e.err != nil {
			// Not serializable, so never the same as anything recorded.
			h = "?"
		} else {
			h = hash(data)
		}
		x.hashes[key] = h
	}
	return h
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(sum[:18])
}

func (x *Index) hashDecl(d *Decl) string {
	switch {
	case d == nil:
		return absent
	case d.Alias != nil:
		return "a" + x.memo(d.Alias, func(e *encoder) any { return e.alias(d.Alias) })
	case d.Data != nil:
		return "d" + x.memo(d.Data, func(e *encoder) any { return e.data(d.Data) })
	case d.Effect != nil:
		return "e" + x.memo(d.Effect, func(e *encoder) any { return e.effect(d.Effect) })
	case d.Class != nil:
		return "c" + x.memo(d.Class, func(e *encoder) any { return e.class(d.Class) })
	}
	return "v" + x.memo(d.Value, func(e *encoder) any { return e.value(d.Value) })
}

func (x *Index) hashInstance(in *types.InstanceInfo) string {
	if in == nil {
		return absent
	}
	return x.memo(in, func(e *encoder) any { return e.instance(in) })
}

func (x *Index) hashAll() string {
	return x.memo(nil, func(e *encoder) any {
		data, err := Marshal(x.Interface)
		e.err = err
		return string(data)
	})
}

const absent = "-"

// Source gives the interfaces that a module is checked against.
type Source interface {
	// Index returns the interface of a module, or nil.
	Index(module string) *Index
	// Foreign returns the foreign instances (Index.Foreign) of the modules
	// that the module depends on, directly or not, in a fixed order.
	Foreign() []*types.InstanceInfo
}

// Reader answers questions about the modules of a Source and remembers them.
type Reader struct {
	src   Source
	mu    sync.Mutex
	reads map[string]string
}

func NewReader(src Source) *Reader { return &Reader{src: src, reads: map[string]string{}} }

// Of returns a Reader of a fixed set of interfaces, by module path.
func Of(deps map[string]*Interface) *Reader {
	s := fixed{}
	for m, i := range deps {
		if i != nil {
			s[m] = NewIndex(i)
		}
	}
	return NewReader(s)
}

type fixed map[string]*Index

func (s fixed) Index(m string) *Index { return s[m] }

func (s fixed) Foreign() []*types.InstanceInfo {
	var out []*types.InstanceInfo
	for _, m := range slices.Sorted(maps.Keys(s)) {
		out = append(out, s[m].foreign...)
	}
	return out
}

// The kinds of question. A question is written as its kind and its arguments,
// separated by tabs.
const (
	askName     = "name"     // module, name: what the module makes visible under it
	askType     = "type"     // module, name: the type, effect or class it declares, private or not
	askInstance = "instance" // class module, class, type module, type
	askForeign  = "foreign"  // the instances of Source.Foreign
	askMethod   = "method"   // module, name: the visible classes that have a method of that name
	askModule   = "module"   // module: everything in its interface
)

// isShipped tells the modules whose interface changes with the compiler only.
// One question about the whole of one stands for all about its names.
func isShipped(module string) bool { return strings.HasPrefix(module, "Std.") }

func (r *Reader) note(kind string, args ...string) {
	if kind == askName || kind == askType {
		if isShipped(args[0]) {
			kind, args = askModule, args[:1]
		}
	}
	if kind == askInstance && isShipped(args[0]) && isShipped(args[2]) {
		r.note(askModule, args[0])
		r.note(askModule, args[2])
		return
	}
	q := kind + "\t" + strings.Join(args, "\t")
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.reads[q]; !ok {
		r.reads[q] = answer(r.src, q)
	}
}

// Reads returns the questions asked so far with hashes of the answers.
func (r *Reader) Reads() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.reads)
}

// Unchanged reports whether every question that was asked has the same answer
// now.
func Unchanged(src Source, reads map[string]string) bool {
	for q, a := range reads {
		if strings.Contains(a, "?") || answer(src, q) != a {
			return false
		}
	}
	return true
}

// Asked returns the modules that questions are about.
func Asked(reads map[string]string) map[string]bool {
	out := map[string]bool{}
	for q := range reads {
		switch f := strings.Split(q, "\t"); {
		case f[0] == askInstance && len(f) == 5:
			out[f[1]], out[f[3]] = true, true
		case len(f) > 1:
			out[f[1]] = true
		}
	}
	return out
}

func answer(src Source, question string) string {
	f := strings.Split(question, "\t")
	switch {
	case f[0] == askName && len(f) == 3:
		if src.Index(f[1]) == nil {
			return "none"
		}
		t, v := visible(src, f[1], f[2])
		return hashIn(src, t) + hashIn(src, v)
	case f[0] == askType && len(f) == 3:
		x := src.Index(f[1])
		if x == nil {
			return absent
		}
		return x.hashDecl(x.types[f[2]])
	case f[0] == askMethod && len(f) == 3:
		all := absent
		for _, cl := range methods(src, f[1], f[2]) {
			all += " " + cl.Name.Name + ":" + src.Index(f[1]).hashDecl(src.Index(f[1]).types[cl.Name.Name])
		}
		return all
	case f[0] == askInstance && len(f) == 5:
		x, in := instance(src, types.InstanceID{Class: types.QName{Module: f[1], Name: f[2]}, Head: types.QName{Module: f[3], Name: f[4]}})
		if in == nil {
			return absent
		}
		return x.hashInstance(in)
	case f[0] == askForeign:
		var all []string
		for _, in := range src.Foreign() {
			x := src.Index(in.Module)
			if x == nil {
				return "?"
			}
			all = append(all, x.hashInstance(in))
		}
		return hash([]byte(strings.Join(all, " ")))
	case f[0] == askModule && len(f) == 2:
		x := src.Index(f[1])
		if x == nil {
			return absent
		}
		return x.hashAll()
	}
	return "?" // written by another version
}

func hashIn(src Source, d *Decl) string {
	if d == nil {
		return absent
	}
	h := src.Index(d.Module).hashDecl(d)
	if d.Ctor != nil {
		h += "/" + d.Ctor.Name
	}
	return d.Module + ":" + h
}

// visible finds a name that a module declares or re-exports: as a type, effect
// or class, and as a function, constant or variant.
func visible(src Source, module, name string) (typ, value *Decl) {
	x := src.Index(module)
	if x == nil {
		return nil, nil
	}
	if !Hidden(name) {
		typ = x.types[name]
	}
	value = x.values[name]
	for _, re := range x.Reexports {
		o := src.Index(re.Module)
		if o == nil {
			continue
		}
		t := o.types[re.Name]
		if t == nil {
			if v := o.values[re.Name]; re.Name == name && v != nil && v.Value != nil {
				value = v
			}
			continue
		}
		if re.Name == name {
			typ = t
		}
		// A type comes with its variants.
		if v := o.values[name]; v != nil && v.Data != nil && v.Data == t.Data {
			value = v
		}
	}
	return typ, value
}

func instance(src Source, id types.InstanceID) (*Index, *types.InstanceInfo) {
	for _, m := range []string{id.Class.Module, id.Head.Module} {
		if x := src.Index(m); x != nil {
			if in := x.instances[id]; in != nil {
				return x, in
			}
		}
	}
	for _, in := range src.Foreign() {
		if in.ID == id {
			return src.Index(in.Module), in
		}
	}
	return nil, nil
}

// Has reports whether there is a module.
func (r *Reader) Has(module string) bool {
	r.note(askName, module, "")
	return r.src.Index(module) != nil
}

// Visible finds a name that a module declares or re-exports: as a type, effect
// or class, and as a function, constant or variant.
func (r *Reader) Visible(module, name string) (typ, value *Decl) {
	r.note(askName, module, name)
	if x := r.src.Index(module); x != nil && isShipped(module) {
		for _, re := range x.Reexports {
			r.note(askModule, re.Module)
		}
	}
	return visible(r.src, module, name)
}

// Type finds the declaration of a type, effect or class, private or not.
func (r *Reader) Type(q types.QName) *Decl {
	x := r.src.Index(q.Module)
	r.note(askType, q.Module, q.Name)
	if x == nil {
		return nil
	}
	return x.types[q.Name]
}

// Instance finds an instance.
func (r *Reader) Instance(id types.InstanceID) *types.InstanceInfo {
	r.note(askInstance, id.Class.Module, id.Class.Name, id.Head.Module, id.Head.Name)
	_, in := instance(r.src, id)
	return in
}

// Foreign returns the instances of Go types that lie neither with their class
// nor, since no module declares it, with their type.
func (r *Reader) Foreign() []*types.InstanceInfo {
	r.note(askForeign)
	return r.src.Foreign()
}

// Module returns the whole interface of a module, or nil. Any change to it
// changes the answer.
func (r *Reader) Module(module string) *Interface {
	r.note(askModule, module)
	if x := r.src.Index(module); x != nil {
		return x.Interface
	}
	return nil
}

// Methods returns the visible classes that a module declares that have a method of
// this name.
func (r *Reader) Methods(module, name string) []*types.ClassInfo {
	if isShipped(module) {
		r.note(askModule, module)
	} else {
		r.note(askMethod, module, name)
	}
	return methods(r.src, module, name)
}

func methods(src Source, module, name string) []*types.ClassInfo {
	x := src.Index(module)
	if x == nil {
		return nil
	}
	var out []*types.ClassInfo
	for _, cl := range x.Classes {
		if !Hidden(cl.Name.Name) && slices.ContainsFunc(cl.Methods, func(m *types.MethodInfo) bool { return m.Name == name }) {
			out = append(out, cl)
		}
	}
	return out
}

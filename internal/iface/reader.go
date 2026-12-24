package iface

import (
	"maps"
	"slices"
	"sync"

	"kelp/internal/types"
)

// What a module is checked against is read through a Reader, which remembers the
// modules that it was asked about. So a step of Nix that was given too few of them
// can say so (driver, lacking).

// Index is an interface with its declarations found by name.
type Index struct {
	*Interface
	types     map[string]*Decl
	values    map[string]*Decl
	instances map[types.InstanceID]*types.InstanceInfo
	// foreign are the instances that lie neither with their class nor with
	// their type. Only Go types have them, which no module declares.
	foreign []*types.InstanceInfo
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
		instances: map[types.InstanceID]*types.InstanceInfo{}}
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

// Source gives the interfaces that a module is checked against.
type Source interface {
	// Index returns the interface of a module, or nil.
	Index(module string) *Index
	// Foreign returns the foreign instances (Index.Foreign) of the modules
	// that the module depends on, directly or not, in a fixed order.
	Foreign() []*types.InstanceInfo
}

// Reader answers questions about the modules of a Source and remembers which.
type Reader struct {
	src   Source
	mu    sync.Mutex
	asked map[string]bool
}

func NewReader(src Source) *Reader { return &Reader{src: src, asked: map[string]bool{}} }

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

func (r *Reader) note(modules ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range modules {
		r.asked[m] = true
	}
}

// Asked returns the modules that were asked about, sorted. One that the Source
// does not have counts too.
func (r *Reader) Asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Sorted(maps.Keys(r.asked))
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
	r.note(module)
	return r.src.Index(module) != nil
}

// Visible finds a name that a module declares or re-exports: as a type, effect
// or class, and as a function, constant or variant.
func (r *Reader) Visible(module, name string) (typ, value *Decl) {
	r.note(module)
	if x := r.src.Index(module); x != nil {
		for _, re := range x.Reexports {
			if re.Name == name {
				r.note(re.Module)
			}
		}
	}
	return visible(r.src, module, name)
}

// Type finds the declaration of a type, effect or class, private or not.
func (r *Reader) Type(q types.QName) *Decl {
	x := r.src.Index(q.Module)
	r.note(q.Module)
	if x == nil {
		return nil
	}
	return x.types[q.Name]
}

// Instance finds an instance.
func (r *Reader) Instance(id types.InstanceID) *types.InstanceInfo {
	r.note(id.Class.Module, id.Head.Module)
	_, in := instance(r.src, id)
	return in
}

// Foreign returns the instances of Go types that lie neither with their class
// nor, since no module declares it, with their type.
func (r *Reader) Foreign() []*types.InstanceInfo {
	return r.src.Foreign()
}

// Module returns the whole interface of a module, or nil.
func (r *Reader) Module(module string) *Interface {
	r.note(module)
	if x := r.src.Index(module); x != nil {
		return x.Interface
	}
	return nil
}

// Methods returns the visible classes that a module declares that have a method of
// this name.
func (r *Reader) Methods(module, name string) []*types.ClassInfo {
	r.note(module)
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

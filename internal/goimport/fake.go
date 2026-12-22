package goimport

import (
	"fmt"
	"sort"
	"strings"

	"kelp/internal/types"
)

// Fake is an Importer backed by fixed tables, for tests of the checker and
// the driver that must not run the go command. It is safe for concurrent
// use as long as its maps are not modified after first use.
//
// Build its objects with FuncObject, MethodObject, VarObject, ConstObject,
// FieldObject and TypeObject (or a Planner, to describe named types that
// are nil-able or func types): they are what the real importer returns for
// the same Go declarations (TestFakeAgreesWithReal checks this). Like the
// real importer, Fake answers error.Error without a table entry.
type Fake struct {
	// Packages maps import paths to package names.
	Packages map[string]string
	// Members maps "path.Name" to the member.
	Members map[string]*types.GoObject
	// Selectors maps recv.String() + "." + name to the field or method.
	Selectors map[string]*types.GoObject
	// Assignable lists extra (value, target) pairs, by GoType.String(), that
	// are assignable besides identical types and targets of type any.
	Assignable map[[2]string]bool
	// Numbers maps "path.Name" of named number types to their underlying basic
	// type.
	Numbers map[string]string
	// Interfaces names, as "path.Name", the types that are interfaces.
	Interfaces map[string]bool
	// Types describes named types, by GoType.String().
	Types map[string]FakeType
}

// FakeType is what a Fake knows about a named type.
type FakeType struct {
	Under  types.GoType
	NoCopy bool
}

// Underlying implements Importer.
func (f *Fake) Underlying(t types.GoType) (types.GoType, bool) {
	if d, ok := f.Types[t.String()]; ok {
		return d.Under, d.NoCopy
	}
	return t, false
}

// Plan implements Importer.
func (f *Fake) Plan(t types.GoType, toKelp bool) (types.GoValue, error) {
	p := Planner{Named: func(t types.GoType) *types.GoType {
		if d, ok := f.Types[t.String()]; ok {
			return &d.Under
		}
		return nil
	}}
	return p.Plan(t, toKelp)
}

var _ Importer = (*Fake)(nil)

// Load implements Importer.
func (f *Fake) Load(paths []string) map[string]error {
	errs := map[string]error{}
	for _, p := range paths {
		if _, err := f.Package(p); err != nil {
			errs[p] = err
		}
	}
	return errs
}

// Package implements Importer.
func (f *Fake) Package(path string) (*Package, error) {
	name, ok := f.Packages[path]
	if !ok {
		return nil, &Error{Code: CodePackageNotFound, Message: fmt.Sprintf("cannot find Go package %q", path)}
	}
	return &Package{Path: path, Name: name}, nil
}

// Member implements Importer.
func (f *Fake) Member(pkgPath, name string) (*types.GoObject, error) {
	if _, err := f.Package(pkgPath); err != nil {
		return nil, err
	}
	if o, ok := f.Members[pkgPath+"."+name]; ok {
		return o, nil
	}
	return nil, &Error{Code: CodeUnknownMember, Message: fmt.Sprintf("Go package %q has no exported member %s", pkgPath, name)}
}

// Selector implements Importer.
func (f *Fake) Selector(recv types.GoType, name string) (*types.GoObject, error) {
	if o, ok := f.Selectors[recv.String()+"."+name]; ok {
		return o, nil
	}
	if IsError(recv) && name == "Error" {
		return zeroPlanner.Method(recv, "", "Error", errorSig), nil
	}
	return nil, &Error{Code: CodeUnknownSelector, Message: fmt.Sprintf("Go type %s has no field or method %s", recv.String(), name)}
}

// AssignableTo implements Importer: identical types, any targets, and the
// Assignable table.
func (f *Fake) AssignableTo(value, target types.GoType) bool {
	v, t := value.String(), target.String()
	return v == t || target.Kind == types.GoAnyType || f.Assignable[[2]string{v, t}]
}

// Number implements Importer.
func (f *Fake) Number(t types.GoType) string {
	if t.Kind != types.GoNamedType {
		return ""
	}
	return f.Numbers[t.Pkg+"."+t.Name]
}

// IsInterface implements Importer.
func (f *Fake) IsInterface(t types.GoType) bool {
	return t.Kind == types.GoAnyType || IsError(t) || t.Kind == types.GoNamedType && f.Interfaces[t.Pkg+"."+t.Name]
}

// ListMembers implements Lister.
func (f *Fake) ListMembers(pkgPath string) ([]*types.GoObject, error) {
	if _, err := f.Package(pkgPath); err != nil {
		return nil, err
	}
	var names []string
	for k := range f.Members {
		if name, ok := strings.CutPrefix(k, pkgPath+"."); ok && !strings.Contains(name, ".") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	out := make([]*types.GoObject, len(names))
	for i, n := range names {
		out[i] = f.Members[pkgPath+"."+n]
	}
	return out, nil
}

// ListSelectors implements Lister.
func (f *Fake) ListSelectors(recv types.GoType) []*types.GoObject {
	prefix := recv.String() + "."
	var names []string
	for k := range f.Selectors {
		if name, ok := strings.CutPrefix(k, prefix); ok && !strings.Contains(name, ".") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	out := make([]*types.GoObject, len(names))
	for i, n := range names {
		out[i] = f.Selectors[prefix+n]
	}
	return out
}

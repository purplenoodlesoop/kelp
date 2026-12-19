package goimport

import (
	"fmt"

	"line/internal/types"
)

// Fake is an Importer backed by fixed tables, for tests of the checker and
// the driver that must not run the go command. It is safe for concurrent
// use as long as its maps are not modified after first use.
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
	return nil, &Error{Code: CodeUnknownSelector, Message: fmt.Sprintf("Go type %s has no field or method %s", recv.String(), name)}
}

// AssignableTo implements Importer.
func (f *Fake) AssignableTo(value, target types.GoType) bool {
	v, t := value.String(), target.String()
	return v == t || target.Kind == types.GoAnyType || f.Assignable[[2]string{v, t}]
}

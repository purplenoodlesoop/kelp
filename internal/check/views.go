package check

import (
	"kelp/internal/core"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// Views returns what other modules need of the bodies of m to write derived
// instances out (internal/derive): the instances of its classes for the view
// types, the defaults of these classes, and the functions of m that those
// call. Named has the instances of m that this code names. It is a part of what Check returns, for a module that another step
// of the build checks, and costs little.
func Views(cfg *Config, m *syntax.Module) *core.Module {
	c := newChecker(cfg, m)
	c.declare()
	mod := &core.Module{Name: c.name, File: c.file, Fields: c.fields}
	for _, ld := range c.datas {
		mod.Data = append(mod.Data, ld.info)
	}
	for _, le := range c.effDecls {
		mod.Effects = append(mod.Effects, le.info)
	}
	done, used := map[types.QName]bool{}, map[*types.ClassInfo]bool{}
	var need func(x core.Expr)
	need = func(x core.Expr) {
		core.Walk(x, func(x core.Expr) {
			g, ok := x.(*core.Global)
			if !ok || g.Name.Module != c.name || done[g.Name] {
				return
			}
			done[g.Name] = true
			if td := c.defByName[g.Name.Name]; td != nil && td.fn != nil && !td.native {
				d := c.checkFunc(td)
				mod.Defs = append(mod.Defs, d)
				need(d.Body)
			}
		})
	}
	for _, li := range c.insts {
		if !isViewType(li.info.ID.Head) {
			continue
		}
		in := c.checkInstance(li)
		mod.Instances = append(mod.Instances, in)
		for _, mi := range in.Methods {
			need(mi.Body)
		}
		used[li.class] = true
	}
	for _, lc := range c.classes {
		cl := &core.Class{Info: lc.info, Span: lc.decl.Span()}
		if used[lc.info] {
			cl = c.checkClass(lc)
			for _, d := range cl.Defaults {
				need(d.Body)
			}
		}
		mod.Classes = append(mod.Classes, cl)
	}
	mod.Named = c.collectForeign(mod)
	return mod
}

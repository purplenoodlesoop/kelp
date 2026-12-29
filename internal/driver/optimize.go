package driver

import (
	"os"
	"slices"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/emit"
	"kelp/internal/opt"
)

// optimizer returns what makes the core that the Go code of each module is
// written from: the optimized one, made of the module and of what those below it
// publish (internal/opt). It is nil for a module that a mistake was found in, which
// is reported.
func (s *session) optimizer(todo []*unit) func(u *unit) *core.Module {
	if s.plain || s.opt.Plain || !s.ok() {
		return s.expanded // what is wrong elsewhere does not hide what is wrong here
	}
	mods := make([]*core.Module, len(todo))
	parallel(len(todo), s.par, func(i int) { mods[i] = s.expanded(todo[i]) })
	mods = slices.DeleteFunc(mods, func(m *core.Module) bool { return m == nil })
	below := s.published
	if below == nil {
		below = make([]*core.Module, len(mods))
		parallel(len(mods), s.par, func(i int) { below[i] = opt.Publish(mods[i]) })
	}
	all := append(slices.Clone(below), mods...)
	core.KnowAllFields(all)
	// KELP_VERIFY makes the optimizer check its own work; the tests set it.
	cfg := opt.Config{Large: emit.LargeTypes(all), Verify: os.Getenv("KELP_VERIFY") != "", Needed: s.needed}
	return func(u *unit) (out *core.Module) {
		m := s.expanded(u)
		if m == nil || s.ctx.Err() != nil {
			return nil
		}
		var its []*core.Module
		for _, b := range below {
			if d := s.units[b.Name]; d == nil || s.reaches(u, d) {
				its = append(its, b)
			}
		}
		cfg := cfg
		if isShipped(u.module.module) && u.ast != nil {
			// Steps that have no optimizer write derived instances out, with names of
			// this module's.
			cfg.Needed = map[string]bool{}
			if views := s.fe.Views(s.config(u, s.reader(u)), u.ast); views != nil {
				for id := range views.Named {
					cfg.Needed[core.InstanceIdent(id)] = true
				}
			}
		}
		var err error
		if d := guard("optimize", u.module.module, u.file, func() { out, err = s.fe.Optimize(m, its, cfg) }); d != nil {
			s.bug(*d)
		} else if err != nil {
			s.bug(diag.Errorf(emit.CodeInternal, diag.Span{File: u.file}, "internal compiler error in %v", err).
				WithNote("this is a bug in the compiler, not in your program"))
		}
		if out == nil {
			u.failed = true
		}
		return out
	}
}

package driver

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// Phase is the wall time of one phase of a command.
type Phase struct {
	Name     string
	Duration time.Duration
}

// Stats describes what a command did, for --timings and for tests of the
// cache.
type Stats struct {
	Phases []Phase
	// Modules is the number of modules in the graph.
	Modules int
	// Checked lists the modules checked in this run, Cached those whose
	// results came from the cache; both sorted.
	Checked, Cached []string
	// Internal is set when a compiler bug was reported.
	Internal bool
}

// phaseGo names the phases that are the go command's time rather than
// Line's own.
var phaseGo = map[string]bool{"go build": true, "run": true, "run tests": true}

// timings records phases in the order they run.
type timings struct {
	phases []Phase
	name   string
	t0     time.Time
}

func (t *timings) start(name string) { t.name, t.t0 = name, time.Now() }

func (t *timings) stop() {
	if t.name != "" {
		t.phases = append(t.phases, Phase{t.name, time.Since(t.t0)})
		t.name = ""
	}
}

// writeTimings prints the --timings report: one line per phase, the total
// split into Line's own time and the go command's, and the cache outcome.
func writeTimings(w io.Writer, st *Stats) {
	var b strings.Builder
	var lineT, goT time.Duration
	b.WriteString("timings (wall clock):\n")
	for _, p := range st.Phases {
		fmt.Fprintf(&b, "  %-10s %9s\n", p.Name, ms(p.Duration))
		if phaseGo[p.Name] {
			goT += p.Duration
		} else {
			lineT += p.Duration
		}
	}
	fmt.Fprintf(&b, "  %-10s %9s  (line %s, go %s)\n", "total", ms(lineT+goT), ms(lineT), ms(goT))
	fmt.Fprintf(&b, "modules: %d, checked %d, cached %d\n", st.Modules, len(st.Checked), len(st.Cached))
	fmt.Fprintf(&b, "checked: %s\n", strings.Join(st.Checked, " "))
	fmt.Fprintf(&b, "cached: %s\n", strings.Join(st.Cached, " "))
	io.WriteString(w, b.String())
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000) }

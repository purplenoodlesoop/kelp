package opt

import (
	"sort"
	"strconv"
	"strings"

	"kelp/internal/diag"
	"kelp/internal/types"
)

// typeKey is a text that identifies a type: equal types, and only they,
// have equal texts. Variables are written by name and ID. The external names of
// fields do not count, as in the checker.
func typeKey(t types.Type) string {
	var b strings.Builder
	writeKey(&b, t, false)
	return b.String()
}

// exactKey tells types apart by the external names of fields too, which derived
// instances depend on.
func exactKey(t types.Type) string {
	var b strings.Builder
	writeKey(&b, t, true)
	return b.String()
}

func writeKey(b *strings.Builder, t types.Type, external bool) {
	list := func(open string, ts []types.Type, end string) {
		b.WriteString(open)
		for i, t := range ts {
			if i > 0 {
				b.WriteByte(',')
			}
			writeKey(b, t, external)
		}
		b.WriteString(end)
	}
	switch t := types.Resolve(t).(type) {
	case nil:
		b.WriteString("<nil>")
	case *types.Con:
		b.WriteString(t.Name.String())
	case *types.App:
		writeKey(b, t.Fun, external)
		list("(", []types.Type{t.Arg}, ")")
	case *types.Each:
		b.WriteString("Each")
		list("(", []types.Type{t.Fun, t.Of}, ")")
	case *types.Var:
		b.WriteString("'" + t.Name + "/" + itoa(t.ID))
	case *types.Tuple:
		list("#(", t.Elems, ")")
	case *types.Record:
		b.WriteByte('{')
		for _, f := range t.Fields {
			b.WriteString(f.Label)
			if external && f.HasExternal {
				b.WriteString(" as " + strconv.Quote(f.External))
			}
			b.WriteByte(':')
			writeKey(b, f.Type, external)
			b.WriteByte(',')
		}
		b.WriteByte('}')
	case *types.Func:
		b.WriteString("fn[")
		writeKey(b, t.Effects, external)
		list("](", t.Params, ")")
		writeKey(b, t.Result, external)
	case *types.EffectRow:
		if len(t.Labels) == 0 && t.Tail != nil {
			writeKey(b, t.Tail, external) // a row that is only a variable is that variable
			return
		}
		for i, l := range t.Labels {
			if i > 0 {
				b.WriteByte(',')
			}
			writeKey(b, l, external)
		}
		if t.Tail != nil {
			b.WriteByte('|')
			writeKey(b, t.Tail, external)
		}
	default:
		fail("a type without identity: %s", types.TypeString(t))
	}
}

func typeKeys(ts []types.Type) string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = exactKey(t)
	}
	return strings.Join(out, ";")
}

// canonical brings the effect rows of a type into one order, with Go and
// Async at most once, and the fields of records too, so that equal types are
// equal trees (types.Equal looks at the order).
func canonical(t types.Type) types.Type {
	all := func(ts []types.Type) []types.Type {
		out := make([]types.Type, len(ts))
		for i, t := range ts {
			out[i] = canonical(t)
		}
		return out
	}
	switch t := types.Resolve(t).(type) {
	case nil:
		return nil
	case *types.App:
		return &types.App{Fun: canonical(t.Fun), Arg: canonical(t.Arg)}
	case *types.Each:
		return &types.Each{Fun: canonical(t.Fun), Of: canonical(t.Of), In: t.In}
	case *types.Tuple:
		return &types.Tuple{Elems: all(t.Elems)}
	case *types.Record:
		fs := make([]types.Field, len(t.Fields))
		for i, f := range t.Fields {
			fs[i] = f.WithType(canonical(f.Type))
		}
		sort.SliceStable(fs, func(i, j int) bool { return fs[i].Label < fs[j].Label })
		return &types.Record{Fields: fs}
	case *types.Func:
		return &types.Func{Params: all(t.Params), Result: canonical(t.Result), Effects: canonicalRow(t.Effects)}
	case *types.EffectRow:
		return canonicalRow(t)
	default:
		return t
	}
}

func canonicalRow(r *types.EffectRow) *types.EffectRow {
	out := &types.EffectRow{}
	for r != nil {
		for _, l := range r.Labels {
			out.Labels = append(out.Labels, canonical(l))
		}
		if r.Tail == nil {
			break
		}
		switch t := types.Resolve(r.Tail).(type) {
		case *types.EffectRow:
			r = t
			continue
		default:
			out.Tail = t
		}
		break
	}
	keys := make(map[types.Type]string, len(out.Labels))
	for _, l := range out.Labels {
		keys[l] = typeKey(l)
	}
	sort.SliceStable(out.Labels, func(i, j int) bool { return keys[out.Labels[i]] < keys[out.Labels[j]] })
	n := 0
	for i, l := range out.Labels {
		if i > 0 && keys[l] == keys[out.Labels[i-1]] {
			if h, _ := types.HeadName(l); h == types.GoEffect || h == types.AsyncEffect {
				continue
			}
		}
		out.Labels[n] = l
		n++
	}
	out.Labels = out.Labels[:n]
	return out
}

type diagSpan = diag.Span

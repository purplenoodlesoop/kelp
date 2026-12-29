package opt

// The file of what a module publishes. Everything that a pointer names is written
// once, before what names it, as its type and its fields; equal types, plans and
// places are one entry. Type variables and variables stay apart, since they are
// told apart by their pointers.

import (
	"encoding/binary"
	"fmt"
	"math"
	"reflect"

	"kelp/internal/core"
	"kelp/internal/diag"
	"kelp/internal/types"
)

// shapes are the types that an interface or a pointer in core can name, in the
// order of their numbers in the file.
var shapes = func() []reflect.Type {
	var out []reflect.Type
	for _, x := range []any{
		core.Module{}, core.Def{}, core.Class{}, core.Instance{}, core.Derived{}, core.MethodImpl{}, core.Var{}, core.DictVar{}, core.Bench{}, core.Test{},
		core.Lit{}, core.Local{}, core.Global{}, core.DictApp{}, core.Method{}, core.Call{}, core.Perform{}, core.GoCall{}, core.GoRead{}, core.GoBuild{},
		core.CaseView{}, core.CaseSwitch{}, core.CaseArm{}, core.Checkpoint{}, core.Construct{}, core.Lambda{}, core.Block{}, core.Let{}, core.Do{}, core.If{},
		core.Match{}, core.Arm{}, core.BoolOp{}, core.Tuple{}, core.Array{}, core.Record{}, core.Select{}, core.Update{}, core.Handle{}, core.Handler{}, core.Clause{},
		core.ReturnClause{}, core.Abort{}, core.Convert{}, core.Prim{}, core.Catch{}, core.Exit{},
		core.PWild{}, core.PVar{}, core.PLit{}, core.PCtor{}, core.PTuple{}, core.PRecord{}, core.PAs{}, core.POr{}, core.PArray{}, core.PGoType{},
		core.DictRef{}, core.DictInst{}, core.DictSuper{}, core.DictKnown{},
		types.BaseKind(0), types.KArrow{}, types.Con{}, types.App{}, types.Var{}, types.Func{}, types.Tuple{}, types.Record{}, types.EffectRow{}, types.Each{},
		types.Scheme{}, types.DataInfo{}, types.CtorInfo{}, types.EffectInfo{}, types.OpInfo{}, types.ClassInfo{}, types.MethodInfo{}, types.InstanceInfo{},
		types.GoType{}, types.GoSignature{}, types.GoValue{}, types.GoFunc{}, types.GoObject{}, types.Number{}, diag.Span{}, "",
	} {
		out = append(out, reflect.TypeOf(x))
	}
	return out
}()

var shapeAt = func() map[reflect.Type]int {
	out := map[reflect.Type]int{}
	for i, t := range shapes {
		out[t] = i
	}
	return out
}()

// apart are the types whose values are told apart by their pointers.
var apart = map[reflect.Type]bool{
	reflect.TypeOf(types.Var{}): true, reflect.TypeOf(core.Var{}): true, reflect.TypeOf(core.DictVar{}): true,
}

var (
	fieldsType = reflect.TypeOf((*types.Fields)(nil))
	spanType   = reflect.TypeOf(diag.Span{})
	exprType   = reflect.TypeOf((*core.Expr)(nil)).Elem()
	kmetaType  = reflect.TypeOf(types.KMeta{})
)

type encoder struct {
	strs  map[string]int
	text  []byte
	n     int
	at    map[any]int    // by pointer
	same  map[string]int // by what is written
	out   []byte
	count int
	in    string // what is being written, for messages
}

// Encode writes what Publish returned.
func Encode(m *core.Module) (data []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			err = fmt.Errorf("publishing %s: %s", m.Name, f.msg)
		}
	}()
	e := &encoder{strs: map[string]int{}, at: map[any]int{}, same: map[string]int{}}
	n := *m
	n.Named, n.Library = nil, nil
	root := e.object(reflect.ValueOf(&n).Elem(), nil)
	head := binary.AppendUvarint(nil, uint64(e.n))
	head = append(head, e.text...)
	head = binary.AppendUvarint(head, uint64(e.count))
	head = append(head, e.out...)
	return binary.AppendUvarint(head, uint64(root)), nil
}

func (e *encoder) str(b []byte, s string) []byte {
	i, ok := e.strs[s]
	if !ok {
		i = e.n
		e.strs[s] = i
		e.n++
		e.text = append(binary.AppendUvarint(e.text, uint64(len(s))), s...)
	}
	return binary.AppendUvarint(b, uint64(i))
}

// object writes v as an entry of its own and returns its number, from 1.
func (e *encoder) object(v reflect.Value, ptr any) int {
	if ptr != nil {
		if i, ok := e.at[ptr]; ok {
			if i == 0 {
				fail("%s holds itself", v.Type())
			}
			return i
		}
		e.at[ptr] = 0
	}
	shape, ok := shapeAt[v.Type()]
	if !ok {
		fail("no form for %s in %s", v.Type(), e.in)
	}
	b := e.value(binary.AppendUvarint(nil, uint64(shape)), v, true)
	one := !apart[v.Type()] && !reflect.PointerTo(v.Type()).Implements(exprType)
	if one {
		if i, ok := e.same[string(b)]; ok {
			if ptr != nil {
				e.at[ptr] = i
			}
			return i
		}
	}
	e.count++
	i := e.count
	e.out = append(e.out, b...)
	if one {
		e.same[string(b)] = i
	}
	if ptr != nil {
		e.at[ptr] = i
	}
	return i
}

func (e *encoder) value(b []byte, v reflect.Value, top bool) []byte {
	t := v.Type()
	if t == spanType && !top {
		return binary.AppendUvarint(b, uint64(e.object(v, nil)))
	}
	switch t.Kind() {
	case reflect.Bool:
		if v.Bool() {
			return append(b, 1)
		}
		return append(b, 0)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return binary.AppendVarint(b, v.Int())
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return binary.AppendUvarint(b, v.Uint())
	case reflect.Float64:
		return binary.AppendUvarint(b, math.Float64bits(v.Float()))
	case reflect.String:
		return e.str(b, v.String())
	case reflect.Slice:
		if v.IsNil() {
			return append(b, 0)
		}
		b = binary.AppendUvarint(b, uint64(v.Len()+1))
		for i := range v.Len() {
			b = e.value(b, v.Index(i), false)
		}
		return b
	case reflect.Array:
		for i := range v.Len() {
			b = e.value(b, v.Index(i), false)
		}
		return b
	case reflect.Struct:
		for i := range v.NumField() {
			if t.Field(i).IsExported() {
				b = e.value(b, v.Field(i), false)
			}
		}
		return b
	case reflect.Map:
		if v.Len() > 0 {
			fail("no form for a map in %s", t)
		}
		return b
	case reflect.Pointer:
		if t == fieldsType {
			if v.IsNil() {
				return append(b, 0)
			}
			return append(b, 1)
		}
		if v.IsNil() {
			return append(b, 0)
		}
		return binary.AppendUvarint(b, uint64(e.object(v.Elem(), v.Interface())))
	case reflect.Interface:
		if v.IsNil() {
			return append(b, 0)
		}
		e.in = t.String()
		x := v.Elem()
		if t, ok := x.Interface().(types.Type); ok {
			x = reflect.ValueOf(types.Resolve(t))
		}
		if x.Kind() == reflect.Pointer {
			switch x.Type().Elem() {
			case kmetaType:
				if ref := x.Elem().FieldByName("Ref"); !ref.IsNil() {
					return e.value(b, ref, false)
				}
				return e.value(b, reflect.ValueOf(&struct{ K types.Kind }{types.KStar}).Elem().Field(0), false)
			}
			return e.value(b, x, false)
		}
		return binary.AppendUvarint(b, uint64(e.object(x, nil)))
	}
	fail("no form for %s", t)
	return nil
}

type decoder struct {
	b    []byte
	strs []string
	objs []reflect.Value // pointers
	in   *types.Fields
}

// Decode reads what Encode wrote.
func Decode(data []byte) (m *core.Module, err error) {
	defer func() {
		if r := recover(); r != nil {
			m, err = nil, fmt.Errorf("a published module that cannot be read: %v", r)
		}
	}()
	d := &decoder{b: data, in: &types.Fields{}}
	d.strs = make([]string, d.uint())
	for i := range d.strs {
		n := d.uint()
		d.strs[i], d.b = string(d.b[:n]), d.b[n:]
	}
	d.objs = make([]reflect.Value, 1, 1+d.uint())
	for len(d.objs) < cap(d.objs) {
		p := reflect.New(shapes[d.uint()])
		d.value(p.Elem(), true)
		d.objs = append(d.objs, p)
	}
	return d.objs[d.uint()].Interface().(*core.Module), nil
}

func (d *decoder) uint() uint64 {
	x, n := binary.Uvarint(d.b)
	if n <= 0 {
		panic("it ends too early")
	}
	d.b = d.b[n:]
	return x
}

func (d *decoder) value(v reflect.Value, top bool) {
	t := v.Type()
	if t == spanType && !top {
		v.Set(d.objs[d.uint()].Elem())
		return
	}
	switch t.Kind() {
	case reflect.Bool:
		v.SetBool(d.uint() == 1)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		x, n := binary.Varint(d.b)
		d.b = d.b[n:]
		v.SetInt(x)
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		v.SetUint(d.uint())
	case reflect.Float64:
		v.SetFloat(math.Float64frombits(d.uint()))
	case reflect.String:
		v.SetString(d.strs[d.uint()])
	case reflect.Slice:
		n := int(d.uint())
		if n == 0 {
			return
		}
		v.Set(reflect.MakeSlice(t, n-1, n-1))
		for i := range n - 1 {
			d.value(v.Index(i), false)
		}
	case reflect.Array:
		for i := range v.Len() {
			d.value(v.Index(i), false)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if t.Field(i).IsExported() {
				d.value(v.Field(i), false)
			}
		}
	case reflect.Map:
	case reflect.Pointer:
		n := d.uint()
		switch {
		case n == 0:
		case t == fieldsType:
			v.Set(reflect.ValueOf(d.in))
		default:
			v.Set(d.objs[n])
		}
	case reflect.Interface:
		if n := d.uint(); n > 0 {
			x := d.objs[n]
			if x.Type().Implements(t) && x.Type().Elem().Kind() == reflect.Struct {
				v.Set(x)
			} else {
				v.Set(x.Elem())
			}
		}
	default:
		panic("a value of type " + t.String())
	}
}

// Package layout measures the candidate Go layouts of Kelp variants
// against each other, to back the layout rules of
// doc/typed-representation.md with numbers.
//
// Functions marked noinline model a call boundary that neither Kelp nor Go
// inlines (a call into another module in a development build).
package layout

// ---------------------------------------------------------------------------
// Enums: type Color { Red, Green, Blue }

// ColorInt is layout L1: a small integer.
type ColorInt uint8

const (
	Red ColorInt = iota
	Green
	Blue
)

// ColorIface is the milestone-1 layout: an interface holding zero-size
// variant structs.
type ColorIface interface{ isColor() }

type (
	RedV   struct{}
	GreenV struct{}
	BlueV  struct{}
)

func (RedV) isColor()   {}
func (GreenV) isColor() {}
func (BlueV) isColor()  {}

// ColorPtr is a pointer to a static tagged struct per variant.
type ColorPtr struct{ Tag uint8 }

var colorPtrs = [3]*ColorPtr{{0}, {1}, {2}}

//go:noinline
func mkColorInt(i int) ColorInt { return ColorInt(i % 3) }

//go:noinline
func mkColorIface(i int) ColorIface {
	switch i % 3 {
	case 0:
		return RedV{}
	case 1:
		return GreenV{}
	}
	return BlueV{}
}

//go:noinline
func mkColorPtr(i int) *ColorPtr { return colorPtrs[i%3] }

func weightInt(c ColorInt) int {
	switch c {
	case Red:
		return 1
	case Green:
		return 2
	}
	return 3
}

func weightIface(c ColorIface) int {
	switch c.(type) {
	case RedV:
		return 1
	case GreenV:
		return 2
	}
	return 3
}

func weightPtr(c *ColorPtr) int {
	switch c.Tag {
	case 0:
		return 1
	case 1:
		return 2
	}
	return 3
}

// ---------------------------------------------------------------------------
// Small non-recursive variants:
// type Shape { Circle(Float r), Rect(Float w, Float h), Empty }

// ShapeIface is the milestone-1 layout: interface plus a pointer per
// variant with fields.
type ShapeIface interface{ isShape() }

type (
	CircleV struct{ R float64 }
	RectV   struct{ W, H float64 }
	EmptyV  struct{}
)

func (*CircleV) isShape() {}
func (*RectV) isShape()   {}
func (EmptyV) isShape()   {}

// Shape is layout L3: a tagged struct holding every variant's fields,
// passed by value.
type Shape struct {
	Tag      uint8
	Circle_0 float64
	Rect_0   float64
	Rect_1   float64
}

//go:noinline
func mkShapeIface(i int) ShapeIface {
	switch i % 3 {
	case 0:
		return &CircleV{float64(i)}
	case 1:
		return &RectV{float64(i), 2}
	}
	return EmptyV{}
}

//go:noinline
func mkShape(i int) Shape {
	switch i % 3 {
	case 0:
		return Shape{Tag: 0, Circle_0: float64(i)}
	case 1:
		return Shape{Tag: 1, Rect_0: float64(i), Rect_1: 2}
	}
	return Shape{Tag: 2}
}

var emptyShape = &Shape{Tag: 2}

//go:noinline
func mkShapePtr(i int) *Shape {
	switch i % 3 {
	case 0:
		return &Shape{Tag: 0, Circle_0: float64(i)}
	case 1:
		return &Shape{Tag: 1, Rect_0: float64(i), Rect_1: 2}
	}
	return emptyShape
}

//go:noinline
func areaIface(s ShapeIface) float64 {
	switch s := s.(type) {
	case *CircleV:
		return 3 * s.R * s.R
	case *RectV:
		return s.W * s.H
	}
	return 0
}

//go:noinline
func area(s Shape) float64 {
	switch s.Tag {
	case 0:
		return 3 * s.Circle_0 * s.Circle_0
	case 1:
		return s.Rect_0 * s.Rect_1
	}
	return 0
}

//go:noinline
func areaPtr(s *Shape) float64 {
	switch s.Tag {
	case 0:
		return 3 * s.Circle_0 * s.Circle_0
	case 1:
		return s.Rect_0 * s.Rect_1
	}
	return 0
}

// ---------------------------------------------------------------------------
// Size sweep: a two-variant type whose larger variant carries P (an array
// of float64), by value or behind a pointer.

type Tagged[P any] struct {
	Tag uint8
	P   P
}

//go:noinline
func mkVal[P any](i int, p P) Tagged[P] { return Tagged[P]{Tag: uint8(i & 1), P: p} }

//go:noinline
func mkPtr[P any](i int, p P) *Tagged[P] { return &Tagged[P]{Tag: uint8(i & 1), P: p} }

//go:noinline
func useVal[P any](v Tagged[P]) int { return int(v.Tag) }

//go:noinline
func usePtr[P any](v *Tagged[P]) int { return int(v.Tag) }

// ---------------------------------------------------------------------------
// Recursive variants with one variant without fields:
// type List { Cons(Int, List), Nil }

// ListNil is layout L4 with Nil as nil and no tag.
type ListNil struct {
	Head int32
	Tail *ListNil
}

// ListTag is layout L4 with a tag and Nil as a shared static value.
type ListTag struct {
	Tag  uint8
	Head int32
	Tail *ListTag
}

var listTagNil = &ListTag{Tag: 1}

func BuildNil(n int) *ListNil {
	var l *ListNil
	for i := 0; i < n; i++ {
		l = &ListNil{int32(i), l}
	}
	return l
}

func BuildTag(n int) *ListTag {
	l := listTagNil
	for i := 0; i < n; i++ {
		l = &ListTag{0, int32(i), l}
	}
	return l
}

func SumNil(l *ListNil) int32 {
	var s int32
	for l != nil {
		s += l.Head
		l = l.Tail
	}
	return s
}

func SumTag(l *ListTag) int32 {
	var s int32
	for l.Tag == 0 {
		s += l.Head
		l = l.Tail
	}
	return s
}

// ---------------------------------------------------------------------------
// Option of a pointer-like type: Option<Go.Ptr<Acct>>.

type Acct struct{ Balance int64 }

// OptStruct is layout L3 for Option<Go.Ptr<Acct>>.
type OptStruct struct {
	Tag    uint8
	Some_0 *Acct
}

//go:noinline
func findNilable(t []*Acct, i int) *Acct {
	if i < len(t) {
		return t[i]
	}
	return nil
}

//go:noinline
func findStruct(t []*Acct, i int) OptStruct {
	if i < len(t) {
		return OptStruct{Tag: 0, Some_0: t[i]}
	}
	return OptStruct{Tag: 1}
}

//go:noinline
func findIface(t []*Acct, i int) any {
	if i < len(t) {
		return t[i]
	}
	return nil
}

// Relays: a value built once and passed down a chain of eight calls that
// do not change it, as a parameter threaded through recursive helpers is.

//go:noinline
func relayVal[P any](v Tagged[P], k int) int {
	if k == 0 {
		return int(v.Tag)
	}
	return relayVal(v, k-1)
}

//go:noinline
func relayPtr[P any](v *Tagged[P], k int) int {
	if k == 0 {
		return int(v.Tag)
	}
	return relayPtr(v, k-1)
}

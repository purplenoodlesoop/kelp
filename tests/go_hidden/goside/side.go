// Package goside has types that no other package can name.
package goside

type gear struct{ Teeth int }

type sizes [2]int32

// Box has fields of such types.
type Box struct {
	Name  string
	Gear  gear
	Sizes sizes
	Spare *gear
}

// NewBox makes a box whose gear has so many teeth.
func NewBox(teeth int) *Box {
	return &Box{Name: "box", Gear: gear{teeth}, Sizes: sizes{int32(teeth), 1}, Spare: &gear{teeth + 1}}
}

// Count is what the box holds.
func (b Box) Count() int {
	n := b.Gear.Teeth*100 + int(b.Sizes[0])
	if b.Spare != nil {
		n += b.Spare.Teeth * 10000
	}
	return n
}

// Parcel is an unnamed struct with one in it.
type Parcel = struct {
	Gear   gear
	Weight int
}

// NewParcel makes a parcel.
func NewParcel(teeth, weight int) Parcel { return Parcel{gear{teeth}, weight} }

// Weigh adds up what a parcel has.
func Weigh(p Parcel) int { return p.Gear.Teeth*100 + p.Weight }

// Wheel is another name for a type that has none here.
type Wheel = gear

// Turn counts the teeth of a wheel.
func Turn(w Wheel) int { return w.Teeth }

type level int

// Level is another name for a number that has none here.
type Level = level

// Above tells whether a level is above another.
func Above(l, other Level) bool { return l > other }

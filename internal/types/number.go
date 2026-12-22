package types

import "strconv"

// Number describes a built-in number type.
type Number struct {
	Con *Con
	// Go is the Go type of its values.
	Go string
	// Bits is the width; Signed is set for signed integers.
	Bits   int
	Signed bool
	Float  bool
	// Of is the type whose instances serve this one, for Go's int and uint,
	// which have none of their own; nil for the others.
	Of *Con
}

// Numbers are the built-in number types by name.
var Numbers = func() map[QName]*Number {
	m := map[QName]*Number{}
	for _, n := range []*Number{
		{Con: Int, Go: "int64", Bits: 64, Signed: true},
		{Con: Int8, Go: "int8", Bits: 8, Signed: true},
		{Con: Int16, Go: "int16", Bits: 16, Signed: true},
		{Con: Int32, Go: "int32", Bits: 32, Signed: true},
		{Con: UInt8, Go: "uint8", Bits: 8},
		{Con: UInt16, Go: "uint16", Bits: 16},
		{Con: UInt32, Go: "uint32", Bits: 32},
		{Con: UInt64, Go: "uint64", Bits: 64},
		{Con: Float, Go: "float64", Bits: 64, Float: true},
		{Con: Float32, Go: "float32", Bits: 32, Float: true},
		{Con: GoInt, Go: "int", Bits: 64, Signed: true, Of: Int},
		{Con: GoUInt, Go: "uint", Bits: 64, Of: UInt64},
	} {
		m[n.Con.Name] = n
	}
	return m
}()

// NumberOfGo returns the built-in number type whose values are of a basic Go
// type ("int", "float32"), or nil.
func NumberOfGo(basic string) *Number { return numbersOfGo[basic] }

var numbersOfGo = func() map[string]*Number {
	m := map[string]*Number{}
	for _, n := range Numbers {
		m[n.Go] = n
	}
	return m
}()

// Instances returns the type whose instances serve n.
func (n *Number) Instances() *Con {
	if n.Of != nil {
		return n.Of
	}
	return n.Con
}

// Fits reports whether the integer v, or -v when neg is set, is a value of n.
func (n *Number) Fits(v uint64, neg bool) bool {
	switch {
	case n.Float:
		return true
	case neg && !n.Signed:
		return v == 0
	case neg:
		return v <= 1<<(n.Bits-1)
	case n.Signed:
		return v <= 1<<(n.Bits-1)-1
	case n.Bits == 64:
		return true
	}
	return v < 1<<n.Bits
}

// Range returns the smallest and the largest value of an integer type, in
// decimal.
func (n *Number) Range() (lowest, highest string) {
	switch {
	case n.Signed && n.Bits == 64:
		return "-9223372036854775808", "9223372036854775807"
	case n.Bits == 64:
		return "0", "18446744073709551615"
	case n.Signed:
		return strconv.Itoa(-1 << (n.Bits - 1)), strconv.Itoa(1<<(n.Bits-1) - 1)
	}
	return "0", strconv.Itoa(1<<n.Bits - 1)
}

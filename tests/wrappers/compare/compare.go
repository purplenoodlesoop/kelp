// Package compare is Go's own view of the messages of proto/, for the tests of
// Lib.Protobuf.
package compare

import (
	"math"
	"math/rand/v2"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"example.org/wrappers/wire"
)

// Lib.Protobuf skips fields it does not know, and Go keeps them.
var read = proto.UnmarshalOptions{DiscardUnknown: true}

// Random returns the bytes Go writes for a message with random fields. Go
// writes the choice of a oneof after all other fields and Lib.Protobuf in its
// place, so the bytes can be compared only without.
func Random(seed int64, withChoices bool) ([]byte, error) {
	m := &wire.Everything{}
	fill(rand.New(rand.NewPCG(uint64(seed), 1)), m.ProtoReflect(), 3)
	if !withChoices {
		clearChoices(m)
	}
	return proto.MarshalOptions{Deterministic: true}.Marshal(m)
}

func clearChoices(m *wire.Everything) {
	for ; m != nil; m = m.Again {
		m.Choice, m.Single = nil, nil
	}
}

// Difference says how two messages differ, and nothing when they do not.
func Difference(a, b []byte) (string, error) {
	x, y := &wire.Everything{}, &wire.Everything{}
	if err := read.Unmarshal(a, x); err != nil {
		return "", err
	}
	if err := read.Unmarshal(b, y); err != nil {
		return "", err
	}
	if proto.Equal(x, y) {
		return "", nil
	}
	return x.String() + "\n" + y.String(), nil
}

// Accepts reports whether Go reads the bytes as a message, and what it writes
// for it.
func Accepts(b []byte) (bool, []byte) {
	m := &wire.Everything{}
	if read.Unmarshal(b, m) != nil {
		return false, nil
	}
	out, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	return err == nil, out
}

// Damaged changes some bytes of a message.
func Damaged(b []byte, seed int64) []byte {
	r := rand.New(rand.NewPCG(uint64(seed), 2))
	out := append([]byte(nil), b...)
	for range 1 + r.IntN(3) {
		switch n := len(out); {
		case n == 0:
			out = append(out, byte(r.Uint32()))
		case r.IntN(4) == 0:
			out = out[:r.IntN(n)]
		case r.IntN(4) == 0:
			out = append(out, out[r.IntN(n):]...)
		default:
			out[r.IntN(n)] = byte(r.Uint32())
		}
	}
	return out
}

func fill(r *rand.Rand, m protoreflect.Message, depth int) {
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		if r.IntN(3) != 0 || f.Message() != nil && !f.IsMap() && depth == 0 {
			continue
		}
		switch {
		case f.IsMap():
			for range r.IntN(4) {
				k := scalar(r, f.MapKey()).MapKey()
				if f.MapValue().Message() != nil {
					v := m.Mutable(f).Map().NewValue()
					if depth > 0 {
						fill(r, v.Message(), depth-1)
					}
					m.Mutable(f).Map().Set(k, v)
				} else {
					m.Mutable(f).Map().Set(k, scalar(r, f.MapValue()))
				}
			}
		case f.IsList():
			for range r.IntN(4) {
				l := m.Mutable(f).List()
				if f.Message() != nil {
					fill(r, l.AppendMutable().Message(), depth-1)
				} else {
					l.Append(scalar(r, f))
				}
			}
		case f.Message() != nil:
			fill(r, m.Mutable(f).Message(), depth-1)
		default:
			m.Set(f, scalar(r, f))
		}
	}
}

func scalar(r *rand.Rand, f protoreflect.FieldDescriptor) protoreflect.Value {
	// Small numbers, large ones and the ends of the range.
	n := r.Uint64() >> r.IntN(64)
	switch r.IntN(6) {
	case 0:
		n = 0
	case 1:
		n = math.MaxUint64
	case 2:
		n = 1 << 63
	case 3:
		n = 1 << 31
	}
	switch f.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(n%2 == 0)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(int32(n))
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(int64(n))
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(uint32(n))
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(n)
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(math.Float32frombits(uint32(n)))
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(math.Float64frombits(n))
	case protoreflect.StringKind:
		return protoreflect.ValueOfString([]string{"", "a", "é😀", "\x00"}[r.IntN(4)])
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte{byte(n), 0xff}[:r.IntN(3)])
	case protoreflect.EnumKind:
		return protoreflect.ValueOfEnum(protoreflect.EnumNumber([]int32{0, 1, 2, 10, -1, 77}[r.IntN(6)]))
	}
	panic("a kind of field that the test does not know")
}

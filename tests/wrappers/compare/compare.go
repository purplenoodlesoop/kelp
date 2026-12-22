// Package compare is Go's own view of the messages of proto/, for the tests of
// Lib.Protobuf.
package compare

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand/v2"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"example.org/wrappers/wire"
	"example.org/wrappers/wire/known"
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

// Rewritten writes a message in another form that means a message as well: its
// fields in any order, some of them twice, repeated numbers one by one, and
// fields that nobody knows in between.
func Rewritten(b []byte, seed int64) []byte {
	r := rand.New(rand.NewPCG(uint64(seed), 3))
	return rewritten(r, b, (&wire.Everything{}).ProtoReflect().Descriptor())
}

func rewritten(r *rand.Rand, b []byte, d protoreflect.MessageDescriptor) []byte {
	var fields [][]byte
	for len(b) > 0 {
		number, kind, tag := protowire.ConsumeTag(b)
		size := tag + protowire.ConsumeFieldValue(number, kind, b[tag:])
		field, value := b[:size], b[tag:size]
		b = b[size:]
		if r.IntN(8) == 0 {
			fields = append(fields, field)
		}
		switch f := d.Fields().ByNumber(number); {
		case f.IsPacked() && r.IntN(2) == 0:
			packed, _ := protowire.ConsumeBytes(value)
			kind := protowire.VarintType
			switch f.Kind() {
			case protoreflect.Fixed32Kind:
				kind = protowire.Fixed32Type
			case protoreflect.DoubleKind:
				kind = protowire.Fixed64Type
			}
			for len(packed) > 0 {
				n := protowire.ConsumeFieldValue(number, kind, packed)
				fields = append(fields, append(protowire.AppendTag(nil, number, kind), packed[:n]...))
				packed = packed[n:]
			}
		case f.Message() != nil:
			inner, _ := protowire.ConsumeBytes(value)
			fields = append(fields, protowire.AppendBytes(protowire.AppendTag(nil, number, kind), rewritten(r, inner, f.Message())))
		default:
			fields = append(fields, field)
		}
	}
	for range r.IntN(3) {
		fields = append(fields, unknown(r))
	}
	r.Shuffle(len(fields), func(i, j int) { fields[i], fields[j] = fields[j], fields[i] })
	return bytes.Join(fields, nil)
}

// unknown is a field with a number that no message of proto/ has.
func unknown(r *rand.Rand) []byte {
	number := protowire.Number(2000 + r.IntN(1000))
	switch r.IntN(5) {
	case 0:
		return protowire.AppendVarint(protowire.AppendTag(nil, number, protowire.VarintType), r.Uint64())
	case 1:
		return protowire.AppendFixed32(protowire.AppendTag(nil, number, protowire.Fixed32Type), r.Uint32())
	case 2:
		return protowire.AppendFixed64(protowire.AppendTag(nil, number, protowire.Fixed64Type), r.Uint64())
	case 3:
		return protowire.AppendGroup(protowire.AppendTag(nil, number, protowire.StartGroupType), number, unknown(r))
	}
	return protowire.AppendBytes(protowire.AppendTag(nil, number, protowire.BytesType), []byte{0xff, byte(r.Uint32())})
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

// ToJson writes a message of proto/ in JSON with Go's generated code.
func ToJson(name string, b []byte) (string, error) {
	m := message(name)
	if err := read.Unmarshal(b, m); err != nil {
		return "", err
	}
	text, err := protojson.Marshal(m)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	err = json.Compact(&out, text)
	return out.String(), err
}

// OfJson reads a message in JSON with Go's generated code, and says whether it
// is one and what its bytes are.
func OfJson(name, text string) (bool, []byte) {
	m := message(name)
	if (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal([]byte(text), m) != nil {
		return false, nil
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	return err == nil, b
}

func message(name string) proto.Message {
	if name == "Known" {
		return &known.Known{}
	}
	return &wire.Everything{}
}

// DamagedJson changes some of a text: characters, and values for others.
func DamagedJson(text string, seed int64) string {
	r := rand.New(rand.NewPCG(uint64(seed), 4))
	values := []string{"null", "1", "1.0", "1e2", "-1", "\"7\"", "\" 7\"", "\"NaN\"", "\"COLOR_RED\"", "true",
		"[]", "{}", "18446744073709551615", "\"_-8\"", "\"/+8=\"", "0.5", "\"\\ud800\""}
	for range 1 + r.IntN(3) {
		at := r.IntN(len(text))
		if r.IntN(3) == 0 {
			text = text[:at] + string(rune(32+r.IntN(95))) + text[at+1:]
			continue
		}
		colon := strings.IndexByte(text[at:], ':')
		if colon < 0 {
			continue
		}
		start := at + colon + 1
		end := strings.IndexAny(text[start:], ",}")
		if end < 0 {
			continue
		}
		text = text[:start] + values[r.IntN(len(values))] + text[start+end:]
	}
	return strings.ToValidUTF8(text, "?")
}

package compare

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"example.org/wrappers/wire/typed"
)

// RandomPeer returns the bytes Go writes for a message whose fields have what
// typed.types says of them; those that may be missing often are.
func RandomPeer(seed int64) ([]byte, error) {
	r := rand.New(rand.NewPCG(uint64(seed), 5))
	return proto.MarshalOptions{Deterministic: true}.Marshal(peer(r))
}

// RandomNetwork does so for a message that holds others.
func RandomNetwork(seed int64) ([]byte, error) {
	r := rand.New(rand.NewPCG(uint64(seed), 6))
	m := &typed.Network{ByName: map[string]*typed.Peer{}}
	for i := range r.IntN(3) {
		m.Peers = append(m.Peers, peer(r))
		m.ByName[fmt.Sprint(i)] = peer(r)
	}
	m.Ports, m.Keys = map[string]uint32{}, map[uint32][]byte{}
	for range r.IntN(3) {
		m.Ports[address(r).String()] = r.Uint32N(65536)
		m.Keys[r.Uint32()] = key(r)
	}
	switch r.IntN(3) {
	case 0:
		m.Edge = peer(r)
	case 1:
		m.Kind = &typed.Network_Peer{Peer: peer(r)}
	}
	return proto.MarshalOptions{Deterministic: true}.Marshal(m)
}

// RandomVisit does so for the message with Google's times, over all of the years 1
// to 9999 and all lengths that a Duration of Go has, which is that of Kelp.
func RandomVisit(seed int64) ([]byte, error) {
	r := rand.New(rand.NewPCG(uint64(seed), 7))
	at := func() *timestamppb.Timestamp {
		return &timestamppb.Timestamp{Seconds: r.Int64N(315537897600) - 62135596800, Nanos: part(r)}
	}
	long := func() *durationpb.Duration {
		if r.IntN(3) == 0 {
			return durationpb.New(time.Duration(r.Int64N(4e9) - 2e9))
		}
		return durationpb.New(time.Duration(r.Uint64()))
	}
	m := &typed.Visit{Start: at(), Lasting: long(), ByName: map[string]*durationpb.Duration{}}
	if r.IntN(2) == 0 {
		m.End, m.Rest, m.Raw = at(), long(), at()
	}
	for i := range r.IntN(3) {
		m.Seen = append(m.Seen, at())
		m.ByName[fmt.Sprint(i)] = long()
	}
	switch r.IntN(3) {
	case 0:
		m.Next = &typed.Visit_At{At: at()}
	case 1:
		m.Next = &typed.Visit_After{After: long()}
	}
	return proto.MarshalOptions{Deterministic: true}.Marshal(m)
}

// part is a part of a second in nanoseconds, often none or one with few digits.
func part(r *rand.Rand) int32 {
	switch r.IntN(3) {
	case 0:
		return 0
	case 1:
		return r.Int32N(1000) * 1000000
	}
	return r.Int32N(1000000000)
}

// VisitOf is a visit with that start, or that length when isLength.
func VisitOf(isLength bool, seconds int64, nanos int32) ([]byte, error) {
	m := &typed.Visit{Start: &timestamppb.Timestamp{}, Lasting: &durationpb.Duration{}}
	if isLength {
		m.Lasting = &durationpb.Duration{Seconds: seconds, Nanos: nanos}
	} else {
		m.Start = &timestamppb.Timestamp{Seconds: seconds, Nanos: nanos}
	}
	return proto.Marshal(m)
}

func address(r *rand.Rand) netip.Addr {
	if r.IntN(2) == 0 {
		return netip.AddrFrom4([4]byte{10, byte(r.Uint32()), byte(r.Uint32()), byte(r.Uint32())})
	}
	var b [16]byte
	b[0], b[15] = 0xfd, byte(1+r.IntN(255))
	return netip.AddrFrom16(b)
}

func key(r *rand.Rand) []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func peer(r *rand.Rand) *typed.Peer {
	port := func() uint32 { return 1 + r.Uint32N(65535) }
	day := time.Unix(r.Int64N(4e9), 0).UTC().Format(time.DateOnly)
	m := &typed.Peer{Address: address(r).String(), Key: key(r), Port: port(), Joined: 1 + r.Int64N(4e9), Born: &day}
	if r.IntN(2) == 0 {
		m.Endpoint = netip.AddrPortFrom(address(r), uint16(port())).String()
		m.OldKey, m.OtherPort, m.Left, m.Note = key(r), port(), uint64(1+r.Int64N(4e9)), "n"
		level := r.Uint32N(256)
		m.Level = &level
		m.Only = &typed.Peer_Prefix{Prefix: netip.PrefixFrom(address(r), 8).String()}
	}
	for range r.IntN(3) {
		m.Routes = append(m.Routes, netip.PrefixFrom(address(r), 24).String())
		m.Keys = append(m.Keys, key(r))
	}
	switch r.IntN(4) {
	case 0:
		m.Contact = &typed.Peer_Reach{Reach: address(r).String()}
	case 1:
		m.Contact = &typed.Peer_Number{Number: 0}
	case 2:
		m.Contact = &typed.Peer_SignedBy{SignedBy: key(r)}
	}
	if r.IntN(2) == 0 {
		m.Plain = &typed.Peer_Word{}
	}
	return m
}

// PeerWith is a right message but for one field: a text, bytes of that length
// or a number, which "" leaves out.
func PeerWith(field, content string) ([]byte, error) {
	m := peer(rand.New(rand.NewPCG(1, 1)))
	f := m.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(field))
	if content == "" {
		m.ProtoReflect().Clear(f)
		return proto.Marshal(m)
	}
	var n uint64
	fmt.Sscan(content, &n)
	var v protoreflect.Value
	switch f.Kind() {
	case protoreflect.StringKind:
		v = protoreflect.ValueOfString(content)
	case protoreflect.BytesKind:
		v = protoreflect.ValueOfBytes(make([]byte, n))
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		v = protoreflect.ValueOfUint32(uint32(n))
	case protoreflect.Uint64Kind:
		v = protoreflect.ValueOfUint64(n)
	case protoreflect.Int64Kind:
		v = protoreflect.ValueOfInt64(int64(n))
	}
	if f.IsList() {
		m.ProtoReflect().Mutable(f).List().Append(v)
	} else {
		m.ProtoReflect().Set(f, v)
	}
	return proto.Marshal(m)
}

// PortsWith is a network with one entry in ports.
func PortsWith(address string, port uint32) ([]byte, error) {
	return proto.Marshal(&typed.Network{Ports: map[string]uint32{address: port}})
}

// SameTyped says how two messages of typed.proto differ.
func SameTyped(message string, a, b []byte) (string, error) {
	var x, y proto.Message = &typed.Peer{}, &typed.Peer{}
	switch message {
	case "Network":
		x, y = &typed.Network{}, &typed.Network{}
	case "Visit":
		x, y = &typed.Visit{}, &typed.Visit{}
	}
	if err := proto.Unmarshal(a, x); err != nil {
		return "", err
	}
	if err := proto.Unmarshal(b, y); err != nil {
		return "", err
	}
	if proto.Equal(x, y) {
		return "", nil
	}
	return fmt.Sprint(x, "\n", y), nil
}

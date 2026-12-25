package rt

import (
	"bytes"
	"unsafe"
)

// Natives of Std.Bytes (std/Std/Bytes.kelp). A Bytes is a Kelp Array<Byte>,
// which never changes.

// N_Std_Bytes__utf8 shares the bytes of the text: neither ever changes, and the
// capacity ends with the length, as for every shared array (array.go).
func N_Std_Bytes__utf8(s string) []uint8 {
	if s == "" {
		return []uint8{}
	}
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

func N_Std_Bytes__equal(a, b []uint8) bool    { return bytes.Equal(a, b) }
func N_Std_Bytes__compare(a, b []uint8) int64 { return int64(bytes.Compare(a, b)) }

// N_Std_Bytes__hash is the hash of the string of the same bytes.
func N_Std_Bytes__hash(b []uint8, seed int64) int64 {
	return N_Std_Prelude__stringHash(string(b), seed)
}

func N_Std_Bytes__index(b, part []uint8, start int64) int64 {
	start = max(start, 0)
	if start > int64(len(b)) {
		return -1
	}
	i := bytes.Index(b[start:], part)
	if i < 0 {
		return -1
	}
	return start + int64(i)
}

func N_Std_Bytes__lastIndex(b, part []uint8) int64 { return int64(bytes.LastIndex(b, part)) }

// N_Std_Bytes__lines breaks lines as N_Std_String_lines does. The lines share the bytes.
func N_Std_Bytes__lines[A any](b []uint8, of func([]uint8) A) []A {
	out := make([]A, 0, bytes.Count(b, []byte{'\n'})+1)
	for len(b) > 0 {
		line, rest, broken := bytes.Cut(b, []byte{'\n'})
		if broken {
			line = bytes.TrimSuffix(line, []byte{'\r'})
		}
		out = append(out, of(line[:len(line):len(line)]))
		b = rest
	}
	return out
}

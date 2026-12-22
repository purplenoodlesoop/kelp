package rt

import "bytes"

// Natives of Std.Bytes (std/Std/Bytes.kelp). A Bytes is a Kelp Array<Byte>,
// which never changes.

func N_Std_Bytes__utf8(s string) []uint8 { return []byte(s) }

func N_Std_Bytes__equal(a, b []uint8) bool    { return bytes.Equal(a, b) }
func N_Std_Bytes__compare(a, b []uint8) int64 { return int64(bytes.Compare(a, b)) }

// N_Std_Bytes__hash is the hash of the string of the same bytes.
func N_Std_Bytes__hash(b []uint8, seed int64) int64 {
	return N_Std_Prelude__stringHash(string(b), seed)
}

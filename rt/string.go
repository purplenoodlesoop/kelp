package rt

import (
	"strings"
	"unicode/utf8"
	"unsafe"
)

// Natives of Std.String (std/Std/String.kelp). Positions count characters; an
// invalid byte, which only Go code can bring in, counts as one.

func N_Std_String_length(s string) int64 { return int64(utf8.RuneCountInString(s)) }

// N_Std_String_slice walks the text once.
func N_Std_String_slice(s string, start, end int64) string {
	start = max(start, 0)
	if start >= end {
		return ""
	}
	from, to, n := len(s), len(s), int64(0)
	for i := range s {
		if n == start {
			from = i
		}
		if n == end {
			to = i
			break
		}
		n++
	}
	return s[from:to]
}

func N_Std_String_copy(s string) string { return strings.Clone(s) }

func N_Std_String_contains(s, part string) bool     { return strings.Contains(s, part) }
func N_Std_String_startsWith(s, prefix string) bool { return strings.HasPrefix(s, prefix) }
func N_Std_String_endsWith(s, suffix string) bool   { return strings.HasSuffix(s, suffix) }

func N_Std_String__cutPrefix(s, prefix string) struct {
	F0 string
	F1 bool
} {
	rest, ok := strings.CutPrefix(s, prefix)
	return struct {
		F0 string
		F1 bool
	}{rest, ok}
}

func N_Std_String__cutSuffix(s, suffix string) struct {
	F0 string
	F1 bool
} {
	rest, ok := strings.CutSuffix(s, suffix)
	return struct {
		F0 string
		F1 bool
	}{rest, ok}
}

func N_Std_String__cut(s, separator string) struct {
	F0 string
	F1 string
	F2 bool
} {
	before, after, ok := strings.Cut(s, separator)
	return struct {
		F0 string
		F1 string
		F2 bool
	}{before, after, ok}
}

// N_Std_String_split differs from Go's Split on an empty separator, which Go
// takes to mean between every two characters.
func N_Std_String_split(s, separator string) []string {
	if separator == "" {
		return []string{s}
	}
	return strings.Split(s, separator)
}

// N_Std_String_lines takes "\n" and "\r\n" as line breaks. A "\r" on its own
// is part of its line.
func N_Std_String_lines(s string) []string {
	if s == "" {
		return []string{}
	}
	body, ended := strings.CutSuffix(s, "\n")
	out := strings.Split(body, "\n")
	for i := range out {
		if ended || i < len(out)-1 {
			out[i] = strings.TrimSuffix(out[i], "\r")
		}
	}
	return out
}

func N_Std_String_words(s string) []string { return strings.Fields(s) }

func N_Std_String_join(parts []string, separator string) string {
	return strings.Join(parts, separator)
}

func N_Std_String_replace(s, old, new string) string {
	if old == "" {
		return s
	}
	return strings.ReplaceAll(s, old, new)
}

func N_Std_String_trim(s string) string    { return strings.TrimSpace(s) }
func N_Std_String_toUpper(s string) string { return strings.ToUpper(s) }
func N_Std_String_toLower(s string) string { return strings.ToLower(s) }

// N_Std_String_repeat stops the program, as Go does, when the result would be
// too long.
func N_Std_String_repeat(s string, count int64) string {
	if count < 1 || s == "" {
		return ""
	}
	return strings.Repeat(s, int(count))
}

// N_Std_String__get walks the text up to the position.
func N_Std_String__get(s string, index int64) struct {
	F0 Char
	F1 bool
} {
	var c Char
	var found bool
	if index >= 0 {
		for _, r := range s {
			if index == 0 {
				c, found = Char(r), true
				break
			}
			index--
		}
	}
	return struct {
		F0 Char
		F1 bool
	}{c, found}
}

// []rune replaces every invalid byte, so what comes out is always characters.
func N_Std_String_toArray(s string) []Char { return Cast[[]Char]([]rune(s)) }

func N_Std_Prelude__characters(s string) []Char { return N_Std_String_toArray(s) }
func N_Std_Prelude__charText(c Char) string     { return string(rune(c)) }

func N_Std_String_fromArray(cs []Char) string { return string(Cast[[]rune](cs)) }

// N_Std_String__fromAny shares the bytes too, when they are valid.
func N_Std_String__fromAny(b []byte) string {
	return Text(unsafe.String(unsafe.SliceData(b), len(b)))
}

// N_Std_String__fromUtf8 shares the bytes, as _utf8 of Std.Bytes does the other way: neither
// ever changes.
func N_Std_String__fromUtf8(b []byte) struct {
	F0 string
	F1 bool
} {
	var s string
	ok := utf8.Valid(b)
	if ok {
		s = unsafe.String(unsafe.SliceData(b), len(b))
	}
	return struct {
		F0 string
		F1 bool
	}{s, ok}
}

package rt

import "unicode"

// Natives of Std.Char (std/Std/Char.kelp).

func N_Std_Char__fromInt(n int64) Char { return Char(n) }

func N_Std_Char_isLetter(c Char) bool { return unicode.IsLetter(rune(c)) }
func N_Std_Char_isSpace(c Char) bool  { return unicode.IsSpace(rune(c)) }
func N_Std_Char_isUpper(c Char) bool  { return unicode.IsUpper(rune(c)) }
func N_Std_Char_isLower(c Char) bool  { return unicode.IsLower(rune(c)) }
func N_Std_Char_toUpper(c Char) Char  { return Char(unicode.ToUpper(rune(c))) }
func N_Std_Char_toLower(c Char) Char  { return Char(unicode.ToLower(rune(c))) }

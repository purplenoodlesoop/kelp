package goimport

import (
	"fmt"
	"sync"
)

// stdPureText is Kelp's purity list for Go's standard library, in
// kelp.pure syntax (purelist.go). Each entry is a function the analysis
// cannot prove pure, or a variable it must assume mutable, with the reason
// it is pure nonetheless. TestStdPureList checks that every entry still
// exists with the listed signature in the pinned toolchain.
const stdPureText = `
math.Sqrt func(float64) float64  # compiler intrinsic: the hardware square root instruction
math.Float64bits func(float64) uint64  # reinterprets the value's bits through unsafe; touches no other memory
math.Float64frombits func(uint64) float64  # reinterprets the value's bits through unsafe; touches no other memory
math.Float32bits func(float32) uint32  # reinterprets the value's bits through unsafe; touches no other memory
math.Float32frombits func(uint32) float32  # reinterprets the value's bits through unsafe; touches no other memory
internal/bytealg.Compare func([]byte, []byte) int  # assembly; reads both slices, writes nothing
internal/bytealg.CompareString func(string, string) int  # calls the runtime's assembly string comparison; reads only its arguments
internal/bytealg.Count func([]byte, byte) int  # assembly; reads the slice, writes nothing
internal/bytealg.CountString func(string, byte) int  # assembly; reads the string, writes nothing
internal/bytealg.Index func([]byte, []byte) int  # assembly; reads both slices, writes nothing
internal/bytealg.IndexString func(string, string) int  # assembly; reads both strings, writes nothing
internal/bytealg.IndexByte func([]byte, byte) int  # assembly; reads the slice, writes nothing
internal/bytealg.IndexByteString func(string, byte) int  # assembly; reads the string, writes nothing
internal/bytealg.MakeNoZero func(int) []byte  # runtime allocation of a fresh slice; touches no existing memory
strings.(*Builder).String func() string  # views the Builder's own buffer as a string through unsafe; later writes only append past it
strings.(*Builder).Len func() int  # reads the Builder; unsafe is used only by copy detection
strings.(*Builder).Cap func() int  # reads the Builder; unsafe is used only by copy detection
strings.(*Builder).Reset func()  # writes only the Builder
strings.(*Builder).Grow func(int)  # writes only the Builder (copy detection uses unsafe to record its own address)
strings.(*Builder).Write func([]byte) (int, error)  # writes only the Builder; always returns a nil error
strings.(*Builder).WriteByte func(byte) error  # writes only the Builder; always returns a nil error
strings.(*Builder).WriteRune func(rune) (int, error)  # writes only the Builder; always returns a nil error
strings.(*Builder).WriteString func(string) (int, error)  # writes only the Builder; always returns a nil error
math.archAcos func(float64) float64  # assembly implementation of Acos, used only when the platform has one; arithmetic on its arguments
math.archAcosh func(float64) float64  # assembly implementation of Acosh, used only when the platform has one; arithmetic on its arguments
math.archAsin func(float64) float64  # assembly implementation of Asin, used only when the platform has one; arithmetic on its arguments
math.archAsinh func(float64) float64  # assembly implementation of Asinh, used only when the platform has one; arithmetic on its arguments
math.archAtan func(float64) float64  # assembly implementation of Atan, used only when the platform has one; arithmetic on its arguments
math.archAtan2 func(float64, float64) float64  # assembly implementation of Atan2, used only when the platform has one; arithmetic on its arguments
math.archAtanh func(float64) float64  # assembly implementation of Atanh, used only when the platform has one; arithmetic on its arguments
math.archCbrt func(float64) float64  # assembly implementation of Cbrt, used only when the platform has one; arithmetic on its arguments
math.archCeil func(float64) float64  # assembly implementation of Ceil, used only when the platform has one; arithmetic on its arguments
math.archCos func(float64) float64  # assembly implementation of Cos, used only when the platform has one; arithmetic on its arguments
math.archCosh func(float64) float64  # assembly implementation of Cosh, used only when the platform has one; arithmetic on its arguments
math.archErf func(float64) float64  # assembly implementation of Erf, used only when the platform has one; arithmetic on its arguments
math.archErfc func(float64) float64  # assembly implementation of Erfc, used only when the platform has one; arithmetic on its arguments
math.archExp func(float64) float64  # assembly implementation of Exp, used only when the platform has one; arithmetic on its arguments
math.archExp2 func(float64) float64  # assembly implementation of Exp2, used only when the platform has one; arithmetic on its arguments
math.archExpm1 func(float64) float64  # assembly implementation of Expm1, used only when the platform has one; arithmetic on its arguments
math.archFloor func(float64) float64  # assembly implementation of Floor, used only when the platform has one; arithmetic on its arguments
math.archFrexp func(float64) (float64, int)  # assembly implementation of Frexp, used only when the platform has one; arithmetic on its arguments
math.archHypot func(float64, float64) float64  # assembly implementation of Hypot, used only when the platform has one; arithmetic on its arguments
math.archLdexp func(float64, int) float64  # assembly implementation of Ldexp, used only when the platform has one; arithmetic on its arguments
math.archLog func(float64) float64  # assembly implementation of Log, used only when the platform has one; arithmetic on its arguments
math.archLog10 func(float64) float64  # assembly implementation of Log10, used only when the platform has one; arithmetic on its arguments
math.archLog1p func(float64) float64  # assembly implementation of Log1p, used only when the platform has one; arithmetic on its arguments
math.archLog2 func(float64) float64  # assembly implementation of Log2, used only when the platform has one; arithmetic on its arguments
math.archMax func(float64, float64) float64  # assembly implementation of Max, used only when the platform has one; arithmetic on its arguments
math.archMin func(float64, float64) float64  # assembly implementation of Min, used only when the platform has one; arithmetic on its arguments
math.archMod func(float64, float64) float64  # assembly implementation of Mod, used only when the platform has one; arithmetic on its arguments
math.archPow func(float64, float64) float64  # assembly implementation of Pow, used only when the platform has one; arithmetic on its arguments
math.archRemainder func(float64, float64) float64  # assembly implementation of Remainder, used only when the platform has one; arithmetic on its arguments
math.archSin func(float64) float64  # assembly implementation of Sin, used only when the platform has one; arithmetic on its arguments
math.archSinh func(float64) float64  # assembly implementation of Sinh, used only when the platform has one; arithmetic on its arguments
math.archTan func(float64) float64  # assembly implementation of Tan, used only when the platform has one; arithmetic on its arguments
math.archTanh func(float64) float64  # assembly implementation of Tanh, used only when the platform has one; arithmetic on its arguments
math.archTrunc func(float64) float64  # assembly implementation of Trunc, used only when the platform has one; arithmetic on its arguments
internal/bytealg.MaxLen var int  # set once by the package's init from CPU features, never written afterwards
internal/stringslite.Clone func(string) string  # copies into a fresh buffer, then views it as a string through unsafe
internal/strconv.float64frombits func(uint64) float64  # reinterprets the value's bits through unsafe; touches no other memory
internal/strconv.float32frombits func(uint32) float32  # reinterprets the value's bits through unsafe; touches no other memory
internal/strconv.float64bits func(float64) uint64  # reinterprets the value's bits through unsafe; touches no other memory
internal/strconv.float32bits func(float32) uint32  # reinterprets the value's bits through unsafe; touches no other memory
strconv.ErrSyntax var error  # sentinel error: exported for comparison, never assigned by the standard library
strconv.ErrRange var error  # sentinel error: exported for comparison, never assigned by the standard library
path.ErrBadPattern var error  # sentinel error: exported for comparison, never assigned by the standard library
io.EOF var error  # sentinel error: exported for comparison, never assigned by the standard library
unicode.CaseRanges var []unicode.CaseRange  # Unicode case table: exported for reading, never assigned by the standard library
unicode.GraphicRanges var []*unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.PrintRanges var []*unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Upper var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Lower var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Title var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Letter var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Digit var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Number var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Mark var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Punct var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.Symbol var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
unicode.White_Space var *unicode.RangeTable  # Unicode table: exported for reading, never assigned by the standard library
`

var (
	stdPureOnce    sync.Once
	stdPureEntries []PureEntry
)

// stdPureList returns the parsed standard-library list.
func stdPureList() []PureEntry {
	stdPureOnce.Do(func() {
		es, diags := ParsePureFile("$std/pure", []byte(stdPureText))
		if len(diags) > 0 {
			panic(fmt.Sprintf("goimport: malformed standard purity list: %s: %s", diags[0].Span, diags[0].Message))
		}
		stdPureEntries = es
	})
	return stdPureEntries
}

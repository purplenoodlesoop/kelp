package emit

import (
	"fmt"
	"math/big"
	"strings"
	"testing"
)

// TestOperators: the operators of every integer type give what arithmetic with
// numbers of any size gives, cut to the type's width, whichever of the operands
// Go knows as constants.
func TestOperators(t *testing.T) {
	goTool(t)
	type operation struct {
		text string
		of   func(a, b *big.Int) *big.Int
	}
	n := func() *big.Int { return new(big.Int) }
	shift := func(b *big.Int) uint { return uint(max(b.Int64(), 0)) }
	operations := []operation{
		{"%s + %s", func(a, b *big.Int) *big.Int { return n().Add(a, b) }},
		{"%s - %s", func(a, b *big.Int) *big.Int { return n().Sub(a, b) }},
		{"%s * %s", func(a, b *big.Int) *big.Int { return n().Mul(a, b) }},
		{"%s / %s", func(a, b *big.Int) *big.Int { return n().Quo(a, b) }},
		{"%s %% %s", func(a, b *big.Int) *big.Int { return n().Rem(a, b) }},
		{"Bits.and(%s, %s)", func(a, b *big.Int) *big.Int { return n().And(a, b) }},
		{"Bits.or(%s, %s)", func(a, b *big.Int) *big.Int { return n().Or(a, b) }},
		{"Bits.xor(%s, %s)", func(a, b *big.Int) *big.Int { return n().Xor(a, b) }},
		{"Bits.shiftLeft(%s, %s)", func(a, b *big.Int) *big.Int { return n().Lsh(a, shift(b)) }},
		{"Bits.shiftRight(%s, %s)", func(a, b *big.Int) *big.Int { return n().Rsh(a, shift(b)) }},
	}
	src := &strings.Builder{}
	src.WriteString("import Std.Bits (Bits)\nimport Std.Int\n")
	for _, kind := range []struct {
		name   string
		width  uint
		signed bool
	}{
		{"Int", 64, true}, {"Int32", 32, true}, {"Int16", 16, true}, {"Int8", 8, true},
		{"UInt64", 64, false}, {"UInt32", 32, false}, {"UInt16", 16, false}, {"UInt8", 8, false},
	} {
		size := n().Lsh(big.NewInt(1), kind.width)
		least, most := big.NewInt(0), n().Sub(size, big.NewInt(1))
		if kind.signed {
			least = n().Neg(n().Rsh(size, 1))
			most = n().Sub(n().Rsh(size, 1), big.NewInt(1))
		}
		cut := func(x *big.Int) *big.Int {
			x = n().Mod(x, size)
			if x.Cmp(most) > 0 {
				x.Sub(x, size)
			}
			return x
		}
		one, seven := big.NewInt(1), big.NewInt(7)
		minus := cut(big.NewInt(-1))
		pairs := [][2]*big.Int{{most, one}, {least, one}, {least, minus}, {most, most}, {least, least}, {cut(big.NewInt(-100)), seven}, {seven, big.NewInt(70)}, {seven, minus}, {one, big.NewInt(0)}}
		for i, op := range operations {
			shifts := strings.Contains(op.text, "shift")
			second := kind.name
			if shifts {
				second = "Int"
			}
			fn := fmt.Sprintf("%s%d", strings.ToLower(kind.name), i)
			var body strings.Builder
			for j, p := range pairs {
				a, b := p[0], p[1]
				if shifts {
					b = []*big.Int{one, seven, big.NewInt(-1), big.NewInt(63), big.NewInt(64), big.NewInt(70), big.NewInt(8), big.NewInt(31), big.NewInt(0)}[j]
				}
				if b.Sign() == 0 && (strings.Contains(op.text, "/") || strings.Contains(op.text, "%%")) {
					continue
				}
				want := cut(op.of(a, b))
				fmt.Fprintf(&body, "  %s(%s, %s, %s)\n", fn, a, b, want)
				fmt.Fprintf(src, "%s %sC%d(%s a) {\n  %s\n}\n\n", kind.name, fn, j, second, fmt.Sprintf(op.text, a, "a"))
				fmt.Fprintf(src, "%s %sD%d(%s a) {\n  %s\n}\n\n", kind.name, fn, j, kind.name, fmt.Sprintf(op.text, "a", b))
				fmt.Fprintf(src, "%s %sE%d() {\n  %s\n}\n\n", kind.name, fn, j, fmt.Sprintf(op.text, a, b))
				fmt.Fprintf(&body, "  Test.assertEqual(%s, %sC%d(%s))\n", want, fn, j, b)
				fmt.Fprintf(&body, "  Test.assertEqual(%s, %sD%d(%s))\n", want, fn, j, a)
				fmt.Fprintf(&body, "  Test.assertEqual(%s, %sE%d())\n", want, fn, j)
			}
			fmt.Fprintf(src, "%s[Test](%s a, %s b, %s want) {\n  Test.assertEqual(want, %s)\n}\n\n", fn, kind.name, second, kind.name, fmt.Sprintf(op.text, "a", "b"))
			fmt.Fprintf(src, "%sTest[Test]() {\n%s}\n\n", fn, body.String())
		}
	}
	res, stderr := runKelpTestsBoth(t, compileKelp(t, map[string]string{"Main": src.String()}))
	if len(res) != 80 {
		t.Errorf("%d tests, want 80\n%s", len(res), stderr)
	}
	for _, r := range res {
		if r.Status != "pass" {
			t.Errorf("%+v", r)
		}
	}
}

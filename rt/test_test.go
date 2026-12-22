package rt

import (
	"math"
	"testing"
)

// A seed must give the same values on every platform and in every version:
// these are pinned, and a change breaks replaying a reported failure.
func TestGeneratedValuesArePinned(t *testing.T) {
	seeds := []int64{N_Std_Test__mix(42, 0), N_Std_Test__mix(42, 1), N_Std_Test__mix(-1, math.MaxInt64)}
	got := []any{
		seeds[0], seeds[1], seeds[2],
		N_Std_Test__int(seeds[0], 100),
		N_Std_Test__int(seeds[1], 100),
		N_Std_Test__int32(seeds[2], 100),
		N_Std_Test__between(seeds[0], math.MinInt64, math.MaxInt64),
		N_Std_Test__float(seeds[0], 100),
		N_Std_Test__string(seeds[1], 8),
		N_Std_Test__fingerprint("kelp"),
	}
	want := []any{
		int64(-5575780348996920605), int64(-6172316073349328215), int64(4625739399061114298),
		int64(-24), int64(-69), int32(51), int64(5018556454218541521),
		-23.669754483851356, "xe e", int64(6360897793009387625),
	}
	if len(want) != len(got) {
		t.Fatalf("got %#v", got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("value %d is %#v, want %#v", i, got[i], want[i])
		}
	}
}

func TestShrinkingIntegersGetsSmaller(t *testing.T) {
	for _, x := range []int64{1, -1, 7, -100, math.MaxInt64, math.MinInt64} {
		for _, y := range N_Std_Test__shrinkInt(x) {
			if y == x {
				t.Errorf("%d shrinks to itself", x)
			}
		}
	}
	for _, x := range []float64{1, -2.5, 1e300, math.NaN(), math.Inf(-1), 0.5} {
		for _, y := range N_Std_Test__shrinkFloat(x) {
			if y == x {
				t.Errorf("%v shrinks to itself", x)
			}
		}
	}
}

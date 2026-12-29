package rt

import "math"

// Natives of Std.Math (std/Std/Math.kelp).

func N_Std_Math_exponential(v float64) float64 { return math.Exp(v) }
func N_Std_Math_logarithm(v float64) float64   { return math.Log(v) }
func N_Std_Math_logarithm2(v float64) float64  { return math.Log2(v) }
func N_Std_Math_logarithm10(v float64) float64 { return math.Log10(v) }
func N_Std_Math_sine(v float64) float64        { return math.Sin(v) }
func N_Std_Math_cosine(v float64) float64      { return math.Cos(v) }
func N_Std_Math_tangent(v float64) float64     { return math.Tan(v) }
func N_Std_Math_arcSine(v float64) float64     { return math.Asin(v) }
func N_Std_Math_arcCosine(v float64) float64   { return math.Acos(v) }
func N_Std_Math_arcTangent(v float64) float64  { return math.Atan(v) }

func N_Std_Math_arcTangent2(y, x float64) float64 { return math.Atan2(y, x) }

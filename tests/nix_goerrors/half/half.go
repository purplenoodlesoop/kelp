// Package half has right declarations and a wrong body.
package half

func Of(n int) int {
	return n / "2"
}

package service

import (
	"testing"

	"kelpbench/service/dev"
	"kelpbench/service/rel"
)

var (
	body, prices = Input(1000)
	sink         string
)

func TestAgree(t *testing.T) {
	want := Respond(body, prices)
	if len(want) < 1000 {
		t.Fatal("workload too small")
	}
	if got := dev.V_respond(body, prices); got != want {
		t.Errorf("dev differs:\n%.200s\nwant\n%.200s", got, want)
	}
	if got := rel.V_respond(body, prices); got != want {
		t.Errorf("rel differs:\n%.200s\nwant\n%.200s", got, want)
	}
}

func BenchmarkDev(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = dev.V_respond(body, prices)
	}
}

func BenchmarkRelease(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = rel.V_respond(body, prices)
	}
}

func BenchmarkGo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = Respond(body, prices)
	}
}

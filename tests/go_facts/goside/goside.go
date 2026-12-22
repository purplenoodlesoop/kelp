// Package goside is a library the project states facts about.
package goside

import (
	"errors"
	"reflect"
	"strings"
	"sync"
)

// Total goes through reflection, which nothing can see through.
func Total(xs []int) (n int) {
	v := reflect.ValueOf(xs)
	for i := 0; i < v.Len(); i++ {
		n += int(v.Index(i).Int())
	}
	return n
}

// Joined only reads its slices.
func Joined(sep string, parts []string, ns []int) string {
	return strings.Join(parts, sep) + sep + strings.Repeat("*", len(ns))
}

type Node struct {
	Name string
	Next *Node
}

func Chain(names ...string) *Node {
	var first *Node
	for i := len(names) - 1; i >= 0; i-- {
		first = &Node{names[i], first}
	}
	return first
}

// Explain makes an error out of another.
func Explain(what string) error { return errors.New("explained: " + what) }

type Visit func(n *Node, depth int)

func Walk(n *Node, f Visit) {
	d := 0
	for ; n != nil; n = n.Next {
		f(n, d)
		d++
	}
	f(nil, d)
}

type Meter struct{ n int }

func (m *Meter) Add(by int) { m.n += by }
func (m Meter) Read() int   { return m.n }

// Panel has a field that is used in place and one that must not be copied.
type Panel struct {
	Speed Meter
	Lock  sync.Mutex
}

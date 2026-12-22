// Package greetlib is the Go library behind the fixture wrapper Lib.Greet.
package greetlib

// Greeter greets with its own word.
type Greeter struct{ word string }

// New makes a Greeter.
func New(word string) *Greeter { return &Greeter{word} }

// Greet greets name.
func (g *Greeter) Greet(name string) string { return g.word + ", " + name }

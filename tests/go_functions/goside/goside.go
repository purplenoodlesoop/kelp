// Package goside has the shapes of function types that Go libraries use and
// the standard library has too few of.
package goside

import (
	"errors"
	"fmt"
	"strings"
)

// Step is a named function type that may fail.
type Step func(input int) (int, error)

// Run runs the steps in order.
func Run(start int, steps ...Step) (int, error) {
	var err error
	for _, s := range steps {
		if start, err = s(start); err != nil {
			return 0, err
		}
	}
	return start, nil
}

// Handlers and Hooks hold functions in containers.
type Handlers map[string]func(args ...string) string

type Hooks struct {
	Before []func(name string)
	After  func(name string, n int) error
	Named  map[string]Step
}

func (h *Hooks) Fire(name string, n int) error {
	for _, f := range h.Before {
		f(name)
	}
	if h.After == nil {
		return errors.New("no After")
	}
	return h.After(name, n)
}

// Dispatch calls a variadic handler.
func Dispatch(h Handlers, name string, args ...string) string {
	return h[name](args...)
}

// Joiners returns functions in a slice.
func Joiners() []func(parts ...string) string {
	return []func(...string) string{
		func(ps ...string) string { return strings.Join(ps, "") },
		func(ps ...string) string { return strings.Join(ps, "-") },
	}
}

// Checks returns functions that may fail, by name.
func Checks() map[string]func(n int) error {
	return map[string]func(int) error{
		"even": func(n int) error {
			if n%2 != 0 {
				return fmt.Errorf("%d is odd", n)
			}
			return nil
		},
	}
}

// Finder returns a pointer that its caller may leave nil.
func Find(names []string, pick func(name string) (*string, error)) (string, error) {
	for _, n := range names {
		p, err := pick(n)
		if err != nil {
			return "", err
		}
		if p != nil {
			return *p, nil
		}
	}
	return "", errors.New("nothing picked")
}

// Counter returns a stop function of a named type and a way to read.
type Stop func()

func Counter() (Stop, func() int) {
	n := 0
	return func() { n++ }, func() int { return n }
}

// Visit gives a callback a struct, an array and an error.
func Visit(f func(p struct{ X, Y int }, sides [3]int, err error) struct{ Sum int }) int {
	return f(struct{ X, Y int }{1, 2}, [3]int{3, 4, 5}, errors.New("e")).Sum
}

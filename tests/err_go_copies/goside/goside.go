// Package goside has a type it does not export and one that counts.
package goside

type gear struct{ Teeth int }

func Gears() []*gear { return []*gear{{8}, {12}} }

type Counter struct{ N int }

func (c *Counter) Add(n int) { c.N += n }
func (c *Counter) Get() int  { return c.N }

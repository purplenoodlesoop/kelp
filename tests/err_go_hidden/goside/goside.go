// Package goside hands out values of a type it does not export.
package goside

type gear struct{ Teeth int }

func Gears() []*gear { return []*gear{{8}, {12}} }

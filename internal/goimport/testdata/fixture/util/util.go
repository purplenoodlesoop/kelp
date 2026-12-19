// Package util is a second local package, a dependency of shapes, so the
// cache must notice edits to it.
package util

// Version is changed by the cache invalidation test.
const Version = 1

// Tag labels shapes.
type Tag string

// Upper returns the tag in upper case.
func (t Tag) Upper() string { return string(t) }

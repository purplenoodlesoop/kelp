package driver

import "io/fs"

// WithSources makes a run read the standard library and the wrapper libraries
// from these directories. Temporary, for tools/dots.
func (o *Options) WithSources(std, lib fs.FS) *Options {
	o.stdFS, o.libFS = std, lib
	return o
}

package driver

import "os"

// programEnviron is the environment of the programs and tests that kelp runs:
// the one that kelp was started with.
var programEnviron = os.Environ

// UseGo makes everything that kelp starts take Go from dir, the Go that kelp
// was built with, whatever the PATH and GOROOT of the user say: an older one
// refuses a go.mod that asks for a newer version, once for every Go package
// that is imported. An empty dir leaves the choice to the PATH: a kelp that
// "go build" made has no Go of its own.
func UseGo(dir string) error {
	if dir == "" {
		return nil
	}
	started := os.Environ()
	programEnviron = func() []string { return started }
	if err := os.Unsetenv("GOROOT"); err != nil {
		return err
	}
	path := dir
	if user := os.Getenv("PATH"); user != "" {
		path += string(os.PathListSeparator) + user
	}
	return os.Setenv("PATH", path)
}

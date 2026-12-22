//go:build !goexperiment.runtimesecret

package rt

func erase(f func()) { f() }

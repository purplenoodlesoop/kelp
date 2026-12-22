//go:build goexperiment.runtimesecret

package rt

import "runtime/secret"

func erase(f func()) { secret.Do(f) }

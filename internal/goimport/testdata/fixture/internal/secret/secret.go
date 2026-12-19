// Package secret is internal to the fixture module.
package secret

// Token is reachable from the fixture's main module only.
type Token struct{ Value string }

// String renders the token.
func (t *Token) String() string { return t.Value }

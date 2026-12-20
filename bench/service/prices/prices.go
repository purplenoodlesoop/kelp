// Package prices is the Go package the Kelp service benchmark imports: a
// price table with a lookup method (Kelp has no map indexing of Go maps).
package prices

type Prices struct{ m map[string]int32 }

func New(m map[string]int32) *Prices { return &Prices{m} }

// Get returns the price of a user and whether there is one.
func (p *Prices) Get(user string) (int32, bool) {
	v, ok := p.m[user]
	return v, ok
}

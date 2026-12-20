// Package service benchmarks a service-shaped workload: decode a
// JSON-like byte buffer into records, look each up in a map, build a
// response string. See dev/ for the Kelp program.
package service

import (
	"bytes"
	"strconv"
	"strings"
)

var (
	userKey = []byte(`"user":"`)
	qtyKey  = []byte(`"qty":`)
)

// Respond is the idiomatic Go version, working on the bytes directly.
func Respond(body []byte, prices map[string]int32) string {
	var b strings.Builder
	first := true
	for len(body) > 0 {
		line := body
		if i := bytes.IndexByte(body, '\n'); i >= 0 {
			line, body = body[:i], body[i+1:]
		} else {
			body = nil
		}
		u := bytes.Index(line, userKey)
		if u < 0 {
			continue
		}
		rest := line[u+len(userKey):]
		ue := bytes.IndexByte(rest, '"')
		user := rest[:ue]
		rest = rest[ue:]
		q := bytes.Index(rest, qtyKey)
		rest = rest[q+len(qtyKey):]
		qty, err := strconv.Atoi(string(rest[:bytes.IndexByte(rest, '}')]))
		if err != nil {
			continue
		}
		p, ok := prices[string(user)]
		if !ok {
			continue
		}
		if !first {
			b.WriteByte('\n')
		}
		first = false
		b.Write(user)
		b.WriteByte(':')
		b.WriteString(strconv.FormatInt(int64(int32(qty)*p), 10))
	}
	return b.String()
}

// Input builds n lines; every tenth user is unknown and every fiftieth
// quantity is malformed.
func Input(n int) ([]byte, map[string]int32) {
	prices := map[string]int32{}
	for i := 0; i < 100; i++ {
		prices["u"+strconv.Itoa(i)] = int32(i + 1)
	}
	var b bytes.Buffer
	for i := 0; i < n; i++ {
		user := "u" + strconv.Itoa(i%100)
		if i%10 == 7 {
			user = "x" + strconv.Itoa(i)
		}
		qty := strconv.Itoa(i % 9)
		if i%50 == 3 {
			qty = "?"
		}
		b.WriteString(`{"user":"` + user + `","qty":` + qty + "}")
		if i < n-1 {
			b.WriteByte('\n')
		}
	}
	return b.Bytes(), prices
}

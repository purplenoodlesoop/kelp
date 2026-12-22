// Command load <seconds> <connections> <method> <url> prints requests per second and latencies.
package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"
)

func main() {
	secs, _ := strconv.Atoi(os.Args[1])
	conns, _ := strconv.Atoi(os.Args[2])
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: conns, MaxConnsPerHost: conns}}
	var mu sync.Mutex
	var all []time.Duration
	codes := map[int]int{}
	bad := 0
	var wg sync.WaitGroup
	start := time.Now()
	end := start.Add(time.Duration(secs) * time.Second)
	for range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var own []time.Duration
			c, e := map[int]int{}, 0
			for time.Now().Before(end) {
				req, _ := http.NewRequest(os.Args[3], os.Args[4], nil)
				t := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					e++
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				own = append(own, time.Since(t))
				c[resp.StatusCode]++
			}
			mu.Lock()
			all = append(all, own...)
			for k, v := range c {
				codes[k] += v
			}
			bad += e
			mu.Unlock()
		}()
	}
	wg.Wait()
	took := time.Since(start).Seconds()
	slices.Sort(all)
	p := func(q float64) time.Duration { return all[int(q*float64(len(all)-1))].Round(time.Microsecond) }
	fmt.Printf("%8.0f req/s  p50 %-8v p99 %-8v max %-8v %v errors %d requests %d\n", float64(len(all))/took, p(.5), p(.99), p(1), codes, bad, len(all))
}

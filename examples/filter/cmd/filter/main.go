// Command filter reads packets through a filter written in Kelp.
package main

import (
	"fmt"

	"example.org/filter/filter"
	"example.org/filter/tunnel"
)

func main() {
	device := filter.Guard(tunnel.Packets{tunnel.From(10, 20), tunnel.From(192, 168)})
	read := func() {
		buffers, sizes := [][]byte{make([]byte, 1500), make([]byte, 1500)}, make([]int, 2)
		if _, err := device.Read(buffers, sizes); err != nil {
			fmt.Println(err)
		}
		fmt.Println(filter.Network(), sizes)
	}
	read()
	filter.SetNetwork("192.168")
	read()
}

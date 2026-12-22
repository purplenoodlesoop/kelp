// Package tunnel is the Go code around the filter.
package tunnel

// A Device gives packets, as many at once as there are buffers. The size of an
// empty one is 0.
type Device interface {
	Read(buffers [][]byte, sizes []int) (count int, err error)
}

// Packets is a device that always gives the same ones.
type Packets [][]byte

func (p Packets) Read(buffers [][]byte, sizes []int) (int, error) {
	count := min(len(p), len(buffers))
	for i := range count {
		sizes[i] = copy(buffers[i], p[i])
	}
	return count, nil
}

// From makes a packet whose sender's address begins with two numbers.
func From(first, second byte) []byte {
	packet := make([]byte, 20)
	packet[12], packet[13] = first, second
	return packet
}

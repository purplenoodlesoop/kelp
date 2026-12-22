// Package server answers over UDP on this machine.
package server

import "net"

// Shouting answers each datagram with its text and a !, and gives its port.
func Shouting() (uint16, error) { return start(true) }

// Silent takes everything and says nothing.
func Silent() (uint16, error) { return start(false) }

// Nobody gives a port that nobody listens on.
func Nobody() (uint16, error) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer c.Close()
	return uint16(c.LocalAddr().(*net.UDPAddr).Port), nil
}

func start(answers bool) (uint16, error) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	go func() {
		buffer := make([]byte, 1<<16)
		for {
			n, from, err := c.ReadFrom(buffer)
			if err != nil {
				return
			}
			if answers {
				c.WriteTo(append(buffer[:n:n], '!'), from)
			}
		}
	}()
	return uint16(c.LocalAddr().(*net.UDPAddr).Port), nil
}

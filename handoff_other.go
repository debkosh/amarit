//go:build !unix

package amarit

import (
	"errors"
	"net"
	"os"
)

func prepareHandoff(files []*os.File) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	return "", errors.New("amarit: descriptor handoff is not supported on this platform yet")
}

// Inherited returns nothing on platforms without the exec handoff.
func Inherited() []*os.File { return nil }

// Listen opens addr: the daemon cannot hand a socket over here.
func Listen(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }

func listening() []*os.File { return nil }

func openPort(addr, name string) (*os.File, error) {
	return nil, errors.New("amarit: holding a port is not supported on this platform yet")
}

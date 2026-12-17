//go:build unix

package amarit

import (
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

func setCloexec(fd int, on bool) error {
	flag := uintptr(0)
	if on {
		flag = syscall.FD_CLOEXEC
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, flag); errno != 0 {
		return errno
	}
	return nil
}

// prepareHandoff makes the files survive the exec and returns the env entry
// that tells the new process which descriptor is which.
func prepareHandoff(files []*os.File) (string, error) {
	var parts []string
	for _, f := range files {
		fd := int(f.Fd()) // Fd() also puts the file in blocking mode, which the exec'd side expects
		if err := setCloexec(fd, false); err != nil {
			return "", fmt.Errorf("handoff %s: %w", f.Name(), err)
		}
		parts = append(parts, handoffPart(fd, f.Name()))
	}
	return handoffEnv + "=" + strings.Join(parts, ","), nil
}

// handed is what this process was started with: unclaimed until Inherited or
// Listen takes it, and listening once Listen has, so that an update in place
// carries those sockets on without the program's help.
var handed struct {
	sync.Mutex
	unclaimed []*os.File
	listening []*os.File
}

// Inherited returns the descriptors a previous process handed over through
// the restart, with the names its Handoff gave them. Empty on a fresh start.
// Each adopted descriptor is made close-on-exec again so it does not leak
// into programs this process spawns.
func Inherited() []*os.File {
	handed.Lock()
	defer handed.Unlock()
	files := append(handed.unclaimed, readHandoff()...)
	handed.unclaimed = nil
	return files
}

// Listen returns the TCP listener on addr that the amarit daemon holds for
// this unit (its "listen" setting, written the same way as addr). Started any
// other way, the program opens the address itself, as net.Listen does. Where
// Inherited is used as well, call Listen first: Inherited takes everything.
func Listen(addr string) (net.Listener, error) {
	handed.Lock()
	defer handed.Unlock()
	handed.unclaimed = append(handed.unclaimed, readHandoff()...)
	for i, f := range handed.unclaimed {
		if f.Name() != addr {
			continue
		}
		ln, err := net.FileListener(f)
		if err != nil {
			return nil, fmt.Errorf("listen %s: the socket handed over: %w", addr, err)
		}
		handed.unclaimed = append(handed.unclaimed[:i], handed.unclaimed[i+1:]...)
		handed.listening = append(handed.listening, f)
		return ln, nil
	}
	return net.Listen("tcp", addr)
}

// listening is the sockets Listen took, for the next image of this process.
func listening() []*os.File {
	handed.Lock()
	defer handed.Unlock()
	return slices.Clone(handed.listening)
}

func readHandoff() []*os.File {
	spec := os.Getenv(handoffEnv)
	if spec == "" {
		return nil
	}
	os.Unsetenv(handoffEnv)
	var files []*os.File
	for _, part := range strings.Split(spec, ",") {
		fdStr, nameB64, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		fd, err := strconv.Atoi(fdStr)
		if err != nil || fd < 0 {
			continue
		}
		name, _ := base64.RawURLEncoding.DecodeString(nameB64)
		_ = setCloexec(fd, true)
		files = append(files, os.NewFile(uintptr(fd), string(name)))
	}
	return files
}

// openPort listens on addr and answers the socket alone, named name: nothing
// here accepts from it, a unit's process does.
func openPort(addr, name string) (*os.File, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	conn, err := ln.(*net.TCPListener).SyscallConn()
	if err != nil {
		return nil, err
	}
	fd, dupErr := -1, error(nil)
	err = conn.Control(func(s uintptr) {
		syscall.ForkLock.RLock() // no unit may start between the two calls and inherit it
		defer syscall.ForkLock.RUnlock()
		if fd, dupErr = syscall.Dup(int(s)); dupErr == nil {
			syscall.CloseOnExec(fd)
		}
	})
	if err == nil {
		err = dupErr
	}
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	return os.NewFile(uintptr(fd), name), nil
}

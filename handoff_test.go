//go:build unix

package amarit

import (
	"context"
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func cloexec(t *testing.T, fd int) bool {
	t.Helper()
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	return flags&syscall.FD_CLOEXEC != 0
}

// Both sides of the handoff live in this one process, so each pipe end gets
// a second *os.File; collected, its finalizer would close a descriptor
// number that another test owns by then. Keep them reachable.
var handoffWrappers []*os.File

func TestHandoffRoundTrip(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if !cloexec(t, int(r.Fd())) {
		t.Fatal("Go opens pipes close-on-exec; the test premise is wrong")
	}

	named, listener := os.NewFile(r.Fd(), "pty:abc:123"), os.NewFile(w.Fd(), "listener")
	handoffWrappers = append(handoffWrappers, named, listener)
	entry, err := prepareHandoff([]*os.File{named, listener})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(entry, handoffEnv+"=") {
		t.Fatalf("entry %q", entry)
	}
	if cloexec(t, int(r.Fd())) {
		t.Fatal("prepareHandoff must clear close-on-exec so the fd survives the exec")
	}

	t.Setenv(handoffEnv, strings.TrimPrefix(entry, handoffEnv+"="))
	files := Inherited()
	handoffWrappers = append(handoffWrappers, files...)
	if len(files) != 2 || files[0].Name() != "pty:abc:123" || files[1].Name() != "listener" {
		t.Fatalf("inherited %v", files)
	}
	if int(files[0].Fd()) != int(r.Fd()) {
		t.Fatalf("fd %d, want %d", files[0].Fd(), r.Fd())
	}
	if !cloexec(t, int(r.Fd())) {
		t.Fatal("Inherited must set close-on-exec again so the fd does not leak into children")
	}
	if os.Getenv(handoffEnv) != "" {
		t.Fatal("Inherited must clear the env so children do not see it")
	}
	if Inherited() != nil {
		t.Fatal("a second call has nothing to return")
	}

	// The descriptor still works after the round trip.
	go w.Write([]byte("hi"))
	buf := make([]byte, 2)
	if n, _ := files[0].Read(buf); n != 2 || string(buf) != "hi" {
		t.Fatalf("read %q", buf[:n])
	}
}

// Listen takes the socket that was handed over under the address, keeps it
// for an update in place, and leaves the rest to Inherited.
func TestListenTakesTheSocketHandedOver(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	f, err := held.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	addr := held.Addr().String()
	handoffWrappers = append(handoffWrappers, f, r)
	named := []*os.File{os.NewFile(r.Fd(), "pty"), os.NewFile(f.Fd(), addr)}
	handoffWrappers = append(handoffWrappers, named...)
	entry, err := prepareHandoff(named)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(handoffEnv, strings.TrimPrefix(entry, handoffEnv+"="))

	ln, err := Listen(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		handoffWrappers = append(handoffWrappers, handed.listening...)
		handed.listening = nil
	})
	go func() {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
		}
	}()
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	ln.Close()
	if next := listening(); len(next) != 1 || next[0].Name() != addr {
		t.Fatalf("an update in place would carry %v, want the socket of %s", next, addr)
	}
	rest := Inherited()
	handoffWrappers = append(handoffWrappers, rest...)
	if len(rest) != 1 || rest[0].Name() != "pty" {
		t.Fatalf("left for Inherited: %v", rest)
	}

	// Nothing handed over for it: the program opens the address itself.
	own, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	own.Close()
	if len(listening()) != 1 {
		t.Fatal("a socket the program opened itself is not amarit's to carry")
	}
}

// A hook may return files nothing else refers to; collected before the exec,
// they would close the descriptors the new process was promised.
func TestHandedFilesStayOpenUntilTheExec(t *testing.T) {
	exe := fakeBinary(t, t.TempDir(), "demo", "v0.5.0")
	u := testUpdater(t, serve(t, manifestFor("0.6.0", "0.5.0", ""), assetBody), exe, "0.5.0")
	var fd int
	u.cfg.Handoff = func() []*os.File {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		w.Close()
		fd = int(r.Fd())
		return []*os.File{r}
	}
	ran := false
	u.execFn = func(string, []string, []string) error {
		ran = true
		for i := 0; i < 5; i++ {
			runtime.GC()
			time.Sleep(10 * time.Millisecond)
		}
		if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0); errno != 0 {
			t.Errorf("the handed descriptor was closed before the exec: %v", errno)
		}
		return nil
	}
	d, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(context.Background(), d); err != nil || !ran {
		t.Fatalf("apply: %v, exec ran: %v", err, ran)
	}
}

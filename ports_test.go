//go:build unix

package amarit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// servePID is the unit the port tests run: this test binary, started as
// `<self> __serve <addr>`. It answers its pid, /slow after a second and a
// half, and on SIGTERM finishes what it is serving, as a server should.
func servePID(addr string) error {
	ln, err := Listen(addr)
	if err != nil {
		return err
	}
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, os.Getpid()) })
	http.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		fmt.Fprint(w, os.Getpid())
	})
	srv := &http.Server{}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	drained := make(chan struct{})
	go func() {
		<-term
		// Shutdown drops a connection whose request it has not read yet, so
		// those accepted last get a moment before it.
		ln.Close()
		time.Sleep(100 * time.Millisecond)
		srv.Shutdown(context.Background())
		close(drained)
	}()
	if err := srv.Serve(ln); !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-drained
	return nil
}

func init() {
	if len(os.Args) > 2 && os.Args[1] == "__serve" {
		if err := servePID(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// askPID asks on a connection of its own, as a new caller does.
func askPID(addr, path string) (int, error) {
	c := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := c.Get("http://" + addr + path)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(string(b))
}

func refused(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		c.Close()
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

func portUnit(addr string) Unit {
	return Unit{Name: "web", Binary: os.Args[0], Args: []string{"__serve", addr}, Listen: []string{addr}, StopTimeout: "20s"}
}

func portDaemon(base Base) *Daemon {
	d := NewDaemon(base)
	d.tick = 50 * time.Millisecond
	return d
}

// callers asks addr from several goroutines without a pause until the
// returned function is called, which answers what came of it.
func callers(addr string) (stop func() (answered, refusals int, others []error)) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var answered, refusals int
	var others []error
	done := make(chan struct{})
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				case <-time.After(2 * time.Millisecond):
				}
				_, err := askPID(addr, "/")
				mu.Lock()
				switch {
				case err == nil:
					answered++
				case errors.Is(err, syscall.ECONNREFUSED):
					refusals++
				default:
					others = append(others, err)
				}
				mu.Unlock()
			}
		}()
	}
	return func() (int, int, []error) {
		close(done)
		wg.Wait()
		return answered, refusals, others
	}
}

func TestNobodyIsRefusedWhileAUnitIsKilled(t *testing.T) {
	base, addr := Base(t.TempDir()), freeAddr(t)
	if err := base.SaveUnit(portUnit(addr)); err != nil {
		t.Fatal(err)
	}
	runDaemon(t, portDaemon(base))
	waitFor(t, "the unit to answer", func() bool { _, err := askPID(addr, "/"); return err == nil })

	stop := callers(addr)
	const kills = 3
	for range kills {
		pid, err := askPID(addr, "/")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		syscall.Kill(pid, syscall.SIGKILL)
		// waits in the socket's queue through the backoff
		next, err := askPID(addr, "/")
		for err != nil && !errors.Is(err, syscall.ECONNREFUSED) {
			next, err = askPID(addr, "/") // it reached the one just killed
		}
		if err != nil || next == pid {
			t.Fatalf("after the kill of %d: %d, %v", pid, next, err)
		}
	}
	answered, refusals, others := stop()
	t.Logf("%d answered, %d refused, %d cut with the process that was serving them", answered, refusals, len(others))
	if refusals != 0 || answered < 100 {
		t.Errorf("%d refused, %d answered", refusals, answered)
	}
	// a kill cuts what the process was serving, one request a caller at most
	if len(others) > 8*kills {
		t.Errorf("%d failed another way, the first: %v", len(others), others[0])
	}
}

// A restart lets the old process finish, starts the new one as soon as it
// has, and what arrives between the two waits for the new one.
func TestRestartDrainsThenHandsThePortOver(t *testing.T) {
	base, addr := Base(t.TempDir()), freeAddr(t)
	if err := base.SaveUnit(portUnit(addr)); err != nil {
		t.Fatal(err)
	}
	runDaemon(t, portDaemon(base))
	var old int
	waitFor(t, "the unit to answer", func() (ok bool) {
		var err error
		old, err = askPID(addr, "/")
		return err == nil
	})

	type answer struct {
		pid int
		err error
	}
	slow := make(chan answer, 1)
	go func() { pid, err := askPID(addr, "/slow"); slow <- answer{pid, err} }()
	time.Sleep(200 * time.Millisecond)
	stop := callers(addr)
	start := time.Now()
	if err := base.RequestRestart("web"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond) // inside the drain
	late, err := askPID(addr, "/")
	took := time.Since(start)
	if err != nil || late == old {
		t.Errorf("a request during the drain got %d, %v; the old process is %d", late, err, old)
	}
	if a := <-slow; a.err != nil || a.pid != old {
		t.Errorf("the request in flight got %d, %v; want the old process %d to finish it", a.pid, a.err, old)
	}
	if took > 5*time.Second {
		t.Errorf("the new process took %s; it must not wait for the whole stop_timeout", took)
	}
	answered, refusals, others := stop()
	t.Logf("%d answered, %d refused, %d failed; the next process answered %s after the restart was asked for", answered, refusals, len(others), took.Round(time.Millisecond))
	if refusals != 0 || len(others) != 0 {
		t.Errorf("%d refused, others %v", refusals, others)
	}
}

func TestAPortClosesWithItsUnit(t *testing.T) {
	base, addr, second := Base(t.TempDir()), freeAddr(t), freeAddr(t)
	u := portUnit(addr)
	u.Listen = append(u.Listen, second)
	if err := base.SaveUnit(u); err != nil {
		t.Fatal(err)
	}
	runDaemon(t, portDaemon(base))
	answers := func() bool { _, err := askPID(addr, "/"); return err == nil }
	waitFor(t, "the unit to answer", answers)

	u.Listen = u.Listen[:1]
	if err := base.SaveUnit(u); err != nil {
		t.Fatal(err)
	}
	if err := base.RequestRestart("web"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the address taken out to close", func() bool { return refused(second) })
	waitFor(t, "the one left to answer", answers)

	if err := base.Enable("web", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a stopped unit's port to close", func() bool { return refused(addr) })
	if err := base.Enable("web", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a started unit to answer again", answers)

	// Left exited by its policy: nobody will answer, so nobody may wait.
	u.Args, u.Binary, u.Restart = []string{"-c", "true"}, "/bin/sh", "never"
	if err := base.SaveUnit(u); err != nil {
		t.Fatal(err)
	}
	if err := base.RequestRestart("web"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "an exited unit's port to close", func() bool { return refused(addr) })
}

func TestATakenAddressIsAFailedStart(t *testing.T) {
	base := Base(t.TempDir())
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	addr := other.Addr().String()
	if err := base.SaveUnit(portUnit(addr)); err != nil {
		t.Fatal(err)
	}
	runDaemon(t, portDaemon(base))
	waitFor(t, "the failed start to be reported", func() bool {
		s, _ := base.Statuses()
		return s["web"].State == "backoff" && strings.Contains(s["web"].LastExit, "address already in use")
	})
	other.Close()
	waitFor(t, "the unit to answer once the address is free", func() bool { _, err := askPID(addr, "/"); return err == nil })
}

// What the daemon's own update does: the next image finds the sockets and
// the running units, and a unit that dies after that still refuses nobody.
func TestPortsSurviveTheDaemonsUpdate(t *testing.T) {
	base, addr := Base(filepath.Join(t.TempDir(), "base")), freeAddr(t)
	if err := base.SaveUnit(portUnit(addr)); err != nil {
		t.Fatal(err)
	}
	first := portDaemon(base)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { first.Run(ctx); close(ended) }()
	var pid int
	waitFor(t, "the unit to answer", func() (ok bool) {
		var err error
		pid, err = askPID(addr, "/")
		return err == nil
	})
	cancel()
	<-ended
	files := first.Ports()
	handoffWrappers = append(handoffWrappers, files...)
	entry, err := prepareHandoff(files)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(handoffEnv, strings.TrimPrefix(entry, handoffEnv+"="))

	second := portDaemon(base)
	runDaemon(t, second)
	waitFor(t, "the next daemon to adopt the unit", func() bool {
		s, _ := base.Statuses()
		return base.DaemonPID() != 0 && s["web"].PID == pid
	})
	stop := callers(addr)
	time.Sleep(100 * time.Millisecond)
	syscall.Kill(pid, syscall.SIGKILL)
	waitFor(t, "another process to answer", func() bool {
		now, err := askPID(addr, "/")
		return err == nil && now != pid
	})
	if _, refusals, _ := stop(); refusals != 0 {
		t.Errorf("%d refused", refusals)
	}
	// The socket is still one its process can be told to leave.
	if err := base.Enable("web", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a stopped unit's port to close", func() bool { return refused(addr) })
}

func TestListenIsChecked(t *testing.T) {
	base := Base(t.TempDir())
	for _, u := range []Unit{
		{Listen: []string{"8080"}},
		{Listen: []string{":8080"}, Instances: 2},
	} {
		u.Name, u.Binary = "web", "/bin/true"
		if err := base.SaveUnit(u); err == nil {
			t.Errorf("listen %v with %d instances was accepted", u.Listen, u.Instances)
		}
	}
	u := Unit{Name: "web", Binary: "/bin/true", Listen: []string{":808{instance}"}, Instances: 2}
	if err := base.SaveUnit(u); err != nil {
		t.Fatal(err)
	}
	if got := u.instances()[1].Listen[0]; got != ":8082" {
		t.Errorf("instance 2 listens on %s", got)
	}
}

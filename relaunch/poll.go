//go:build unix && !darwin

package relaunch

import (
	"errors"
	"syscall"
	"time"
)

// pollExited waits by asking every 50 ms; EPERM is a process of another user,
// still there.
func pollExited(pids []int) error {
	for _, pid := range pids {
		for {
			err := syscall.Kill(pid, 0)
			if err != nil && !errors.Is(err, syscall.EPERM) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	return nil
}

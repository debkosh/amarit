//go:build unix && !darwin && !linux

package relaunch

// WaitExited returns once every process of pids has ended.
func WaitExited(pids []int) error { return pollExited(pids) }

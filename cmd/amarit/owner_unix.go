//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// writableByOthers says why someone other than root could replace path: the
// file or its directory is owned by another account or writable by its
// group or everyone. "" when only root can.
func writableByOthers(path string) string {
	for _, p := range []string{path, filepath.Dir(path)} {
		fi, err := os.Stat(p)
		if err != nil {
			return err.Error()
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
			return fmt.Sprintf("%s is owned by uid %d", p, st.Uid)
		}
		if fi.Mode().Perm()&0o022 != 0 {
			return fmt.Sprintf("%s is writable by group or others (%v)", p, fi.Mode().Perm())
		}
	}
	return ""
}

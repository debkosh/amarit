package amarit

import (
	"encoding/base64"
	"strconv"
)

// handoffEnv carries "fd:name,fd:name" (names base64url) to the process that
// gets the descriptors: across an exec, or from the daemon to a unit.
const handoffEnv = "AMARIT_HANDOFF"

func handoffPart(fd int, name string) string {
	return strconv.Itoa(fd) + ":" + base64.RawURLEncoding.EncodeToString([]byte(name))
}

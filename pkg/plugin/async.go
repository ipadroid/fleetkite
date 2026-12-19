package plugin

import (
	"errors"
	"strconv"
	"strings"
)

// ParseAsyncExitStatus accepts one shell exit code as written by the worker.
// Never echo an invalid remote response in diagnostics.
func ParseAsyncExitStatus(raw []byte) (int, error) {
	text := strings.TrimSuffix(string(raw), "\n")
	rc, err := strconv.ParseUint(text, 10, 8)
	if err != nil || strconv.FormatUint(rc, 10) != text {
		return 0, errors.New("invalid async exit status")
	}
	return int(rc), nil
}

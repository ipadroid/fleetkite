package executor

import (
	"fmt"

	apperrors "github.com/ipadroid/fleetkite/pkg/errors"
)

// NewTaskError creates a task error with server info
func NewTaskError(taskName, plugin, server string, cause error) error {
	return apperrors.NewTaskError(taskName, plugin, server, cause)
}

// NewPlayError creates a play error with server info
func NewPlayError(playName, server string, cause error) error {
	return apperrors.NewPlayError(playName, server, cause)
}

// NewConnectionError creates a connection error
func NewConnectionError(server string, cause error) error {
	return apperrors.NewConnectionError(server, cause)
}

// TaskErrorf creates a formatted task error
func TaskErrorf(taskName, plugin, server string, format string, args ...interface{}) error {
	return apperrors.NewTaskError(taskName, plugin, server, fmt.Errorf(format, args...))
}

// PlayErrorf creates a formatted play error
func PlayErrorf(playName, server string, format string, args ...interface{}) error {
	return apperrors.NewPlayError(playName, server, fmt.Errorf(format, args...))
}

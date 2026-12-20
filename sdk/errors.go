package sdk

import (
	"errors"
	"io/fs"

	"github.com/ipadroid/fleetkite/sdk/store"
)

// ErrProjectEditConflict reports that a conditional edit's base state no longer
// matches the stored project, file, or role. The message intentionally contains
// no user content.
var ErrProjectEditConflict = errors.New("PROJECT_EDIT_CONFLICT: project content changed or target is missing; reload and retry")

var (
	// Host errors
	ErrHostNotFound = errors.New("host not found")

	// Group errors
	ErrGroupNotFound = errors.New("group not found")

	// Project errors
	ErrProjectNotFound = errors.New("project not found")

	// Execution errors
	ErrExecutionNotFound = errors.New("execution not found")
	ErrExecutionRunning  = errors.New("execution is running")
	ErrExecutionStopped  = errors.New("execution was stopped")

	// Configuration errors
	ErrInvalidConfig = errors.New("invalid configuration")

	// Connection errors
	ErrConnectionFailed = errors.New("connection failed")

	// Validation errors
	ErrInvalidInput = errors.New("invalid input")
)

func isProjectEditTargetMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, store.ErrProjectNotFound) || errors.Is(err, ErrProjectNotFound)
}

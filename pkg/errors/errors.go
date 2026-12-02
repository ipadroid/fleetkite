package errors

import (
	"fmt"
)

// TaskError represents an error that occurred during task execution
type TaskError struct {
	TaskName string // Name of the task that failed
	Plugin   string // Plugin type (shell, file, etc.)
	Server   string // Server IP where the error occurred
	Cause    error   // Underlying error
	Ignored  bool    // Whether this error was ignored (ignore_errors: true)
}

func (e *TaskError) Error() string {
	if e.Ignored {
		return fmt.Sprintf("task '%s' (plugin=%s) on %s [ignored]: %v", e.TaskName, e.Plugin, e.Server, e.Cause)
	}
	return fmt.Sprintf("task '%s' (plugin=%s) on %s: %v", e.TaskName, e.Plugin, e.Server, e.Cause)
}

// Unwrap returns the underlying cause error for errors.Is/IsKind checking
func (e *TaskError) Unwrap() error {
	return e.Cause
}

// NewTaskError creates a new TaskError
func NewTaskError(taskName, plugin, server string, cause error) *TaskError {
	return &TaskError{
		TaskName: taskName,
		Plugin:   plugin,
		Server:   server,
		Cause:    cause,
		Ignored:  false,
	}
}

// MarkIgnored returns a copy of the error with Ignored set to true
func (e *TaskError) MarkIgnored() *TaskError {
	return &TaskError{
		TaskName: e.TaskName,
		Plugin:   e.Plugin,
		Server:   e.Server,
		Cause:    e.Cause,
		Ignored:  true,
	}
}

// PlayError represents an error that occurred during play execution
type PlayError struct {
	PlayName string // Name of the play that failed
	Server   string // Server IP where the error occurred
	Cause    error  // Underlying error
}

func (e *PlayError) Error() string {
	return fmt.Sprintf("play '%s' on %s: %v", e.PlayName, e.Server, e.Cause)
}

// Unwrap returns the underlying cause error
func (e *PlayError) Unwrap() error {
	return e.Cause
}

// NewPlayError creates a new PlayError
func NewPlayError(playName, server string, cause error) *PlayError {
	return &PlayError{
		PlayName: playName,
		Server:   server,
		Cause:    cause,
	}
}

// ConnectionError represents an SSH connection error
type ConnectionError struct {
	Server string // Server IP that failed
	Cause  error  // Underlying error
}

func (e *ConnectionError) Error() string {
	return fmt.Sprintf("connection to %s failed: %v", e.Server, e.Cause)
}

// Unwrap returns the underlying cause error
func (e *ConnectionError) Unwrap() error {
	return e.Cause
}

// NewConnectionError creates a new ConnectionError
func NewConnectionError(server string, cause error) *ConnectionError {
	return &ConnectionError{
		Server: server,
		Cause:  cause,
	}
}

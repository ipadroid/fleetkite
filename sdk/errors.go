package sdk

import "errors"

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

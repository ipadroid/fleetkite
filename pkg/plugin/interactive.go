package plugin

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// ExpectPair represents a prompt-answer pair for interactive commands
type ExpectPair struct {
	Prompt string `yaml:"prompt"`
	Answer string `yaml:"answer"`
}

// Session is an interface that matches the methods we need from ssh.Session
// This allows for easier testing with mock sessions
type Session interface {
	RequestPty(term string, h, w int, termmodes ssh.TerminalModes) error
	Shell() error
	StdinPipe() (io.WriteCloser, error)
	StdoutPipe() (io.Reader, error)
	Close() error
}

// InteractiveCommandExecutor handles interactive shell execution with expect logic
type InteractiveCommandExecutor struct {
	session    Session
	stdin      io.WriteCloser
	stdout     io.Reader
	expectDone chan struct{}
	timeout    time.Duration
}

// NewInteractiveCommandExecutor creates a new executor
func NewInteractiveCommandExecutor(session Session, timeout time.Duration) (*InteractiveCommandExecutor, error) {
	if session == nil {
		return nil, fmt.Errorf("session cannot be nil")
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("failed to get stdin: %w", err)
	}

	stdout, err := session.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("failed to get stdout: %w", err)
	}

	return &InteractiveCommandExecutor{
		session:    session,
		stdin:      stdin,
		stdout:     stdout,
		expectDone: make(chan struct{}),
		timeout:    timeout,
	}, nil
}

// Execute runs an interactive command with expect pairs and returns the accumulated output
func (e *InteractiveCommandExecutor) Execute(command string, expectPairs []ExpectPair, endPrompt string) (string, error) {
	output, _, err := e.ExecuteWithWriteOutcome(command, expectPairs, endPrompt)
	return output, err
}

// ExecuteWithWriteOutcome distinguishes setup failures from a command that
// may already have reached the interactive shell.
func (e *InteractiveCommandExecutor) ExecuteWithWriteOutcome(command string, expectPairs []ExpectPair, endPrompt string) (string, WriteOutcome, error) {
	// Request PTY for interactive commands
	termWidth := 80
	termHeight := 24
	modes := ssh.TerminalModes{
		ssh.ECHO:          0,     // Disable echo
		ssh.TTY_OP_ISPEED: 14400, // Input speed = 14.4kbaud
		ssh.TTY_OP_OSPEED: 14400, // Output speed = 14.4kbaud
	}

	if err := e.session.RequestPty("xterm", termHeight, termWidth, modes); err != nil {
		return "", WriteOutcome{}, fmt.Errorf("failed to request PTY: %w", err)
	}

	// Start the shell
	if err := e.session.Shell(); err != nil {
		return "", WriteOutcome{}, fmt.Errorf("failed to start shell: %w", err)
	}

	// Buffer to accumulate output
	var outputBuffer bytes.Buffer
	var bufferMu sync.Mutex // Protect buffer access

	// Channel for reading goroutine
	readChan := make(chan []byte, 1024)
	errChan := make(chan error, 1)
	doneChan := make(chan struct{}) // Signal to stop reading

	// Start goroutine to read stdout with proper cleanup
	go func() {
		defer close(readChan)
		buf := make([]byte, 4096)
		for {
			select {
			case <-doneChan:
				return
			default:
				n, err := e.stdout.Read(buf)
				if err != nil {
					if err != io.EOF {
						select {
						case errChan <- err:
						default:
						}
					}
					return
				}
				if n > 0 {
					data := make([]byte, n)
					copy(data, buf[:n])
					select {
					case readChan <- data:
					case <-doneChan:
						return
					}
				}
			}
		}
	}()

	var doneOnce sync.Once
	closeDone := func() {
		doneOnce.Do(func() {
			close(doneChan)
		})
	}
	defer closeDone()

	// No per-command exit status is available after dispatch, even on EOF.
	writes := WriteOutcome{Unconfirmed: true}
	// Send the initial command
	if _, err := e.stdin.Write([]byte(command + "\n")); err != nil {
		return "", writes, fmt.Errorf("failed to write command: %w", err)
	}

	// Process expect pairs
	for _, pair := range expectPairs {
		if err := e.processExpectPair(pair, &outputBuffer, &bufferMu, readChan, errChan, doneChan); err != nil {
			return outputBuffer.String(), writes, err
		}
	}

	// Wait for end prompt if specified
	if endPrompt != "" {
		if err := e.waitForEndPrompt(endPrompt, &outputBuffer, &bufferMu, readChan, errChan, doneChan); err != nil {
			return outputBuffer.String(), writes, err
		}
	}

	// Send exit to close the shell
	if _, err := e.stdin.Write([]byte("exit\n")); err != nil {
		return outputBuffer.String(), writes, fmt.Errorf("failed to send exit: %w", err)
	}

	// Wait for shell to exit cleanly or timeout
	exitTimer := time.NewTimer(e.timeout)
	defer exitTimer.Stop()

	for {
		select {
		case data, ok := <-readChan:
			if !ok {
				// stdout closed, shell exited cleanly
				return outputBuffer.String(), writes, nil
			}
			bufferMu.Lock()
			outputBuffer.Write(data)
			bufferMu.Unlock()

		case err := <-errChan:
			if err == io.EOF {
				return outputBuffer.String(), writes, nil
			}
			return outputBuffer.String(), writes, fmt.Errorf("error reading stdout: %w", err)

		case <-exitTimer.C:
			return outputBuffer.String(), writes, fmt.Errorf("command execution timed out after %v", e.timeout)
		}
	}
}

func (e *InteractiveCommandExecutor) processExpectPair(
	pair ExpectPair,
	outputBuffer *bytes.Buffer,
	bufferMu *sync.Mutex,
	readChan <-chan []byte,
	errChan <-chan error,
	doneChan chan struct{},
) error {
	promptRegex, err := regexp.Compile(pair.Prompt)
	if err != nil {
		return fmt.Errorf("invalid prompt regex '%s': %w", pair.Prompt, err)
	}

	timeoutTimer := time.NewTimer(e.timeout)
	defer timeoutTimer.Stop()

	for {
		select {
		case data, ok := <-readChan:
			if !ok {
				return fmt.Errorf("stdout closed unexpectedly")
			}
			bufferMu.Lock()
			outputBuffer.Write(data)
			strOutput := outputBuffer.String()
			bufferMu.Unlock()

			// Check if prompt matches
			if promptRegex.MatchString(strOutput) {
				// Send the answer
				if _, err := e.stdin.Write([]byte(pair.Answer + "\n")); err != nil {
					return fmt.Errorf("failed to send answer: %w", err)
				}
				// Clear buffer for next expect
				bufferMu.Lock()
				outputBuffer.Reset()
				bufferMu.Unlock()
				return nil
			}

		case err := <-errChan:
			return fmt.Errorf("error reading stdout: %w", err)

		case <-timeoutTimer.C:
			bufferMu.Lock()
			output := outputBuffer.String()
			bufferMu.Unlock()
			return fmt.Errorf("timeout waiting for prompt '%s'. Last output: %s", pair.Prompt, output)
		}
	}
}

func (e *InteractiveCommandExecutor) waitForEndPrompt(
	endPrompt string,
	outputBuffer *bytes.Buffer,
	bufferMu *sync.Mutex,
	readChan <-chan []byte,
	errChan <-chan error,
	doneChan chan struct{},
) error {
	endRegex, err := regexp.Compile(endPrompt)
	if err != nil {
		return fmt.Errorf("invalid end prompt regex '%s': %w", endPrompt, err)
	}

	timeoutTimer := time.NewTimer(e.timeout * 2) // Longer timeout for end prompt
	defer timeoutTimer.Stop()

	for {
		select {
		case data, ok := <-readChan:
			if !ok {
				return fmt.Errorf("stdout closed unexpectedly")
			}
			bufferMu.Lock()
			outputBuffer.Write(data)
			strOutput := outputBuffer.String()
			bufferMu.Unlock()

			// Check if end prompt matches
			if endRegex.MatchString(strOutput) {
				return nil
			}

		case err := <-errChan:
			// EOF is expected when shell exits
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("error reading stdout: %w", err)

		case <-timeoutTimer.C:
			// Timeout is acceptable for end prompt - shell might have exited
			return nil
		}
	}
}

// Close cleans up resources
func (e *InteractiveCommandExecutor) Close() error {
	if e.stdin != nil {
		e.stdin.Close()
	}
	return nil
}

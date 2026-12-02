package sdk

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ReadLog returns the tail of the execution's own log from the SDK workspace.
func (m *ExecutionManager) ReadLog(ctx context.Context, id int64) (string, error) {
	execution, err := m.GetExecution(ctx, id)
	if err != nil {
		return "", err
	}
	return m.readLog(execution)
}

func (m *ExecutionManager) readLog(execution *Execution) (string, error) {
	if execution.LogPath == "" {
		return "", nil
	}
	logDir := filepath.Join(m.store.DataDir(), "executions")
	name, err := filepath.Rel(logDir, execution.LogPath)
	if err != nil || !filepath.IsLocal(name) {
		return "", fmt.Errorf("execution log is outside the log directory")
	}
	root, err := os.OpenRoot(logDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := root.Open(name)
	if os.IsNotExist(err) && execution.Status == "running" {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("execution log is not a regular file")
	}
	const limit = 256 * 1024
	start := max(0, info.Size()-limit)
	data, err := io.ReadAll(io.NewSectionReader(file, start, limit))
	if err != nil {
		return "", err
	}
	if start > 0 {
		if newline := bytes.IndexByte(data, '\n'); newline >= 0 {
			data = data[newline+1:]
		}
		return "[Showing the last 256 KiB]\n" + strings.ToValidUTF8(string(data), "�"), nil
	}
	return strings.ToValidUTF8(string(data), "�"), nil
}

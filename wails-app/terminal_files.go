package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/pkg/sftp"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"
)

const (
	maxConcurrentTerminalTransfers = 3
	sftpConcurrentRequestsPerFile  = 16
	dedicatedTransferThreshold     = 512 << 10 // 大于等于 512 KiB 或目录传输时使用独立 SSH 连接，避免大流量阻塞终端 TCP。
	transferProgressEmitInterval   = 200 * time.Millisecond
	maxTerminalTextFileBytes       = 1 << 20 // 在线文本预览与编辑大小上限 1 MiB。
)

type terminalFileTransport struct {
	ctx           context.Context
	hostID        int64
	ssh           *ssh.Client
	openHost      terminalHostDialer
	adhocDial     func(context.Context) (*util.SSHClient, string, error)
	browseBusy    chan struct{}
	transferSem   chan struct{}
	browseMu      sync.Mutex
	browseClient  *sftp.Client
	browseSession *ssh.Session
}

// TerminalTextFile 描述远端小体积 UTF-8 文本文件的读取结果。
type TerminalTextFile struct {
	Path     string    `json:"path"`
	Content  string    `json:"content"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Mode     uint32    `json:"mode"`
}

type TerminalFileEntry struct {
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

type TerminalDirectory struct {
	Path    string              `json:"path"`
	Entries []TerminalFileEntry `json:"entries"`
}

// TerminalTransfer 描述一条异步 SFTP 上传或下载任务的实时状态。
type TerminalTransfer struct {
	ID               string `json:"id"`
	Token            string `json:"token"`
	Direction        string `json:"direction"` // "download" | "upload"
	Name             string `json:"name"`
	RemotePath       string `json:"remote_path"`
	LocalPath        string `json:"local_path"`
	Phase            string `json:"phase"` // "queued" | "scanning" | "verifying" | "transferring" | "completed" | "failed" | "cancelled"
	TransferredBytes int64  `json:"transferred_bytes"`
	TotalBytes       int64  `json:"total_bytes"`
	FilesDone        int    `json:"files_done"`
	FilesTotal       int    `json:"files_total"`
	SpeedBps         int64  `json:"speed_bps"`
	Error            string `json:"error,omitempty"`
	StartedAt        string `json:"started_at"`
	UpdatedAt        string `json:"updated_at"`
}

type terminalTransferEntryState struct {
	snapshot      TerminalTransfer
	cancel        context.CancelFunc
	lastEmit      time.Time
	lastSpeedAt   time.Time
	lastSpeedByte int64
}

type terminalTransferManager struct {
	mu    sync.Mutex
	order []string
	items map[string]*terminalTransferEntryState
	emit  func(TerminalTransfer)
}

func newTerminalTransferManager(emit func(TerminalTransfer)) *terminalTransferManager {
	return &terminalTransferManager{
		items: make(map[string]*terminalTransferEntryState),
		emit:  emit,
	}
}

func (m *terminalTransferManager) create(token, direction, name, remotePath, localPath string, totalBytes int64, cancel context.CancelFunc) TerminalTransfer {
	now := time.Now()
	nowText := now.UTC().Format(time.RFC3339Nano)
	id := "tr-" + rand.Text()
	snapshot := TerminalTransfer{
		ID:         id,
		Token:      token,
		Direction:  direction,
		Name:       name,
		RemotePath: remotePath,
		LocalPath:  localPath,
		Phase:      "queued",
		TotalBytes: totalBytes,
		StartedAt:  nowText,
		UpdatedAt:  nowText,
	}
	m.mu.Lock()
	m.order = append(m.order, id)
	m.items[id] = &terminalTransferEntryState{
		snapshot:    snapshot,
		cancel:      cancel,
		lastEmit:    now,
		lastSpeedAt: now,
	}
	// 控制历史条目总量，优先淘汰最早的终态记录。
	if len(m.order) > 100 {
		trimmed := m.order[:0]
		dropped := 0
		needDrop := len(m.order) - 100
		for _, existingID := range m.order {
			st := m.items[existingID]
			if dropped < needDrop && st != nil && isTerminalTransferFinal(st.snapshot.Phase) {
				delete(m.items, existingID)
				dropped++
				continue
			}
			trimmed = append(trimmed, existingID)
		}
		m.order = trimmed
	}
	m.mu.Unlock()
	if m.emit != nil {
		m.emit(snapshot)
	}
	return snapshot
}

func isTerminalTransferFinal(phase string) bool {
	return phase == "completed" || phase == "failed" || phase == "cancelled"
}

func (m *terminalTransferManager) updateProgress(id string, progress terminalTransferProgress) {
	now := time.Now()
	var toEmit *TerminalTransfer

	m.mu.Lock()
	entry := m.items[id]
	if entry == nil || isTerminalTransferFinal(entry.snapshot.Phase) {
		m.mu.Unlock()
		return
	}
	phaseChanged := entry.snapshot.Phase != progress.Phase
	entry.snapshot.Phase = progress.Phase
	if progress.TotalBytes > 0 || progress.Phase != "scanning" {
		entry.snapshot.TotalBytes = progress.TotalBytes
	}
	entry.snapshot.TransferredBytes = progress.TransferredBytes
	entry.snapshot.FilesDone = progress.FilesDone
	entry.snapshot.FilesTotal = progress.FilesTotal
	entry.snapshot.UpdatedAt = now.UTC().Format(time.RFC3339Nano)

	elapsed := now.Sub(entry.lastSpeedAt).Seconds()
	if elapsed >= 0.4 {
		delta := progress.TransferredBytes - entry.lastSpeedByte
		if delta >= 0 {
			entry.snapshot.SpeedBps = int64(float64(delta) / elapsed)
		}
		entry.lastSpeedAt = now
		entry.lastSpeedByte = progress.TransferredBytes
	}

	if phaseChanged || now.Sub(entry.lastEmit) >= transferProgressEmitInterval {
		entry.lastEmit = now
		cp := entry.snapshot
		toEmit = &cp
	}
	m.mu.Unlock()

	if toEmit != nil && m.emit != nil {
		m.emit(*toEmit)
	}
}

func (m *terminalTransferManager) finish(id, phase string, err error) {
	now := time.Now()
	var toEmit *TerminalTransfer

	m.mu.Lock()
	entry := m.items[id]
	if entry == nil {
		m.mu.Unlock()
		return
	}
	entry.snapshot.Phase = phase
	entry.snapshot.SpeedBps = 0
	entry.snapshot.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	if phase == "completed" && entry.snapshot.TotalBytes > 0 {
		entry.snapshot.TransferredBytes = entry.snapshot.TotalBytes
		if entry.snapshot.FilesTotal > 0 {
			entry.snapshot.FilesDone = entry.snapshot.FilesTotal
		}
	}
	if err != nil && phase == "failed" {
		entry.snapshot.Error = err.Error()
	} else if phase != "failed" {
		entry.snapshot.Error = ""
	}
	entry.cancel = nil
	cp := entry.snapshot
	toEmit = &cp
	m.mu.Unlock()

	if toEmit != nil && m.emit != nil {
		m.emit(*toEmit)
	}
}

func (m *terminalTransferManager) cancel(id string) error {
	m.mu.Lock()
	entry := m.items[id]
	if entry == nil {
		m.mu.Unlock()
		return errors.New("transfer not found")
	}
	if isTerminalTransferFinal(entry.snapshot.Phase) {
		m.mu.Unlock()
		return nil
	}
	cancelFn := entry.cancel
	m.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	return nil
}

func (m *terminalTransferManager) dismiss(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.items[id]
	if entry == nil {
		return nil
	}
	if !isTerminalTransferFinal(entry.snapshot.Phase) {
		return errors.New("cannot dismiss an active transfer")
	}
	delete(m.items, id)
	nextOrder := m.order[:0]
	for _, existingID := range m.order {
		if existingID != id {
			nextOrder = append(nextOrder, existingID)
		}
	}
	m.order = nextOrder
	return nil
}

func (m *terminalTransferManager) list(token string) []TerminalTransfer {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]TerminalTransfer, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		entry := m.items[m.order[i]]
		if entry == nil {
			continue
		}
		if token != "" && entry.snapshot.Token != token {
			continue
		}
		result = append(result, entry.snapshot)
	}
	return result
}

func (a *App) transferManager() *terminalTransferManager {
	a.terminalMu.Lock()
	defer a.terminalMu.Unlock()
	if a.transfers == nil {
		a.transfers = newTerminalTransferManager(func(snapshot TerminalTransfer) {
			a.emitEvent("terminal:transfer", snapshot)
		})
	}
	return a.transfers
}

func (s *terminalServer) attachFileTransport(token string, ticket *terminalTicket, ctx context.Context, client *ssh.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tickets[token] == ticket && ctx.Err() == nil {
		var adhocDial func(context.Context) (*util.SSHClient, string, error)
		if ticket.adhocConfig != nil {
			cfgCopy := *ticket.adhocConfig
			ep := ticket.adhocEndpoint
			adhocDial = func(dialCtx context.Context) (*util.SSHClient, string, error) {
				return dialAdhocSSH(dialCtx, cfgCopy, ep)
			}
		}
		transport := &terminalFileTransport{
			ctx:         ctx,
			hostID:      ticket.hostID,
			ssh:         client,
			openHost:    s.openHost,
			adhocDial:   adhocDial,
			browseBusy:  make(chan struct{}, 1),
			transferSem: make(chan struct{}, maxConcurrentTerminalTransfers),
		}
		context.AfterFunc(ctx, transport.closeBrowse)
		ticket.files = transport
	}
}

func (s *terminalServer) fileTransport(token string) (*terminalFileTransport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ticket := s.tickets[token]; ticket != nil && ticket.files != nil && ticket.files.ctx.Err() == nil {
		return ticket.files, nil
	}
	return nil, errors.New("SSH session is closed or still connecting")
}

func (a *App) terminalFiles(token string) (*terminalFileTransport, error) {
	a.terminalMu.Lock()
	server := a.terminal
	a.terminalMu.Unlock()
	if server == nil {
		return nil, errors.New("SSH terminal is unavailable")
	}
	return server.fileTransport(token)
}

func openSFTPSession(ctx context.Context, sshClient *ssh.Client) (*ssh.Session, *sftp.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	session, err := sshClient.NewSession()
	if err != nil {
		return nil, nil, fmt.Errorf("open SFTP channel: %w", err)
	}
	setup := time.AfterFunc(15*time.Second, func() { _ = session.Close() })
	defer setup.Stop()
	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, err
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		_ = session.Close()
		return nil, nil, fmt.Errorf("server refused the SFTP subsystem: %w", err)
	}
	client, err := sftp.NewClientPipe(
		stdout,
		stdin,
		sftp.UseConcurrentReads(true),
		sftp.UseConcurrentWrites(true),
		sftp.MaxConcurrentRequestsPerFile(sftpConcurrentRequestsPerFile),
	)
	if err != nil {
		_ = session.Close()
		return nil, nil, fmt.Errorf("start SFTP: %w", err)
	}
	setup.Stop()
	return session, client, nil
}

func (t *terminalFileTransport) closeBrowse() {
	t.browseMu.Lock()
	client, session := t.browseClient, t.browseSession
	t.browseClient, t.browseSession = nil, nil
	t.browseMu.Unlock()
	if session != nil {
		_ = session.Close()
	}
	if client != nil {
		_ = client.Close()
	}
}

func (t *terminalFileTransport) ensureBrowseClient() (*sftp.Client, error) {
	t.browseMu.Lock()
	existing := t.browseClient
	t.browseMu.Unlock()
	if existing != nil {
		return existing, nil
	}
	session, client, err := openSFTPSession(t.ctx, t.ssh)
	if err != nil {
		return nil, err
	}
	t.browseMu.Lock()
	if t.ctx.Err() != nil {
		t.browseMu.Unlock()
		_ = session.Close()
		_ = client.Close()
		return nil, t.ctx.Err()
	}
	t.browseSession = session
	t.browseClient = client
	t.browseMu.Unlock()
	return client, nil
}

func isSFTPConnectionLost(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, sftp.ErrSSHFxConnectionLost) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection lost") || strings.Contains(msg, "closed")
}

func openSFTPWithCancel(ctx context.Context, sshClient *ssh.Client, operation func(*sftp.Client) error) error {
	session, client, err := openSFTPSession(ctx, sshClient)
	if err != nil {
		return err
	}
	stopOnCancel := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer func() {
		stopOnCancel()
		_ = session.Close()
		_ = client.Close()
	}()
	return operation(client)
}

// withClient 复用持久 SFTP 浏览客户端，减少每次切目录重建 sftp-server 的多次 RTT；
// 对只读操作在通道断开时自动重建并重试一次。
func (t *terminalFileTransport) withClient(operation func(*sftp.Client) error) error {
	return t.withBrowseClient(false, operation)
}

func (t *terminalFileTransport) withBrowseClient(retryable bool, operation func(*sftp.Client) error) error {
	select {
	case t.browseBusy <- struct{}{}:
		defer func() { <-t.browseBusy }()
	default:
		return errors.New("another SFTP browse operation is in progress")
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := t.ctx.Err(); err != nil {
			return err
		}
		client, err := t.ensureBrowseClient()
		if err != nil {
			return err
		}
		err = operation(client)
		if err == nil {
			return nil
		}
		if isSFTPConnectionLost(err) {
			t.closeBrowse()
			if retryable && attempt == 0 && t.ctx.Err() == nil {
				continue
			}
		}
		return err
	}
	return errors.New("SFTP browse failed")
}

// withTransferClient 在大文件或目录传输时优先使用独立 SSH 连接，彻底避免大流量阻塞交互式终端 TCP；
// 小文件直接复用现有连接减少握手耗时；若独立建连失败则自动降级回退到当前终端 SSH 连接。
func (t *terminalFileTransport) withTransferClient(ctx context.Context, preferDedicated bool, operation func(*sftp.Client) error) error {
	select {
	case t.transferSem <- struct{}{}:
		defer func() { <-t.transferSem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if preferDedicated && (t.adhocDial != nil || (t.hostID > 0 && t.openHost != nil)) {
		dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
		var (
			dedicated *util.SSHClient
			err       error
		)
		if t.adhocDial != nil {
			dedicated, _, err = t.adhocDial(dialCtx)
		} else {
			dedicated, _, err = t.openHost(dialCtx, t.hostID)
		}
		dialCancel()
		if err == nil && dedicated != nil {
			stopOnCancel := context.AfterFunc(ctx, func() { _ = dedicated.Close() })
			defer func() {
				stopOnCancel()
				_ = dedicated.Close()
			}()
			return openSFTPWithCancel(ctx, dedicated.GetClient(), operation)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return openSFTPWithCancel(ctx, t.ssh, operation)
}

func (a *App) ListTerminalFiles(token, directory string) (TerminalDirectory, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return TerminalDirectory{}, err
	}
	if directory == "" {
		directory = "."
	}
	result := TerminalDirectory{Entries: []TerminalFileEntry{}}
	err = transport.withBrowseClient(true, func(client *sftp.Client) error {
		resolved, err := client.RealPath(directory)
		if err != nil {
			return err
		}
		entries, err := client.ReadDir(resolved)
		if err != nil {
			return err
		}
		result.Path = resolved
		for _, entry := range entries {
			name := entry.Name()
			if !validRemoteName(name) {
				continue
			}
			kind := "other"
			switch {
			case entry.IsDir():
				kind = "directory"
			case entry.Mode().IsRegular():
				kind = "file"
			case entry.Mode()&fs.ModeSymlink != 0:
				kind = "link"
			}
			result.Entries = append(result.Entries, TerminalFileEntry{Name: name, Kind: kind, Size: entry.Size(), Modified: entry.ModTime()})
		}
		sort.Slice(result.Entries, func(i, j int) bool {
			a, b := result.Entries[i], result.Entries[j]
			if (a.Kind == "directory") != (b.Kind == "directory") {
				return a.Kind == "directory"
			}
			return a.Name < b.Name
		})
		return nil
	})
	return result, err
}

func validRemoteName(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) && !strings.ContainsAny(name, "/\x00")
}

func (a *App) startAsyncUpload(token string, transport *terminalFileTransport, localPath, remoteDir string) (TerminalTransfer, error) {
	name := filepath.Base(localPath)
	if !validRemoteName(name) {
		return TerminalTransfer{}, errors.New("invalid file name")
	}
	var (
		initialSize     int64
		preferDedicated bool
	)
	if info, err := os.Lstat(localPath); err == nil {
		if info.IsDir() {
			preferDedicated = true
		} else if info.Mode().IsRegular() {
			initialSize = info.Size()
			preferDedicated = initialSize >= dedicatedTransferThreshold
		}
	}
	remotePath := path.Join(remoteDir, name)
	transferCtx, cancel := context.WithCancel(transport.ctx)
	mgr := a.transferManager()
	snapshot := mgr.create(token, "upload", name, remotePath, localPath, initialSize, cancel)

	go func() {
		defer cancel()
		err := transport.withTransferClient(transferCtx, preferDedicated, func(client *sftp.Client) error {
			return transferTerminalPathWithProgress(
				transferCtx,
				localTerminalFS,
				remoteTerminalFS(client),
				filepath.ToSlash(localPath),
				remotePath,
				"upload",
				false,
				func(p terminalTransferProgress) { mgr.updateProgress(snapshot.ID, p) },
			)
		})
		switch {
		case err == nil:
			mgr.finish(snapshot.ID, "completed", nil)
		case errors.Is(err, context.Canceled) || transferCtx.Err() != nil:
			mgr.finish(snapshot.ID, "cancelled", nil)
		default:
			mgr.finish(snapshot.ID, "failed", err)
		}
	}()
	return snapshot, nil
}

// StartUploadTerminalFile 弹出文件选择框后在后台异步上传并推送进度事件。
func (a *App) StartUploadTerminalFile(token, directory string) (*TerminalTransfer, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return nil, err
	}
	if !path.IsAbs(directory) {
		return nil, errors.New("select a remote directory")
	}
	filename, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: "SFTP · Select file to upload"})
	if err != nil || filename == "" {
		return nil, err
	}
	task, err := a.startAsyncUpload(token, transport, filename, directory)
	if err != nil {
		return nil, err
	}
	return &task, nil
}

// StartUploadTerminalDirectory 弹出目录选择框后在后台异步上传并推送进度事件。
func (a *App) StartUploadTerminalDirectory(token, directory string) (*TerminalTransfer, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return nil, err
	}
	if !path.IsAbs(directory) {
		return nil, errors.New("select a remote directory")
	}
	filename, err := wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: "SFTP · Select directory to upload"})
	if err != nil || filename == "" {
		return nil, err
	}
	task, err := a.startAsyncUpload(token, transport, filename, directory)
	if err != nil {
		return nil, err
	}
	return &task, nil
}

// StartUploadDroppedTerminalFiles 为拖拽的文件/目录列表启动后台异步上传。
func (a *App) StartUploadDroppedTerminalFiles(token, directory string, filenames []string) ([]TerminalTransfer, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return nil, err
	}
	if !path.IsAbs(directory) || len(filenames) == 0 || len(filenames) > 100 {
		return nil, errors.New("select a remote directory and up to 100 local files")
	}
	tasks := make([]TerminalTransfer, 0, len(filenames))
	var failures []error
	for _, filename := range filenames {
		if !filepath.IsAbs(filename) {
			failures = append(failures, errors.New("select an absolute local file path"))
			continue
		}
		task, err := a.startAsyncUpload(token, transport, filename, directory)
		if err != nil {
			failures = append(failures, fmt.Errorf("%q: %w", filepath.Base(filename), err))
			continue
		}
		tasks = append(tasks, task)
	}
	return tasks, errors.Join(failures...)
}

// StartDownloadTerminalFile 弹出保存路径后立即返回并在后台独立 SFTP 通道下载文件/目录。
func (a *App) StartDownloadTerminalFile(token, remotePath string) (*TerminalTransfer, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return nil, err
	}
	name := path.Base(remotePath)
	if !path.IsAbs(remotePath) || !validRemoteName(name) {
		return nil, errors.New("select a remote file")
	}
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		name = "download"
	}
	var (
		isDirectory bool
		initialSize int64
	)
	if err := transport.withBrowseClient(true, func(client *sftp.Client) error {
		info, err := client.Lstat(remotePath)
		if err != nil {
			return err
		}
		isDirectory = info.IsDir()
		if !isDirectory && !info.Mode().IsRegular() {
			return errors.New("select a file or directory")
		}
		if !isDirectory {
			initialSize = info.Size()
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var filename string
	if isDirectory {
		if name == "download" && path.Base(remotePath) != name {
			return nil, errors.New("unsupported local directory name")
		}
		var parent string
		parent, err = wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: "SFTP · Select destination parent directory"})
		if parent != "" {
			filename = filepath.Join(parent, name)
		}
	} else {
		filename, err = wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{Title: "SFTP · Save downloaded file", DefaultFilename: name})
	}
	if err != nil || filename == "" {
		return nil, err
	}
	transferCtx, cancel := context.WithCancel(transport.ctx)
	mgr := a.transferManager()
	snapshot := mgr.create(token, "download", name, remotePath, filename, initialSize, cancel)
	preferDedicated := isDirectory || initialSize >= dedicatedTransferThreshold

	go func() {
		defer cancel()
		err := transport.withTransferClient(transferCtx, preferDedicated, func(client *sftp.Client) error {
			return transferTerminalPathWithProgress(
				transferCtx,
				remoteTerminalFS(client),
				localTerminalFS,
				remotePath,
				filepath.ToSlash(filename),
				fmt.Sprintf("download:%d", transport.hostID),
				!isDirectory,
				func(p terminalTransferProgress) { mgr.updateProgress(snapshot.ID, p) },
			)
		})
		switch {
		case err == nil:
			mgr.finish(snapshot.ID, "completed", nil)
		case errors.Is(err, context.Canceled) || transferCtx.Err() != nil:
			mgr.finish(snapshot.ID, "cancelled", nil)
		default:
			mgr.finish(snapshot.ID, "failed", err)
		}
	}()
	return &snapshot, nil
}

// ListTerminalTransfers 返回指定会话（为空则返回全部）的传输任务快照。
func (a *App) ListTerminalTransfers(token string) []TerminalTransfer {
	return a.transferManager().list(token)
}

// CancelTerminalTransfer 取消指定进行中的异步传输。
func (a *App) CancelTerminalTransfer(transferID string) error {
	return a.transferManager().cancel(transferID)
}

// DismissTerminalTransfer 移除已完成的传输记录。
func (a *App) DismissTerminalTransfer(transferID string) error {
	return a.transferManager().dismiss(transferID)
}

func (a *App) UploadTerminalFile(token, directory string) (bool, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return false, err
	}
	if !path.IsAbs(directory) {
		return false, errors.New("select a remote directory")
	}
	filename, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: "SFTP · Select file to upload"})
	if err != nil || filename == "" {
		return false, err
	}
	err = transport.withTransferClient(transport.ctx, false, func(client *sftp.Client) error {
		return uploadTerminalFile(transport.ctx, client, filename, directory)
	})
	return err == nil, err
}

func (a *App) UploadTerminalDirectory(token, directory string) (bool, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return false, err
	}
	if !path.IsAbs(directory) {
		return false, errors.New("select a remote directory")
	}
	filename, err := wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: "SFTP · Select directory to upload"})
	if err != nil || filename == "" {
		return false, err
	}
	err = transport.withTransferClient(transport.ctx, true, func(client *sftp.Client) error {
		return uploadTerminalFile(transport.ctx, client, filename, directory)
	})
	return err == nil, err
}

func uploadTerminalFile(ctx context.Context, client *sftp.Client, filename, directory string) error {
	name := filepath.Base(filename)
	if !validRemoteName(name) {
		return errors.New("invalid file name")
	}
	return transferTerminalPath(ctx, localTerminalFS, remoteTerminalFS(client), filepath.ToSlash(filename),
		path.Join(directory, name), "upload", false)
}

func (a *App) DownloadTerminalFile(token, remotePath string) (bool, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return false, err
	}
	name := path.Base(remotePath)
	if !path.IsAbs(remotePath) || !validRemoteName(name) {
		return false, errors.New("select a remote file")
	}
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		name = "download"
	}
	var isDirectory bool
	if err := transport.withBrowseClient(true, func(client *sftp.Client) error {
		info, err := client.Lstat(remotePath)
		if err != nil {
			return err
		}
		isDirectory = info.IsDir()
		if !isDirectory && !info.Mode().IsRegular() {
			return errors.New("select a file or directory")
		}
		return nil
	}); err != nil {
		return false, err
	}
	var filename string
	if isDirectory {
		if name == "download" && path.Base(remotePath) != name {
			return false, errors.New("unsupported local directory name")
		}
		var parent string
		parent, err = wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: "SFTP · Select destination parent directory"})
		if parent != "" {
			filename = filepath.Join(parent, name)
		}
	} else {
		filename, err = wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{Title: "SFTP · Save downloaded file", DefaultFilename: name})
	}
	if err != nil || filename == "" {
		return false, err
	}
	err = transport.withTransferClient(transport.ctx, isDirectory, func(client *sftp.Client) error {
		return transferTerminalPath(transport.ctx, remoteTerminalFS(client), localTerminalFS, remotePath,
			filepath.ToSlash(filename), fmt.Sprintf("download:%d", transport.hostID), !isDirectory)
	})
	return err == nil, err
}

func downloadTerminalFile(ctx context.Context, client *sftp.Client, remotePath, filename string) error {
	return transferTerminalPath(ctx, remoteTerminalFS(client), localTerminalFS, remotePath, filepath.ToSlash(filename), "download", true)
}

func (a *App) UploadDroppedTerminalFiles(token, directory string, filenames []string) error {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return err
	}
	if !path.IsAbs(directory) || len(filenames) == 0 || len(filenames) > 100 {
		return errors.New("select a remote directory and up to 100 local files")
	}
	return transport.withTransferClient(transport.ctx, false, func(client *sftp.Client) error {
		var failures []error
		for _, filename := range filenames {
			if !filepath.IsAbs(filename) {
				failures = append(failures, errors.New("select an absolute local file path"))
				continue
			}
			if err := uploadTerminalFile(transport.ctx, client, filename, directory); err != nil {
				failures = append(failures, fmt.Errorf("%q: %w", filepath.Base(filename), err))
			}
		}
		return errors.Join(failures...)
	})
}

// ChangeTerminalFile applies one directory operation. Delete never recurses.
func (a *App) ChangeTerminalFile(token, directory, name, newName, operation string) error {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return err
	}
	if !path.IsAbs(directory) || !validRemoteName(name) || (operation == "rename" && !validRemoteName(newName)) {
		return errors.New("invalid remote file name or directory")
	}
	target := path.Join(directory, name)
	return transport.withClient(func(client *sftp.Client) error {
		switch operation {
		case "mkdir":
			return client.Mkdir(target)
		case "rename":
			if name == newName {
				return nil
			}
			destination := path.Join(directory, newName)
			if _, err := client.Lstat(destination); err == nil {
				return fmt.Errorf("remote file already exists: %q", newName)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return client.Rename(target, destination)
		case "delete":
			info, err := client.Lstat(target)
			if err != nil {
				return err
			}
			if info.IsDir() {
				return client.RemoveDirectory(target)
			}
			return client.Remove(target)
		default:
			return errors.New("unknown remote file operation")
		}
	})
}

func validateEditableTextBytes(data []byte) error {
	if len(data) > maxTerminalTextFileBytes {
		return fmt.Errorf("file exceeds the 1 MiB inline editor limit")
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	for _, b := range sample {
		if b == 0 {
			return errors.New("binary file cannot be edited inline; download it instead")
		}
	}
	if !utf8.Valid(data) {
		return errors.New("file is not valid UTF-8 text; download it instead")
	}
	return nil
}

// ReadTerminalTextFile 读取远端不超过 1 MiB 的 UTF-8 普通文本文件，供内置在线编辑器预览与编辑。
func (a *App) ReadTerminalTextFile(token, remotePath string) (TerminalTextFile, error) {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return TerminalTextFile{}, err
	}
	if !path.IsAbs(remotePath) || !validRemoteName(path.Base(remotePath)) {
		return TerminalTextFile{}, errors.New("invalid remote file path")
	}
	var out TerminalTextFile
	err = transport.withBrowseClient(true, func(client *sftp.Client) error {
		return readRemoteTextFile(client, remotePath, &out)
	})
	return out, err
}

func readRemoteTextFile(client *sftp.Client, remotePath string, out *TerminalTextFile) error {
	info, err := client.Lstat(remotePath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("only regular files can be opened in the inline editor")
	}
	if info.Size() > maxTerminalTextFileBytes {
		return fmt.Errorf("file is too large (%d bytes); inline editor supports up to 1 MiB", info.Size())
	}
	file, err := client.Open(remotePath)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTerminalTextFileBytes+1))
	if err != nil {
		return err
	}
	if err := validateEditableTextBytes(data); err != nil {
		return err
	}
	*out = TerminalTextFile{
		Path:     remotePath,
		Content:  string(data),
		Size:     int64(len(data)),
		Modified: info.ModTime(),
		Mode:     uint32(info.Mode().Perm()),
	}
	return nil
}

// WriteTerminalTextFile 将在线编辑后的 UTF-8 文本写回远端文件，优先采用临时文件原子替换并保留原权限。
func (a *App) WriteTerminalTextFile(token, remotePath, content string) error {
	transport, err := a.terminalFiles(token)
	if err != nil {
		return err
	}
	if !path.IsAbs(remotePath) || !validRemoteName(path.Base(remotePath)) {
		return errors.New("invalid remote file path")
	}
	data := []byte(content)
	if err := validateEditableTextBytes(data); err != nil {
		return err
	}
	return transport.withClient(func(client *sftp.Client) error {
		return writeRemoteTextFile(client, remotePath, data)
	})
}

func writeRemoteTextFile(client *sftp.Client, remotePath string, data []byte) error {
	mode := fs.FileMode(0600)
	if info, err := client.Lstat(remotePath); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("target is not a regular file")
		}
		if perm := info.Mode().Perm(); perm != 0 {
			mode = perm
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	tmpPath := path.Join(path.Dir(remotePath), ".fleetkite-edit-"+rand.Text())
	tmpFile, err := client.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err == nil {
		writeErr := func() error {
			if _, werr := tmpFile.Write(data); werr != nil {
				return werr
			}
			_ = tmpFile.Chmod(mode)
			return tmpFile.Close()
		}()
		if writeErr == nil {
			if rerr := client.PosixRename(tmpPath, remotePath); rerr == nil {
				return nil
			}
			if rerr := client.Rename(tmpPath, remotePath); rerr == nil {
				return nil
			}
		} else {
			_ = tmpFile.Close()
		}
		_ = client.Remove(tmpPath)
	}

	// 部分老旧 SFTP 服务端不支持原子覆盖 Rename，回退为原地截断写入。
	direct, err := client.OpenFile(remotePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := direct.Write(data); err != nil {
		_ = direct.Close()
		return err
	}
	return direct.Close()
}

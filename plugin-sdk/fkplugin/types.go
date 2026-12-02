// Package fkplugin helps authors write native FleetKite plugins for JSON-RPC.
package fkplugin

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

const (
	ProtocolVersion        = protocol.Version
	MaxFrameBytes          = protocol.MaxFrameBytes
	ErrCodeParseError      = protocol.ParseError
	ErrCodeInvalidRequest  = protocol.InvalidRequest
	ErrCodeMethodNotFound  = protocol.MethodNotFound
	ErrCodeInvalidParams   = protocol.InvalidParams
	ErrCodeInternal        = protocol.Internal
	ErrCodeBusinessFailure = protocol.BusinessFailure
	ErrCodePluginPanic     = protocol.PluginPanic
	ErrCodeCancelled       = protocol.Cancelled
	ErrCodeNotInitialized  = protocol.NotInitialized
)

var (
	ErrHTTPSkipped   = errors.New("HTTP request skipped in check mode")
	ErrFrameTooLarge = protocol.ErrFrameTooLarge
)

type InitializeParams = protocol.InitializeParams
type RunMode = protocol.Mode

type HostRPCError struct {
	Code    int
	Message string
}

func (e *HostRPCError) Error() string {
	return fmt.Sprintf("host RPC error [%d]: %s", e.Code, e.Message)
}

type BusinessError struct{ Message string }

func (e *BusinessError) Error() string       { return e.Message }
func Fail(message string) error              { return &BusinessError{Message: message} }
func Failf(format string, args ...any) error { return Fail(fmt.Sprintf(format, args...)) }

type Output struct {
	Message string         `json:"message,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

func OK(message string) Output                       { return Output{Message: message} }
func (o Output) WithData(data map[string]any) Output { o.Data = data; return o }

type OperationStatus string

const (
	Unchanged   OperationStatus = "unchanged"
	WouldChange OperationStatus = "would_change"
	Applied     OperationStatus = "applied"
	Skipped     OperationStatus = "skipped"
)

type OperationOutcome struct {
	Capability string          `json:"capability"`
	Status     OperationStatus `json:"status"`
	Reason     string          `json:"reason,omitempty"`
}

type HostFacts struct {
	OSID           string `json:"osId,omitempty"`
	OSVersionID    string `json:"osVersionId,omitempty"`
	Architecture   string `json:"architecture,omitempty"`
	ServiceManager string `json:"serviceManager,omitempty"`
}

type ServiceStatus struct {
	Unit          string `json:"unit"`
	Exists        bool   `json:"exists"`
	LoadState     string `json:"loadState"`
	ActiveState   string `json:"activeState,omitempty"`
	SubState      string `json:"subState,omitempty"`
	UnitFileState string `json:"unitFileState,omitempty"`
}

type ServiceEnsureRequest struct {
	Unit   string `json:"unit"`
	Action string `json:"action"`
}

type TextRequest struct {
	Root    string `json:"root"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

type TextOutcome struct {
	Action  string `json:"action"`
	Applied bool   `json:"applied"`
}

type FSPathRequest struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

type FSStat struct {
	Exists  bool    `json:"exists"`
	Kind    string  `json:"kind,omitempty"`
	Size    int64   `json:"size,omitempty"`
	Content *string `json:"content,omitempty"`
}

type FSSymlinkRequest struct {
	Root   string `json:"root"`
	Path   string `json:"path"`
	Target string `json:"target"`
}

type FSWriteRequest struct {
	Root     string `json:"root"`
	Path     string `json:"path"`
	Content  string `json:"content"`
	Validate string `json:"validate,omitempty"`
}

type HTTPRequestOptions struct {
	Authorization string            `json:"authorization,omitempty"`
	PathSegment   string            `json:"pathSegment,omitempty"`
	Query         map[string]string `json:"query,omitempty"`
}

// HTTPRequest is the wire payload for host.http.request.
type HTTPRequest struct {
	Alias          string              `json:"alias"`
	Body           json.RawMessage     `json:"body,omitempty"`
	Options        *HTTPRequestOptions `json:"options,omitempty"`
	ExpectedMethod string              `json:"expectedMethod,omitempty"`
}

type HTTPResponse struct {
	StatusCode int    `json:"statusCode"`
	Content    string `json:"content,omitempty"`
	Skipped    bool   `json:"skipped"`
}

type NetProbeResult struct {
	Reachable bool     `json:"reachable"`
	Verified  bool     `json:"verified"`
	NotAfter  string   `json:"notAfter,omitempty"`
	Issuer    string   `json:"issuer,omitempty"`
	SAN       []string `json:"san,omitempty"`
}

type PkgStatus struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
}

type ArtifactFetchResult struct {
	Alias  string          `json:"alias"`
	Status OperationStatus `json:"status"`
}

type ArchiveExtractRequest struct {
	Alias      string `json:"alias"`
	Member     string `json:"member"`
	Root       string `json:"root"`
	Path       string `json:"path"`
	Executable bool   `json:"executable,omitempty"`
}

type CmdOptions struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

type CmdResult struct {
	Stdout  string `json:"stdout,omitempty"`
	Skipped bool   `json:"skipped"`
}

// TemplateOptions 配置 Std().Template().Render 的模板引擎与自定义分隔符。
type TemplateOptions struct {
	Engine     string   `json:"engine,omitempty"`
	Delimiters []string `json:"delimiters,omitempty"`
}

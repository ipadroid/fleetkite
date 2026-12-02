package workflow

import (
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"gopkg.in/yaml.v3"
)

type Finding struct {
	Code   string `json:"code"`
	Host   string `json:"host,omitempty"`
	Play   string `json:"play,omitempty"`
	Detail string `json:"detail"`
	Action string `json:"action"`
}

type Diagnosis struct {
	Status   string    `json:"status"`
	Findings []Finding `json:"findings"`
}

func ReadSummary(reader io.Reader) (executor.ExecutionSummaryJSON, error) {
	var summary executor.ExecutionSummaryJSON
	decoder := json.NewDecoder(reader)
	count := 0
	for {
		var envelope struct {
			executor.ExecutionSummaryJSON
			Summary *executor.ExecutionSummaryJSON `json:"summary"`
			Result  *executor.ExecutionSummaryJSON `json:"result"`
		}
		if err := decoder.Decode(&envelope); err != nil {
			if err == io.EOF && count > 0 {
				return summary, nil
			}
			return summary, fmt.Errorf("read execution summary: %w", err)
		}
		summary = envelope.ExecutionSummaryJSON
		if envelope.Summary != nil {
			summary = *envelope.Summary
		} else if envelope.Result != nil {
			summary = *envelope.Result
		}
		if summary.Status == "" {
			if summary.Timestamp == "" || summary.Version != 0 {
				return summary, fmt.Errorf("expected a FleetKite execution summary or history")
			}
			summary.Status = "success"
			if summary.FailedServers > 0 {
				summary.Status = "failed"
			}
		}
		if summary.Version < 0 || summary.Version > 2 {
			return summary, fmt.Errorf("unsupported execution summary schema %d", summary.Version)
		}
		count++
	}
}

func Diagnose(summary executor.ExecutionSummaryJSON) Diagnosis {
	result := Diagnosis{Status: summary.Status, Findings: []Finding{}}
	switch summary.Status {
	case "invalid_input":
		result.Findings = append(result.Findings, Finding{
			Code: "invalid_input", Detail: "The CLI rejected its input before running tasks.",
			Action: "Check the original error and use fleetkite validate to check the playbook.",
		})
	case "no_targets":
		result.Findings = append(result.Findings, Finding{
			Code: "no_targets", Detail: "No play selected a target.",
			Action: "Use fleetkite inspect to compare play host selectors and any --limit with your inventory.",
		})
	case "stopped":
		result.Findings = append(result.Findings, Finding{
			Code: "stopped", Detail: "Execution was canceled.", Action: "Review completed host results before deciding whether to rerun.",
		})
	}
	for _, server := range summary.Servers {
		for _, failed := range server.Errors {
			if len(result.Findings) >= 50 {
				return result
			}
			code, detail, action := classifyFailure(failed.Error, summary.CheckMode && summary.Tasks.Skipped > 0, server.Unreachable)
			result.Findings = append(result.Findings, Finding{
				Code: code, Host: server.Label(), Play: failed.Play, Detail: detail, Action: action,
			})
		}
	}
	if summary.Status == "failed" && len(result.Findings) == 0 {
		result.Findings = append(result.Findings, Finding{
			Code: "details_missing", Detail: "The report lacks per-host error details.",
			Action: "Use the complete CLI JSON summary or inspect the execution log.",
		})
	}
	return result
}

func classifyFailure(message string, skipped, unreachable bool) (string, string, string) {
	message = strings.ToLower(message)
	switch {
	case strings.Contains(message, "knownhosts:") || strings.Contains(message, "host key fingerprint") || strings.Contains(message, "unverified ssh host key"):
		return "ssh_host_key", "SSH host key verification failed.", "Verify the fingerprint with a trusted source and review the known_hosts entry."
	case strings.Contains(message, "unable to authenticate") || strings.Contains(message, "permission denied (publickey"):
		return "ssh_auth", "SSH authentication failed.", "Check the inventory user, private key or password and account permissions."
	case unreachable || strings.HasPrefix(message, "connection failed"):
		return "ssh_connection", "The SSH connection failed.", "Check the configured address, port and host reachability."
	case skipped && strings.Contains(message, "assertion failed"):
		return "check_mode_dependency", "An assertion failed during check mode and at least one task was skipped.", "Check whether the assertion uses a skipped task's output or a file that would only be created during execution."
	case strings.Contains(message, "assertion failed"):
		return "assertion", "A task assertion failed.", "Check the referenced variables and the condition in the indicated play."
	case strings.Contains(message, "permission denied"):
		return "permission", "A task reported insufficient permissions.", "Check the SSH user's permissions and the task's become configuration."
	case strings.Contains(message, "no such file") || strings.Contains(message, "file does not exist"):
		return "missing_path", "A referenced path could not be found.", "Check the task base directory, target path and preceding tasks that should create the file."
	case strings.Contains(message, "deadline exceeded") || strings.Contains(message, "timed out"):
		return "timeout", "A task or connection timed out.", "Check connectivity and the task-specific or CLI timeout."
	default:
		return "task_failed", "The report records a failure in this play.", "Open its task log and check the documented plugin arguments with fleetkite plugins show."
	}
}

type Template struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Inputs      []string `json:"inputs"`
}

func Templates() []Template {
	return []Template{
		{Name: "facts", Description: "Collect system facts and display the operating-system family.", Inputs: []string{"host", "user", "port (optional)"}},
		{Name: "file-stat", Description: "Read remote file metadata and display whether the file exists.", Inputs: []string{"host", "user", "port (optional)", "path"}},
	}
}

type TemplateInput struct {
	Host string `json:"host" jsonschema:"Explicit target IP for the generated draft"`
	User string `json:"user" jsonschema:"SSH user"`
	Port int    `json:"port,omitempty" jsonschema:"Optional SSH port, default 22"`
	Path string `json:"path,omitempty" jsonschema:"Absolute file path for the file-stat template"`
}

type Draft struct {
	Template string `json:"template"`
	YAML     string `json:"yaml"`
}

var userPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]{0,63}$`)

// DraftTemplate fills a fixed read-only recipe. It does not read or write the
// filesystem and it never executes the rendered playbook.
func DraftTemplate(name string, input TemplateInput) (Draft, error) {
	ip, err := netip.ParseAddr(input.Host)
	if err != nil || !ip.IsGlobalUnicast() && !ip.IsLoopback() || ip.Zone() != "" {
		return Draft{}, fmt.Errorf("host must be an explicit unicast IP address")
	}
	if !userPattern.MatchString(input.User) {
		return Draft{}, fmt.Errorf("user must be a valid SSH account name")
	}
	if input.Port == 0 {
		input.Port = 22
	}
	if input.Port < 1 || input.Port > 65535 {
		return Draft{}, fmt.Errorf("port must be between 1 and 65535")
	}
	var tasks []config.Task
	switch name {
	case "facts":
		tasks = []config.Task{
			{Name: "Collect system facts", Type: "setup"},
			{Name: "Show OS family", Type: "debug", Args: map[string]any{"var": "fleetkite_os_family"}},
		}
	case "file-stat":
		if !strings.HasPrefix(input.Path, "/") || len(input.Path) > 1024 ||
			strings.ContainsAny(input.Path, "\x00\r\n") || strings.Contains(input.Path, "{{") {
			return Draft{}, fmt.Errorf("path must be a literal absolute remote path")
		}
		tasks = []config.Task{
			{Name: "Read file metadata", Type: "stat", Register: "file_info", Args: map[string]any{"path": input.Path}},
			{Name: "Show file existence", Type: "debug", Args: map[string]any{"var": "file_info.stat.exists"}},
		}
	default:
		return Draft{}, fmt.Errorf("unknown template %q", name)
	}
	doc := struct {
		Servers []config.Server `yaml:"servers"`
		Plays   []config.Play   `yaml:"plays"`
	}{
		Servers: []config.Server{{IP: ip.String(), Port: input.Port, User: input.User}},
		Plays:   []config.Play{{Name: name, Hosts: "all", Tasks: tasks}},
	}
	body, err := yaml.Marshal(doc)
	if err != nil {
		return Draft{}, err
	}
	if _, err := ValidateInline(string(body)); err != nil {
		return Draft{}, err
	}
	return Draft{Template: name, YAML: string(body)}, nil
}

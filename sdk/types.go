package sdk

import (
	"time"

	"github.com/ipadroid/fleetkite/executor"
)

// Host represents a managed server
type Host struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Notes        string    `json:"notes"`
	ProfileOS    string    `json:"profile_os,omitempty"`
	IP           string    `json:"ip"` // Dial address (IP literal or hostname).
	Port         int       `json:"port"`
	User         string    `json:"user"`
	Password     string    `json:"password,omitempty"` // Encrypted storage
	KeepPassword bool      `json:"keep_password,omitempty"`
	HasPassword  bool      `json:"has_password,omitempty"`
	AuthMode     string    `json:"auth_mode,omitempty"`
	CredentialID int64     `json:"credential_id,omitempty"`
	SSHUser      string    `json:"ssh_user,omitempty"`
	KeyPath      string    `json:"key_path"`
	Groups       []int64   `json:"groups"`
	Vars         string    `json:"vars"` // JSON string
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Group represents a group of hosts
type Group struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Vars      string    `json:"vars"` // JSON string
	CreatedAt time.Time `json:"created_at"`
}

// Project represents an FleetKite project configuration
type Project struct {
	MissingPlugins  []string  `json:"missing_plugins,omitempty"`
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	Config          string    `json:"config"` // YAML content
	InventoryID     int64     `json:"inventory_id"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	BundleDirectory string    `json:"bundle_directory,omitempty"`
}

// Execution represents a task execution record
type Execution struct {
	ID                int64      `json:"id"`
	ProjectID         int64      `json:"project_id"`
	Status            string     `json:"status"`  // running, success, failed, stopped, interrupted
	Summary           string     `json:"summary"` // JSON: {"ok":5,"failed":1,"changed":3}
	LogPath           string     `json:"log_path"`
	StartedAt         time.Time  `json:"started_at"`
	EndedAt           *time.Time `json:"ended_at"`
	CreatedAt         time.Time  `json:"created_at"`
	TriggerSource     string     `json:"trigger_source,omitempty"`
	ScheduledTaskID   int64      `json:"scheduled_task_id,omitempty"`
	ScheduledTaskName string     `json:"scheduled_task_name,omitempty"`
}

// ExecutionOptions represents runtime options for executing a project
type ExecutionOptions struct {
	adHoc             bool
	restrictInventory bool
	ExtraVars         map[string]any `json:"-"`
	Queue             bool           `json:"-"`
	CheckMode         bool           `json:"check_mode"`
	DiffMode          bool           `json:"diff_mode"`
	Concurrency       int            `json:"concurrency"`
	Limit             string         `json:"limit"`
	Tags              string         `json:"tags"`
	TaskTimeout       time.Duration  `json:"-"`
	SkipTags          string         `json:"skip_tags,omitempty"`
	TriggerSource     string         `json:"-"`
	ScheduledTaskID   int64          `json:"-"`
	ScheduledTaskName string         `json:"-"`
}

// Progress represents execution progress event
type Progress struct {
	Phase       string `json:"phase,omitempty"`
	ExecutionID int64  `json:"execution_id"`
	TaskID      string `json:"task_id,omitempty"`
	Timestamp   string `json:"timestamp,omitempty"`
	Type        string `json:"type"` // task_start, task_end, play_start, play_end, output, error
	Play        string `json:"play,omitempty"`
	Task        string `json:"task,omitempty"`
	Host        string `json:"host,omitempty"`
	AssetID     int64  `json:"asset_id,omitempty"`
	HostName    string `json:"host_name,omitempty"`
	HostPort    int    `json:"host_port,omitempty"`
	HostUser    string `json:"host_user,omitempty"`
	Status      string `json:"status,omitempty"`
	Line        string `json:"line,omitempty"`
	Err         string `json:"err,omitempty"`
	Diff        string `json:"diff,omitempty"`
}

// ExecutionDetails contains the retained host and task progress for a saved execution.
type ExecutionDetails struct {
	Events    []Progress                     `json:"events"`
	Truncated bool                           `json:"truncated"`
	Partial   bool                           `json:"partial,omitempty"`
	SavedAt   string                         `json:"saved_at,omitempty"`
	Report    *executor.ExecutionSummaryJSON `json:"report,omitempty"`
}

// DashboardStats represents dashboard statistics
type DashboardStats struct {
	TotalHosts      int     `json:"total_hosts"`
	OnlineHosts     int     `json:"online_hosts"`
	FailedHosts     int     `json:"failed_hosts"`
	SuccessRate     float64 `json:"success_rate"`
	AvgDuration     float64 `json:"avg_duration_seconds"`
	TotalExecutions int     `json:"total_executions"`
}

// ExecutionSummary represents the JSON summary of an execution
type ExecutionSummary struct {
	Result        *executor.ExecutionSummaryJSON `json:"result,omitempty"`
	OK            int                            `json:"ok"`
	Failed        int                            `json:"failed"`
	Changed       int                            `json:"changed"`
	FailureReason string                         `json:"failure_reason,omitempty"`
}

// GlobalConfig represents global default settings
type GlobalConfig struct {
	DefaultPort         int    `json:"default_port"`
	DefaultUser         string `json:"default_user"`
	DefaultPassword     string `json:"default_password"`
	DefaultKeyPath      string `json:"default_key_path"`
	DefaultBecome       bool   `json:"default_become"`
	DefaultBecomeMethod string `json:"default_become_method"`
	DefaultBecomeUser   string `json:"default_become_user"`
	LogLevel            string `json:"log_level"`
	LogFile             string `json:"log_file"`
	WorkspaceDir        string `json:"workspace_dir"`
	Concurrency         int    `json:"concurrency"`
	TimeoutSeconds      int    `json:"timeout_seconds"`
}

// Action represents a task action (plugin call)
type Action struct {
	Type string                 `json:"type"` // shell, transfer_file, apt, etc.
	Args map[string]interface{} `json:"args"`
}

// Task represents a task definition
type Task struct {
	ID           int64  `json:"id"`
	PlaybookID   int64  `json:"playbook_id"`
	PlayID       *int64 `json:"play_id,omitempty"`
	Name         string `json:"name"`
	ActionType   string `json:"action_type"`
	ActionArgs   string `json:"action_args"` // JSON string
	When         string `json:"when,omitempty"`
	Tags         string `json:"tags,omitempty"` // comma-separated
	Loop         string `json:"loop,omitempty"`
	Retries      int    `json:"retries,omitempty"`
	Delay        int    `json:"delay,omitempty"`
	IgnoreErrors bool   `json:"ignore_errors,omitempty"`
	Order        int    `json:"order"` // task order
}

// Play represents a play within a playbook
type Play struct {
	ID         int64  `json:"id"`
	PlaybookID int64  `json:"playbook_id"`
	Name       string `json:"name"`
	Hosts      string `json:"hosts"` // all, web, db, etc.
	Vars       string `json:"vars"`  // JSON string
	Order      int    `json:"order"` // play order
}

// Role represents an FleetKite role definition
type Role struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	TasksPath string    `json:"tasks_path"` // roles/{name}/tasks/main.yml
	VarsPath  string    `json:"vars_path"`
	CreatedAt time.Time `json:"created_at"`
}

package auditplan

import (
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"gopkg.in/yaml.v3"
)

const (
	maxSourceBytes    = 1 << 20
	maxTasks          = 128
	maxNestingDepth   = 16
	builtinAuditCheck = "audit_check"
	allowedHostsAll   = "all"
)

var (
	auditIDPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	yamlLinePattern = regexp.MustCompile(`line ([0-9]+)`)
	allowedPerms    = map[string]struct{}{
		extension.FactsRead:               {},
		extension.ServiceStatusPermission: {},
	}
)

// Plan is a single-play, read-only audit plan.
type Plan struct {
	Name  string
	Tasks []Task
}

// Task is one sequential audit check. Args are passed to the plugin untouched.
type Task struct {
	Name          string
	Type          string
	Args          map[string]any
	When          string
	Audit         Metadata
	Builtin       BuiltinOptions `json:"-" yaml:"-"`
	RunIf, PassIf *Condition     `json:"-" yaml:"-"`
}

// Metadata describes how a task contributes to the audit report.
type Metadata struct {
	ID             string
	Enabled        bool
	PassWhen       string
	Severity       string
	Recommendation string
}

// ValidatePermissions accepts only the read-only permissions allowed in SA02.
func ValidatePermissions(permissions []string) error {
	seen := make(map[string]struct{}, len(permissions))
	for i, permission := range permissions {
		if _, ok := allowedPerms[permission]; !ok {
			return fmt.Errorf("permission at index %d is not allowed", i)
		}
		if _, duplicate := seen[permission]; duplicate {
			return fmt.Errorf("permission at index %d is duplicated", i)
		}
		seen[permission] = struct{}{}
	}
	return nil
}

// Parse strictly parses one YAML audit plan source.
func Parse(source string) (Plan, error) {
	if len(source) > maxSourceBytes {
		return Plan{}, errorAt(1, 1, "source exceeds the 1 MiB limit")
	}

	decoder := yaml.NewDecoder(strings.NewReader(source))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return Plan{}, errorAt(1, 1, "empty document")
		}
		return Plan{}, yamlSyntaxError(err)
	}

	var extra yaml.Node
	if err := decoder.Decode(&extra); err == nil {
		line, column := 1, 1
		if len(extra.Content) > 0 {
			line, column = nodePosition(extra.Content[0])
		} else {
			line, column = nodePosition(&extra)
		}
		return Plan{}, errorAt(line, column, "multiple documents are not allowed")
	} else if !errors.Is(err, io.EOF) {
		return Plan{}, yamlSyntaxError(err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return Plan{}, nodeError(&doc, "invalid document structure")
	}
	if err := checkTree(&doc, 0); err != nil {
		return Plan{}, err
	}
	plan, err := parseRoot(doc.Content[0])
	if err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func parseRoot(root *yaml.Node) (Plan, error) {
	fields, err := readFields(root, "document", "plays")
	if err != nil {
		return Plan{}, err
	}
	playsField, err := requireField(fields, root, "plays")
	if err != nil {
		return Plan{}, err
	}
	plays := playsField.value
	if plays.Kind != yaml.SequenceNode {
		return Plan{}, nodeError(plays, "plays must be a sequence")
	}
	if len(plays.Content) == 0 {
		return Plan{}, nodeError(plays, "plays must contain exactly one play")
	}
	if len(plays.Content) > 1 {
		return Plan{}, nodeError(plays.Content[1], "only one play is allowed")
	}
	return parsePlay(plays.Content[0])
}

func parsePlay(play *yaml.Node) (Plan, error) {
	fields, err := readFields(play, "play", "name", "hosts", "gather_facts", "tasks")
	if err != nil {
		return Plan{}, err
	}

	name := ""
	if field, ok := fields["name"]; ok {
		value, err := nonBlankString(field.value, "play name")
		if err != nil {
			return Plan{}, err
		}
		name = value
	}

	hostsField, err := requireField(fields, play, "hosts")
	if err != nil {
		return Plan{}, err
	}
	hosts, err := stringValue(hostsField.value, "hosts")
	if err != nil {
		return Plan{}, err
	}
	if err := rejectTemplate(hostsField.value, hosts); err != nil {
		return Plan{}, err
	}
	if hosts != allowedHostsAll {
		return Plan{}, nodeError(hostsField.value, "hosts must be all")
	}

	gatherField, err := requireField(fields, play, "gather_facts")
	if err != nil {
		return Plan{}, err
	}
	gather, err := boolValue(gatherField.value, "gather_facts")
	if err != nil {
		return Plan{}, err
	}
	if gather {
		return Plan{}, nodeError(gatherField.value, "gather_facts must be false")
	}

	tasksField, err := requireField(fields, play, "tasks")
	if err != nil {
		return Plan{}, err
	}
	tasksNode := tasksField.value
	if tasksNode.Kind != yaml.SequenceNode {
		return Plan{}, nodeError(tasksNode, "tasks must be a sequence")
	}
	if len(tasksNode.Content) == 0 {
		return Plan{}, nodeError(tasksNode, "tasks must not be empty")
	}
	if len(tasksNode.Content) > maxTasks {
		return Plan{}, nodeError(tasksNode.Content[maxTasks], "too many tasks; limit is 128")
	}

	seenIDs := make(map[string]struct{}, len(tasksNode.Content))
	scopes := map[[2]string]bool{}
	tasks := make([]Task, 0, len(tasksNode.Content))
	for _, taskNode := range tasksNode.Content {
		task, err := parseTask(taskNode, seenIDs)
		if err != nil {
			return Plan{}, err
		}
		// A second task ID must not double-charge the same production read.
		if task.Audit.Enabled && IsProductionCheck(task.Builtin.Check) {
			key := [2]string{task.Builtin.Check, task.Builtin.Production.Target}
			if scopes[key] {
				return Plan{}, nodeError(taskNode, "duplicate enabled production check target")
			}
			scopes[key] = true
		}
		tasks = append(tasks, task)
	}
	return Plan{Name: name, Tasks: tasks}, nil
}

func parseTask(node *yaml.Node, seenIDs map[string]struct{}) (Task, error) {
	fields, err := readFields(node, "task", "name", "type", "args", "audit", "when")
	if err != nil {
		return Task{}, err
	}

	nameField, err := requireField(fields, node, "name")
	if err != nil {
		return Task{}, err
	}
	name, err := nonBlankString(nameField.value, "task name")
	if err != nil {
		return Task{}, err
	}

	typeField, err := requireField(fields, node, "type")
	if err != nil {
		return Task{}, err
	}
	taskType, err := nonBlankString(typeField.value, "task type")
	if err != nil {
		return Task{}, err
	}
	builtin := taskType == builtinAuditCheck
	if !builtin && !extension.ValidID(taskType) {
		return Task{}, nodeError(typeField.value, "unsupported task type")
	}

	argsField, err := requireField(fields, node, "args")
	if err != nil {
		return Task{}, err
	}
	args, err := parseArgs(argsField.value)
	if err != nil {
		return Task{}, err
	}
	auditField, err := requireField(fields, node, "audit")
	if err != nil {
		return Task{}, err
	}
	metadata, err := parseAudit(auditField.value, builtin, seenIDs)
	if err != nil {
		return Task{}, err
	}

	var options BuiltinOptions
	if builtin {
		id, _ := args["check"].(string)
		if IsProductionCheck(id) {
			if findMappingValue(auditField.value, "enabled") == nil {
				return Task{}, nodeError(auditField.value, "production checks require explicit audit.enabled")
			}
			options.Check = id
			options.Production, err = parseProduction(id, args, metadata.Enabled)
		} else {
			options, err = parseBuiltin(args)
		}
		if err != nil {
			return Task{}, nodeError(argsField.value, "%v", err)
		}
	}

	var passIf, runIf *Condition
	if !builtin {
		passIf, err = CompilePassWhen(metadata.PassWhen)
		if err != nil {
			return Task{}, nodeError(findMappingValue(auditField.value, "pass_when"), "pass_when: %v", err)
		}
	}
	when := ""
	if field, ok := fields["when"]; ok {
		value, err := stringValue(field.value, "when")
		if err != nil {
			return Task{}, err
		}
		if strings.TrimSpace(value) == "" {
			return Task{}, nodeError(field.value, "when must not be blank")
		}
		runIf, err = compileCondition(value, "host")
		if err != nil {
			return Task{}, nodeError(field.value, "invalid when condition: %v", err)
		}
		when = value
	}

	return Task{
		Name: name,
		Type: taskType,
		Args: args, Builtin: options,
		When:  when,
		Audit: metadata,
		RunIf: runIf, PassIf: passIf,
	}, nil
}

func parseArgs(node *yaml.Node) (map[string]any, error) {
	if node.Kind != yaml.MappingNode {
		return nil, nodeError(node, "args must be a mapping")
	}
	value, err := convertValue(node)
	if err != nil {
		return nil, err
	}
	args, ok := value.(map[string]any)
	if !ok || args == nil {
		return nil, nodeError(node, "args must be a mapping")
	}
	return args, nil
}

func parseAudit(node *yaml.Node, builtin bool, seenIDs map[string]struct{}) (Metadata, error) {
	fields, err := readFields(node, "audit", "id", "enabled", "pass_when", "severity", "recommendation")
	if err != nil {
		return Metadata{}, err
	}
	if builtin {
		for _, forbidden := range []string{"pass_when", "severity", "recommendation"} {
			if field, ok := fields[forbidden]; ok {
				return Metadata{}, nodeError(field.key, "field is not allowed for audit_check")
			}
		}
	}

	idField, err := requireField(fields, node, "id")
	if err != nil {
		return Metadata{}, err
	}
	id, err := nonBlankString(idField.value, "audit id")
	if err != nil {
		return Metadata{}, err
	}
	if !auditIDPattern.MatchString(id) {
		return Metadata{}, nodeError(idField.value, "invalid audit id")
	}
	if _, duplicate := seenIDs[id]; duplicate {
		return Metadata{}, nodeError(idField.value, "duplicate audit id")
	}
	seenIDs[id] = struct{}{}

	enabled := true
	if field, ok := fields["enabled"]; ok {
		value, err := boolValue(field.value, "enabled")
		if err != nil {
			return Metadata{}, err
		}
		enabled = value
	}

	if builtin {
		return Metadata{ID: id, Enabled: enabled}, nil
	}

	passField, err := requireField(fields, node, "pass_when")
	if err != nil {
		return Metadata{}, err
	}
	passWhen, err := stringValue(passField.value, "pass_when")
	if err != nil {
		return Metadata{}, err
	}
	if strings.TrimSpace(passWhen) == "" {
		return Metadata{}, nodeError(passField.value, "pass_when must not be blank")
	}

	severityField, err := requireField(fields, node, "severity")
	if err != nil {
		return Metadata{}, err
	}
	severity, err := stringValue(severityField.value, "severity")
	if err != nil {
		return Metadata{}, err
	}
	switch severity {
	case "high", "medium", "low":
	default:
		return Metadata{}, nodeError(severityField.value, "severity must be high, medium, or low")
	}

	recommendation := ""
	if field, ok := fields["recommendation"]; ok {
		value, err := stringValue(field.value, "recommendation")
		if err != nil {
			return Metadata{}, err
		}
		if err := rejectTemplate(field.value, value); err != nil {
			return Metadata{}, err
		}
		if !validTextField(value, maxRecommendationRunes, false) {
			return Metadata{}, nodeError(field.value, "invalid recommendation")
		}
		recommendation = value
	}

	return Metadata{
		ID:             id,
		Enabled:        enabled,
		PassWhen:       passWhen,
		Severity:       severity,
		Recommendation: recommendation,
	}, nil
}

func convertValue(node *yaml.Node) (any, error) {
	switch node.Kind {
	case yaml.MappingNode:
		out := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			value, err := convertValue(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[key.Value] = value
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			value, err := convertValue(child)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str":
			if err := rejectTemplate(node, node.Value); err != nil {
				return nil, err
			}
			return node.Value, nil
		case "!!bool", "!!int", "!!float":
			var value any
			if err := node.Decode(&value); err != nil {
				return nil, nodeError(node, "invalid scalar value")
			}
			switch typed := value.(type) {
			case bool, int, int64, uint64, string:
				return typed, nil
			case float64:
				if math.IsNaN(typed) || math.IsInf(typed, 0) {
					return nil, nodeError(node, "non-finite numbers are not allowed")
				}
				return typed, nil
			default:
				return nil, nodeError(node, "unsupported scalar value")
			}
		default:
			return nil, nodeError(node, "unsupported scalar value")
		}
	default:
		return nil, nodeError(node, "unsupported value")
	}
}

// checkTree enforces structural limits and rejects YAML features that make a
// plan non-static before any field-specific parsing happens.
func checkTree(node *yaml.Node, depth int) error {
	if node == nil {
		return errorAt(1, 1, "invalid YAML structure")
	}
	if depth > maxNestingDepth {
		return nodeError(node, "document nesting exceeds the limit")
	}
	if node.Kind == yaml.AliasNode || node.Anchor != "" {
		return nodeError(node, "anchors and aliases are not allowed")
	}

	switch node.Kind {
	case yaml.DocumentNode:
		if node.Tag != "" {
			return nodeError(node, "unsupported YAML tag")
		}
		if len(node.Content) != 1 {
			return nodeError(node, "invalid document structure")
		}
		return checkTree(node.Content[0], depth+1)
	case yaml.MappingNode:
		if node.Tag != "!!map" {
			return nodeError(node, "unsupported YAML tag")
		}
		seenKeys := make(map[string]struct{}, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			value := node.Content[i+1]
			if key == nil || value == nil {
				return nodeError(node, "invalid mapping")
			}
			if key.Kind == yaml.AliasNode || key.Anchor != "" {
				return nodeError(key, "anchors and aliases are not allowed")
			}
			if key.Tag == "!!merge" {
				return nodeError(key, "merge keys are not allowed")
			}
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return nodeError(key, "mapping keys must be strings")
			}
			if containsTemplate(key.Value) {
				return nodeError(key, "dynamic templates are not allowed")
			}
			if _, duplicate := seenKeys[key.Value]; duplicate {
				return nodeError(key, "duplicate field")
			}
			seenKeys[key.Value] = struct{}{}
			if err := checkTree(value, depth+1); err != nil {
				return err
			}
		}
		return nil
	case yaml.SequenceNode:
		if node.Tag != "!!seq" {
			return nodeError(node, "unsupported YAML tag")
		}
		for _, child := range node.Content {
			if err := checkTree(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str", "!!bool", "!!int", "!!float":
			return nil
		case "!!null":
			return nodeError(node, "null values are not allowed")
		case "!!merge":
			return nodeError(node, "merge keys are not allowed")
		default:
			return nodeError(node, "unsupported YAML tag")
		}
	default:
		return nodeError(node, "unsupported YAML node")
	}
}

type fieldEntry struct {
	key   *yaml.Node
	value *yaml.Node
}

func readFields(node *yaml.Node, kind string, allowed ...string) (map[string]fieldEntry, error) {
	if node.Kind != yaml.MappingNode {
		return nil, nodeError(node, "expected a mapping for %s", kind)
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		allowedSet[name] = struct{}{}
	}
	fields := make(map[string]fieldEntry, len(allowed))
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i]
		value := node.Content[i+1]
		if _, ok := allowedSet[key.Value]; !ok {
			return nil, nodeError(key, "unknown field in %s", kind)
		}
		fields[key.Value] = fieldEntry{key: key, value: value}
	}
	return fields, nil
}

func requireField(fields map[string]fieldEntry, parent *yaml.Node, name string) (fieldEntry, error) {
	field, ok := fields[name]
	if !ok {
		return fieldEntry{}, nodeError(parent, "missing required field: %s", name)
	}
	return field, nil
}

func findMappingValue(node *yaml.Node, name string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == name {
			return node.Content[i+1]
		}
	}
	return nil
}

func stringValue(node *yaml.Node, field string) (string, error) {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
		return "", nodeError(node, "%s must be a string", field)
	}
	return node.Value, nil
}

func nonBlankString(node *yaml.Node, field string) (string, error) {
	value, err := stringValue(node, field)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(value) == "" {
		return "", nodeError(node, "%s must not be blank", field)
	}
	if !validTextField(value, maxSummaryRunes, true) {
		return "", nodeError(node, "invalid %s", field)
	}
	if err := rejectTemplate(node, value); err != nil {
		return "", err
	}
	return value, nil
}

func boolValue(node *yaml.Node, field string) (bool, error) {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
		return false, nodeError(node, "%s must be a boolean", field)
	}
	var value bool
	if err := node.Decode(&value); err != nil {
		return false, nodeError(node, "%s must be a boolean", field)
	}
	return value, nil
}

func rejectTemplate(node *yaml.Node, value string) error {
	if containsTemplate(value) {
		return nodeError(node, "dynamic templates are not allowed")
	}
	return nil
}

func containsTemplate(value string) bool {
	return strings.Contains(value, "{{") || strings.Contains(value, "{%")
}

func yamlSyntaxError(err error) error {
	line := 1
	if match := yamlLinePattern.FindStringSubmatch(err.Error()); len(match) == 2 {
		if parsed, parseErr := strconv.Atoi(match[1]); parseErr == nil && parsed > 0 {
			line = parsed
		}
	}
	return errorAt(line, 1, "invalid YAML syntax")
}

func nodeError(node *yaml.Node, format string, args ...any) error {
	line, column := nodePosition(node)
	return errorAt(line, column, format, args...)
}

func nodePosition(node *yaml.Node) (int, int) {
	line, column := 1, 1
	if node != nil {
		if node.Line > 0 {
			line = node.Line
		}
		if node.Column > 0 {
			column = node.Column
		}
	}
	return line, column
}

func errorAt(line, column int, format string, args ...any) error {
	return fmt.Errorf("line %d, column %d: %s", line, column, fmt.Sprintf(format, args...))
}

package sdk

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"gopkg.in/yaml.v3"
)

// AuditMigrationPreview is a read-only preview of a legacy security audit
// playbook migrated to a quick-baseline audit plan. Source is empty when no
// task can be mapped safely.
type AuditMigrationPreview struct {
	Source  string `json:"source"`
	Mapped  int    `json:"mapped"`
	Pending int    `json:"pending"`
}

type auditMigrationReference struct {
	meta   string
	checks map[string]string
}

type auditMigrationTaskKind uint8

const (
	auditMigrationTaskPending auditMigrationTaskKind = iota
	auditMigrationTaskMeta
	auditMigrationTaskMapped
)

type auditMigrationScanner struct {
	refs    auditMigrationReference
	mapped  map[string]bool
	pending int
}

// PreviewAuditMigration reads an ordinary project and the current audit policy
// without executing anything, writing data, or changing the source project.
// Only tasks exactly generated from the fixed built-in audit snippets, with a
// shape whose semantics can be preserved by a quick baseline task, are mapped.
func (a *FleetKite) PreviewAuditMigration(projectID int64, english bool) (AuditMigrationPreview, error) {
	if a == nil || a.store == nil {
		return AuditMigrationPreview{}, errors.New("audit migration preview unavailable")
	}

	a.mu.RLock()
	defer a.mu.RUnlock()

	project, err := a.store.GetProject(projectID)
	if err != nil {
		return AuditMigrationPreview{}, err
	}
	policy, err := a.store.GetSecurityAuditPolicy()
	if err != nil {
		return AuditMigrationPreview{}, errors.New("cannot load security audit policy")
	}
	if _, err := securityaudit.NormalizeAuditPolicy(policy); err != nil {
		return AuditMigrationPreview{}, errors.New("invalid security audit policy")
	}

	refs, err := buildAuditMigrationReference()
	if err != nil {
		return AuditMigrationPreview{}, errors.New("cannot prepare audit migration reference")
	}
	mapped, pending, err := auditMigrationScanSource(project.Config, refs)
	if err != nil {
		return AuditMigrationPreview{}, err
	}
	if len(mapped) == 0 {
		return AuditMigrationPreview{Source: "", Mapped: 0, Pending: pending}, nil
	}

	source, err := a.buildAuditMigrationSource(project.Name, english, policy, mapped)
	if err != nil {
		return AuditMigrationPreview{}, errors.New("cannot build audit migration preview")
	}
	return AuditMigrationPreview{Source: source, Mapped: len(mapped), Pending: pending}, nil
}

// auditMigrationReference asks the real legacy playbook generator for its
// fixed task scripts. Mapping is done by exact command content, never by task
// names or marker strings.
func buildAuditMigrationReference() (auditMigrationReference, error) {
	ids := securityaudit.BuiltinCheckIDs()
	_, source, err := securityaudit.BuildAuditPlaybook(nil, securityaudit.DefaultAuditPolicy())
	if err != nil {
		return auditMigrationReference{}, err
	}
	root, empty, err := decodeAuditMigrationYAML(source)
	if err != nil || empty {
		return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
	}
	playFields, ok := auditMigrationFields(root)
	if !ok {
		return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
	}
	plays, ok := auditMigrationSequence(playFields["plays"])
	if !ok || len(plays) != 1 {
		return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
	}
	firstPlay, ok := auditMigrationFields(plays[0])
	if !ok {
		return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
	}
	tasks, ok := auditMigrationSequence(firstPlay["tasks"])
	if !ok || len(tasks) != len(ids)+1 {
		return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
	}
	metaCommand, ok := auditMigrationTaskCommand(tasks[0])
	if !ok {
		return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
	}
	ref := auditMigrationReference{
		meta:   normalizeAuditMigrationCommand(metaCommand),
		checks: make(map[string]string, len(ids)),
	}
	if ref.meta == "" {
		return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
	}
	for i, id := range ids {
		command, ok := auditMigrationTaskCommand(tasks[i+1])
		if !ok {
			return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
		}
		command = normalizeAuditMigrationCommand(command)
		if command == "" || command == ref.meta {
			return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
		}
		if _, duplicate := ref.checks[command]; duplicate {
			return auditMigrationReference{}, errors.New("unexpected legacy audit generator output")
		}
		ref.checks[command] = id
	}
	return ref, nil
}

func auditMigrationScanSource(source string, refs auditMigrationReference) (map[string]bool, int, error) {
	root, empty, err := decodeAuditMigrationYAML(source)
	if err != nil {
		return nil, 0, err
	}
	if empty {
		return map[string]bool{}, 0, nil
	}
	scanner := &auditMigrationScanner{refs: refs, mapped: map[string]bool{}}

	switch root.Kind {
	case yaml.SequenceNode:
		for _, play := range root.Content {
			if err := scanner.scanPlay(play, false); err != nil {
				return nil, 0, err
			}
		}
	case yaml.MappingNode:
		fields, ok := auditMigrationFields(root)
		if !ok {
			return nil, 0, errors.New("cannot parse legacy audit playbook")
		}
		blocked := false
		var playsNode, rootTasks *yaml.Node
		for key, value := range fields {
			switch key {
			case "plays":
				playsNode = value
			case "tasks":
				rootTasks = value
			case "handlers":
				nodes, ok := auditMigrationTaskSequence(value)
				if !ok {
					return nil, 0, errors.New("cannot parse legacy audit playbook")
				}
				scanner.pending += len(nodes)
			case "roles":
				if value.Tag != "!!null" {
					blocked = true
					if value.Kind == yaml.SequenceNode {
						scanner.pending += len(value.Content)
					} else {
						return nil, 0, errors.New("cannot parse legacy audit playbook")
					}
				}
			case "vars", "servers", "inventory", "concurrency":
			case "gather_facts":
				if value.Tag != "!!null" && !auditMigrationBoolValue(value, false) {
					blocked = true
				}
			case "global":
				if value.Tag != "!!null" {
					blocked = true
				}
			}
		}
		if playsNode != nil {
			if playsNode.Tag != "!!null" {
				plays, ok := auditMigrationSequence(playsNode)
				if !ok {
					return nil, 0, errors.New("cannot parse legacy audit playbook")
				}
				for _, play := range plays {
					if err := scanner.scanPlay(play, blocked); err != nil {
						return nil, 0, err
					}
				}
			}
			if rootTasks != nil && rootTasks.Tag != "!!null" {
				nodes, ok := auditMigrationTaskSequence(rootTasks)
				if !ok {
					return nil, 0, errors.New("cannot parse legacy audit playbook")
				}
				scanner.pending += len(nodes)
			}
		} else if rootTasks != nil && rootTasks.Tag != "!!null" {
			nodes, ok := auditMigrationTaskSequence(rootTasks)
			if !ok {
				return nil, 0, errors.New("cannot parse legacy audit playbook")
			}
			for _, task := range nodes {
				if blocked {
					scanner.pending++
					continue
				}
				scanner.countTask(task)
			}
		}
	default:
		return nil, 0, errors.New("cannot parse legacy audit playbook")
	}

	return scanner.mapped, scanner.pending, nil
}

func (s *auditMigrationScanner) scanPlay(node *yaml.Node, blocked bool) error {
	fields, ok := auditMigrationFields(node)
	if !ok {
		return errors.New("cannot parse legacy audit playbook")
	}
	for key, value := range fields {
		switch key {
		case "name", "hosts":
			if _, ok := auditMigrationScalarString(value); !ok {
				if value.Tag != "!!null" {
					return errors.New("cannot parse legacy audit playbook")
				}
			}
		case "tasks":
		case "vars":
		case "gather_facts":
			if value.Tag != "!!null" && !auditMigrationBoolValue(value, false) {
				blocked = true
			}
		case "handlers":
			nodes, ok := auditMigrationTaskSequence(value)
			if !ok {
				return errors.New("cannot parse legacy audit playbook")
			}
			s.pending += len(nodes)
		case "roles":
			if value.Tag != "!!null" {
				blocked = true
				if value.Kind == yaml.SequenceNode {
					s.pending += len(value.Content)
				} else {
					return errors.New("cannot parse legacy audit playbook")
				}
			}
		default:
			blocked = true
		}
	}

	tasksNode, exists := fields["tasks"]
	if !exists || tasksNode.Tag == "!!null" {
		return nil
	}
	tasks, ok := auditMigrationTaskSequence(tasksNode)
	if !ok {
		return errors.New("cannot parse legacy audit playbook")
	}
	for _, task := range tasks {
		if blocked {
			s.pending++
			continue
		}
		s.countTask(task)
	}
	return nil
}

func (s *auditMigrationScanner) countTask(node *yaml.Node) {
	kind, id := s.matchTask(node)
	switch kind {
	case auditMigrationTaskMeta:
	case auditMigrationTaskMapped:
		if s.mapped[id] {
			s.pending++
			return
		}
		s.mapped[id] = true
	default:
		s.pending++
	}
}

func (s *auditMigrationScanner) matchTask(node *yaml.Node) (auditMigrationTaskKind, string) {
	fields, ok := auditMigrationFields(node)
	if !ok || len(fields) != 5 {
		return auditMigrationTaskPending, ""
	}
	for _, key := range []string{"name", "type", "changed_when", "ignore_errors", "args"} {
		if _, exists := fields[key]; !exists {
			return auditMigrationTaskPending, ""
		}
	}
	name, ok := auditMigrationScalarString(fields["name"])
	if !ok || strings.TrimSpace(name) == "" {
		return auditMigrationTaskPending, ""
	}
	taskType, ok := auditMigrationScalarString(fields["type"])
	if !ok || taskType != "shell" {
		return auditMigrationTaskPending, ""
	}
	if !auditMigrationFalseValue(fields["changed_when"]) || !auditMigrationBoolValue(fields["ignore_errors"], true) {
		return auditMigrationTaskPending, ""
	}
	args, ok := auditMigrationFields(fields["args"])
	if !ok || len(args) != 1 {
		return auditMigrationTaskPending, ""
	}
	commandNode, exists := args["command"]
	if !exists {
		return auditMigrationTaskPending, ""
	}
	command, ok := auditMigrationScalarString(commandNode)
	if !ok {
		return auditMigrationTaskPending, ""
	}
	command = normalizeAuditMigrationCommand(command)
	if command == s.refs.meta {
		return auditMigrationTaskMeta, ""
	}
	if id, matched := s.refs.checks[command]; matched {
		return auditMigrationTaskMapped, id
	}
	return auditMigrationTaskPending, ""
}

func (a *FleetKite) buildAuditMigrationSource(projectName string, english bool, policy securityaudit.AuditPolicy, mapped map[string]bool) (string, error) {
	template, err := baselineTemplate(policy, english, "quick")
	if err != nil {
		return "", err
	}
	var doc auditPlanTemplateDocument
	if err := yaml.Unmarshal([]byte(template), &doc); err != nil {
		return "", err
	}
	if len(doc.Plays) != 1 {
		return "", errors.New("unexpected audit baseline")
	}
	play := doc.Plays[0]
	tasks := make([]auditPlanTemplateTask, 0, len(mapped))
	for _, task := range play.Tasks {
		if mapped[task.Audit.ID] {
			tasks = append(tasks, task)
		}
	}
	if len(tasks) == 0 || len(tasks) != len(mapped) {
		return "", errors.New("unexpected audit baseline")
	}
	play.Tasks = tasks
	play.Name = auditMigrationPlanName(projectName, english, a.auditMigrationTakenNames())
	doc.Plays = []auditPlanTemplatePlay{play}
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}
	source := string(raw)
	if _, err := auditplan.Parse(source); err != nil {
		return "", errors.New("generated audit migration preview is invalid")
	}
	return source, nil
}

func (a *FleetKite) auditMigrationTakenNames() map[string]bool {
	taken := map[string]bool{}
	if plans, err := a.store.ListAuditPlans(); err == nil {
		for i := range plans {
			taken[plans[i].Name] = true
		}
	}
	if projects, err := a.store.ListProjects(); err == nil {
		for i := range projects {
			taken[projects[i].Name] = true
		}
	}
	return taken
}

func auditMigrationPlanName(projectName string, english bool, taken map[string]bool) string {
	suffix := "（快速体检迁移副本）"
	fallback := "旧巡检剧本"
	if english {
		suffix = " (quick audit migration copy)"
		fallback = "Legacy audit playbook"
	}
	clean := strings.ToValidUTF8(projectName, "")
	clean = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if r == '{' {
			return '('
		}
		return r
	}, clean)
	clean = strings.TrimSpace(clean)
	if clean == "" {
		clean = fallback
	}
	const maxNameRunes = 128
	baseLimit := maxNameRunes - utf8.RuneCountInString(suffix) - 8
	if baseLimit < 1 {
		baseLimit = 1
	}
	base := strings.TrimSpace(truncateAuditMigrationRunes(clean, baseLimit))
	if base == "" {
		base = fallback
	}
	candidate := base + suffix
	if !taken[candidate] {
		return candidate
	}
	for number := 2; number < 100000; number++ {
		tag := " (" + strconv.Itoa(number) + ")"
		limit := maxNameRunes - utf8.RuneCountInString(suffix) - utf8.RuneCountInString(tag)
		if limit < 1 {
			limit = 1
		}
		shortBase := strings.TrimSpace(truncateAuditMigrationRunes(clean, limit))
		if shortBase == "" {
			shortBase = fallback
		}
		candidate = shortBase + suffix + tag
		if !taken[candidate] {
			return candidate
		}
	}
	return strings.TrimSpace(truncateAuditMigrationRunes(clean, maxNameRunes-utf8.RuneCountInString(suffix))) + suffix
}

func truncateAuditMigrationRunes(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	var b strings.Builder
	count := 0
	for _, r := range value {
		if count == limit {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

func decodeAuditMigrationYAML(source string) (*yaml.Node, bool, error) {
	if strings.TrimSpace(source) == "" {
		return nil, true, nil
	}
	decoder := yaml.NewDecoder(strings.NewReader(source))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, true, nil
		}
		return nil, false, errors.New("cannot parse legacy audit playbook")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err == nil {
		return nil, false, errors.New("cannot parse legacy audit playbook")
	} else if !errors.Is(err, io.EOF) {
		return nil, false, errors.New("cannot parse legacy audit playbook")
	}
	if err := validateAuditMigrationNode(&doc, 0); err != nil {
		return nil, false, errors.New("cannot parse legacy audit playbook")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, false, errors.New("cannot parse legacy audit playbook")
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return nil, true, nil
	}
	return root, false, nil
}

func validateAuditMigrationNode(node *yaml.Node, depth int) error {
	if node == nil || depth > 64 {
		return errors.New("invalid yaml")
	}
	if node.Kind == yaml.AliasNode || node.Anchor != "" {
		return errors.New("invalid yaml")
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) != 1 {
			return errors.New("invalid yaml")
		}
		return validateAuditMigrationNode(node.Content[0], depth+1)
	case yaml.MappingNode:
		seen := make(map[string]bool, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return errors.New("invalid yaml")
			}
			if seen[key.Value] {
				return errors.New("invalid yaml")
			}
			seen[key.Value] = true
			if err := validateAuditMigrationNode(node.Content[i+1], depth+1); err != nil {
				return err
			}
		}
		return nil
	case yaml.SequenceNode:
		for _, child := range node.Content {
			if err := validateAuditMigrationNode(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str", "!!bool", "!!int", "!!float", "!!null":
			return nil
		default:
			return errors.New("unsupported scalar")
		}
	default:
		return errors.New("unsupported node")
	}
}

func auditMigrationFields(node *yaml.Node) (map[string]*yaml.Node, bool) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, false
	}
	fields := make(map[string]*yaml.Node, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return nil, false
		}
		if _, duplicate := fields[key.Value]; duplicate {
			return nil, false
		}
		fields[key.Value] = value
	}
	return fields, true
}

func auditMigrationSequence(node *yaml.Node) ([]*yaml.Node, bool) {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil, false
	}
	return node.Content, true
}

func auditMigrationTaskSequence(node *yaml.Node) ([]*yaml.Node, bool) {
	if node == nil || (node.Kind == yaml.ScalarNode && node.Tag == "!!null") {
		return nil, true
	}
	return auditMigrationSequence(node)
}

func auditMigrationScalarString(node *yaml.Node) (string, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
		return "", false
	}
	return node.Value, true
}

func auditMigrationTaskCommand(node *yaml.Node) (string, bool) {
	fields, ok := auditMigrationFields(node)
	if !ok {
		return "", false
	}
	args, ok := auditMigrationFields(fields["args"])
	if !ok {
		return "", false
	}
	return auditMigrationScalarString(args["command"])
}

func auditMigrationBoolValue(node *yaml.Node, want bool) bool {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
		return false
	}
	var value bool
	if err := node.Decode(&value); err != nil {
		return false
	}
	return value == want
}

func auditMigrationFalseValue(node *yaml.Node) bool {
	if node == nil || node.Kind != yaml.ScalarNode {
		return false
	}
	switch node.Tag {
	case "!!str":
		return node.Value == "false"
	case "!!bool":
		return auditMigrationBoolValue(node, false)
	default:
		return false
	}
}

func normalizeAuditMigrationCommand(command string) string {
	command = strings.ReplaceAll(command, "\r\n", "\n")
	return strings.TrimRight(command, "\n")
}

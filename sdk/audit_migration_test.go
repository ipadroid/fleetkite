package sdk

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
	"gopkg.in/yaml.v3"
)

func newAuditMigrationClient(t *testing.T) *FleetKite {
	t.Helper()
	client, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func auditMigrationExpectedIDs(skip ...string) []string {
	disabled := map[string]bool{}
	for _, id := range skip {
		disabled[id] = true
	}
	var out []string
	for _, id := range securityaudit.BuiltinCheckIDs() {
		if !disabled[id] {
			out = append(out, id)
		}
	}
	return out
}

func auditMigrationPlanIDs(plan auditplan.Plan) []string {
	ids := make([]string, 0, len(plan.Tasks))
	for _, task := range plan.Tasks {
		ids = append(ids, task.Audit.ID)
	}
	return ids
}

func assertAuditMigrationTasks(t *testing.T, plan auditplan.Plan, want []string) {
	t.Helper()
	if len(plan.Tasks) != len(want) {
		t.Fatalf("mapped tasks = %d, want %d: %v", len(plan.Tasks), len(want), auditMigrationPlanIDs(plan))
	}
	got := auditMigrationPlanIDs(plan)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mapped IDs = %v, want %v", got, want)
		}
		task := plan.Tasks[i]
		if task.Type != "audit_check" || task.Builtin.Check != want[i] || task.Audit.ID != want[i] {
			t.Fatalf("unexpected migrated task %d: %+v", i, task)
		}
	}
}

func assertAuditMigrationNoLegacyContent(t *testing.T, source string, secrets ...string) {
	t.Helper()
	forbidden := append([]string{
		"===FK_AUDIT", "shell", "command:", "changed_when", "ignore_errors",
		"采集主机基础信息", "CUSTOM_SECRET", "LEGACY_COMMAND_SECRET", "TOPSECRET",
	}, secrets...)
	for _, text := range forbidden {
		if strings.Contains(source, text) {
			t.Fatalf("migration preview leaked legacy content %q:\n%s", text, source)
		}
	}
}

func auditMigrationNode(t *testing.T, text string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) != 1 {
			t.Fatalf("unexpected document node: %+v", doc)
		}
		return doc.Content[0]
	}
	return &doc
}

func auditMigrationMapValue(t *testing.T, node *yaml.Node, key string) *yaml.Node {
	t.Helper()
	if node == nil || node.Kind != yaml.MappingNode {
		t.Fatalf("expected mapping while looking up %q", key)
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	t.Fatalf("mapping has no key %q", key)
	return nil
}

func auditMigrationSetMapValue(t *testing.T, node *yaml.Node, key string, value *yaml.Node) {
	t.Helper()
	if node == nil || node.Kind != yaml.MappingNode {
		t.Fatalf("expected mapping while setting %q", key)
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content[i+1] = value
			return
		}
	}
	node.Content = append(node.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		value,
	)
}

func TestAuditMigrationPreviewRealGenerator(t *testing.T) {
	t.Run("all-eight-default", func(t *testing.T) {
		client := newAuditMigrationClient(t)
		_, legacy, err := securityaudit.BuildAuditPlaybook(
			[]securityaudit.RemediationHost{{HostID: 1, Name: "noble", IP: "192.0.2.10", Port: 22, User: "ops"}},
			securityaudit.DefaultAuditPolicy(),
		)
		if err != nil {
			t.Fatalf("BuildAuditPlaybook: %v", err)
		}
		projectID, err := client.CreateProject(&Project{Name: "legacy-audit", Config: legacy})
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}

		preview, err := client.PreviewAuditMigration(projectID, false)
		if err != nil {
			t.Fatalf("PreviewAuditMigration: %v", err)
		}
		wantIDs := auditMigrationExpectedIDs()
		if preview.Mapped != len(wantIDs) || preview.Pending != 0 || preview.Source == "" {
			t.Fatalf("unexpected preview counts: %+v", preview)
		}
		plan, err := auditplan.Parse(preview.Source)
		if err != nil {
			t.Fatalf("auditplan.Parse rejected migration preview: %v", err)
		}
		assertAuditMigrationTasks(t, plan, wantIDs)
		if plan.Name == "legacy-audit" || !strings.Contains(plan.Name, "legacy-audit") {
			t.Fatalf("migration plan needs a clear new name, got %q", plan.Name)
		}
		if strings.Contains(preview.Source, "192.0.2.10") {
			t.Fatalf("migration preview copied the old host selector:\n%s", preview.Source)
		}
		assertAuditMigrationNoLegacyContent(t, preview.Source)

		// Preview is read-only and must not alter the project or create plans.
		saved, err := client.GetProject(projectID)
		if err != nil {
			t.Fatalf("GetProject: %v", err)
		}
		if saved.Config != legacy {
			t.Fatal("migration preview modified the source project")
		}
		if plans, err := client.ListAuditPlans(); err != nil || len(plans) != 0 {
			t.Fatalf("migration preview created audit plans: %v, %v", plans, err)
		}
		if projects, err := client.ListProjects(); err != nil || len(projects) != 1 {
			t.Fatalf("unexpected project list after preview: %v, %v", projects, err)
		}
	})

	t.Run("current-policy-and-english", func(t *testing.T) {
		client := newAuditMigrationClient(t)
		policy := securityaudit.DefaultAuditPolicy()
		policy.DisabledChecks = []string{securityaudit.FindingPendingUpdates}
		policy.AllowedPorts = []int{22, 443}
		policy.SSHBruteforceHigh = 500
		policy.SSHBruteforceMedium = 50
		policy.DiskHighPercent = 88
		policy.DiskMediumPercent = 72
		policy.MemHighPercent = 77
		policy.MemMediumPercent = 66
		policy.HighCPUPercent = 93
		policy.ExposedPortsMediumCount = 3
		if err := client.Store().SaveSecurityAuditPolicy(policy); err != nil {
			t.Fatalf("SaveSecurityAuditPolicy: %v", err)
		}
		_, legacy, err := securityaudit.BuildAuditPlaybook(
			[]securityaudit.RemediationHost{{HostID: 1, Name: "noble", IP: "192.0.2.11", Port: 22, User: "ops"}},
			policy,
		)
		if err != nil {
			t.Fatalf("BuildAuditPlaybook: %v", err)
		}
		projectID, err := client.CreateProject(&Project{Name: "legacy-en", Config: legacy})
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}

		zh, err := client.PreviewAuditMigration(projectID, false)
		if err != nil {
			t.Fatalf("PreviewAuditMigration zh: %v", err)
		}
		en, err := client.PreviewAuditMigration(projectID, true)
		if err != nil {
			t.Fatalf("PreviewAuditMigration en: %v", err)
		}
		wantIDs := auditMigrationExpectedIDs(securityaudit.FindingPendingUpdates)
		for name, preview := range map[string]AuditMigrationPreview{"zh": zh, "en": en} {
			if preview.Mapped != len(wantIDs) || preview.Pending != 0 || preview.Source == "" {
				t.Fatalf("%s preview counts: %+v", name, preview)
			}
			plan, err := auditplan.Parse(preview.Source)
			if err != nil {
				t.Fatalf("%s auditplan.Parse: %v", name, err)
			}
			assertAuditMigrationTasks(t, plan, wantIDs)
			assertAuditMigrationNoLegacyContent(t, preview.Source)
			if plan.Tasks[1].Builtin.SSHMedium != 50 || plan.Tasks[1].Builtin.SSHHigh != 500 {
				t.Fatalf("%s lost ssh thresholds: %+v", name, plan.Tasks[1].Builtin)
			}
			if len(plan.Tasks[2].Builtin.AllowedPorts) != 2 || plan.Tasks[2].Builtin.AllowedPorts[0] != 22 || plan.Tasks[2].Builtin.AllowedPorts[1] != 443 || plan.Tasks[2].Builtin.PortCount != 3 {
				t.Fatalf("%s lost exposed_ports policy: %+v", name, plan.Tasks[2].Builtin)
			}
			if plan.Tasks[3].Builtin.Check != "firewall_fail2ban" || plan.Tasks[5].Builtin.CPU != 93 {
				t.Fatalf("%s lost builtin check mapping: %+v", name, plan.Tasks)
			}
			health := plan.Tasks[6].Builtin.Health
			if health.DiskMediumPercent != 72 || health.DiskHighPercent != 88 || health.MemMediumPercent != 66 || health.MemHighPercent != 77 {
				t.Fatalf("%s lost health thresholds: %+v", name, health)
			}
		}
		if !strings.Contains(zh.Source, "快速体检迁移副本") || strings.Contains(zh.Source, "quick audit migration copy") {
			t.Fatalf("unexpected zh plan name:\n%s", zh.Source)
		}
		for _, r := range en.Source {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("english preview contains Chinese text %q:\n%s", r, en.Source)
			}
		}
		if strings.Contains(en.Source, "快速体检迁移副本") {
			t.Fatalf("english preview contains Chinese plan suffix:\n%s", en.Source)
		}
	})
}

func TestAuditMigrationPreviewMixedAndUnknown(t *testing.T) {
	t.Run("mixed-safe-tampered-custom", func(t *testing.T) {
		client := newAuditMigrationClient(t)
		_, legacy, err := securityaudit.BuildAuditPlaybook(
			[]securityaudit.RemediationHost{{HostID: 1, Name: "noble", IP: "192.0.2.12", Port: 22, User: "ops"}},
			securityaudit.DefaultAuditPolicy(),
		)
		if err != nil {
			t.Fatalf("BuildAuditPlaybook: %v", err)
		}
		root := auditMigrationNode(t, legacy)
		plays := auditMigrationMapValue(t, root, "plays")
		play := plays.Content[0]
		tasks := auditMigrationMapValue(t, play, "tasks")
		if len(tasks.Content) != 9 {
			t.Fatalf("legacy generator tasks = %d, want meta + 8", len(tasks.Content))
		}

		// Tamper one fixed script with an appended command.
		args := auditMigrationMapValue(t, tasks.Content[3], "args")
		command := auditMigrationMapValue(t, args, "command")
		command.Value = command.Value + "echo LEGACY_COMMAND_SECRET_123\n"
		// Add execution controls that a quick baseline task cannot preserve.
		auditMigrationSetMapValue(t, tasks.Content[5], "when", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "false"})
		auditMigrationSetMapValue(t, tasks.Content[6], "become", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		// A duplicate exact built-in task cannot map twice to one check ID.
		tasks.Content = append(tasks.Content, tasks.Content[1])
		// Marker/name spoofing with a custom command must stay pending.
		custom := auditMigrationNode(t, `- name: "采集 SSH 服务安全配置 (ssh_config)"
  type: shell
  changed_when: "false"
  ignore_errors: true
  args:
    command: |
      echo "===FK_AUDIT:ssh_config==="
      echo "CUSTOM_SECRET_TOKEN_abc"
`)
		if custom.Kind != yaml.SequenceNode {
			t.Fatalf("unexpected custom task node: %+v", custom)
		}
		tasks.Content = append(tasks.Content, custom.Content...)

		mixed, err := yaml.Marshal(root)
		if err != nil {
			t.Fatalf("yaml.Marshal mixed: %v", err)
		}
		projectID, err := client.CreateProject(&Project{Name: "mixed-audit", Config: string(mixed)})
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}
		preview, err := client.PreviewAuditMigration(projectID, false)
		if err != nil {
			t.Fatalf("PreviewAuditMigration: %v", err)
		}
		if preview.Mapped != 5 || preview.Pending != 5 {
			t.Fatalf("mixed preview = %+v, want mapped=5 pending=5", preview)
		}
		plan, err := auditplan.Parse(preview.Source)
		if err != nil {
			t.Fatalf("auditplan.Parse: %v", err)
		}
		assertAuditMigrationTasks(t, plan, []string{
			securityaudit.FindingSSHConfig,
			securityaudit.FindingSSHBruteforce,
			securityaudit.FindingFirewallFail2ban,
			securityaudit.FindingSystemHealth,
			securityaudit.FindingPendingUpdates,
		})
		assertAuditMigrationNoLegacyContent(t, preview.Source, "LEGACY_COMMAND_SECRET_123", "CUSTOM_SECRET_TOKEN_abc")
		encoded, err := json.Marshal(preview)
		if err != nil {
			t.Fatalf("json.Marshal preview: %v", err)
		}
		for _, secret := range []string{"LEGACY_COMMAND_SECRET_123", "CUSTOM_SECRET_TOKEN_abc", "===FK_AUDIT"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("preview JSON leaked %q", secret)
			}
		}
		saved, err := client.GetProject(projectID)
		if err != nil || saved.Config != string(mixed) {
			t.Fatalf("mixed source project changed: %v", err)
		}
	})

	t.Run("unknown-only-returns-empty-source", func(t *testing.T) {
		client := newAuditMigrationClient(t)
		config := `vars:
  legacy_secret: "TOPSECRET_VAR_VALUE"
plays:
  - name: custom audit
    hosts: all
    gather_facts: false
    tasks:
      - name: "采集 SSH 服务安全配置 (ssh_config)"
        type: shell
        changed_when: "false"
        ignore_errors: true
        args:
          command: |
            echo "===FK_AUDIT:ssh_config==="
            echo "CUSTOM_SECRET_COMMAND"
      - name: "custom restricted"
        type: shell
        when: false
        args:
          command: "echo {{ legacy_secret }}"
`
		projectID, err := client.CreateProject(&Project{Name: "custom-only", Config: config})
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}
		preview, err := client.PreviewAuditMigration(projectID, false)
		if err != nil {
			t.Fatalf("PreviewAuditMigration: %v", err)
		}
		if preview.Source != "" || preview.Mapped != 0 || preview.Pending != 2 {
			t.Fatalf("unknown-only preview = %+v, want empty source mapped=0 pending=2", preview)
		}
		encoded, err := json.Marshal(preview)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		for _, secret := range []string{"TOPSECRET_VAR_VALUE", "CUSTOM_SECRET_COMMAND", "===FK_AUDIT", "{{ legacy_secret }}"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("empty preview leaked %q: %s", secret, encoded)
			}
		}
	})

	t.Run("empty-and-malformed", func(t *testing.T) {
		client := newAuditMigrationClient(t)
		emptyID, err := client.CreateProject(&Project{Name: "empty-audit", Config: ""})
		if err != nil {
			t.Fatalf("CreateProject empty: %v", err)
		}
		preview, err := client.PreviewAuditMigration(emptyID, false)
		if err != nil || preview != (AuditMigrationPreview{}) {
			t.Fatalf("empty project preview = %+v, err=%v", preview, err)
		}
		badID, err := client.CreateProject(&Project{Name: "bad-audit", Config: "plays: [\n  secret: TOPSECRET_BAD_YAML\n"})
		if err != nil {
			t.Fatalf("CreateProject bad: %v", err)
		}
		badPreview, err := client.PreviewAuditMigration(badID, false)
		if err == nil || badPreview != (AuditMigrationPreview{}) {
			t.Fatalf("malformed project preview = %+v, err=%v", badPreview, err)
		}
		if strings.Contains(err.Error(), "TOPSECRET_BAD_YAML") {
			t.Fatalf("parse error leaked secret: %v", err)
		}
	})
}

func TestAuditMigrationPreviewOfflineAndCompatibility(t *testing.T) {
	client := newAuditMigrationClient(t)

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	if _, err := client.CreateHost(&Host{Name: "audit-probe", IP: "127.0.0.1", Port: port, User: "ops", Password: "fixture-password"}); err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_ = conn.Close()
			accepted <- struct{}{}
		}
	}()

	_, legacy, err := securityaudit.BuildAuditPlaybook(nil, securityaudit.DefaultAuditPolicy())
	if err != nil {
		t.Fatalf("BuildAuditPlaybook: %v", err)
	}
	marker := filepath.Join(t.TempDir(), "must-not-exist")
	config := legacy + `      - name: "custom local marker"
        type: shell
        changed_when: "false"
        ignore_errors: true
        args:
          command: "touch ` + marker + `"
`
	// The appended task must stay under the generated tasks list; comments at
	// the end of the generated playbook do not terminate the YAML sequence.
	projectID, err := client.CreateProject(&Project{Name: "offline-audit", Config: config})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	beforePlans, err := client.ListAuditPlans()
	if err != nil {
		t.Fatalf("ListAuditPlans: %v", err)
	}
	preview, err := client.PreviewAuditMigration(projectID, false)
	if err != nil {
		t.Fatalf("PreviewAuditMigration: %v", err)
	}
	if preview.Mapped != len(securityaudit.BuiltinCheckIDs()) || preview.Pending != 1 || preview.Source == "" {
		t.Fatalf("offline preview = %+v", preview)
	}
	select {
	case <-accepted:
		t.Fatal("migration preview connected to the configured host")
	case <-time.After(150 * time.Millisecond):
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("migration preview executed a legacy command: %v", err)
	}
	saved, err := client.GetProject(projectID)
	if err != nil || saved.Config != config {
		t.Fatalf("offline preview mutated project: %v", err)
	}
	afterPlans, err := client.ListAuditPlans()
	if err != nil || len(afterPlans) != len(beforePlans) {
		t.Fatalf("offline preview changed audit plans: %v, %v", afterPlans, err)
	}

	// Restricted audit plans are not ordinary projects and cannot be migrated as legacy playbooks.
	restrictedID, err := client.Store().CreateAuditPlan(&store.Project{Name: "restricted-audit", Config: "plays: []\n"})
	if err != nil {
		t.Fatalf("CreateAuditPlan: %v", err)
	}
	if preview, err := client.PreviewAuditMigration(restrictedID, false); err == nil || preview != (AuditMigrationPreview{}) {
		t.Fatalf("audit plan was treated as an ordinary project: %+v, %v", preview, err)
	}
	if preview, err := client.PreviewAuditMigration(999999, false); err == nil || preview != (AuditMigrationPreview{}) {
		t.Fatalf("missing project was accepted: %+v, %v", preview, err)
	}

	// Compatibility: legacy root play lists, long/template-like project names,
	// and a name collision must still produce a parseable, non-colliding plan.
	root := auditMigrationNode(t, legacy)
	rootPlays := auditMigrationMapValue(t, root, "plays")
	rootList, err := yaml.Marshal(rootPlays)
	if err != nil {
		t.Fatalf("yaml.Marshal plays: %v", err)
	}
	longName := strings.Repeat("迁移剧本", 40) + "{{secret}}"
	longID, err := client.CreateProject(&Project{Name: longName, Config: string(rootList)})
	if err != nil {
		t.Fatalf("CreateProject long: %v", err)
	}
	first, err := client.PreviewAuditMigration(longID, false)
	if err != nil {
		t.Fatalf("PreviewAuditMigration long: %v", err)
	}
	firstPlan, err := auditplan.Parse(first.Source)
	if err != nil {
		t.Fatalf("auditplan.Parse long: %v", err)
	}
	if firstPlan.Name == longName || utf8.RuneCountInString(firstPlan.Name) > 128 || strings.Contains(firstPlan.Name, "{{") || strings.Contains(firstPlan.Name, "{%") {
		t.Fatalf("invalid migration plan name %q", firstPlan.Name)
	}
	if first.Mapped != len(securityaudit.BuiltinCheckIDs()) || first.Pending != 0 {
		t.Fatalf("root-list preview = %+v", first)
	}
	if _, err := client.Store().CreateAuditPlan(&store.Project{Name: firstPlan.Name, Config: "plays: []\n"}); err != nil {
		t.Fatalf("CreateAuditPlan collision fixture: %v", err)
	}
	second, err := client.PreviewAuditMigration(longID, false)
	if err != nil {
		t.Fatalf("PreviewAuditMigration collision: %v", err)
	}
	secondPlan, err := auditplan.Parse(second.Source)
	if err != nil {
		t.Fatalf("auditplan.Parse collision: %v", err)
	}
	if secondPlan.Name == firstPlan.Name {
		t.Fatalf("migration preview reused an existing plan name %q", secondPlan.Name)
	}
	if utf8.RuneCountInString(secondPlan.Name) > 128 || strings.Contains(secondPlan.Name, "{{") {
		t.Fatalf("invalid collision plan name %q", secondPlan.Name)
	}
}

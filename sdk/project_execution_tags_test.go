package sdk

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestListProjectExecutionTags(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	workspace := t.TempDir()
	if err := client.UpdateGlobalConfig(&GlobalConfig{WorkspaceDir: workspace}); err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{
		"tasks/entry.yml":             "- {type: debug, tags: [workspace-shadowed]}\n",
		"tasks/unrelated.yml":         "- {type: debug, tags: [unreachable]}\n",
		"roles/common/tasks/main.yml": "- {type: debug, tags: [public-shadowed]}\n",
		"roles/extra/tasks/alternate.yaml": `- type: include_tasks
  tags: [alternate]
  args: {file: more.yml}
`,
		"roles/extra/tasks/more.yml":    "- {type: debug, tags: [role-child]}\n",
		"roles/extra/tasks/main.yml":    "- {type: debug, tags: [unused-main]}\n",
		"roles/extra/handlers/main.yml": "- {type: debug, tags: [unused-handler]}\n",
		"roles/extra/handlers/alt.yaml": "- {type: debug, tags: [role-handler]}\n",
	}
	for file, body := range fixtures {
		writeRoleFixture(t, filepath.Join(workspace, file), body)
	}

	id, err := client.CreateProject(&Project{Name: "Execution tags", Config: `- hosts: all
  roles: [common]
  tasks:
    - {type: debug, tags: [inline, shared]}
    - {type: include_tasks, tags: [shared], args: {file: tasks/entry.yml}}
    - {type: include_tasks, args: {file: "tasks/{{ variable }}.yml"}}
    - type: block
      block: [{type: debug, tags: [nested]}]
      rescue: [{type: debug, tags: [recovery]}]
      always: [{type: debug, tags: [finally]}]
  handlers: [{type: debug, tags: [inline-handler]}]
- hosts: all
  tasks:
    - {type: include_role, args: {name: extra, tasks_from: alternate, handlers_from: alt}}
    - {type: debug, tags: [second-play]}
`})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectRole(id, "common", true, &ProjectRoleFiles{
		TasksContent: "- {type: debug, tags: [private-role]}\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectTaskFile(id, "tasks/entry.yml", `- {type: include_tasks, args: {file: next.yml}}
- {type: debug, tags: [private-task, shared]}
`, true); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveProjectTaskFile(id, "tasks/next.yml", `- {type: include_tasks, args: {file: entry.yml}}
- {type: debug, tags: [included]}
`, true); err != nil {
		t.Fatal(err)
	}

	tags, err := client.ListProjectExecutionTags(id)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"alternate", "always", "finally", "included", "inline", "inline-handler", "nested", "private-role",
		"private-task", "recovery", "role-child", "role-handler", "second-play", "shared", "untagged"}
	if !slices.Equal(tags, want) {
		t.Fatalf("tags = %v, want %v", tags, want)
	}
}

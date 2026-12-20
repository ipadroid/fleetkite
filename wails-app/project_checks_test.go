package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/sdk"
)

func TestDesktopRecheckPluginChange(t *testing.T) {
	app, done := setupTestApp(t)
	defer done()
	dir := filepath.Join("..", "examples", "plugins", "service-status")
	first, err := app.sdk.InstallPlugin(dir)
	if err != nil {
		t.Fatal(err)
	}
	candidate := t.TempDir()
	for _, file := range []string{"manifest.yaml", "index.js"} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if file == "manifest.yaml" {
			data = []byte(strings.NewReplacer("0.1.0", "0.2.0", "maxLength: 256", "maxLength: 32").Replace(string(data)))
		}
		if err := os.WriteFile(filepath.Join(candidate, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	next, err := app.sdk.InstallPlugin(candidate)
	if err != nil {
		t.Fatal(err)
	}
	project := &sdk.Project{Name: "preview", Config: "tasks: [{type: fleetkite/service-status, args: {unit: ok.service}}]"}
	id, err := app.sdk.CreateProject(project)
	if err != nil {
		t.Fatal(err)
	}
	name := first.Info.Name
	if err := app.ChangeProjectPlugin(id, name, "", first.Info.SHA256); err != nil {
		t.Fatal(err)
	}
	report, err := app.PreviewPluginChange(id, name, next.Info.SHA256)
	if err != nil || report.Checked != 1 || report.HasErrors() {
		t.Fatalf("%+v %v", report, err)
	}
	// A separate edit between preview and confirmation invalidates the candidate.
	saved := project.Config
	project.Config = strings.Replace(saved, "ok.service", strings.Repeat("x", 40), 1)
	if err := app.sdk.UpdateProject(id, project); err != nil {
		t.Fatal(err)
	}
	if err := app.ChangeProjectPlugin(id, name, first.Info.SHA256, next.Info.SHA256); err == nil {
		t.Fatal("confirmed a stale preview")
	}
	project.Config = saved
	if err := app.sdk.UpdateProject(id, project); err != nil {
		t.Fatal(err)
	}
	if err := app.sdk.ApprovePlugin(name, next.Info.SHA256, nil); err != nil {
		t.Fatal(err)
	}
	if report, err := app.PreviewPluginChange(id, name, next.Info.SHA256); err != nil || !report.Approved {
		t.Fatalf("%+v %v", report, err)
	}
	if err := app.sdk.RevokePlugin(name, next.Info.SHA256); err != nil {
		t.Fatal(err)
	}
	if err := app.UpgradeProjectPlugin(id, name, first.Info.SHA256, next.Info.SHA256); err == nil || !strings.Contains(err.Error(), "approved") {
		t.Fatalf("revoked batch upgrade: %v", err)
	}
	if err := app.ChangeProjectPlugin(id, name, first.Info.SHA256, next.Info.SHA256); err != nil {
		t.Fatal(err)
	}
	after, err := app.PreflightProject(id)
	if err != nil || !after.HasErrors() {
		t.Fatal("missing approval not detected", err)
	}
	if err := app.ChangeProjectPlugin(id, name, next.Info.SHA256, first.Info.SHA256); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopPublicRoleConflict(t *testing.T) {
	app, done := setupTestApp(t)
	defer done()
	id, err := app.CreateRole(&sdk.Role{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SavePublicRoleFile(id, "tasks", "main.yml", "- type: debug", true); err != nil {
		t.Fatal(err)
	}
	changes := []sdk.RoleFileChange{
		{Section: "vars", Path: "main.yml", Missing: true, Content: "text: ok"},
		{Section: "tasks", Path: "main.yml", Base: "changed", Content: "- type: setup"},
	}
	if err := app.SavePublicRoleChanges(id, changes); !errors.Is(err, sdk.ErrProjectEditConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	if _, err := app.ReadPublicRoleFile(id, "vars", "main.yml"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial write: %v", err)
	}
	changes[1].Base = "- type: debug"
	if err := app.SavePublicRoleChanges(id, changes); err != nil {
		t.Fatal(err)
	}
	if role, err := app.sdk.GetRole(id); err != nil || role.VarsPath == "" {
		t.Fatalf("missing role metadata %v", err)
	}
}

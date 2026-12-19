package sdk

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestTargetInputPreviewAndExecution(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	project := &store.Project{Name: "Target input", Config: "tasks: [{type: debug}]"}
	id, err := client.Store().CreateProject(project)
	if err != nil {
		t.Fatal(err)
	}
	project.ID = id
	for _, tc := range []struct{ document, field string }{
		{"global: [bad]", "global"},
		{"global: {default_port: '2201'}", "global.default_port"},
		{"servers: [{ip: node, port: 22.0}]", "servers[0].port"},
		{"servers: [{ip: node, groups: [web, 123]}]", "servers[0].groups[1]"},
		{"plays: [{hosts: [web], tasks: [{type: debug}]}]", "plays[0].hosts"},
	} {
		project.Config = tc.document + "\ntasks: [{type: debug}]"
		_, previewErr := client.PreviewProjectTargets(id, 0, project.Config)
		_, executionErr := buildTestConfig(t, client, project)
		for _, err := range []error{previewErr, executionErr} {
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Errorf("%s: preview %v, execution %v", tc.field, previewErr, executionErr)
				break
			}
		}
	}
}

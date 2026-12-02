package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/ipadroid/fleetkite/internal/workflow"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (c cli) mcp(ctx context.Context, args []string) int {
	fs := c.flags("mcp")
	if goOn, code := c.parse(fs, args); !goOn {
		return code
	}
	if fs.NArg() > 0 {
		return c.errorf(exitUsage, "mcp takes no positional arguments")
	}
	server := newMCPServer()
	if err := server.Run(ctx, &mcp.StdioTransport{MaxLineLength: 4 << 20}); err != nil &&
		!errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		return c.errorf(exitFailed, "MCP: %v", err)
	}
	return 0
}

func readOnlyTool(name, description string) *mcp.Tool {
	openWorld := false
	return &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: true, OpenWorldHint: &openWorld, IdempotentHint: true,
	}}
}

func newMCPServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "fleetkite", Title: "FleetKite", Version: currentVersion().Version},
		&mcp.ServerOptions{Instructions: "Start with list_plugins, then describe_plugin. Validate candidate playbooks with validate_playbook. Templates produce drafts for human review. The tools analyze supplied text and metadata offline."})

	mcp.AddTool(server, readOnlyTool("list_plugins", "List registered plugins, include directives, and check-mode support."),
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			list, err := workflow.PluginCatalogue(extension.DefaultStore(), "")
			if err != nil {
				return nil, nil, err
			}
			return nil, map[string]any{"plugins": workflow.PluginList(list)}, nil
		})
	type pluginInput struct {
		Name    string `json:"name" jsonschema:"Plugin name from list_plugins"`
		Version string `json:"version,omitempty" jsonschema:"Exact installed external plugin version"`
		SHA256  string `json:"sha256,omitempty" jsonschema:"Exact installed external plugin digest"`
	}
	mcp.AddTool(server, readOnlyTool("describe_plugin", "Get arguments, defaults, check-mode behavior and a valid task example."),
		func(_ context.Context, _ *mcp.CallToolRequest, input pluginInput) (*mcp.CallToolResult, any, error) {
			if extension.ValidID(input.Name) {
				bundle, err := extension.DefaultStore().Select(input.Name, input.Version, input.SHA256)
				if err != nil {
					return nil, nil, err
				}
				return nil, workflow.ExternalPluginInfo(bundle), nil
			}
			info, ok := workflow.DescribePlugin(input.Name)
			if !ok {
				return nil, nil, fmt.Errorf("unknown plugin %q; use list_plugins", input.Name)
			}
			return nil, info, nil
		})
	mcp.AddTool(server, readOnlyTool("describe_cli", "Show CLI commands, automation options, exit codes and common playbook task fields."),
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return nil, (cli{}).commandSchema(), nil
		})
	type playbookInput struct {
		Document string `json:"document" jsonschema:"Inline YAML or JSON playbook content"`
	}
	mcp.AddTool(server, readOnlyTool("validate_playbook", "Validate the supplied playbook text offline. Reports visible tasks, unknown arguments and runtime-only dependencies."),
		func(_ context.Context, _ *mcp.CallToolRequest, input playbookInput) (*mcp.CallToolResult, any, error) {
			report, err := workflow.ValidateInline(input.Document)
			return nil, report, err
		})
	type summaryInput struct {
		Summary map[string]any `json:"summary" jsonschema:"JSON summary emitted by fleetkite run --format json"`
	}
	mcp.AddTool(server, readOnlyTool("diagnose_execution", "Classify failures from a supplied FleetKite summary and suggest specific checks."),
		func(_ context.Context, _ *mcp.CallToolRequest, input summaryInput) (*mcp.CallToolResult, any, error) {
			body, err := json.Marshal(input.Summary)
			if err != nil {
				return nil, nil, err
			}
			result, err := workflow.ReadSummary(bytes.NewReader(body))
			if err != nil {
				return nil, nil, err
			}
			return nil, workflow.Diagnose(result), nil
		})
	mcp.AddTool(server, readOnlyTool("list_templates", "List fixed read-only playbook recipes and their permitted inputs."),
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return nil, map[string]any{"templates": workflow.Templates()}, nil
		})
	type draftInput struct {
		Name   string                 `json:"name" jsonschema:"Template name from list_templates"`
		Inputs workflow.TemplateInput `json:"inputs" jsonschema:"Explicit target parameters for the draft"`
	}
	mcp.AddTool(server, readOnlyTool("prepare_template", "Render a fixed recipe as an offline YAML draft for review."),
		func(_ context.Context, _ *mcp.CallToolRequest, input draftInput) (*mcp.CallToolResult, any, error) {
			draft, err := workflow.DraftTemplate(input.Name, input.Inputs)
			return nil, draft, err
		})
	return server
}

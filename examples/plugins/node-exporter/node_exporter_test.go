package nodeexporter_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

type nodeExporterHostStub struct {
	check            bool
	fetchedArtifacts []string
	extractRequests  []extension.ExtractRequest
	serviceRequests  []extension.ServiceRequest
	extractStatus    extension.OperationStatus
}

func (*nodeExporterHostStub) Facts(context.Context) (extension.HostFacts, error) {
	return extension.HostFacts{}, fmt.Errorf("unexpected facts call")
}

func (*nodeExporterHostStub) ServiceStatus(context.Context, string) (extension.ServiceStatus, error) {
	return extension.ServiceStatus{}, fmt.Errorf("unexpected service query")
}

func (*nodeExporterHostStub) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	return extension.TextOutcome{}, fmt.Errorf("unexpected text modification")
}

func (*nodeExporterHostStub) ReadFile(context.Context, string, extension.FileRequest) (extension.FileStatus, error) {
	return extension.FileStatus{}, fmt.Errorf("unexpected file read")
}

func (*nodeExporterHostStub) ManageFile(context.Context, string, extension.FileRequest) (extension.OperationOutcome, error) {
	return extension.OperationOutcome{}, fmt.Errorf("unexpected file manage")
}

func (*nodeExporterHostStub) QueryPackage(context.Context, string) (extension.PackageStatus, error) {
	return extension.PackageStatus{}, fmt.Errorf("unexpected pkg query")
}

func (*nodeExporterHostStub) EnsurePackage(context.Context, string) (extension.OperationOutcome, error) {
	return extension.OperationOutcome{}, fmt.Errorf("unexpected pkg ensure")
}

func (*nodeExporterHostStub) ProbeNetwork(context.Context, string) (extension.ProbeOutcome, error) {
	return extension.ProbeOutcome{}, fmt.Errorf("unexpected net probe")
}

func (h *nodeExporterHostStub) FetchArtifact(_ context.Context, alias string) (extension.ArtifactOutcome, error) {
	h.fetchedArtifacts = append(h.fetchedArtifacts, alias)
	return extension.ArtifactOutcome{
		Alias:  alias,
		Status: extension.OperationApplied,
	}, nil
}

func (h *nodeExporterHostStub) ExtractArtifact(_ context.Context, req extension.ExtractRequest) (extension.OperationOutcome, error) {
	h.extractRequests = append(h.extractRequests, req)
	status := h.extractStatus
	if status == "" {
		if h.check {
			status = extension.OperationWouldChange
		} else {
			status = extension.OperationApplied
		}
	}
	return extension.OperationOutcome{
		Capability: extension.ArchiveExtract,
		Status:     status,
	}, nil
}

func (h *nodeExporterHostStub) EnsureService(_ context.Context, req extension.ServiceRequest) (extension.OperationOutcome, error) {
	h.serviceRequests = append(h.serviceRequests, req)
	status := extension.OperationApplied
	if h.check {
		status = extension.OperationWouldChange
	}
	return extension.OperationOutcome{
		Capability: extension.ServiceEnsure,
		Status:     status,
	}, nil
}

func packageForTest(t *testing.T) extension.Selected {
	t.Helper()
	bundle, err := extension.Read(extension.Directory("."))
	if err != nil {
		t.Fatal(err)
	}
	return extension.Selected{
		Bundle: bundle,
		Approval: extension.Approval{
			Grants: []string{extension.ArtifactFetch, extension.ArchiveExtract, extension.FSBecome, extension.ServiceEnsure},
			ResourceScopes: extension.ResourceScopes{
				ArtifactSources: map[string]extension.ArtifactSource{
					"release": {
						URL:    "https://github.com/prometheus/node_exporter/releases/download/v1.8.2/node_exporter-1.8.2.linux-amd64.tar.gz",
						SHA256: "6809dd0b3ec45fd6e992c19071d6b5253aed3ead7bf0686885a51d85c6643c66",
						Format: "tar.gz",
					},
				},
				ServiceUnits: map[string][]string{
					"node_exporter.service": {"restart", "start"},
				},
			},
			TextRoots: []extension.TextRoots{
				{
					Target: extension.Target{Address: "host.example.test", Port: 22, User: "ops"},
					Become: &extension.BecomeIdentity{Method: "sudo", User: "root"},
					Roots:  map[string]string{"bin": "/opt/fleetkite-node-exporter"},
				},
			},
		},
	}
}

func execute(t *testing.T, bundle extension.Selected, host *nodeExporterHostStub, args map[string]any) (extension.Output, error) {
	t.Helper()
	if err := bundle.Bundle.Validate(args); err != nil {
		return extension.Output{}, err
	}
	return (extension.Goja{}).Execute(t.Context(), bundle, extension.Invocation{Args: args, Check: host.check}, host)
}

func TestNodeExporterInstallAndRestartService(t *testing.T) {
	bundle := packageForTest(t)
	host := &nodeExporterHostStub{
		check:         false,
		extractStatus: extension.OperationApplied,
	}

	out, err := execute(t, bundle, host, map[string]any{
		"source":        "release",
		"member":        "node_exporter-1.8.2.linux-amd64/node_exporter",
		"root":          "bin",
		"path":          "node_exporter",
		"serviceUnit":   "node_exporter.service",
		"serviceAction": "restart",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["file"] != "applied" || out.Data["service"] != "applied" {
		t.Fatalf("unexpected output data: %#v", out.Data)
	}
	if len(host.fetchedArtifacts) != 1 || host.fetchedArtifacts[0] != "release" {
		t.Fatalf("expected artifact fetch 'release', got: %#v", host.fetchedArtifacts)
	}
	if len(host.extractRequests) != 1 {
		t.Fatalf("expected 1 extract request, got %d", len(host.extractRequests))
	}
	req := host.extractRequests[0]
	if req.Alias != "release" || req.Root != "bin" || req.Path != "node_exporter" || !req.Executable {
		t.Fatalf("unexpected extract request: %#v", req)
	}
	if len(host.serviceRequests) != 1 || host.serviceRequests[0].Unit != "node_exporter.service" || host.serviceRequests[0].Action != "restart" {
		t.Fatalf("unexpected service requests: %#v", host.serviceRequests)
	}
}

func TestNodeExporterUnchangedNoServiceRestart(t *testing.T) {
	bundle := packageForTest(t)
	host := &nodeExporterHostStub{
		check:         false,
		extractStatus: extension.OperationUnchanged,
	}

	out, err := execute(t, bundle, host, map[string]any{
		"source":        "release",
		"member":        "node_exporter-1.8.2.linux-amd64/node_exporter",
		"root":          "bin",
		"path":          "node_exporter",
		"serviceUnit":   "node_exporter.service",
		"serviceAction": "restart",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["file"] != "unchanged" || out.Data["service"] != "not_requested" {
		t.Fatalf("unexpected output data: %#v", out.Data)
	}
	// 当文件 unchanged 时，不应触发 service.ensure
	if len(host.serviceRequests) != 0 {
		t.Fatalf("expected no service restart on unchanged binary, got %d calls", len(host.serviceRequests))
	}
}

func TestNodeExporterPreviewMode(t *testing.T) {
	bundle := packageForTest(t)
	host := &nodeExporterHostStub{
		check: true,
	}

	out, err := execute(t, bundle, host, map[string]any{
		"source":        "release",
		"member":        "node_exporter-1.8.2.linux-amd64/node_exporter",
		"root":          "bin",
		"serviceUnit":   "node_exporter.service",
		"serviceAction": "restart",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Data["file"] != "would_change" || out.Data["service"] != "would_change" {
		t.Fatalf("unexpected preview output data: %#v", out.Data)
	}
}

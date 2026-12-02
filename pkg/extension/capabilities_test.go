package extension

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type capabilityTestHost struct{ testHost }

func (*capabilityTestHost) RequestHTTP(_ context.Context, alias string, body json.RawMessage) (HTTPOutcome, error) {
	return HTTPOutcome{StatusCode: 201, Content: alias + string(body)}, nil
}

func (*capabilityTestHost) RunCommand(_ context.Context, permission, profile string) (CommandOutcome, error) {
	return CommandOutcome{Stdout: permission + ":" + profile}, nil
}

func TestHostAPI15TrustAndDispatch(t *testing.T) {
	selected := runtimeVersionFixture(t, APIVersion15, `module.exports = h => ({ data: {
        http: h.http.request('notify', {test: true}).content,
        query: h.cmd.query('disk-usage').stdout,
        change: h.cmd.change('systemd-daemon-reload').stdout
    } });`, HTTPRequest, CommandQuery, CommandChange)
	scopes := ApprovalScopes{
		HTTPEndpoints:   map[string]HTTPEndpoint{"notify": {Method: "POST", URL: "https://hooks.example.test/project"}},
		CommandProfiles: []string{DiskUsageProfile, DaemonReloadProfile},
	}
	store := Store(t.TempDir())
	bundle, err := store.Install(fixtureSource(selected.Bundle.files))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(bundle, nil); err == nil {
		t.Fatal("accepted new grants without scopes")
	}
	if err := store.ApproveWithScopes(bundle, scopes); err != nil {
		t.Fatal(err)
	}
	lock := ProjectLock{Version: 1, Plugins: map[string]Pin{bundle.Manifest.ID: {Version: bundle.Manifest.Version, Digest: bundle.Digest}}}
	resolved, err := store.Resolve(lock, true)
	if err != nil {
		t.Fatal(err)
	}
	result, err := (Goja{}).Execute(t.Context(), resolved[bundle.Manifest.ID], Invocation{}, &capabilityTestHost{})
	if err != nil || result.Data["http"] != `notify{"test":true}` || result.Data["query"] != "cmd.query:disk-usage" ||
		result.Data["change"] != "cmd.change:systemd-daemon-reload" {
		t.Fatalf("unexpected v1.5 output: %#v, %v", result, err)
	}
	_, err = parseManifest([]byte(strings.Replace(string(bundle.files[manifestName]), APIVersion15, APIVersion, 1)))
	if err == nil {
		t.Fatal("v1 manifest accepted a v1.5 permission")
	}
	updatedFiles := fixtureSource{}
	for name, body := range bundle.files {
		updatedFiles[name] = body
	}
	updatedFiles["index.js"] = []byte("module.exports = () => ({});")
	updated, err := store.Install(updatedFiles)
	if err != nil {
		t.Fatal(err)
	}
	suggested, err := store.SuggestedScopes(updated)
	if err != nil || len(suggested.HTTPEndpoints) != 0 || len(suggested.CommandProfiles) != 0 {
		t.Fatalf("new digest inherited sensitive approvals: %+v %v", suggested, err)
	}
}

type fixtureSource map[string][]byte

func (f fixtureSource) Files() (map[string][]byte, error) { return f, nil }

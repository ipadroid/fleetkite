package sdk

import (
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"slices"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/sdk/store"
	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

func TestAssetHostnameConnectsAndExports(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	_, port, key, attempts := sdkReviewSSH(t)
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	group, err := client.CreateGroup(&Group{Name: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	const hostname = "localhost"
	host := Host{IP: " " + hostname + " ", Port: port, User: "fixture", Password: "fixture-password", Groups: []int64{group}}
	hostID, err := client.CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := client.GetHost(hostID)
	if err != nil || saved.IP != hostname {
		t.Fatalf("expected stored hostname, got %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	inv := client.Inventory()
	if err := inv.TrustHostKey(ctx, hostID, ssh.FingerprintSHA256(key)); err != nil {
		t.Fatal(err)
	}
	if err := inv.TestConnection(ctx, hostID); err != nil {
		t.Fatal(err)
	}
	conn, _, err := inv.OpenHostTerminal(ctx, hostID)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	projectID, err := client.CreateProject(&Project{Name: "Hostname fixture", Config: `
plays:
  - hosts: lab
    tasks: [{type: debug, args: {msg: matched by group}}]
  - hosts: localhost
    tasks: [{type: debug, args: {msg: matched by address}}]
`})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		preview, err := client.PreviewProjectTargets(projectID, i, "")
		if err != nil || preview.Matched != 1 {
			t.Fatalf("play %d missed the hostname: %+v %v", i, preview, err)
		}
	}
	if err := client.Runner().ExecuteWithOptions(ctx, projectID, ExecutionOptions{Limit: hostname}, nil); err != nil {
		t.Fatal(err)
	}
	if attempts.Load() < 3 {
		t.Fatal("runner did not authenticate to the hostname")
	}
	var bundle bytes.Buffer
	if err := client.WriteProjectBundle(&bundle, projectID, false); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
	if err != nil {
		t.Fatal(err)
	}
	playbook, err := fs.ReadFile(archive, "playbook.yml")
	if err != nil {
		t.Fatal(err)
	}
	var exported config.Config
	if err := yaml.Unmarshal(playbook, &exported); err != nil {
		t.Fatal(err)
	}
	if len(exported.Servers) != 1 || exported.Servers[0].IP != hostname || exported.Servers[0].Port != port {
		t.Fatalf("exported hostname or SSH port was changed: %v", exported.Servers)
	}
}

func TestPreviewProjectTargetsMatchesExecution(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	web, err := client.CreateGroup(&Group{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := client.CreateGroup(&Group{Name: "db"})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []*Host{
		{IP: "192.0.2.10", Groups: []int64{web, db}},
		{IP: "192.0.2.11", Groups: []int64{web}},
	} {
		if _, err := client.CreateHost(host); err != nil {
			t.Fatal(err)
		}
	}

	const tasks = "    tasks: [{type: debug, args: {msg: fixture}}]\n"
	const assetPlaybook = "inventory:\n  all:\n    vars: {label: fixture}\nplays:\n" +
		"  - name: Asset deployment\n    hosts: web:db,missing\n" + tasks +
		"  - name: Direct target\n    hosts: 192.0.2.11\n" + tasks
	const embedded = "servers: [{ip: 192.0.2.90, groups: [ignored]}]\n" +
		"inventory:\n  staging:\n    hosts: [192.0.2.20, 192.0.2.21]\n" +
		"plays:\n  - hosts: staging,web\n" + tasks
	const explicit = "servers: [{ip: '192.0.2.[30-31]', groups: [standalone]}]\n" +
		"plays:\n  - hosts: all\n" + tasks
	const roleWithoutFiles = "plays:\n  - hosts: web\n    roles: [missing_role]\n"
	id, err := client.CreateProject(&Project{Name: "Preview fixture", Config: assetPlaybook})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, draft, source, pattern string
		play, total, matched         int
		groups, unmatched            []string
	}{
		{"overlapping asset groups", "", "assets", "web:db,missing", 0, 2, 2, []string{"db", "web"}, []string{"missing"}},
		{"second play by IP", "", "assets", "192.0.2.11", 1, 2, 1, []string{"db", "web"}, nil},
		{"embedded group wins", embedded, "inventory", "staging,web", 0, 2, 2, []string{"staging"}, []string{"web"}},
		{"legacy server IP range", explicit, "servers", "all", 0, 2, 2, []string{"standalone"}, nil},
		{"missing role still previews targets", roleWithoutFiles, "assets", "web", 0, 2, 2, []string{"db", "web"}, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := client.PreviewProjectTargets(id, test.play, test.draft)
			if err != nil {
				t.Fatal(err)
			}
			if got.Source != test.source || got.Pattern != test.pattern || got.Total != test.total || got.Matched != test.matched ||
				!slices.Equal(got.Groups, test.groups) || !slices.Equal(got.Unmatched, test.unmatched) {
				t.Fatalf("unexpected target preview: %+v", got)
			}
			if test.draft == roleWithoutFiles {
				return
			}
			defaults, err := client.store.GetGlobalConfig()
			if err != nil {
				t.Fatal(err)
			}
			text := test.draft
			if text == "" {
				text = assetPlaybook
			}
			cfg, err := client.Runner().buildConfig(&store.Project{ID: id, Config: text}, defaults)
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Servers) != got.Total || cfg.Plays[test.play].Hosts != got.Pattern {
				t.Fatalf("preview and loaded execution config disagree: %+v", got)
			}
		})
	}

	saved, err := client.GetProject(id)
	if err != nil || saved.Config != assetPlaybook {
		t.Fatalf("target preview changed the saved project: %v", err)
	}
}

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
)

//go:embed index.html console.js console.css
var files embed.FS

type grant struct {
	User     string  `json:"user"`
	Role     string  `json:"role"`
	Digest   string  `json:"token_sha256"`
	Projects []int64 `json:"projects"`
	hash     []byte
}

func readGrants(path string) ([]grant, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const maxGrantFile = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxGrantFile+1))
	if err != nil || len(data) > maxGrantFile {
		return nil, fmt.Errorf("cannot read grants or grants file exceeds 64 KiB")
	}
	var grants []grant
	if err := json.Unmarshal(data, &grants); err != nil {
		return nil, fmt.Errorf("invalid grants file: %w", err)
	}
	if len(grants) == 0 || len(grants) > 100 {
		return nil, fmt.Errorf("configure between 1 and 100 access grants")
	}
	digests := map[string]bool{}
	for i := range grants {
		g := &grants[i]
		g.hash, err = hex.DecodeString(g.Digest)
		digest := hex.EncodeToString(g.hash)
		if err != nil || len(g.hash) != sha256.Size || digests[digest] ||
			strings.TrimSpace(g.User) == "" || len(g.User) > 100 ||
			(g.Role != "viewer" && g.Role != "operator") || len(g.Projects) == 0 {
			return nil, fmt.Errorf("invalid access grant at row %d", i+1)
		}
		for _, id := range g.Projects {
			if id <= 0 {
				return nil, fmt.Errorf("invalid project ID in grant %d", i+1)
			}
		}
		digests[digest] = true
		g.Digest = ""
	}
	return grants, nil
}

func (g grant) allows(id int64) bool {
	for _, project := range g.Projects {
		if project == id {
			return true
		}
	}
	return false
}

type auditFile struct {
	mu   sync.Mutex
	file *os.File
}

type auditEvent struct {
	Time      time.Time `json:"time"`
	User      string    `json:"user"`
	Action    string    `json:"action"`
	Project   int64     `json:"project_id"`
	Execution int64     `json:"execution_id,omitempty"`
	Status    string    `json:"status,omitempty"`
	CheckMode bool      `json:"check_mode,omitempty"`
}

func (a *auditFile) write(event auditEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	event.Time = time.Now().UTC()
	if err := json.NewEncoder(a.file).Encode(event); err != nil {
		return err
	}
	return a.file.Sync()
}

type console struct {
	client *sdk.FleetKite
	grants []grant
	audit  *auditFile
	ctx    context.Context
	active chan struct{}
}

func (c *console) withGrant(next func(http.ResponseWriter, *http.Request, grant)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(token) < 32 || len(token) > 1024 {
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		hash := sha256.Sum256([]byte(token))
		var matched *grant
		for i := range c.grants {
			if subtle.ConstantTimeCompare(hash[:], c.grants[i].hash) == 1 {
				matched = &c.grants[i]
			}
		}
		if matched == nil {
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		next(w, r, *matched)
	}
}

func (c *console) handler() http.Handler {
	mux := http.NewServeMux()
	for _, filename := range []string{"index.html", "console.js", "console.css"} {
		path := "/" + filename
		if filename == "index.html" {
			path = "/{$}"
		}
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, files, filename)
		})
	}
	mux.HandleFunc("GET /api/projects", c.withGrant(c.projects))
	mux.HandleFunc("GET /api/projects/{id}/runs", c.withGrant(c.runs))
	mux.HandleFunc("POST /api/projects/{id}/runs", c.withGrant(c.start))
	mux.HandleFunc("GET /api/runs/{id}", c.withGrant(c.executionView))
	mux.HandleFunc("GET /api/runs/{id}/report", c.withGrant(c.report))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func (c *console) projects(w http.ResponseWriter, _ *http.Request, g grant) {
	type projectName struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	names := []projectName{}
	for _, id := range g.Projects {
		project, err := c.client.GetProject(id)
		if err != nil {
			continue
		}
		names = append(names, projectName{id, project.Name})
	}
	writeJSON(w, http.StatusOK, struct {
		User     string        `json:"user"`
		Role     string        `json:"role"`
		Projects []projectName `json:"projects"`
	}{g.User, g.Role, names})
}

func projectID(w http.ResponseWriter, r *http.Request, g grant) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !g.allows(id) {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func (c *console) runs(w http.ResponseWriter, r *http.Request, g grant) {
	id, ok := projectID(w, r, g)
	if !ok {
		return
	}
	records, err := c.client.Executions().ListExecutions(r.Context(), id, 50)
	if err != nil {
		http.Error(w, "Unable to load runs", http.StatusInternalServerError)
		return
	}
	type run struct {
		ID        int64      `json:"id"`
		Status    string     `json:"status"`
		Started   time.Time  `json:"started_at"`
		Ended     *time.Time `json:"ended_at"`
		CheckMode *bool      `json:"check_mode,omitempty"`
	}
	result := make([]run, 0, len(records))
	for _, record := range records {
		entry := run{ID: record.ID, Status: record.Status, Started: record.StartedAt, Ended: record.EndedAt}
		var summary sdk.ExecutionSummary
		if json.Unmarshal([]byte(record.Summary), &summary) == nil && summary.Result != nil {
			entry.CheckMode = &summary.Result.CheckMode
		}
		result = append(result, entry)
	}
	writeJSON(w, http.StatusOK, result)
}

func (c *console) start(w http.ResponseWriter, r *http.Request, g grant) {
	id, ok := projectID(w, r, g)
	if !ok {
		return
	}
	if g.Role != "operator" {
		http.Error(w, "Operator role required", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var input struct {
		CheckMode *bool `json:"check_mode"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF || input.CheckMode == nil {
		http.Error(w, "Provide check_mode as a boolean", http.StatusBadRequest)
		return
	}
	select {
	case c.active <- struct{}{}:
	default:
		http.Error(w, "A team run is already in progress", http.StatusConflict)
		return
	}
	event := auditEvent{User: g.User, Project: id, CheckMode: *input.CheckMode}
	event.Action = "run_requested"
	if err := c.audit.write(event); err != nil {
		<-c.active
		log.Printf("write audit: %v", err)
		http.Error(w, "Audit unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, time.Hour)
	ready := make(chan struct{})
	executionID, err := c.client.Runner().StartWithOptions(ctx, id, sdk.ExecutionOptions{CheckMode: *input.CheckMode, DiffMode: true}, func(p sdk.Progress) {
		if p.Type != "execution_"+p.Status {
			return
		}
		<-ready
		defer cancel()
		defer func() { <-c.active }()
		finished := auditEvent{User: g.User, Action: "run_finished", Project: id,
			Execution: p.ExecutionID, Status: p.Status, CheckMode: *input.CheckMode}
		if err := c.audit.write(finished); err != nil {
			log.Printf("write audit for run %d: %v", p.ExecutionID, err)
		}
	})
	if err != nil {
		cancel()
		<-c.active
		event.Action, event.Status = "run_rejected", "invalid_project"
		if err := c.audit.write(event); err != nil {
			log.Printf("write audit: %v", err)
		}
		http.Error(w, "Project could not start. Check the project configuration.", http.StatusUnprocessableEntity)
		return
	}
	event.Action, event.Execution = "run_started", executionID
	if err := c.audit.write(event); err != nil {
		log.Printf("write audit for run %d: %v", executionID, err)
	}
	close(ready)
	writeJSON(w, http.StatusAccepted, struct {
		ID int64 `json:"id"`
	}{executionID})
}

func (c *console) executionView(w http.ResponseWriter, r *http.Request, g grant) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	execution, err := c.client.Executions().GetExecution(r.Context(), id)
	if err != nil || !g.allows(execution.ProjectID) {
		http.NotFound(w, r)
		return
	}
	view, err := c.client.Executions().ReadExecutionView(r.Context(), id)
	if err != nil {
		http.Error(w, "Unable to read execution details", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (c *console) report(w http.ResponseWriter, r *http.Request, g grant) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	execution, err := c.client.Executions().GetExecution(r.Context(), id)
	if err != nil || !g.allows(execution.ProjectID) {
		http.NotFound(w, r)
		return
	}
	var record bytes.Buffer
	if err := c.client.Executions().RenderExecutionRecord(r.Context(), &record, id); err != nil {
		log.Printf("render execution %d: %v", id, err)
		http.Error(w, "Report unavailable", http.StatusConflict)
		return
	}
	if err := c.audit.write(auditEvent{User: g.User, Action: "download_report", Project: execution.ProjectID, Execution: id}); err != nil {
		log.Printf("write audit: %v", err)
		http.Error(w, "Audit unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=fleetkite-execution-%d.html", id))
	_, _ = record.WriteTo(w)
}

func run(ctx context.Context, dataDir, grantsFile, listen, cert, key string) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	ip, _ := netip.ParseAddr(host)
	if (cert == "") != (key == "") || (!ip.IsLoopback() && cert == "") {
		return fmt.Errorf("configure both TLS files for a non-loopback listener")
	}
	grants, err := readGrants(grantsFile)
	if err != nil {
		return err
	}
	client, err := sdk.New(dataDir)
	if err != nil {
		return err
	}
	defer client.Store().Close()
	file, err := os.OpenFile(filepath.Join(dataDir, "web-audit.jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Chmod(0600); err != nil {
		return err
	}
	c := &console{client: client, grants: grants, audit: &auditFile{file: file}, ctx: ctx, active: make(chan struct{}, 1)}
	server := &http.Server{Addr: listen, Handler: c.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 8192}
	done := make(chan error, 1)
	go func() {
		if cert != "" {
			done <- server.ListenAndServeTLS(cert, key)
		} else {
			done <- server.ListenAndServe()
		}
	}()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		closing, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		err := server.Shutdown(closing)
		select {
		case c.active <- struct{}{}:
			return err
		case <-closing.Done():
			return errors.Join(err, closing.Err())
		}
	}
}

func main() {
	data := flag.String("data-dir", "", "SDK data directory containing the team projects")
	grants := flag.String("grants", "", "JSON file with user, role, token_sha256 and projects")
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP(S) listen address")
	cert := flag.String("tls-cert", "", "TLS certificate file")
	key := flag.String("tls-key", "", "TLS private key file")
	flag.Parse()
	if *data == "" || *grants == "" {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *data, *grants, *listen, *cert, *key); err != nil {
		log.Fatal(err)
	}
}

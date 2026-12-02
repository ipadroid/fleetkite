package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestDesktopVariablesAcceptOnlyOneMapping(t *testing.T) {
	vars, err := parseDesktopExtraVars("items: [1, true]\nname: example")
	if err != nil || vars["name"] != "example" || len(vars["items"].([]any)) != 2 {
		t.Fatalf("variables: %v %v", vars, err)
	}
	for _, input := range []string{"[]", "null", "value: hi\n---\nmore: nope", strings.Repeat("x", 1<<20+1)} {
		if _, err := parseDesktopExtraVars(input); err == nil {
			t.Fatal("expected invalid input to be rejected")
		}
	}
}

func TestDesktopAutomationClaimsAndAuthenticates(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()
	db := app.sdk.Store()
	id, err := db.CreateProject(&store.Project{Name: "automation fixture", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	const token = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	digest := sha256.Sum256([]byte(token))
	initial := time.Unix(10000, 0)
	if err := db.SetProjectWebhook(id, digest[:]); err != nil {
		t.Fatal(err)
	}
	if err := db.SetProjectSchedule(id, 60, true, initial); err != nil {
		t.Fatal(err)
	}
	starts := 0
	service := &projectAutomationService{ctx: t.Context(), store: db, start: func(_ context.Context, project int64, check bool) (int64, error) {
		if project != id || !check {
			t.Fatalf("unexpected trigger parameters %d %t", project, check)
		}
		starts++
		return 123, nil
	}}
	if err := service.runDue(initial.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := service.runDue(initial.Add(time.Hour + time.Second)); err != nil {
		t.Fatal(err)
	}
	if starts != 1 {
		t.Fatalf("missed schedule should submit once, got %d", starts)
	}
	post := func(secret, host, body string) int {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/webhooks/projects/"+strconv.FormatInt(id, 10), strings.NewReader(body))
		r.SetPathValue("id", strconv.FormatInt(id, 10))
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		service.webhook(w, r)
		return w.Code
	}
	if status := post(token, desktopWebhookAddress, "untrusted input"); status != 400 {
		t.Fatalf("body accepted: %d", status)
	}
	if status := post(token, "foreign.example.test", ""); status != 400 {
		t.Fatalf("unexpected host accepted: %d", status)
	}
	if status := post(strings.Repeat("0", 64), desktopWebhookAddress, ""); status != 401 {
		t.Fatalf("invalid bearer accepted: %d", status)
	}
	if status := post(token, desktopWebhookAddress, ""); status != 202 || starts != 2 {
		t.Fatalf("valid webhook did not enqueue: %d, starts=%d", status, starts)
	}
	if err := db.SetProjectWebhook(id, nil); err != nil {
		t.Fatal(err)
	}
	if status := post(token, desktopWebhookAddress, ""); status != 401 {
		t.Fatalf("revoked token accepted: %d", status)
	}
}

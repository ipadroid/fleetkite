package util

import (
	"strings"
	"testing"
)

func TestDiff_IdenticalContent(t *testing.T) {
	diff := GenerateUnifiedDiff("test.conf", "hello\nworld\n", "hello\nworld\n")
	if diff != "" {
		t.Errorf("expected empty diff for identical content, got: %s", diff)
	}
}

func TestDiff_NewFile(t *testing.T) {
	newContent := "line 1\nline 2\n"
	diff := GenerateUnifiedDiff("app.conf", "", newContent)
	if !strings.Contains(diff, "--- /dev/null") {
		t.Errorf("expected --- /dev/null in header, got: %s", diff)
	}
	if !strings.Contains(diff, "+++ b/app.conf") {
		t.Errorf("expected +++ b/app.conf in header, got: %s", diff)
	}
	if !strings.Contains(diff, "+line 1") || !strings.Contains(diff, "+line 2") {
		t.Errorf("expected added lines in diff, got: %s", diff)
	}
}

func TestDiff_DeletedFile(t *testing.T) {
	oldContent := "line 1\nline 2\n"
	diff := GenerateUnifiedDiff("app.conf", oldContent, "")
	if !strings.Contains(diff, "--- a/app.conf") {
		t.Errorf("expected --- a/app.conf in header, got: %s", diff)
	}
	if !strings.Contains(diff, "+++ /dev/null") {
		t.Errorf("expected +++ /dev/null in header, got: %s", diff)
	}
	if !strings.Contains(diff, "-line 1") || !strings.Contains(diff, "-line 2") {
		t.Errorf("expected deleted lines in diff, got: %s", diff)
	}
}

func TestDiff_Modification(t *testing.T) {
	oldContent := "server_name example.com;\nport 80;\nworker_processes 1;\n"
	newContent := "server_name example.com;\nport 8080;\nworker_processes 4;\n"

	diff := GenerateUnifiedDiff("nginx.conf", oldContent, newContent)
	if !strings.Contains(diff, "--- a/nginx.conf") {
		t.Errorf("missing old header, got: %s", diff)
	}
	if !strings.Contains(diff, "+++ b/nginx.conf") {
		t.Errorf("missing new header, got: %s", diff)
	}
	if !strings.Contains(diff, "-port 80;") {
		t.Errorf("expected -port 80;, got: %s", diff)
	}
	if !strings.Contains(diff, "+port 8080;") {
		t.Errorf("expected +port 8080;, got: %s", diff)
	}
	if !strings.Contains(diff, " server_name example.com;") {
		t.Errorf("expected context line, got: %s", diff)
	}
	if !strings.Contains(diff, "@@") {
		t.Errorf("expected hunk header @@, got: %s", diff)
	}
}

func TestDiff_CRLFNormalization(t *testing.T) {
	oldContent := "line1\r\nline2\r\n"
	newContent := "line1\nline2_modified\n"

	diff := GenerateUnifiedDiff("crlf.txt", oldContent, newContent)
	if !strings.Contains(diff, "-line2") || !strings.Contains(diff, "+line2_modified") {
		t.Errorf("unexpected diff for CRLF: %s", diff)
	}
}

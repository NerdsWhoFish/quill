package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheOutdoorProgrammer/quill/internal/actions"
)

func TestRunExportRequiresRunnerFileForCredentials(t *testing.T) {
	const secret = "dummy-publisher-secret"
	var output bytes.Buffer
	originalOut := actions.Out
	actions.Out = &output
	t.Cleanup(func() { actions.Out = originalOut })

	t.Setenv("GITHUB_ENV", "")
	if err := os.Unsetenv("GITHUB_ENV"); err != nil {
		t.Fatal(err)
	}
	t.Setenv(exportVar, "PUBLISHER_TOKEN="+secret)
	checkFailure := func() {
		t.Helper()
		err := runExport(nil)
		if err == nil || !strings.Contains(err.Error(), "GITHUB_ENV") {
			t.Fatal("export should report the unavailable runner file")
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(output.String(), secret) {
			t.Fatal("export exposed the credential")
		}
	}
	checkFailure()

	path := filepath.Join(t.TempDir(), secret)
	t.Setenv("GITHUB_ENV", path)
	checkFailure()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("export should require an existing runner file")
	}

	path = filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_ENV", path)
	if err := runExport(nil); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(contents, []byte("\n"+secret+"\n")) ||
		strings.Contains(output.String(), secret) {
		t.Fatal("export should write the credential only to the runner file")
	}

	t.Setenv(exportVar, "")
	t.Setenv("GITHUB_ENV", "")
	if err := runExport(nil); err != nil {
		t.Fatal("export without credentials should succeed")
	}
}

func TestRunExportOmitsMalformedCredentialFromError(t *testing.T) {
	const secret = "dummy-publisher-secret"
	t.Setenv(exportVar, secret+"=mistyped")
	err := runExport(nil)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("export should reject malformed input without repeating it")
	}
}

func TestParseExport(t *testing.T) {
	raw := `
# a comment
HOMEBREW_TAP_GITHUB_TOKEN=ghs_example
EMPTY=
SPACED = value with spaces
BASE64=aGVsbG8=d29ybGQ=
`
	got, err := parseExport(raw)
	if err != nil {
		t.Fatalf("parseExport: %v", err)
	}

	want := [][2]string{
		{"HOMEBREW_TAP_GITHUB_TOKEN", "ghs_example"},
		{"EMPTY", ""},
		{"SPACED", " value with spaces"},
		// Splitting on the first = only, or a padded base64 value loses its tail.
		{"BASE64", "aGVsbG8=d29ybGQ="},
	}
	if len(got) != len(want) {
		t.Fatalf("parseExport returned %d pairs, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("pair %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestParseExportIgnoresNothing(t *testing.T) {
	got, err := parseExport("")
	if err != nil {
		t.Fatalf("parseExport: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("parseExport(\"\") = %v, want none", got)
	}
}

func TestParseExportRejectsBadLines(t *testing.T) {
	bad := map[string]string{
		"no separator":     "JUST_A_NAME",
		"empty name":       "=value",
		"name with a dash": "MY-VAR=value",
		"name with a dot":  "my.var=value",
		"leading digit":    "1VAR=value",
	}
	for name, raw := range bad {
		if _, err := parseExport(raw); err == nil {
			t.Errorf("%s: parseExport(%q) was accepted, want an error", name, raw)
		}
	}
}

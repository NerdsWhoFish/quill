package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanPinsCheckoutBeforePublishing(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
	head := git("rev-parse", "HEAD")
	t.Setenv("GITHUB_OUTPUT", filepath.Join(t.TempDir(), "outputs"))
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(t.TempDir(), "summary"))
	for _, source := range []string{"main", head[:12], strings.Repeat("0", 40), strings.ToUpper(head)} {
		if err := runPlan([]string{"-dir", dir, "-source-sha", source}); err == nil {
			t.Fatalf("accepted source %q", source)
		}
	}
	for _, source := range []string{"", head} {
		if err := runPlan([]string{"-dir", dir, "-source-sha", source}); err != nil {
			t.Fatal(err)
		}
	}
	if tags := git("tag", "--list"); tags != "" {
		t.Fatalf("planning created tags: %s", tags)
	}
}

func TestNextPlanAfterReleaseFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		published bool
		want      string
	}{
		{name: "before publication", want: "v0.0.1"},
		{name: "publisher wrote an artifact before failing", published: true, want: "v0.0.2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			remote := filepath.Join(root, "remote.git")
			checkout := filepath.Join(root, "release")
			nextCheckout := filepath.Join(root, "next")
			output := filepath.Join(root, "outputs")
			t.Setenv("GITHUB_OUTPUT", output)
			t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(root, "summary"))

			git := func(args ...string) {
				t.Helper()
				out, err := exec.Command("git", args...).CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
			}
			commit := func(dir, message string) {
				t.Helper()
				git("-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com",
					"commit", "--allow-empty", "-m", message)
			}
			nextVersion := func(dir string) string {
				t.Helper()
				if err := os.WriteFile(output, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := runPlan([]string{"-dir", dir}); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(output)
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(string(data), "\n")
				for i, line := range lines[:len(lines)-1] {
					if strings.HasPrefix(line, "next<<") {
						return lines[i+1]
					}
				}
				t.Fatalf("plan did not output a next version: %s", data)
				return ""
			}

			git("init", "--bare", "--initial-branch=main", remote)
			git("clone", remote, checkout)
			commit(checkout, "release source")
			git("-C", checkout, "push", "origin", "HEAD:refs/heads/main")
			version := nextVersion(checkout)
			if version != "v0.0.1" {
				t.Fatalf("first plan = %s, want v0.0.1", version)
			}
			args := []string{"-dir", checkout, "-version", version}
			if err := runTag(args); err != nil {
				t.Fatal(err)
			}

			if tc.published {
				artifact := filepath.Join(root, version+".artifact")
				if err := os.WriteFile(artifact, []byte("published before failure"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if err := runUntag(args); err != nil {
				t.Fatal(err)
			}

			git("clone", remote, nextCheckout)
			commit(nextCheckout, "next release source")
			if got := nextVersion(nextCheckout); got != tc.want {
				t.Errorf("next plan = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestParseScope(t *testing.T) {
	candidates := []string{"Release Candidate", "release candidate", "rc", "CANDIDATE"}
	for _, in := range candidates {
		got, err := parseScope(in)
		if err != nil {
			t.Errorf("parseScope(%q): %v", in, err)
			continue
		}
		if !got {
			t.Errorf("parseScope(%q) = false, want a candidate", in)
		}
	}

	for _, in := range []string{"Release", "release", " RELEASE "} {
		got, err := parseScope(in)
		if err != nil {
			t.Errorf("parseScope(%q): %v", in, err)
			continue
		}
		if got {
			t.Errorf("parseScope(%q) = true, want a full release", in)
		}
	}

	for _, in := range []string{"", "beta", "Release Cand"} {
		if _, err := parseScope(in); err == nil {
			t.Errorf("parseScope(%q): accepted, want an error", in)
		}
	}
}

func TestGuardRef(t *testing.T) {
	if err := guardRef("refs/heads/topic", ""); err != nil {
		t.Errorf("no requirement should permit any ref: %v", err)
	}
	if err := guardRef("refs/heads/main", "refs/heads/main"); err != nil {
		t.Errorf("matching refs should pass: %v", err)
	}
	if err := guardRef("refs/heads/topic", "refs/heads/main"); err == nil {
		t.Error("releasing off a topic branch should be refused")
	}
	// A requirement that cannot be checked is a broken guard, not a pass.
	if err := guardRef("", "refs/heads/main"); err == nil {
		t.Error("an empty ref against a requirement should be refused")
	}
}

func TestCheckArtifacts(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
		return path
	}

	one := write("App.ipa")
	if err := checkArtifacts([]string{one}); err != nil {
		t.Errorf("exactly one match should pass: %v", err)
	}
	if err := checkArtifacts(nil); err != nil {
		t.Errorf("no requirement should pass: %v", err)
	}

	if err := checkArtifacts([]string{filepath.Join(dir, "missing.ipa")}); err == nil {
		t.Error("a pattern matching nothing should be refused")
	}

	// Two matches is the dangerous case: a publisher would pick one silently.
	write("Other.ipa")
	if err := checkArtifacts([]string{filepath.Join(dir, "*.ipa")}); err == nil {
		t.Error("a pattern matching two files should be refused")
	}
}

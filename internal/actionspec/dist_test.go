package actionspec

import (
	"os"
	"strings"
	"testing"
)

func TestCICancelsSupersededPullRequestRuns(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatalf("reading CI workflow: %v", err)
	}
	want := "\nconcurrency:\n" +
		"  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.event.pull_request.number || github.run_id }}\n" +
		"  cancel-in-progress: ${{ github.event_name == 'pull_request' }}\n"
	if !strings.Contains(string(raw), want) {
		t.Error("CI must cancel superseded runs for the same PR and give each push its own group")
	}
}

func TestDistCIUploadsCompleteRebuildEvenOnDrift(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatalf("reading CI workflow: %v", err)
	}
	workflow := string(raw)
	beforeDist, distJob, found := strings.Cut(workflow, "\n  dist:\n")
	if !found {
		t.Fatal("CI workflow has no dist job")
	}
	if !strings.Contains(beforeDist, "\npermissions:\n  contents: read\n") {
		t.Error("CI workflow must default to read-only repository access")
	}
	distJob, _, _ = strings.Cut(distJob, "\n  action:\n")
	if strings.Contains(distJob, "\n    permissions:") {
		t.Error("dist job must inherit read-only repository access")
	}

	beforeCheck, afterCheck, found := strings.Cut(distJob, "\n      - name: dist matches the source\n        run: make check-dist\n")
	if !found || !strings.Contains(beforeCheck, "\n        id: build-dist\n        run: make dist\n") {
		t.Fatal("dist job must rebuild before running the drift check")
	}
	if strings.Contains(distJob, "continue-on-error:") {
		t.Error("dist job must report drift as a failure")
	}

	archive, upload, found := strings.Cut(afterCheck, "\n      - name: Upload rebuilt dist\n")
	if !found {
		t.Fatal("dist job has no artifact upload after the drift check")
	}
	for _, want := range []string{
		"id: archive-dist",
		"if: ${{ !cancelled() && github.event_name == 'pull_request' && steps.build-dist.outcome == 'success' }}",
		`tar -cf "$RUNNER_TEMP/quill-dist.tar" dist/ apple-signing/dist/`,
	} {
		if !strings.Contains(archive, want) {
			t.Errorf("archive step is missing %q", want)
		}
	}
	for _, want := range []string{
		"if: ${{ !cancelled() && steps.archive-dist.outcome == 'success' }}",
		"uses: actions/upload-artifact@",
		"name: quill-dist-${{ github.sha }}-${{ github.run_attempt }}",
		"path: ${{ runner.temp }}/quill-dist.tar",
		"if-no-files-found: error",
	} {
		if !strings.Contains(upload, want) {
			t.Errorf("upload step is missing %q", want)
		}
	}
}

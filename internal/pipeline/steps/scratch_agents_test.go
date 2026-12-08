package steps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestAgentFixStepsDoNotCommitScratch(t *testing.T) {
	for _, step := range []types.StepName{types.StepReview, types.StepTest, types.StepLint} {
		t.Run(string(step), func(t *testing.T) {
			dir, base, head := setupGitRepo(t)
			gitCmd(t, dir, "checkout", "--detach", head)
			ag := &mockAgent{name: "test", runFn: func(_ context.Context, _ agent.RunOpts) (*agent.Result, error) {
				if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("real edit\n"), 0o644); err != nil {
					return nil, err
				}
				if err := os.WriteFile(filepath.Join(dir, "scratch.sh"), []byte("scratch\n"), 0o644); err != nil {
					return nil, err
				}
				return &agent.Result{Output: json.RawMessage(`{"summary":"fix","edited_paths":["README.md"]}`)}, nil
			}}
			sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
			sctx.Fixing = true
			if _, err := executeFixMode(sctx, step, fixExecutionOptions{Prompt: "fix"}); err != nil {
				t.Fatal(err)
			}
			assertScratchExcludedFromCommit(t, dir)
		})
	}
}

func TestStandaloneLintDoesNotCommitScratch(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	gitCmd(t, dir, "checkout", "--detach", head)
	ag := &mockAgent{name: "test", runFn: func(_ context.Context, _ agent.RunOpts) (*agent.Result, error) {
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("real edit\n"), 0o644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "scratch.sh"), []byte("scratch\n"), 0o644); err != nil {
			return nil, err
		}
		return &agent.Result{Output: json.RawMessage(`{"summary":"fix","findings":[],"edited_paths":["README.md"]}`)}, nil
	}}
	sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
	if _, err := (&LintStep{}).Execute(sctx); err != nil {
		t.Fatal(err)
	}
	assertScratchExcludedFromCommit(t, dir)
}

func TestCIRepairDoesNotCommitScratch(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	gitCmd(t, dir, "checkout", "--detach", head)
	ag := &mockAgent{name: "test", runFn: func(_ context.Context, _ agent.RunOpts) (*agent.Result, error) {
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("real edit\n"), 0o644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "scratch.sh"), []byte("scratch\n"), 0o644); err != nil {
			return nil, err
		}
		return &agent.Result{Output: json.RawMessage(`{"summary":"fix","code_change_needed":true,"edited_paths":["README.md"]}`)}, nil
	}}
	sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
	pr := &scm.PR{Number: "42", URL: "https://github.com/test/repo/pull/42"}
	if _, err := (&CIStep{}).autoFixCI(sctx, &forgejoLogTestHost{}, pr, ciTargetsFor([]string{"test"}, false)); err != nil {
		t.Fatal(err)
	}
	assertScratchExcludedFromCommit(t, dir)
}

func TestMergeResolverDoesNotStageScratchLater(t *testing.T) {
	f := newMergeFixture(t, true)
	ag := &mockAgent{name: "test", runFn: func(_ context.Context, _ agent.RunOpts) (*agent.Result, error) {
		writeFixtureFile(t, f.dir, "shared.txt", "main line\nfeature line\n")
		writeFixtureFile(t, f.dir, "scratch.sh", "scratch\n")
		fixtureGit(t, f.dir, "add", "shared.txt")
		fixtureGit(t, f.dir, "commit", "--no-edit")
		return &agent.Result{Output: json.RawMessage(`{"summary":"resolve","edited_paths":["shared.txt"]}`)}, nil
	}}
	sctx := f.context(t, ag, config.RebaseStrategyMerge)
	if err := mergeWithAgent(context.Background(), sctx, f.mainSHA); err != nil {
		t.Fatal(err)
	}
	if err := stagePipelineChanges(sctx); err != nil {
		t.Fatal(err)
	}
	if files := gitCmd(t, f.dir, "diff", "--cached", "--name-only"); strings.Contains(files, "scratch.sh") {
		t.Fatalf("staged scratch: %s", files)
	}
	if got := gitCmd(t, f.dir, "show", "HEAD:shared.txt"); !strings.Contains(got, "feature line") {
		t.Fatalf("missing resolution: %s", got)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "scratch.sh")); err != nil {
		t.Fatal(err)
	}
}

func TestMergeResolverRejectsCommittedScratchWithoutLosingIt(t *testing.T) {
	f := newMergeFixture(t, true)
	ag := &mockAgent{name: "test", runFn: func(_ context.Context, _ agent.RunOpts) (*agent.Result, error) {
		writeFixtureFile(t, f.dir, "shared.txt", "main line\nfeature line\n")
		writeFixtureFile(t, f.dir, "scratch.sh", "scratch\n")
		fixtureGit(t, f.dir, "add", "shared.txt", "scratch.sh")
		fixtureGit(t, f.dir, "commit", "--no-edit")
		return &agent.Result{Output: json.RawMessage(`{"summary":"resolve","edited_paths":["shared.txt"]}`)}, nil
	}}
	sctx := f.context(t, ag, config.RebaseStrategyMerge)
	if err := mergeWithAgent(context.Background(), sctx, f.mainSHA); err == nil {
		t.Fatal("accepted committed scratch")
	}
	if head := gitCmd(t, f.dir, "rev-parse", "HEAD"); head != f.headSHA {
		t.Fatalf("head = %s, want %s", head, f.headSHA)
	}
	data, err := os.ReadFile(filepath.Join(f.dir, "scratch.sh"))
	if err != nil || string(data) != "scratch\n" {
		t.Fatalf("scratch = %q, %v", data, err)
	}
}

// advanceMainWithTrackedDoc commits a new tracked doc on main after the fixture
// diverged, the way a base-branch doc lands while a later repair merges it.
// It returns the new main tip.
func advanceMainWithTrackedDoc(t *testing.T, f mergeFixture, name, content string) string {
	t.Helper()
	gitCmd(t, f.dir, "checkout", "main")
	if err := os.MkdirAll(filepath.Join(f.dir, filepath.Dir(name)), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, f.dir, name, content)
	gitCmd(t, f.dir, "add", "-A")
	gitCmd(t, f.dir, "commit", "-m", "main adds tracked doc")
	gitCmd(t, f.dir, "push", "origin", "main")
	mainSHA := gitCmd(t, f.dir, "rev-parse", "HEAD")
	gitCmd(t, f.dir, "checkout", "feature")
	return mainSHA
}

// TestMergeResolverDoesNotRefuseBaseBranchFileAsScratch rejects refusing a
// merge that carries a tracked base-branch doc whose path an earlier agent
// round recorded as scratch, even though the repair itself added nothing there.
func TestMergeResolverDoesNotRefuseBaseBranchFileAsScratch(t *testing.T) {
	f := newMergeFixture(t, true)
	const doc = "docs/run/legacy-backlog-import.md"
	mainSHA := advanceMainWithTrackedDoc(t, f, doc, "# backlog\n")
	ag := &mockAgent{name: "test", runFn: func(_ context.Context, _ agent.RunOpts) (*agent.Result, error) {
		writeFixtureFile(t, f.dir, "shared.txt", "main line\nfeature line\n")
		fixtureGit(t, f.dir, "add", "shared.txt")
		fixtureGit(t, f.dir, "commit", "--no-edit")
		return &agent.Result{Output: json.RawMessage(`{"summary":"resolve","edited_paths":["shared.txt"]}`)}, nil
	}}
	sctx := f.context(t, ag, config.RebaseStrategyMerge)
	if err := sctx.DB.AddRunScratchFile(sctx.Run.ID, doc); err != nil {
		t.Fatal(err)
	}
	if err := mergeWithAgent(context.Background(), sctx, mainSHA); err != nil {
		t.Fatalf("merge refused a file already on the base branch: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(f.dir, doc))
	if err != nil || string(data) != "# backlog\n" {
		t.Fatalf("base doc = %q, %v", data, err)
	}
	if got := gitCmd(t, f.dir, "show", "HEAD:"+doc); got != "# backlog" {
		t.Fatalf("merged doc = %q", got)
	}
}

// TestMergeResolverStillRefusesGenuineScratchWhenBaseAddsFiles keeps the guard
// honest once base-branch files are excluded: a repair that itself commits a
// scratch file is still refused, naming the repair's own file and not the
// base file that merely shares the scratch table.
func TestMergeResolverStillRefusesGenuineScratchWhenBaseAddsFiles(t *testing.T) {
	f := newMergeFixture(t, true)
	const doc = "docs/run/legacy-backlog-import.md"
	mainSHA := advanceMainWithTrackedDoc(t, f, doc, "# backlog\n")
	ag := &mockAgent{name: "test", runFn: func(_ context.Context, _ agent.RunOpts) (*agent.Result, error) {
		writeFixtureFile(t, f.dir, "shared.txt", "main line\nfeature line\n")
		writeFixtureFile(t, f.dir, "scratch.sh", "scratch\n")
		fixtureGit(t, f.dir, "add", "shared.txt", "scratch.sh")
		fixtureGit(t, f.dir, "commit", "--no-edit")
		return &agent.Result{Output: json.RawMessage(`{"summary":"resolve","edited_paths":["shared.txt"]}`)}, nil
	}}
	sctx := f.context(t, ag, config.RebaseStrategyMerge)
	if err := sctx.DB.AddRunScratchFile(sctx.Run.ID, doc); err != nil {
		t.Fatal(err)
	}
	err := mergeWithAgent(context.Background(), sctx, mainSHA)
	if err == nil {
		t.Fatal("accepted committed scratch")
	}
	if !strings.Contains(err.Error(), "scratch.sh") {
		t.Fatalf("refusal names %v, want the repair's own scratch.sh", err)
	}
	if head := gitCmd(t, f.dir, "rev-parse", "HEAD"); head != f.headSHA {
		t.Fatalf("head = %s, want %s", head, f.headSHA)
	}
	data, readErr := os.ReadFile(filepath.Join(f.dir, "scratch.sh"))
	if readErr != nil || string(data) != "scratch\n" {
		t.Fatalf("scratch = %q, %v", data, readErr)
	}
}

func assertScratchExcludedFromCommit(t *testing.T, dir string) {
	t.Helper()
	files := gitCmd(t, dir, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD")
	if strings.Contains(files, "scratch.sh") || !strings.Contains(files, "README.md") {
		t.Fatalf("committed files: %s", files)
	}
	if _, err := os.Stat(filepath.Join(dir, "scratch.sh")); err != nil {
		t.Fatal(err)
	}
}

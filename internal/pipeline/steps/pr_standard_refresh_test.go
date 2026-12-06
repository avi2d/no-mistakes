package steps

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const standardAuthorFixture = "## Why\n\nKeep this exact text.\n\n## What changed\n\n- A change.\n\n## Before and After\n\nBefore: old. After: new.\n\n## How it was checked\n\n- Checked.\n\n## What is out of scope or left\n\nNothing.\n"

func TestPRStandardRefreshDoesNotReplaceAuthorSectionsOrDuplicateValidation(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	env, _ := fakeGH(t, "https://github.com/test/repo/pull/42")
	bodyFile := envEntry(env, "FAKE_CLI_PR_BODY_FILE")
	author := standardAuthorFixture
	if err := os.WriteFile(bodyFile, []byte(author), 0600); err != nil {
		t.Fatal(err)
	}
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		data, _ := json.Marshal(prContent{Title: "replacement", Body: "## What Changed\n\nreplacement"})
		return &agent.Result{Output: data}, nil
	}}
	sctx := newPRTestContext(t, ag, dir, base, head, config.Commands{})
	sctx.Env = env
	insertCompletedStep(t, sctx, types.StepReview, `{"risk_level":"medium","risk_rationale":"Risk from the review\n## Risk Assessment\n\n</details>"}`, "")
	insertCompletedStep(t, sctx, types.StepTest, `{"testing_summary":"Recorded Test result"}`, "")
	for i := 0; i < 2; i++ {
		if _, err := (&PRStep{}).Execute(sctx); err != nil {
			t.Fatal(err)
		}
		body := string(mustRead(t, bodyFile))
		record := assertStandardPRBody(t, body, author, head)
		t.Run("review risk cannot add a heading or close Validation", func(t *testing.T) {
			if !strings.Contains(record, "Risk from the review ## Risk Assessment &lt;/details&gt;") {
				t.Fatalf("review rationale was not rendered as one line of text: %s", record)
			}
		})
		for _, evidence := range []string{"Risk from the review", "Recorded Test result"} {
			if !strings.Contains(record, evidence) {
				t.Fatalf("refresh %d omitted %q: %s", i, evidence, record)
			}
		}
	}
}

func TestPRStandardCreateDoesNotPublishDraftWithoutFiveAuthorSections(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		supplied bool
		wantErr  bool
	}{
		{name: "drafted", body: standardAuthorFixture},
		{name: "supplied", body: standardAuthorFixture, supplied: true},
		{name: "malformed", body: strings.Replace(standardAuthorFixture, "## Before and After", "### Before and After", 1), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, base, head := setupGitRepo(t)
			env, logFile := fakeGH(t, "")
			const title = "feat: add bar"
			ag := &mockAgent{name: "test", runFn: func(_ context.Context, opts agent.RunOpts) (*agent.Result, error) {
				if tc.supplied {
					t.Fatal("the supplied title and description must not be drafted")
				}
				if !strings.Contains(opts.Prompt, "## Before and After") || !strings.Contains(opts.Prompt, "Private intent for the drafting turn") {
					t.Fatal("the draft prompt omitted the structure or intent")
				}
				data, _ := json.Marshal(prContent{Title: title, Body: tc.body})
				return &agent.Result{Output: data}, nil
			}}
			sctx := newPRTestContext(t, ag, dir, base, head, config.Commands{})
			sctx.Env = env
			completeCleanReview(t, sctx)
			sctx.UserIntent = "Private intent for the drafting turn."
			sctx.Config.PR.Appendix = config.PRAppendixCollapsed
			publishIntent := false
			sctx.Config.PR.PublishIntent = &publishIntent
			if tc.supplied {
				suppliedTitle := title
				sctx.Run.PRTitle, sctx.Run.PRBody = &suppliedTitle, &tc.body
			}
			_, err := (&PRStep{}).Execute(sctx)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "five standard headings") ||
					strings.Contains(string(mustRead(t, logFile)), "pr create") {
					t.Fatalf("malformed draft was not refused before create: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			body := string(mustRead(t, envEntry(env, "FAKE_CLI_PR_BODY_FILE")))
			assertStandardPRBody(t, body, tc.body, head)
			if strings.Contains(body, sctx.UserIntent) {
				t.Fatal("raw intent was published")
			}
		})
	}
}

func assertStandardPRBody(t *testing.T, body, author, head string) string {
	t.Helper()
	parts, err := parsePROwnedBody(body)
	if err != nil {
		t.Fatal(err)
	}
	if parts.before != author+"\n\n" {
		t.Fatalf("author bytes changed: %q", parts.before)
	}
	if parts.after != "" || strings.Count(body, "<summary>Validation</summary>") != 1 ||
		!strings.HasPrefix(parts.appendix, "<details>\n<summary>Validation</summary>\n\n") ||
		!strings.HasSuffix(parts.appendix, "\n</details>") {
		t.Fatalf("body does not end with one closed Validation record: %q", body)
	}
	for _, heading := range []string{"## Risk Assessment", "## Testing", "## Pipeline"} {
		if strings.Contains(body, "\n"+heading+"\n") {
			t.Fatalf("body contains a generated H2 %q: %q", heading, body)
		}
	}
	if got := publishedAttestationHead(t, body); got != head {
		t.Fatalf("attestation head = %q, want %q", got, head)
	}
	return parts.appendix
}

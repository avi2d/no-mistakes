package steps

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
)

func TestPRStandardRefreshDoesNotReplaceAuthorSectionsOrDuplicateValidation(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	env, _ := fakeGH(t, "https://github.com/test/repo/pull/42")
	bodyFile := envEntry(env, "FAKE_CLI_PR_BODY_FILE")
	author := "## Why\n\nKeep this exact text.\n\n## What changed\n\n- A change.\n\n## Before and After\n\nBefore: old. After: new.\n\n## How it was checked\n\n- Checked.\n\n## What is out of scope or left\n\nNothing.\n"
	if err := os.WriteFile(bodyFile, []byte(author), 0600); err != nil {
		t.Fatal(err)
	}
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		data, _ := json.Marshal(prContent{Title: "replacement", Body: "## What Changed\n\nreplacement"})
		return &agent.Result{Output: data}, nil
	}}
	sctx := newPRTestContext(t, ag, dir, base, head, config.Commands{})
	sctx.Env = env
	for i := 0; i < 2; i++ {
		if _, err := (&PRStep{}).Execute(sctx); err != nil {
			t.Fatal(err)
		}
		body := string(mustRead(t, bodyFile))
		parts, err := parsePROwnedBody(body)
		if err != nil {
			t.Fatalf("refresh %d: %v", i, err)
		}
		if parts.before != author+"\n\n" {
			t.Fatalf("refresh %d changed author bytes: %q", i, parts.before)
		}
		if parts.after != "" || strings.Count(parts.appendix, "<summary>Validation</summary>") != 1 {
			t.Fatalf("refresh %d does not have one final Validation record: %q", i, body)
		}
		if !strings.HasPrefix(parts.appendix, validationDetailsOpen) || !strings.HasSuffix(parts.appendix, validationDetailsClose) {
			t.Fatalf("refresh %d has generated content outside Validation: %q", i, parts.appendix)
		}
	}
}

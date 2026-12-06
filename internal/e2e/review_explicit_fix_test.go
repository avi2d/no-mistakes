//go:build e2e

package e2e

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestLaterReviewDoesNotPublishWithoutTheSelectedAskUserFix(t *testing.T) {
	scenario := writeScenario(t, "review.yaml", `actions:
  - match: "Investigate previous review findings"
    edits:
      - {path: card.txt, new: "id=toast testId=toast\n"}
    structured: {summary: "set the card ID"}
  - match: "Fix-round provenance:"
    structured:
      findings:
        - {id: keep-testid, severity: warning, file: card.txt, line: 1, description: "Keep the existing test ID", action: ask-user, review_scope: source}
        - {id: style, severity: info, file: card.txt, line: 1, description: "Use separate lines", action: auto-fix, review_scope: source}
      risk_level: low
      risk_rationale: "Selector compatibility"
      risk_scope: source-or-external
  - match: "Review the code changes and return structured findings"
    structured:
      findings:
        - {id: add-id, severity: warning, file: card.txt, line: 1, description: "Add a stable card ID", action: ask-user, review_scope: source}
      risk_level: low
      risk_rationale: "The card has no ID"
      risk_scope: source-or-external
`)
	h := NewHarness(t, SetupOpts{Agent: "claude", Scenario: scenario})
	h.setTrustedConfig("review:\n  defer_non_errors: true\n  max_fix_rounds: 2\n", "defer later review warnings")
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	const branch = "feature/card"
	h.CommitChange(branch, "card.txt", "testId=error-card\n", "add card")
	if out, err := h.Run("axi", "run", "--intent", "Give the card a stable ID"); err != nil || !strings.Contains(out, "add-id") {
		t.Fatalf("initial review: %v\n%s", err, out)
	}
	if out, err := h.Run("axi", "respond", "--action", "fix", "--findings", "add-id"); err != nil || !strings.Contains(out, "keep-testid") {
		t.Fatalf("second review: %v\n%s", err, out)
	}

	const secondFix = `actions:
  - match: "Investigate previous review findings"
    edits:
      - {path: card.txt, old: "testId=toast", new: "testId=error-card"}
    structured: {summary: "restore the original test ID"}
`
	if err := os.WriteFile(scenario, []byte(secondFix+cleanCatchAllAction), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := h.Run("axi", "respond", "--action", "fix", "--findings", "keep-testid,style")
	if err != nil {
		t.Fatalf("second fix: %v\n%s", err, out)
	}
	card, err := h.runGit(context.Background(), h.UpstreamDir, "show", "refs/heads/"+branch+":card.txt")
	if err != nil || string(card) != "id=toast testId=error-card\n" {
		t.Fatalf("published card = %q, error = %v\n%s", card, err, out)
	}
	recorded := recordedDispositionsBlock(out)
	for _, want := range []string{"sent_to_fixer[1]: keep-testid", "follow_ups[1]: style", "kept[1]: add-id"} {
		if !strings.Contains(recorded, want) {
			t.Errorf("missing %q in dispositions:\n%s", want, recorded)
		}
	}
}

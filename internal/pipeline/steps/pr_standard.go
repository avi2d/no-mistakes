package steps

import (
	"fmt"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

const (
	standardPRNarrativeBudget = 8 * 1024
	standardPRRecordMarker    = "<!-- no-mistakes-validation:standard -->"
)

const standardPRTemplate = `## Why

Explain the problem and the goal in at most two sentences. Use intent as context, not as prose to quote. If the reason is not known, say so.

## What changed

Use up to four bullets about behavior supported by the final diff, not a commit list.

## Before and After

Describe the observable behavior before and after. If there is no visible change, say so.

## How it was checked

Name only checks and results you know took place. If none are known, say so; the recorded pipeline checks are attached separately.

## What is out of scope or left

Name known limits and work that remains. Do not infer an approval or a clean result.
`

func standardPRConfigured(sctx *pipeline.StepContext, provider scm.Provider) bool {
	return provider == scm.ProviderGitHub && sctx.Config != nil &&
		appendixMode(sctx) == config.PRAppendixCollapsed && !sctx.Config.PR.PublishesIntent()
}

var standardPRHeadings = [...]string{
	"## Why",
	"## What changed",
	"## Before and After",
	"## How it was checked",
	"## What is out of scope or left",
}

func hasStandardPRNarrative(body string) bool {
	headings := standardPRH2s(body)
	next := 0
	for _, heading := range headings {
		if next < len(standardPRHeadings) && heading == standardPRHeadings[next] {
			next++
		}
	}
	return next == len(standardPRHeadings)
}

func validateStandardPRNarrative(body string) error {
	headings := standardPRH2s(body)
	if len(headings) != len(standardPRHeadings) {
		return fmt.Errorf("PR narrative must contain the five standard headings exactly once")
	}
	for i, heading := range headings {
		if heading != standardPRHeadings[i] {
			return fmt.Errorf("PR narrative heading %d must be %q", i+1, standardPRHeadings[i])
		}
	}
	return nil
}

func standardPRH2s(body string) []string {
	var headings []string
	var fence markdownFence
	inComment := false
	for _, raw := range strings.Split(body, "\n") {
		if !inComment {
			inFence := fence.marker != 0
			fence.consume(raw)
			if inFence || fence.marker != 0 {
				continue
			}
		}
		line := strings.TrimSuffix(raw, "\r")
		if !inComment {
			if strings.HasPrefix(line, "## ") {
				headings = append(headings, line)
			}
			_, line, inComment = strings.Cut(line, "<!--")
		}
		if inComment && strings.Contains(line, "-->") {
			inComment = false
		}
	}
	return headings
}

func hasStandardPRRecord(parts prOwnedBody) bool {
	return strings.HasPrefix(parts.appendix, validationDetailsOpen+standardPRRecordMarker+"\n")
}

func (s *PRStep) buildStandardPRAppendix(sctx *pipeline.StepContext, provider scm.Provider) (string, error) {
	pipelineMD, risk, testing, evidence := s.buildPipelineSectionFor(sctx, provider, true)
	if strings.Count(pipelineMD, pipelineAttestationCommentPrefix) != 1 {
		return "", fmt.Errorf("cannot publish Validation without recorded pipeline evidence and attestation")
	}
	var riskMD string
	if strings.TrimSpace(risk) != "" {
		riskText := escapePRText(oneLineRisk(risk), prBodyHTML)
		riskMD = "**Recorded review risk**\n\n" + neutralizeAttestationMarkers(provider, riskText)
	}
	if rest, ok := strings.CutPrefix(testing, "## Testing\n\n"); ok {
		testing = "**Testing**\n\n" + rest
	}
	if rest, ok := strings.CutPrefix(pipelineMD, "## Pipeline\n\n"); ok {
		pipelineMD = "**Pipeline**\n\n" + rest
	}
	return joinBlocks(standardPRRecordMarker, pipelineMD, riskMD, neutralizeAttestationMarkers(provider, testing), neutralizeAttestationMarkers(provider, evidence)), nil
}

func (s *PRStep) publishStandardPRNarrative(sctx *pipeline.StepContext, provider scm.Provider, content prContent, bodyLimit int) (prContent, error) {
	if err := validateStandardPRNarrative(content.Body); err != nil {
		return prContent{}, err
	}
	warnStandardPRNarrativeBudget(sctx, content.Body)
	appendix, err := s.buildStandardPRAppendix(sctx, provider)
	if err != nil {
		return prContent{}, err
	}
	narrative := neutralizeAttestationMarkers(provider, content.Body)
	return composeOwnedPRContent(prOwnedBody{before: narrative}, content.Title, wrapValidation(appendIssuesSection(appendix, issuesSection(sctx, narrative))), bodyLimit, sctx.WorkDir, nmWorktreesRoot())
}

func warnStandardPRNarrativeBudget(sctx *pipeline.StepContext, body string) {
	if len(body) > standardPRNarrativeBudget {
		sctx.Log(fmt.Sprintf("PR author text is %d bytes, over the %d-byte PR description guidance; shorten it or link to extra material", len(body), standardPRNarrativeBudget))
	}
}

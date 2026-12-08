package steps

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
)

const scratchFilePrompt = "\n\nPut scratch scripts in a temporary directory outside the worktree. In edited_paths, list every repository-relative file you intentionally created or edited for the change, excluding scratch files."

func runScratchAwareAgent(sctx *pipeline.StepContext, opts agent.RunOpts, run func(agent.RunOpts) (*agent.Result, error), preservedRefs ...string) (*agent.Result, error) {
	before, err := scratchFileSnapshot(sctx)
	if err != nil {
		return nil, err
	}
	// Files already tracked on a preserved ref (the recorded head, the base
	// tip) are never the repair's own additions, even when the concluded
	// merge makes the before..HEAD tree diff report them as added.
	preserved := make(map[string]bool)
	for _, ref := range preservedRefs {
		if ref == "" {
			continue
		}
		raw, err := stepGitRunRaw(sctx, "ls-tree", "-r", "--name-only", "-z", ref)
		if err != nil {
			return nil, fmt.Errorf("list preserved files: %w", err)
		}
		for _, path := range strings.Split(raw, "\x00") {
			before[path] = true
			preserved[path] = true
		}
	}
	head, err := stepGitRun(sctx, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	opts.JSONSchema, err = schemaWithEditedPaths(opts.JSONSchema)
	if err != nil {
		return nil, err
	}
	opts.Prompt += scratchFilePrompt
	result, runErr := run(opts)
	var output []byte
	if result != nil {
		output = result.Output
	}
	if err := recordAgentScratchFiles(sctx, before, output); err != nil {
		return nil, err
	}
	if runErr != nil {
		return result, runErr
	}
	if err := refuseCommittedScratchFiles(sctx, head, preserved); err != nil {
		return nil, err
	}
	return result, nil
}

func scratchFileSnapshot(sctx *pipeline.StepContext) (map[string]bool, error) {
	raw, err := stepGitRunRaw(sctx, "ls-files", "-c", "-o", "--exclude-standard", "-z")
	if err != nil {
		return nil, fmt.Errorf("list worktree files: %w", err)
	}
	files := make(map[string]bool)
	for _, path := range strings.Split(raw, "\x00") {
		if path != "" {
			files[path] = true
		}
	}
	return files, nil
}

func recordAgentScratchFiles(sctx *pipeline.StepContext, before map[string]bool, output []byte) error {
	after, err := scratchFileSnapshot(sctx)
	if err != nil {
		return err
	}
	var result struct {
		EditedPaths *[]string `json:"edited_paths"`
	}
	validOutput := json.Unmarshal(output, &result) == nil
	intended := make(map[string]bool)
	if validOutput && result.EditedPaths != nil {
		for _, path := range *result.EditedPaths {
			intended[path] = true
		}
	}
	for path := range after {
		if before[path] || intended[path] {
			continue
		}
		if err := sctx.DB.AddRunScratchFile(sctx.Run.ID, path); err != nil {
			return err
		}
		sctx.Log(fmt.Sprintf("warning: leaving agent scratch file uncommitted: %s", path))
	}
	return nil
}

func untrackScratchBeforeRestore(sctx *pipeline.StepContext, restoreHead string) error {
	scratch, err := sctx.DB.RunScratchFiles(sctx.Run.ID)
	if err != nil {
		return err
	}
	raw, err := stepGitRunRaw(sctx, "ls-tree", "-r", "--name-only", "-z", restoreHead)
	if err != nil {
		return err
	}
	tracked := make(map[string]bool)
	for _, path := range strings.Split(raw, "\x00") {
		tracked[path] = true
	}
	args := []string{"--literal-pathspecs", "rm", "--cached", "-f", "--ignore-unmatch", "--"}
	for _, path := range scratch {
		if !tracked[path] {
			args = append(args, path)
		}
	}
	if len(args) == 6 {
		return nil
	}
	_, err = stepGitRun(sctx, args...)
	return err
}

// refuseCommittedScratchFiles refuses a head that commits a recorded
// scratch file. exclude names files already tracked where the repair started
// (the recorded head, the base tip): a merge concludes with those files added
// relative to beforeHead, but the repair did not add them, so only paths
// outside exclude count as the repair's own additions.
func refuseCommittedScratchFiles(sctx *pipeline.StepContext, beforeHead string, exclude map[string]bool) error {
	raw, err := stepGitRunRaw(sctx, "diff", "--name-only", "--diff-filter=A", "-z", beforeHead+"..HEAD")
	if err != nil {
		return fmt.Errorf("inspect agent commits for scratch files: %w", err)
	}
	scratch, err := sctx.DB.RunScratchFiles(sctx.Run.ID)
	if err != nil {
		return err
	}
	added := make(map[string]bool)
	for _, path := range strings.Split(raw, "\x00") {
		added[path] = true
	}
	for _, path := range scratch {
		if added[path] && !exclude[path] {
			return fmt.Errorf("agent committed scratch file %q; refusing to publish the commit", path)
		}
	}
	return nil
}

func schemaWithEditedPaths(schema json.RawMessage) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(schema, &object); err != nil {
		return nil, err
	}
	var properties map[string]json.RawMessage
	if err := json.Unmarshal(object["properties"], &properties); err != nil {
		return nil, err
	}
	properties["edited_paths"] = json.RawMessage(`{"type":"array","items":{"type":"string"}}`)
	encoded, err := json.Marshal(properties)
	if err != nil {
		return nil, err
	}
	object["properties"] = encoded
	return json.Marshal(object)
}

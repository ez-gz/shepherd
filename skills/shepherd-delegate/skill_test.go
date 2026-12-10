package shepherddelegate

import (
	"strings"
	"testing"
)

func TestDelegationSkillCarriesCoreWorkflowContract(t *testing.T) {
	skill := strings.Join(strings.Fields(Skill), " ")
	for _, want := range []string{
		"skills/manage-shepherd/SKILL.md",
		"RUNNERS.md",
		"$SHEPHERD_SESSION_ID",
		"shepherd ws root add",
		"shepherd spawn --json -r claude -m sonnet",
		"returned `id` field",
		"brief-<tag>.md",
		"<TAG>-PLAN",
		"<TAG>-Q",
		"<TAG>-DONE",
		"shepherd peek",
		"shepherd keys",
		"shepherd send --no-enter",
		"accepted, stand down",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("shepherd-delegate SKILL.md is missing %q", want)
		}
	}
}

// Every field lesson captured from pilot operations must remain in RUNNERS.md
// so future edits cannot silently drop hard-won operational knowledge.
func TestRunnersReferenceCarriesAllFieldLessons(t *testing.T) {
	runners := strings.Join(strings.Fields(Runners), " ")
	for _, want := range []string{
		"## Codex",
		"cursor starts on the **current** model",
		"press `s`",
		"session-only",
		"## Claude Code",
		"saves `<model>` as the user's global default",
		"CLAUDE_CODE_CHILD_SESSION",
		"Shepherd strips these verified Claude nesting markers",
		"panes launched outside Shepherd may still inherit them",
		"## Hosted CLIs (`-r no-agent`)",
		"never executed as a shell command",
		"### `agy`",
		"trust-folder prompt",
		"shepherd keys <id> Enter",
		"--dangerously-skip-permissions",
		"(known issue)",
	} {
		if !strings.Contains(runners, want) {
			t.Errorf("shepherd-delegate RUNNERS.md is missing field lesson %q", want)
		}
	}
	for _, forbidden := range []string{
		"improvements item 4",
		"Fixed in Shepherd",
	} {
		if strings.Contains(runners, forbidden) {
			t.Errorf("shepherd-delegate RUNNERS.md still contains %q", forbidden)
		}
	}
}

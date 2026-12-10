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
		"shepherd spawn -r claude -m sonnet",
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
		"Fixed in Shepherd ≥ this release",
		"## Hosted CLIs (`-r no-agent`)",
		"never executed as a shell command",
		"### `agy`",
		"trust-folder prompt",
		"shepherd keys <id> Enter",
		"--dangerously-skip-permissions",
		"under investigation",
		"improvements item 4",
	} {
		if !strings.Contains(runners, want) {
			t.Errorf("shepherd-delegate RUNNERS.md is missing field lesson %q", want)
		}
	}
}

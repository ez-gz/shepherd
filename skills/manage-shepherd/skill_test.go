package manageshepherd

import (
	"strings"
	"testing"
)

func TestManageShepherdSkillStaysFocusedAndCarriesMultiAgentRecipe(t *testing.T) {
	skill := strings.Join(strings.Fields(Skill), " ")
	for _, want := range []string{
		"skills/shepherd-delegate/SKILL.md",
		"skills/shepherd-delegate/RUNNERS.md",
		"shepherd keys",
		"shepherd send [--no-enter]",
		"shepherd ws create X -C ~/code/app",
		"shepherd spawn --json -r claude --model sonnet -t",
		"shepherd spawn --json -r no-agent -t",
		"read the `id` field",
		`agy --model gemini-4-neon-xhigh --dangerously-skip-permissions --mode accept-edits --settings '{\"artifactReviewPolicy\":\"always-proceed\"}'`,
		"shepherd peek <neon-id> --lines 25",
		"shepherd keys <neon-id> Enter",
		"confirm the spawns",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("manage-shepherd SKILL.md is missing %q", want)
		}
	}

	for _, obsolete := range []string{
		"## Leading builder sessions",
		"below the list",
	} {
		if strings.Contains(skill, obsolete) {
			t.Errorf("manage-shepherd SKILL.md still contains %q", obsolete)
		}
	}
}

func TestAgentsPointsToBothSkillsAndUsesCurrentLayoutTerms(t *testing.T) {
	agents := strings.Join(strings.Fields(Agents), " ")
	for _, want := range []string{
		"skills/manage-shepherd/SKILL.md",
		"skills/shepherd-delegate/SKILL.md",
		"skills/shepherd-delegate/RUNNERS.md",
		"preview pane",
	} {
		if !strings.Contains(agents, want) {
			t.Errorf("AGENTS.md is missing %q", want)
		}
	}
	if strings.Contains(agents, "pane below the list") {
		t.Error("AGENTS.md still mentions stale 'pane below the list'")
	}
}

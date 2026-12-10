// Package shepherddelegate exposes the agent-to-agent delegation skill and
// per-runner reference to the installed Shepherd binary so `shepherd init` can
// install them into ~/.shepherd without a checkout.
package shepherddelegate

import _ "embed"

// Skill is the agent-to-agent delegation and coordination playbook.
//
//go:embed SKILL.md
var Skill string

// Runners is the extensible per-runner reference (Codex, Claude, hosted CLIs).
//
//go:embed RUNNERS.md
var Runners string

package shepherd

import (
	"strings"
	"testing"
	"time"
)

func TestParseKeyNormalizesNamedKeysAndChords(t *testing.T) {
	tests := []struct {
		raw      string
		wantTmux string
		literal  bool
	}{
		{"Enter", "Enter", false},
		{"return", "Enter", false},
		{"Esc", "Escape", false},
		{"escape", "Escape", false},
		{"Up", "Up", false},
		{"down", "Down", false},
		{"Left", "Left", false},
		{"Right", "Right", false},
		{"Tab", "Tab", false},
		{"S-Tab", "BTab", false},
		{"btab", "BTab", false},
		{"Space", "Space", false},
		{" ", "Space", false},
		{"Backspace", "BSpace", false},
		{"Delete", "DC", false},
		{"PgUp", "PPage", false},
		{"PgDn", "NPage", false},
		{"Home", "Home", false},
		{"End", "End", false},
		{"F1", "F1", false},
		{"f12", "F12", false},
		{"C-c", "C-c", false},
		{"c-C", "C-c", false},
		{"C-\\", "C-\\", false},
		{"s", "s", true},
		{"1", "1", true},
		{"-", "-", true},
		{"/", "/", true},
	}
	for _, test := range tests {
		spec, err := ParseKey(test.raw)
		if err != nil {
			t.Errorf("ParseKey(%q) unexpected error: %v", test.raw, err)
			continue
		}
		if spec.TmuxName != test.wantTmux || spec.Literal != test.literal {
			t.Errorf("ParseKey(%q) = %+v, want TmuxName=%q Literal=%v", test.raw, spec, test.wantTmux, test.literal)
		}
	}
}

func TestParseKeyRejectsUnknownMultiCharTokensAndControlBytes(t *testing.T) {
	for _, bad := range []string{"", "hello", "F0", "F13", "C-1", "C-cc", " Enter", "\n", "\x03", "Up Down"} {
		if _, err := ParseKey(bad); err == nil {
			t.Errorf("ParseKey(%q) succeeded, want error", bad)
		}
	}
	if _, err := ParseKey("hello"); err == nil || !strings.Contains(err.Error(), "send --no-enter") {
		t.Fatalf("multi-char error = %v, want hint to use send --no-enter", err)
	}
}

func TestValidateKeysBoundsCountAndDelay(t *testing.T) {
	if _, err := ValidateKeys(nil, 0); err == nil {
		t.Fatal("ValidateKeys(nil) succeeded")
	}
	tooMany := make([]string, MaxKeysPerCall+1)
	for index := range tooMany {
		tooMany[index] = "Down"
	}
	if _, err := ValidateKeys(tooMany, 0); err == nil {
		t.Fatal("ValidateKeys accepted oversized key burst")
	}
	if _, err := ValidateKeys([]string{"Enter"}, -time.Millisecond); err == nil {
		t.Fatal("ValidateKeys accepted negative delay")
	}
	if _, err := ValidateKeys([]string{"Enter"}, MaxKeyDelay+time.Millisecond); err == nil {
		t.Fatal("ValidateKeys accepted excessive delay")
	}
	if _, err := ValidateKeys([]string{"Down", "Enter"}, 150*time.Millisecond); err != nil {
		t.Fatalf("ValidateKeys valid call failed: %v", err)
	}
}

func TestValidateModelChecksSyntaxAndRunnerSupport(t *testing.T) {
	for _, valid := range []struct {
		backend Backend
		model   string
	}{
		{BackendClaude, "sonnet"},
		{BackendClaude, "claude-sonnet-4-6"},
		{BackendCodex, "gpt-5.4"},
	} {
		if err := ValidateModel(valid.backend, valid.model); err != nil {
			t.Errorf("ValidateModel(%q, %q) unexpected error: %v", valid.backend, valid.model, err)
		}
	}
	for _, bad := range []struct {
		backend Backend
		model   string
		want    string
	}{
		{BackendClaude, "", "cannot be empty"},
		{BackendClaude, "-sonnet", "cannot start with '-'"},
		{BackendCodex, "--dangerously-skip-permissions", "cannot start with '-'"},
		{BackendClaude, "sonnet 4", "whitespace"},
		{BackendCodex, "gpt\t5", "whitespace"},
		{BackendCodex, "gpt\n5", "whitespace"},
		{BackendNoAgent, "sonnet", "no-agent"},
	} {
		err := ValidateModel(bad.backend, bad.model)
		if err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("ValidateModel(%q, %q) = %v, want error containing %q", bad.backend, bad.model, err, bad.want)
		}
	}
}

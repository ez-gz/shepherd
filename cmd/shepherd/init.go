package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ez-gz/shepherd/internal/format"
	"github.com/ez-gz/shepherd/internal/home"
	learnshepherd "github.com/ez-gz/shepherd/skills/learn-shepherd"
	manageshepherd "github.com/ez-gz/shepherd/skills/manage-shepherd"
	shepherddelegate "github.com/ez-gz/shepherd/skills/shepherd-delegate"
)

const quickstartDocumentName = "QUICKSTART.md"

// claudePointer keeps one source of truth. Claude Code looks for CLAUDE.md and
// Codex looks for AGENTS.md, so the pointer exists rather than a second copy of
// the instructions that could drift from the first.
const claudePointer = `# Shepherd

Read [AGENTS.md](AGENTS.md) in this directory. It is the operating contract for
maintaining Shepherd state, and it applies to you in full.
`

// pilotDoc is one file installed into the Shepherd home directory.
type pilotDoc struct {
	relative string
	contents string
}

func pilotDocs() []pilotDoc {
	return []pilotDoc{
		{relative: "AGENTS.md", contents: manageshepherd.Agents},
		{relative: "CLAUDE.md", contents: claudePointer},
		{relative: quickstartDocumentName, contents: learnshepherd.Instructions},
		{relative: filepath.Join("skills", "manage-shepherd", "SKILL.md"), contents: manageshepherd.Skill},
		{relative: filepath.Join("skills", "shepherd-delegate", "SKILL.md"), contents: shepherddelegate.Skill},
		{relative: filepath.Join("skills", "shepherd-delegate", "RUNNERS.md"), contents: shepherddelegate.Runners},
	}
}

func (a *app) runInit(args []string) error {
	flags := a.newFlagSet("shepherd init")
	force := flags.Bool("force", false, "overwrite existing instruction files")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: shepherd init [--force]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: shepherd init [--force]")
	}
	dir, written, err := installPilotDocs(*force)
	if err != nil {
		return err
	}
	for _, name := range written {
		fmt.Fprintf(a.out, "wrote %s\n", filepath.Join(dir, name))
	}
	if !*force {
		if outdated := outdatedPilotDocs(dir); len(outdated) > 0 {
			fmt.Fprintf(a.out, "outdated instructions in %s (pass --force to refresh):\n", dir)
			for _, name := range outdated {
				fmt.Fprintf(a.out, "  %s\n", filepath.Join(dir, name))
			}
		} else if len(written) == 0 {
			fmt.Fprintf(a.out, "%s already has current instructions; pass --force to rewrite them\n", dir)
		}
	}

	// shepherd init is the explicit opt-in. An installation that already has
	// state is never seeded implicitly, so this is how a user asks for the managers
	// workstream, and how they get it back after deleting it.
	if controller, err := a.dial(defaultSocket()); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), organizeTimeout)
		if err := reprovisionManagersWorkstream(ctx, controller, a.out); err != nil {
			fmt.Fprintln(a.err, "shepherd:", format.OneLine(err.Error()))
		}
		cancel()
	}
	fmt.Fprintf(a.out, "\nStart a pilot by running an agent in %s:\n\n", dir)
	fmt.Fprintf(a.out, "  cd %s && claude\n", dir)
	fmt.Fprintf(a.out, "  cd %s && codex\n", dir)
	return nil
}

// ensurePilotDocs installs missing instruction files on any invocation, so the
// Shepherd home directory is always ready for a pilot without the user having to
// know that shepherd init exists. It never overwrites, so it costs one stat per
// file once the directory is set up.
//
// A failure here is reported but not fatal: not being able to write AGENTS.md
// is no reason to refuse to list sessions.
func ensurePilotDocs(writer io.Writer) {
	if _, _, err := installPilotDocs(false); err != nil {
		fmt.Fprintln(writer, "shepherd: could not install pilot instructions:", format.OneLine(err.Error()))
	}
}

// installPilotDocs writes any missing instruction file into the Shepherd home
// directory. Existing files are never overwritten without --force, matching how
// settings are handled: a file the user has edited is theirs.
func installPilotDocs(force bool) (string, []string, error) {
	dir, err := home.Ensure()
	if err != nil {
		return "", nil, err
	}
	var written []string
	for _, doc := range pilotDocs() {
		path := filepath.Join(dir, doc.relative)
		if !force {
			if _, err := os.Stat(path); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return "", nil, fmt.Errorf("inspect %q: %w", path, err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", nil, fmt.Errorf("create %q: %w", filepath.Dir(path), err)
		}
		if err := writePrivateFile(path, doc.contents); err != nil {
			return "", nil, err
		}
		written = append(written, doc.relative)
	}
	return dir, written, nil
}

// outdatedPilotDocs returns the relative paths of installed instruction files
// whose contents differ from what this binary embeds, so `shepherd init` can
// tell upgrading users what `--force` would refresh without overwriting edits.
func outdatedPilotDocs(dir string) []string {
	var outdated []string
	for _, doc := range pilotDocs() {
		data, err := os.ReadFile(filepath.Join(dir, doc.relative))
		if err != nil {
			continue
		}
		if string(data) != doc.contents {
			outdated = append(outdated, doc.relative)
		}
	}
	return outdated
}

// writePrivateFile installs one file atomically at mode 0600, matching how
// Shepherd writes every other file it owns.
func writePrivateFile(path, contents string) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".shepherd-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file for %q: %w", path, err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("protect temporary file for %q: %w", path, err)
	}
	if _, err := io.WriteString(temporary, contents); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("sync %q: %w", path, err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close temporary file for %q: %w", path, err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("install %q: %w", path, err)
	}
	return nil
}

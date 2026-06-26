package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// skillTargetPath returns ~/.claude/skills/teamscli/SKILL.md.
func skillTargetPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	return filepath.Join(home, ".claude", "skills", "teamscli", "SKILL.md"), nil
}

// installSkill writes the embedded SKILL.md to its target path without prompting.
// Reports whether the install was new, an update, or already current.
// Used by `teamscli setup --install-skill` (non-interactive).
func installSkill(out io.Writer, content []byte) error {
	path, err := skillTargetPath()
	if err != nil {
		return err
	}
	if existing, rerr := os.ReadFile(path); rerr == nil {
		if bytes.Equal(existing, content) {
			fmt.Fprintf(out, "skill already up to date at %s\n", path)
			return nil
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			return fmt.Errorf("updating skill: %w", err)
		}
		fmt.Fprintf(out, "skill updated at %s\n", path)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating skill directory: %w", err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("writing skill: %w", err)
	}
	fmt.Fprintf(out, "skill installed at %s\n", path)
	return nil
}

// promptAndInstallSkill is the interactive variant used by the setup wizard.
// If the skill is already up to date it reports so and skips the prompt.
// If missing or outdated it asks the user before writing.
func promptAndInstallSkill(out io.Writer, content []byte) error {
	path, err := skillTargetPath()
	if err != nil {
		return err
	}

	if existing, rerr := os.ReadFile(path); rerr == nil {
		if bytes.Equal(existing, content) {
			fmt.Fprintf(out, "✓ Skill already up to date at %s\n", path)
			return nil
		}
		fmt.Fprintf(out, "Skill at %s is outdated.\n", path)
		if !promptYesNoDefault("Update it? [Y/n]: ", true) {
			fmt.Fprintln(out, "Skipped. Run `teamscli setup` again to update later.")
			return nil
		}
	} else {
		fmt.Fprintf(out, "Install the teamscli skill for Claude into:\n  %s\n\n", path)
		if !promptYesNoDefault("Install? [Y/n]: ", true) {
			fmt.Fprintln(out, "Skipped. Run `teamscli setup` again to install later.")
			return nil
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating skill directory: %w", err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("writing skill: %w", err)
	}
	fmt.Fprintf(out, "✓ Skill installed at %s\n", path)
	return nil
}

// uninstallSkillFile removes the installed SKILL.md.
func uninstallSkillFile(out io.Writer) error {
	path, err := skillTargetPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(out, "skill not installed (no file at %s)\n", path)
			return nil
		}
		return fmt.Errorf("removing skill: %w", err)
	}
	fmt.Fprintf(out, "skill removed from %s\n", path)
	return nil
}

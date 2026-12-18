package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/tahardi/xena/internal/config"
)

const (
	betaDotclaudeDir = "/usr/local/share/dotclaude-beta"
	dotclaudeURL     = "https://github.com/tahardi/dotclaude"
	mainInstructions = "main"
)

var errInvalidCommit = errors.New("invalid commit")

func (m *Machine) InstallInstructions(ctx context.Context, commit string, out io.Writer) error {
	if err := m.installInstructions(ctx, commit, out); err != nil {
		return fmt.Errorf("installing instructions: %w", err)
	}

	return nil
}

func (m *Machine) installInstructions(ctx context.Context, commit string, out io.Writer) error {
	if commit != mainInstructions && !refPattern.MatchString(commit) {
		return errInvalidCommit
	}

	if _, err := os.Stat(config.CutMarker()); err == nil {
		return ErrCut
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking cut marker: %w", err)
	}

	state, err := m.State(ctx)
	if err != nil {
		return err
	}

	if state != StateRunning {
		return fmt.Errorf("%w: %s", ErrNotRunning, state)
	}

	if err = m.checkGuestAgent(ctx); err != nil {
		return err
	}

	env := updateEnv(m.config)
	if commit == mainInstructions {
		if err = m.guestExec(ctx, env, dotclaudeDir+"/install.sh", "vm"); err != nil {
			return err
		}

		_, err = fmt.Fprintln(out, "installed main instructions")
		return err
	}

	err = m.guestExec(ctx, env, "/usr/bin/test", "-d", betaDotclaudeDir+"/.git")
	if errors.Is(err, errGuestExecFailed) {
		err = m.guestExec(ctx, env, gitPath, "clone", dotclaudeURL, betaDotclaudeDir)
	}

	if err != nil {
		return err
	}

	steps := [][]string{
		{gitPath, "-C", betaDotclaudeDir, "fetch", "origin"},
		{gitPath, "-C", betaDotclaudeDir, "checkout", "--detach", commit},
		{dotclaudeDir + "/install.sh", "vm-instructions", betaDotclaudeDir},
	}

	for _, step := range steps {
		if err = m.guestExec(ctx, env, step[0], step[1:]...); err != nil {
			return err
		}
	}

	_, err = fmt.Fprintln(out, "installed instructions "+commit)
	return err
}

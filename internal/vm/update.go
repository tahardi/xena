package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tahardi/xena/internal/config"
)

const (
	updateStageDir = "/run/xena-update"
	installPath    = "/usr/bin/install"
	runuserPath    = "/usr/sbin/runuser"
	chownPath      = "/usr/bin/chown"
	rebuildHowTo   = "xena vm stop\nxena vm destroy\nmake vm\n"
)

var (
	ErrRebuildNeeded = errors.New("vm needs a rebuild")

	fileReloads = [][]string{
		{"/usr/bin/systemctl", "daemon-reload"},
		{"/usr/bin/systemctl", "--user", "--machine=dev@", "daemon-reload"},
		{"/usr/sbin/sysctl", "--system"},
		{"/usr/sbin/apparmor_parser", "-r", "/etc/apparmor.d/bwrap"},
		{"/usr/bin/systemctl", "restart", "systemd-resolved"},
		{"/usr/bin/systemctl", "reload-or-restart", "ssh"},
	}
)

func (m *Machine) Update(ctx context.Context, out io.Writer) error {
	if _, err := os.Stat(config.CutMarker()); err == nil {
		return fmt.Errorf("updating vm: %w", ErrCut)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("updating vm: checking cut marker: %w", err)
	}

	state, err := m.State(ctx)
	if err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	if state == stateUndef {
		_, err = fmt.Fprintln(out, "no vm to update")
		return err
	}

	built, err := ReadRecipe(RecipePath())
	if errors.Is(err, fs.ErrNotExist) {
		_, err = fmt.Fprint(out, "the vm was built before recipe stamps, so it needs a rebuild:\n"+rebuildHowTo)
		return errors.Join(fmt.Errorf("updating vm: %w", ErrRebuildNeeded), err)
	}

	if err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	want, err := m.Recipe()
	if err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	changes := Diff(built, want)
	if blocked := blockingParts(changes); len(blocked) > 0 {
		_, err = fmt.Fprintf(out, "the vm needs a rebuild for: %s\n%s", strings.Join(blocked, ", "), rebuildHowTo)
		return errors.Join(fmt.Errorf("updating vm: %w", ErrRebuildNeeded), err)
	}

	if len(changes) == 0 {
		_, err = fmt.Fprintln(out, "the vm is up to date")
		return err
	}

	if state != StateRunning {
		return fmt.Errorf("updating vm: %w: %s; run xena vm start, then make vm-update", ErrNotRunning, state)
	}

	if err = m.updateFiles(ctx); err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	if _, err = fmt.Fprintln(out, "updated files"); err != nil {
		return err
	}

	if err = WriteRecipe(RecipePath(), want); err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	return nil
}

func (m *Machine) updateFiles(ctx context.Context) error {
	data, err := m.updateSeedData()
	if err != nil {
		return err
	}

	seed, err := RenderSeed(data)
	if err != nil {
		return err
	}

	files, err := parseWriteFiles(seed.UserData)
	if err != nil {
		return err
	}

	m.logger.Info("checking vm guest agent", "name", m.config.Name)

	if err = m.checkGuestAgent(ctx); err != nil {
		return err
	}

	return m.applyFiles(ctx, files)
}

func (m *Machine) updateSeedData() (SeedData, error) {
	keys, err := m.readTouchKeys()
	if err != nil {
		return SeedData{}, fmt.Errorf("reading ssh key: %w", err)
	}

	automationKey, err := readPublicKey(filepath.Join(config.ConfigDir(), "automation_ed25519.pub"))
	if err != nil {
		return SeedData{}, fmt.Errorf("reading automation key: %w", err)
	}

	builtAt, err := readBuildTime()
	if err != nil {
		return SeedData{}, err
	}

	return NewSeedData(m.config, keys[0], keys[1], keys[2], automationKey, builtAt), nil
}

func (m *Machine) applyFiles(ctx context.Context, files []writeFile) error {
	if err := m.guestExec(ctx, nil, installPath, "-d", "-m", "0711", updateStageDir); err != nil {
		return err
	}

	m.logger.Info("writing vm files", "count", len(files))

	for i, file := range files {
		if err := m.applyFile(ctx, updateStageDir+"/"+strconv.Itoa(i), file); err != nil {
			return err
		}
	}

	m.logger.Info("reloading vm services", "count", len(fileReloads))

	for _, reload := range fileReloads {
		if err := m.guestExec(ctx, nil, reload[0], reload[1:]...); err != nil {
			return err
		}
	}

	return m.guestExec(ctx, nil, "/usr/bin/rm", "-rf", updateStageDir)
}

func (m *Machine) applyFile(ctx context.Context, stage string, file writeFile) error {
	if err := m.writeGuestFile(ctx, stage, file.Content); err != nil {
		return err
	}

	owner, group, _ := strings.Cut(file.Owner, ":")
	if file.Owner == defaultOwner {
		return m.guestExec(ctx, nil, installPath, "-D", "-o", owner, "-g", group, "-m", file.Permissions, stage, file.Path)
	}

	if err := m.guestExec(ctx, nil, chownPath, file.Owner, stage); err != nil {
		return err
	}

	return m.guestExec(
		ctx,
		nil,
		runuserPath,
		"-u",
		owner,
		"-g",
		group,
		"--",
		installPath,
		"-D",
		"-m",
		file.Permissions,
		stage,
		file.Path,
	)
}

func blockingParts(changes []Change) []string {
	var blocked []string
	for _, c := range changes {
		switch {
		case c.Rebuild:
			blocked = append(blocked, c.Part)
		case !filePassPart(c.Part):
			blocked = append(blocked, c.Part+" (no in-place update yet)")
		}
	}

	return blocked
}

func filePassPart(part string) bool {
	switch {
	case part == "keys", part == "git", part == "vm/agent/xena-agent":
		return true
	case strings.HasPrefix(part, guardDir+"/"):
		return true
	case strings.HasPrefix(part, filesDir+"/"):
		return part != filesDir+"/firstboot.sh"
	}

	return false
}

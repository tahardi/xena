package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tahardi/xena/internal/config"
)

const (
	updateStageDir = "/run/xena-update"
	installPath    = "/usr/bin/install"
	runuserPath    = "/usr/sbin/runuser"
	chownPath      = "/usr/bin/chown"
	npmPath        = "/usr/local/bin/npm"
	gitPath        = "/usr/bin/git"
	dotclaudeDir   = "/usr/local/share/dotclaude"
	rebuildHowTo   = "make vm-rebuild\n"
)

var (
	ErrRebuildNeeded = errors.New("vm needs a rebuild")
	ErrNoVM          = errors.New("no vm exists")

	fileReloads = [][]string{
		{"/usr/bin/systemctl", "daemon-reload"},
		{"/usr/bin/systemctl", "--user", "--machine=dev@", "daemon-reload"},
		{"/usr/sbin/sysctl", "--system"},
		{"/usr/sbin/apparmor_parser", "-r", "/etc/apparmor.d/bwrap"},
		{"/usr/sbin/apparmor_parser", "-r", "/etc/apparmor.d/maple"},
		{"/usr/bin/systemctl", "restart", "systemd-resolved"},
		{"/usr/bin/systemctl", "reload-or-restart", "ssh"},
	}

	softwareParts = []softwarePart{
		{name: "claude", apply: (*Machine).applyClaude},
		{name: "dotclaude", apply: (*Machine).applyDotclaude},
		{name: "repos", apply: (*Machine).applyRepos},
	}
)

type softwarePart struct {
	name  string
	apply func(m *Machine, ctx context.Context, env []string) (string, error)
}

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
		return errors.Join(fmt.Errorf("updating vm: %w", ErrNoVM), err)
	}

	built, err := ReadRecipe(RecipePath())
	if errors.Is(err, fs.ErrNotExist) {
		_, err = fmt.Fprint(out, "the vm was built before recipe stamps, so it needs a rebuild:\n"+rebuildHowTo)
		return errors.Join(fmt.Errorf("updating vm: %w", ErrRebuildNeeded), err)
	}

	if err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	if err = m.resolveDotclaude(ctx); err != nil {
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
		if err = WriteRecipe(RecipePath(), want); err != nil {
			return fmt.Errorf("updating vm: %w", err)
		}

		_, err = fmt.Fprintln(out, "the vm is up to date")
		return err
	}

	if state != StateRunning {
		return fmt.Errorf("updating vm: %w: %s; run xena vm start, then make vm-update", ErrNotRunning, state)
	}

	if err = m.applyChanges(ctx, changes, out); err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	if err = WriteRecipe(RecipePath(), want); err != nil {
		return fmt.Errorf("updating vm: %w", err)
	}

	return nil
}

func (m *Machine) applyChanges(ctx context.Context, changes []Change, out io.Writer) error {
	if err := validateSoftware(m.config); err != nil {
		return err
	}

	changed := map[string]bool{}
	filePass := false
	for _, c := range changes {
		changed[c.Part] = true
		filePass = filePass || !isSoftwarePart(c.Part)
	}

	var files []writeFile
	if filePass {
		var err error
		if files, err = m.updateWriteFiles(); err != nil {
			return err
		}
	}

	m.logger.Info("checking vm guest agent", "name", m.config.Name)

	if err := m.checkGuestAgent(ctx); err != nil {
		return err
	}

	if filePass {
		if err := m.applyFiles(ctx, files); err != nil {
			return err
		}

		if _, err := fmt.Fprintln(out, "updated files"); err != nil {
			return err
		}
	}

	env := updateEnv(m.config)
	for _, part := range softwareParts {
		if !changed[part.name] {
			continue
		}

		m.logger.Info("updating vm software", "part", part.name)

		note, err := part.apply(m, ctx, env)
		if err != nil {
			return err
		}

		if _, err = fmt.Fprintln(out, "updated "+part.name+note); err != nil {
			return err
		}
	}

	return nil
}

func (m *Machine) updateWriteFiles() ([]writeFile, error) {
	data, err := m.updateSeedData()
	if err != nil {
		return nil, err
	}

	seed, err := RenderSeed(data)
	if err != nil {
		return nil, err
	}

	return parseWriteFiles(seed.UserData)
}

func validateSoftware(cfg config.VM) error {
	checks := []struct {
		name  string
		valid bool
	}{
		{"claude code version", versionPattern.MatchString(cfg.ClaudeCodeVersion)},
		{"npm version", versionPattern.MatchString(cfg.NpmVersion)},
		{"dotclaude ref", refPattern.MatchString(cfg.DotclaudeRef)},
	}
	for _, check := range checks {
		if !check.valid {
			return fmt.Errorf("checking %s: %w", check.name, ErrInvalidSeedData)
		}
	}

	return validateRepos(cfg.Repos)
}

func updateEnv(cfg config.VM) []string {
	proxy := "http://" + cfg.Network.BridgeAddress + ":" + strconv.Itoa(cfg.ProxyPort)

	return []string{
		"HTTP_PROXY=" + proxy,
		"HTTPS_PROXY=" + proxy,
		"http_proxy=" + proxy,
		"https_proxy=" + proxy,
		"NO_PROXY=localhost,127.0.0.1",
		"NPM_CONFIG_GLOBALCONFIG=/etc/npmrc",
		"HOME=/root",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	}
}

func (m *Machine) applyClaude(ctx context.Context, env []string) (string, error) {
	err := m.guestExec(ctx, env, npmPath, "install", "--global", "npm@"+m.config.NpmVersion)
	if err != nil {
		return "", fmt.Errorf("updating claude code: %w", err)
	}

	err = m.guestExec(
		ctx,
		env,
		npmPath,
		"install",
		"--global",
		"--ignore-scripts=false",
		"@anthropic-ai/claude-code@"+m.config.ClaudeCodeVersion,
	)
	if err != nil {
		return "", fmt.Errorf("updating claude code: %w", err)
	}

	return "\nrestart open Claude sessions to use " + m.config.ClaudeCodeVersion, nil
}

func (m *Machine) applyDotclaude(ctx context.Context, env []string) (string, error) {
	steps := [][]string{
		{gitPath, "-C", dotclaudeDir, "fetch", "origin"},
		{gitPath, "-C", dotclaudeDir, "checkout", "--detach", m.config.DotclaudeRef},
		{dotclaudeDir + "/install.sh", "vm"},
	}

	for _, step := range steps {
		if err := m.guestExec(ctx, env, step[0], step[1:]...); err != nil {
			return "", fmt.Errorf("updating dotclaude: %w", err)
		}
	}

	return "", nil
}

func (m *Machine) applyRepos(ctx context.Context, env []string) (string, error) {
	extras, warnings := vmRepos(m.config.Repos, config.MapleConfig())

	var note strings.Builder
	for _, warning := range warnings {
		note.WriteString("\n" + warning)
	}

	for _, repo := range m.config.Repos {
		cloned, err := m.cloneMissingRepo(ctx, env, repo)
		if err != nil {
			return "", err
		}

		if cloned {
			note.WriteString("\ncloned " + repo)
		}
	}

	for _, repo := range extras {
		cloned, err := m.cloneMissingRepo(ctx, env, repo)
		switch {
		case err != nil:
			note.WriteString("\n" + skippedCloneWarning(err))
		case cloned:
			note.WriteString("\ncloned " + repo)
		}
	}

	return note.String(), nil
}

func (m *Machine) cloneMissingRepo(ctx context.Context, env []string, repo string) (bool, error) {
	dest := repoDest(repo)

	err := m.guestExec(ctx, env, "/usr/bin/test", "-d", dest)
	if err == nil {
		return false, nil
	}

	if !errors.Is(err, errGuestExecFailed) {
		return false, fmt.Errorf("cloning %s: %w", repo, err)
	}

	m.logger.Info("cloning repo", "repo", repo)

	devEnv := append(slices.DeleteFunc(slices.Clone(env), func(v string) bool {
		return strings.HasPrefix(v, "HOME=")
	}), "HOME="+vmHome)

	err = m.guestExec(
		ctx,
		devEnv,
		runuserPath,
		"-u",
		"dev",
		"--",
		gitPath,
		"clone",
		"https://github.com/"+repo,
		dest,
	)
	if err != nil {
		return false, fmt.Errorf("cloning %s: %w", repo, err)
	}

	return true, nil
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
	case part == "keys", part == "git", part == "vm/agent/xena-agent", isSoftwarePart(part):
		return true
	case strings.HasPrefix(part, guardDir+"/"):
		return true
	case strings.HasPrefix(part, filesDir+"/"):
		return part != filesDir+"/firstboot.sh"
	}

	return false
}

func isSoftwarePart(part string) bool {
	return slices.ContainsFunc(softwareParts, func(p softwarePart) bool { return p.name == part })
}

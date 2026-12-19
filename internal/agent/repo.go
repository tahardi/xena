package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const repoOwner = "tahardi/"

var (
	repoPattern = regexp.MustCompile(`^tahardi/[A-Za-z0-9_-][A-Za-z0-9._-]*$`)

	proxyVars = []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "NO_PROXY", "no_proxy"}
)

func IsRepoName(name string) bool {
	return repoPattern.MatchString(name)
}

func (a *Agent) cloneRepo(ctx context.Context, name string) error {
	dest := filepath.Join(a.home, "Documents", "code", strings.TrimPrefix(name, repoOwner))
	if info, err := os.Stat(dest); err == nil && info.IsDir() {
		return nil
	}

	// #nosec G204 -- a.git is fixed in main, and name matched the tahardi repo pattern.
	cmd := exec.CommandContext(ctx, a.git, "clone", "--", "https://github.com/"+name, dest)
	cmd.Dir = a.home
	cmd.Env = append([]string{"HOME=" + a.home, cleanPath, "GIT_TERMINAL_PROMPT=0"}, proxyEnv()...)
	cmd.Stdout = a.stderr
	cmd.Stderr = a.stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cloning %s: %w", name, err)
	}

	return nil
}

func proxyEnv() []string {
	var env []string
	for _, name := range proxyVars {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}

	return env
}

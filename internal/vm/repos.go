package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"

	"github.com/tahardi/xena/internal/agent"
	"github.com/tahardi/xena/internal/vmexec"
)

type mapleProjects struct {
	Projects []struct {
		Repo string `json:"repo"`
		// Maple's config names this field otherRepos.
		OtherRepos []string `json:"otherRepos"` //nolint:tagliatelle
	} `json:"projects"`
}

func CloneRepos(
	ctx context.Context,
	runner vmexec.Runner,
	repos []string,
	mapleConfigPath string,
	out io.Writer,
	logger *slog.Logger,
) error {
	extras, warnings := vmRepos(repos, mapleConfigPath)
	for _, warning := range warnings {
		_, _ = fmt.Fprintln(out, warning)
	}

	for _, repo := range repos {
		if err := cloneRepo(ctx, runner, repo, logger); err != nil {
			return err
		}
	}

	for _, repo := range extras {
		if err := cloneRepo(ctx, runner, repo, logger); err != nil {
			_, _ = fmt.Fprintln(out, skippedCloneWarning(err))
		}
	}

	return nil
}

func cloneRepo(ctx context.Context, runner vmexec.Runner, repo string, logger *slog.Logger) error {
	logger.Info("cloning repo", "repo", repo)

	if _, err := runner.Run(ctx, "repo-clone", []string{repo}, nil); err != nil {
		return fmt.Errorf("cloning %s: %w", repo, err)
	}

	return nil
}

func skippedCloneWarning(err error) string {
	return fmt.Sprintf("skipping a repo from the Maple config, so the VM goes without it: %v", err)
}

func vmRepos(repos []string, mapleConfigPath string) ([]string, []string) {
	projects, err := readMapleProjects(mapleConfigPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, []string{
			fmt.Sprintf("no Maple config at %s, so the VM gets only the repos in vm.yaml", mapleConfigPath),
		}
	}

	if err != nil {
		return nil, []string{fmt.Sprintf("skipping the repos in the Maple config: %v", err)}
	}

	var extras, warnings []string
	for _, project := range projects.Projects {
		for _, repo := range append([]string{project.Repo}, project.OtherRepos...) {
			switch {
			case repo == "" || slices.Contains(repos, repo) || slices.Contains(extras, repo):
			case !agent.IsRepoName(repo):
				warnings = append(
					warnings,
					fmt.Sprintf("skipping repo %q in the Maple config: not a tahardi repo name", repo),
				)
			default:
				extras = append(extras, repo)
			}
		}
	}

	return extras, warnings
}

func readMapleProjects(path string) (mapleProjects, error) {
	var projects mapleProjects

	raw, err := os.ReadFile(path)
	if err != nil {
		return projects, fmt.Errorf("reading maple config: %w", err)
	}

	if err = json.Unmarshal(raw, &projects); err != nil {
		return projects, fmt.Errorf("parsing maple config: %w", err)
	}

	return projects, nil
}

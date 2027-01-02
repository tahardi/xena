package kill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/github"
)

var (
	ErrGitHubTokenAccepted = errors.New("github token still accepted")
	ErrNotSuspended        = errors.New("installation not suspended")
	ErrJiraTokenAccepted   = errors.New("jira bot token still accepted")
	ErrUnexpectedStatus    = errors.New("unexpected status")
	ErrNotLoaded           = errors.New("input not loaded")
	ErrInsecureSite        = errors.New("jira site is not https")
)

const executeSteps = 9

const manualSteps = `Manual steps:
- Jira bot token: sign in as the bot user at https://id.atlassian.com/manage-profile/security/api-tokens and revoke ` +
	`all tokens; or suspend the bot at https://admin.atlassian.com (Directory, Users).
- VM Claude login: https://claude.ai/settings/account, "Log out of all devices".
- AWS grant: https://console.aws.amazon.com/iam/home#/roles, open the Xena grant role, Revoke active sessions.
- GCP grant: https://console.cloud.google.com/iam-admin/serviceaccounts, disable the Xena grant service account.
- Confirm the suspension at https://github.com/settings/installations.
- Follow the runbook vault note Projects/Xena/Docs/Runbook.md.
`

type Command func(ctx context.Context, name string, args ...string) error

type JiraBot struct {
	Site  string
	Email string
	Token string
}

type Kill struct {
	Run    Command
	VMName string
	App    github.App
	Jira   JiraBot
	Load   func(ctx context.Context) (github.App, JiraBot, error)
	HTTP   *http.Client
	Out    io.Writer
}

type installation struct {
	SuspendedAt *time.Time `json:"suspended_at"`
}

func ExecCommand(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func (k *Kill) Execute(ctx context.Context) error {
	errs := make([]error, 0, executeSteps)
	errs = append(
		errs,
		k.step("cut", k.command(ctx, "cutting network", "systemctl", "start", "xena-cut.service")),
		k.step(
			"stop tokens",
			k.command(ctx, "stopping token service", "systemctl", "--user", "stop", "xena-tokend.service"),
		),
		k.step(
			"pause",
			k.command(ctx, "pausing vm", "virsh", "--connect", "qemu:///system", "suspend", k.VMName),
		),
		k.load(ctx),
	)

	errs = append(errs, k.github(ctx, true)...)

	_, err := k.jira(ctx)
	errs = append(errs, err)

	PrintManualSteps(k.Out)

	return errors.Join(errs...)
}

func (k *Kill) Verify(ctx context.Context) error {
	errs := []error{k.load(ctx)}
	errs = append(errs, k.github(ctx, false)...)

	accepted, err := k.jira(ctx)
	errs = append(errs, err)
	if accepted {
		errs = append(errs, ErrJiraTokenAccepted)
	}

	return errors.Join(errs...)
}

func PrintManualSteps(w io.Writer) {
	_, _ = fmt.Fprint(w, manualSteps)
}

func (k *Kill) load(ctx context.Context) error {
	if k.Load == nil {
		return nil
	}

	app, bot, err := k.Load(ctx)
	k.App = app
	k.Jira = bot

	return k.step("load secrets", err)
}

func (k *Kill) command(ctx context.Context, what, name string, args ...string) error {
	if err := k.Run(ctx, name, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}

	return nil
}

func (k *Kill) github(ctx context.Context, withProbe bool) []error {
	if k.App.Key == nil {
		return []error{k.step("github", fmt.Errorf("checking github app key: %w", ErrNotLoaded))}
	}

	var probe string
	var errs []error
	if withProbe {
		tok, err := k.App.InstallationToken(ctx)
		if err != nil {
			err = fmt.Errorf("minting probe token: %w", err)
		}
		probe = tok.Value
		errs = append(errs, k.step("probe token", err), k.step("suspend", k.App.Suspend(ctx)))
	}

	if probe != "" {
		errs = append(errs, k.step("verify github token", k.probeRejected(ctx, probe)))
	}

	errs = append(errs, k.step("verify suspension", k.suspended(ctx)))

	if probe != "" {
		_ = github.RevokeToken(ctx, k.App.API, probe, k.App.HTTP)
	}

	return errs
}

func (k *Kill) probeRejected(ctx context.Context, probe string) error {
	status, err := k.get(ctx, k.App.API+"/installation/repositories", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+probe)
	}, nil)
	if err != nil {
		return fmt.Errorf("checking github token: %w", err)
	}

	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil
	case http.StatusOK:
		return ErrGitHubTokenAccepted
	default:
		return fmt.Errorf("checking github token: %w: %d", ErrUnexpectedStatus, status)
	}
}

func (k *Kill) suspended(ctx context.Context) error {
	jwt, err := k.App.JWT(time.Now())
	if err != nil {
		return fmt.Errorf("checking installation: %w", err)
	}

	var inst installation
	path := fmt.Sprintf("%s/app/installations/%d", k.App.API, k.App.InstallationID)
	status, err := k.get(ctx, path, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+jwt)
	}, &inst)
	if err != nil {
		return fmt.Errorf("checking installation: %w", err)
	}

	if status != http.StatusOK {
		return fmt.Errorf("checking installation: %w: %d", ErrUnexpectedStatus, status)
	}

	if inst.SuspendedAt == nil {
		return ErrNotSuspended
	}

	return nil
}

func (k *Kill) jira(ctx context.Context) (bool, error) {
	if k.Jira.Token == "" {
		return false, k.step("jira-bot-token", fmt.Errorf("checking jira token: %w", ErrNotLoaded))
	}

	if !strings.HasPrefix(k.Jira.Site, "https://") {
		return false, k.step("jira-bot-token", fmt.Errorf("checking jira token: %w", ErrInsecureSite))
	}

	status, err := k.get(ctx, k.Jira.Site+"/rest/api/3/myself", func(r *http.Request) {
		r.SetBasicAuth(k.Jira.Email, k.Jira.Token)
	}, nil)
	if err != nil {
		return false, k.step("jira-bot-token", fmt.Errorf("checking jira token: %w", err))
	}

	switch status {
	case http.StatusUnauthorized:
		_, _ = fmt.Fprintln(k.Out, "jira-bot-token: rejected")
		return false, nil
	case http.StatusOK:
		_, _ = fmt.Fprintln(k.Out, "jira-bot-token: still accepted")
		return true, nil
	default:
		err := fmt.Errorf("checking jira token: %w: %d", ErrUnexpectedStatus, status)
		return false, k.step("jira-bot-token", err)
	}
}

func (k *Kill) get(ctx context.Context, url string, auth func(*http.Request), into any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("building request: %w", err)
	}

	req.Header.Set("Accept", "application/json")
	auth(req)

	client := k.HTTP
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("sending request: %w", err)
	}

	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if into != nil && resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
			return 0, fmt.Errorf("decoding response: %w", err)
		}
	}

	return resp.StatusCode, nil
}

func (k *Kill) step(name string, err error) error {
	if err != nil {
		_, _ = fmt.Fprintf(k.Out, "%s: FAILED: %v\n", name, err)
		return err
	}

	_, _ = fmt.Fprintf(k.Out, "%s: ok\n", name)

	return nil
}

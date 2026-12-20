package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/config"
)

const (
	updateBuiltAt = "2026-11-02T00:00:00Z"
	stageDir      = "/run/xena-update"
	rebuildSteps  = "make vm-rebuild\n"
)

var wantReloads = []string{
	"exec /usr/bin/systemctl daemon-reload",
	"exec /usr/bin/systemctl --user --machine=dev@ daemon-reload",
	"exec /usr/sbin/sysctl --system",
	"exec /usr/sbin/apparmor_parser -r /etc/apparmor.d/bwrap",
	"exec /usr/sbin/apparmor_parser -r /etc/apparmor.d/maple",
	"exec /usr/bin/systemctl restart systemd-resolved",
	"exec /usr/bin/systemctl reload-or-restart ssh",
}

var (
	wantRootEnv = []string{
		"HTTP_PROXY=http://192.168.150.1:3128",
		"HTTPS_PROXY=http://192.168.150.1:3128",
		"http_proxy=http://192.168.150.1:3128",
		"https_proxy=http://192.168.150.1:3128",
		"NO_PROXY=localhost,127.0.0.1",
		"NPM_CONFIG_GLOBALCONFIG=/etc/npmrc",
		"HOME=/root",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	}
	wantDevEnv = []string{
		"HTTPS_PROXY=http://192.168.150.1:3128",
		"HOME=/home/dev",
	}
)

const (
	wantNpm      = "exec /usr/local/bin/npm install --global npm@11.21.2"
	wantClaude   = "exec /usr/local/bin/npm install --global --ignore-scripts=false @anthropic-ai/claude-code@2.1.0"
	wantFetch    = "exec /usr/bin/git -C /usr/local/share/dotclaude fetch origin"
	wantCheckout = "exec /usr/bin/git -C /usr/local/share/dotclaude checkout --detach " + dotclaudeMain
	wantInstall  = "exec /usr/local/share/dotclaude/install.sh vm"
	wantClone    = "exec /usr/sbin/runuser -u dev -- /usr/bin/git clone https://github.com/tahardi/maple " +
		"/home/dev/Documents/code/maple"
)

var errAgentGone = errors.New("agent gone")

func withRepos(repos ...string) func(c *config.VM) {
	return func(c *config.VM) { c.Repos = repos }
}

func softwareResponses(statuses ...string) []response {
	responses := make([]response, 0, 1+2*len(statuses))
	responses = append(responses, response{Match: agentCall(infoCall), Out: guestInfo("", "")})
	for _, status := range statuses {
		responses = append(responses, execResponses(status)...)
	}

	return responses
}

func execEnvs(t *testing.T, lines []string) map[string][]string {
	t.Helper()

	envs := map[string][]string{}
	for _, line := range lines {
		var command struct {
			Execute   string `json:"execute"`
			Arguments struct {
				Path string   `json:"path"`
				Arg  []string `json:"arg"`
				Env  []string `json:"env"`
			} `json:"arguments"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, agentCall(""))), &command) != nil {
			continue
		}

		if command.Execute == "guest-exec" {
			key := strings.Join(append([]string{"exec", command.Arguments.Path}, command.Arguments.Arg...), " ")
			envs[key] = command.Arguments.Env
		}
	}

	return envs
}

func newUpdateFixture(t *testing.T) (*Machine, []writeFile) {
	t.Helper()

	configDir := t.TempDir()
	t.Setenv("XENA_CONFIG_DIR", configDir)
	t.Setenv("XENA_STATE_DIR", t.TempDir())
	t.Setenv("XENA_MAPLE_CONFIG", writeMapleConfig(t, `{"projects": []}`))

	keys := writeKeyFiles(t)
	automation := "ssh-ed25519 " + ed25519Blob(t, "ssh-ed25519", nil) + " xena-automation"
	automationPath := filepath.Join(configDir, "automation_ed25519.pub")
	require.NoError(t, os.WriteFile(automationPath, []byte(automation+"\n"), 0o600))
	require.NoError(t, recordBuildTime(mustParseTime(t, updateBuiltAt)))

	m := newTestMachine(t, newFakeExec(t, nil), &fakeSecrets{}, &fakeRotator{})
	m.interactiveKey, m.backupKey, m.carryKey = keys[0], keys[1], keys[2]
	m.config.DotclaudeRef = dotclaudeMain

	touch, err := m.readTouchKeys()
	require.NoError(t, err)

	data := NewSeedData(m.config, touch[0], touch[1], touch[2], automation, mustParseTime(t, updateBuiltAt))
	seed, err := RenderSeed(data)
	require.NoError(t, err)

	files, err := parseWriteFiles(seed.UserData)
	require.NoError(t, err)

	return m, files
}

func mustParseTime(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)

	return parsed
}

func execResponses(status string) []response {
	return []response{
		{Match: agentCall(`{"execute":"guest-exec",`), Out: execStarted},
		{Match: agentCall(execStatus), Out: status},
	}
}

func filePassResponses(files []writeFile, failAt string) []response {
	failed := execExits(1, "install: cannot create regular file")

	responses := []response{{Match: agentCall(infoCall), Out: guestInfo("", "")}}
	responses = append(responses, execResponses(execExitsZero)...)

	for i, file := range files {
		status := execExitsZero
		if failAt == "install" {
			status = failed
		}

		open := `{"execute":"guest-file-open","arguments":{"path":"` + stageDir + "/" + strconv.Itoa(i) + `"`
		responses = append(responses, response{Match: agentCall(open), Out: `{"return":7}`})

		for start := 0; start < len(file.Content); start += guestWriteSize {
			responses = append(responses, response{Match: agentCall(writeCall), Out: `{"return":{"count":1}}`})
		}

		responses = append(responses, response{Match: agentCall(writeClose), Out: `{"return":{}}`})

		if file.Owner != defaultOwner {
			responses = append(responses, execResponses(execExitsZero)...)
			if failAt == "dev install" {
				status = failed
			}
		}

		responses = append(responses, execResponses(status)...)
	}

	reload := execExitsZero
	if failAt == "reload" {
		reload = failed
	}

	responses = append(responses, execResponses(reload)...)
	for range len(wantReloads) {
		responses = append(responses, execResponses(execExitsZero)...)
	}

	return responses
}

func wantFilePass(files []writeFile) []string {
	want := []string{"guest-info", "exec /usr/bin/install -d -m 0711 " + stageDir}
	for i, file := range files {
		owner, group, _ := strings.Cut(file.Owner, ":")
		stage := stageDir + "/" + strconv.Itoa(i)
		want = append(want, "open "+stage)
		if len(file.Content) > 0 {
			want = append(want, "write")
		}
		want = append(want, "close")

		if file.Owner != defaultOwner {
			want = append(
				want,
				"exec /usr/bin/chown "+file.Owner+" "+stage,
				"exec /usr/sbin/runuser -u "+owner+" -g "+group+" -- /usr/bin/install -D -m "+file.Permissions+
					" "+stage+" "+file.Path,
			)
			continue
		}

		want = append(
			want,
			"exec /usr/bin/install -D -o "+owner+" -g "+group+" -m "+file.Permissions+" "+stage+" "+file.Path,
		)
	}

	want = append(want, wantReloads...)

	return append(want, "exec /usr/bin/rm -rf "+stageDir)
}

func summarize(t *testing.T, lines []string) []string {
	t.Helper()

	var summary []string
	for _, line := range lines {
		if line == stateCall || line == lsRemoteCall {
			continue
		}

		var command struct {
			Execute   string `json:"execute"`
			Arguments struct {
				Path string   `json:"path"`
				Arg  []string `json:"arg"`
			} `json:"arguments"`
		}
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, agentCall(""))), &command), line)

		switch command.Execute {
		case "guest-file-open":
			summary = append(summary, "open "+command.Arguments.Path)
		case "guest-file-write":
			if summary[len(summary)-1] != "write" {
				summary = append(summary, "write")
			}
		case "guest-file-close":
			summary = append(summary, "close")
		case "guest-exec":
			summary = append(summary, strings.Join(append([]string{"exec", command.Arguments.Path}, command.Arguments.Arg...), " "))
		case "guest-exec-status":
		default:
			summary = append(summary, command.Execute)
		}
	}

	return summary
}

func TestMachine_Update(t *testing.T) {
	tests := []struct {
		name          string
		state         string
		stamp         func(r Recipe) *Recipe
		cut           bool
		noBuildTime   bool
		lsRemoteErr   error
		responses     func(files []writeFile) []response
		wantPass      bool
		wantCalls     []string
		wantEnv       map[string][]string
		wantNotEnv    map[string]string
		configure     func(c *config.VM)
		mapleConfig   string
		wantOut       []string
		wantNotOut    string
		wantStamp     bool
		wantInstalled bool
		wantErr       error
		wantErrPrefix string
	}{
		{
			name:          "happy path - up to date",
			state:         StateRunning,
			stamp:         func(r Recipe) *Recipe { return &r },
			wantOut:       []string{"the vm is up to date\n"},
			wantStamp:     true,
			wantInstalled: true,
		},
		{
			name:          "error - no vm",
			state:         stateUndef,
			stamp:         func(r Recipe) *Recipe { return &r },
			wantOut:       []string{"no vm to update\n"},
			wantStamp:     true,
			wantErr:       ErrUndefined,
			wantErrPrefix: "updating vm: ",
		},
		{
			name:  "happy path - file changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, "") },
			wantPass:  true,
			wantOut:   []string{"updated files\n"},
			wantStamp: true,
		},
		{
			name:  "happy path - agent changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["vm/agent/xena-agent"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, "") },
			wantPass:  true,
			wantOut:   []string{"updated files\n"},
			wantStamp: true,
		},
		{
			name:  "happy path - keys changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["keys"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, "") },
			wantPass:  true,
			wantOut:   []string{"updated files\n"},
			wantStamp: true,
		},
		{
			name:          "error - no vm and no stamp",
			state:         stateUndef,
			stamp:         func(Recipe) *Recipe { return nil },
			wantOut:       []string{"no vm to update\n"},
			wantErr:       ErrUndefined,
			wantErrPrefix: "updating vm: ",
		},
		{
			name:          "happy path - vm off and up to date",
			state:         stateShutOff,
			stamp:         func(r Recipe) *Recipe { return &r },
			wantOut:       []string{"the vm is up to date\n"},
			wantStamp:     true,
			wantInstalled: true,
		},
		{
			name:  "happy path - guard changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["vm/guard/net-lan.sh"] = "old"
				return &r
			},
			responses:     func(files []writeFile) []response { return filePassResponses(files, "") },
			wantPass:      true,
			wantOut:       []string{"updated files\n"},
			wantStamp:     true,
			wantInstalled: true,
		},
		{
			name:  "happy path - git changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["git"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, "") },
			wantPass:  true,
			wantOut:   []string{"updated files\n"},
			wantStamp: true,
		},
		{
			name:  "error - reload fails",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, "reload") },
			wantErr:   errGuestExecFailed,
			wantErrPrefix: "updating vm: running /usr/bin/systemctl in vm: command failed in vm: exit 1: " +
				"install: cannot create regular file",
		},
		{
			name:  "error - dev file install fails",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/pnpm-rc"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, "dev install") },
			wantErr:   errGuestExecFailed,
			wantErrPrefix: "updating vm: running /usr/sbin/runuser in vm: command failed in vm: exit 1: " +
				"install: cannot create regular file",
		},
		{
			name:  "error - no build time",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			noBuildTime:   true,
			wantErrPrefix: "updating vm: reading build time: ",
		},
		{
			name:  "error - rebuild part changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["disk"] = "old"
				r.Parts["keys"] = "old"
				return &r
			},
			wantOut:    []string{"the vm needs a rebuild for: disk\n" + rebuildSteps},
			wantNotOut: "keys",
			wantErr:    ErrRebuildNeeded,
		},
		{
			name:  "happy path - claude changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["claude"] = "old"
				return &r
			},
			responses: func([]writeFile) []response { return softwareResponses(execExitsZero, execExitsZero) },
			wantCalls: []string{"guest-info", wantNpm, wantClaude},
			wantEnv:   map[string][]string{wantNpm: wantRootEnv, wantClaude: wantRootEnv},
			wantOut:   []string{"updated claude\n", "restart open Claude sessions to use 2.1.0\n"},
			wantStamp: true,
		},
		{
			name:  "happy path - dotclaude changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["dotclaude"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(execExitsZero, execExitsZero, execExitsZero)
			},
			wantCalls: []string{
				"guest-info",
				wantFetch,
				wantCheckout,
				wantInstall,
			},
			wantEnv: map[string][]string{
				wantFetch:    wantRootEnv,
				wantCheckout: wantRootEnv,
				wantInstall:  wantRootEnv,
			},
			wantOut:   []string{"updated dotclaude\n"},
			wantStamp: true,
		},
		{
			name:      "happy path - repos changed",
			state:     StateRunning,
			configure: withRepos("tahardi/xena", "tahardi/maple"),
			stamp: func(r Recipe) *Recipe {
				r.Parts["repos"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(execExitsZero, execExits(1, ""), execExitsZero)
			},
			wantCalls: []string{
				"guest-info",
				"exec /usr/bin/test -d /home/dev/Documents/code/xena",
				"exec /usr/bin/test -d /home/dev/Documents/code/maple",
				wantClone,
			},
			wantEnv:    map[string][]string{wantClone: wantDevEnv},
			wantNotEnv: map[string]string{wantClone: "HOME=/root"},
			wantOut:    []string{"updated repos\ncloned tahardi/maple\n"},
			wantStamp:  true,
		},
		{
			name:        "happy path - repos changed clones desktop project repos",
			state:       StateRunning,
			configure:   withRepos("tahardi/xena"),
			mapleConfig: `{"projects": [{"repo": "tahardi/xena", "otherRepos": ["tahardi/maple"]}]}`,
			stamp: func(r Recipe) *Recipe {
				r.Parts["repos"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(execExitsZero, execExits(1, ""), execExitsZero)
			},
			wantCalls: []string{
				"guest-info",
				"exec /usr/bin/test -d /home/dev/Documents/code/xena",
				"exec /usr/bin/test -d /home/dev/Documents/code/maple",
				wantClone,
			},
			wantOut:   []string{"updated repos\ncloned tahardi/maple\n"},
			wantStamp: true,
		},
		{
			name:      "happy path - all software parts changed",
			state:     StateRunning,
			configure: withRepos("tahardi/maple"),
			stamp: func(r Recipe) *Recipe {
				r.Parts["claude"] = "old"
				r.Parts["dotclaude"] = "old"
				r.Parts["repos"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(
					execExitsZero,
					execExitsZero,
					execExitsZero,
					execExitsZero,
					execExitsZero,
					execExits(1, ""),
					execExitsZero,
				)
			},
			wantCalls: []string{
				"guest-info",
				wantNpm,
				wantClaude,
				wantFetch,
				wantCheckout,
				wantInstall,
				"exec /usr/bin/test -d /home/dev/Documents/code/maple",
				wantClone,
			},
			wantOut:   []string{"updated claude\n", "updated dotclaude\nupdated repos\ncloned tahardi/maple\n"},
			wantStamp: true,
		},
		{
			name:  "error - dotclaude checkout fails",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["dotclaude"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(execExitsZero, execExits(128, "fatal: reference is not a tree"))
			},
			wantCalls: []string{
				"guest-info",
				wantFetch,
				wantCheckout,
			},
			wantErr:       errGuestExecFailed,
			wantErrPrefix: "updating vm: updating dotclaude: running /usr/bin/git in vm: ",
		},
		{
			name:        "happy path - desktop repo clone failure only warns",
			state:       StateRunning,
			configure:   withRepos("tahardi/xena"),
			mapleConfig: `{"projects": [{"repo": "tahardi/maple"}]}`,
			stamp: func(r Recipe) *Recipe {
				r.Parts["repos"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(
					execExitsZero,
					execExits(1, ""),
					execExits(128, "fatal: repository not found"),
				)
			},
			wantCalls: []string{
				"guest-info",
				"exec /usr/bin/test -d /home/dev/Documents/code/xena",
				"exec /usr/bin/test -d /home/dev/Documents/code/maple",
				wantClone,
			},
			wantOut: []string{
				"updated repos\nskipping a repo from the Maple config, so the VM goes without it: " +
					"cloning tahardi/maple: running /usr/sbin/runuser in vm: ",
			},
			wantStamp: true,
		},
		{
			name:      "error - clone fails",
			state:     StateRunning,
			configure: withRepos("tahardi/maple"),
			stamp: func(r Recipe) *Recipe {
				r.Parts["repos"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(execExits(1, ""), execExits(128, "fatal: repository not found"))
			},
			wantCalls:     []string{"guest-info", "exec /usr/bin/test -d /home/dev/Documents/code/maple", wantClone},
			wantErr:       errGuestExecFailed,
			wantErrPrefix: "updating vm: cloning tahardi/maple: running /usr/sbin/runuser in vm: ",
		},
		{
			name:      "error - guest agent fails checking repo",
			state:     StateRunning,
			configure: withRepos("tahardi/maple"),
			stamp: func(r Recipe) *Recipe {
				r.Parts["repos"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return []response{
					{Match: agentCall(infoCall), Out: guestInfo("", "")},
					{Match: agentCall(`{"execute":"guest-exec",`), Err: errAgentGone},
				}
			},
			wantCalls:     []string{"guest-info", "exec /usr/bin/test -d /home/dev/Documents/code/maple"},
			wantErr:       errAgentGone,
			wantErrPrefix: "updating vm: cloning tahardi/maple: running /usr/bin/test in vm: ",
		},
		{
			name:      "error - invalid claude code version",
			state:     StateRunning,
			configure: func(c *config.VM) { c.ClaudeCodeVersion = "latest --foo" },
			stamp: func(r Recipe) *Recipe {
				r.Parts["claude"] = "old"
				return &r
			},
			wantErr:       ErrInvalidSeedData,
			wantErrPrefix: "updating vm: checking claude code version: ",
		},
		{
			name:  "error - dotclaude main unreadable",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["dotclaude"] = "old"
				return &r
			},
			lsRemoteErr:   errLsRemote,
			wantErr:       errLsRemote,
			wantErrPrefix: "updating vm: resolving dotclaude main: ",
		},
		{
			name:  "happy path - file and claude changed",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				r.Parts["claude"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response {
				return append(filePassResponses(files, ""), softwareResponses(execExitsZero, execExitsZero)[1:]...)
			},
			wantPass:  true,
			wantCalls: []string{wantNpm, wantClaude},
			wantOut:   []string{"updated files\nupdated claude\n"},
			wantStamp: true,
		},
		{
			name:  "error - npm install fails",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts["claude"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return softwareResponses(execExits(1, "npm error network"))
			},
			wantCalls:     []string{"guest-info", wantNpm},
			wantErr:       errGuestExecFailed,
			wantErrPrefix: "updating vm: updating claude code: running /usr/local/bin/npm in vm: ",
		},
		{
			name:      "error - invalid repo",
			state:     StateRunning,
			configure: withRepos("tahardi/../etc"),
			stamp: func(r Recipe) *Recipe {
				r.Parts["repos"] = "old"
				return &r
			},
			wantErr:       ErrInvalidRepo,
			wantErrPrefix: `updating vm: checking repo "tahardi/../etc": `,
		},
		{
			name:    "error - no stamp",
			state:   StateRunning,
			stamp:   func(Recipe) *Recipe { return nil },
			wantOut: []string{"built before recipe stamps", rebuildSteps},
			wantErr: ErrRebuildNeeded,
		},
		{
			name:  "error - vm off",
			state: stateShutOff,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			wantErr:       ErrNotRunning,
			wantErrPrefix: "updating vm: vm is not running: shut off; run xena vm start, then make vm-update",
		},
		{
			name:          "error - network cut",
			state:         StateRunning,
			stamp:         func(r Recipe) *Recipe { return &r },
			cut:           true,
			wantErr:       ErrCut,
			wantErrPrefix: "updating vm: ",
			wantStamp:     true,
		},
		{
			name:  "error - guest-exec disabled",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			responses: func([]writeFile) []response {
				return []response{{Match: agentCall(infoCall), Out: guestInfo("guest-exec", "")}}
			},
			wantCalls:     []string{"guest-info"},
			wantErr:       errGuestCommandDisabled,
			wantErrPrefix: "updating vm: checking guest agent: ",
		},
		{
			name:  "error - install fails in vm",
			state: StateRunning,
			stamp: func(r Recipe) *Recipe {
				r.Parts[filesDir+"/motd-rebuild"] = "old"
				return &r
			},
			responses: func(files []writeFile) []response { return filePassResponses(files, "install") },
			wantErr:   errGuestExecFailed,
			wantErrPrefix: "updating vm: running /usr/bin/install in vm: command failed in vm: exit 1: " +
				"install: cannot create regular file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			m, files := newUpdateFixture(t)
			if tt.configure != nil {
				tt.configure(&m.config)
			}

			if tt.mapleConfig != "" {
				t.Setenv("XENA_MAPLE_CONFIG", writeMapleConfig(t, tt.mapleConfig))
			}

			responses := []response{
				{Match: stateCall, Out: tt.state + "\n"},
				lsRemoteResponse(dotclaudeMain, tt.lsRemoteErr),
			}
			if tt.responses != nil {
				responses = append(responses, tt.responses(files)...)
			}
			fake := newFakeExec(t, responses)
			m.run = fake.run
			m.virt = fakeHypervisor{exec: fake}

			current, err := m.Recipe()
			require.NoError(t, err)
			m.config.DotclaudeRef = ""

			stamp := tt.stamp(Recipe{Version: current.Version, Parts: maps.Clone(current.Parts)})
			if stamp != nil {
				require.NoError(t, WriteRecipe(RecipePath(), *stamp))
			}

			if tt.noBuildTime {
				require.NoError(t, os.Remove(filepath.Join(config.StateDir(), "vm-built-at")))
			}

			if tt.cut {
				require.NoError(t, os.WriteFile(config.CutMarker(), nil, 0o600))
			}

			var out bytes.Buffer

			// when
			err = m.Update(context.Background(), &out)

			// then
			requireErr(t, err, tt.wantErr, tt.wantErrPrefix)

			for _, want := range tt.wantOut {
				require.Contains(t, out.String(), want)
			}

			if tt.wantNotOut != "" {
				require.NotContains(t, out.String(), tt.wantNotOut)
			}

			calls := summarize(t, fake.lines())
			switch {
			case tt.wantPass:
				require.Equal(t, append(wantFilePass(files), tt.wantCalls...), calls)

				var want, got []byte
				for _, file := range files {
					want = append(want, file.Content...)
				}
				for _, chunk := range writtenChunks(t, fake) {
					got = append(got, chunk...)
				}
				require.Equal(t, want, got)
			case tt.wantCalls != nil:
				require.Equal(t, tt.wantCalls, calls)
			case tt.wantErr == nil && tt.wantErrPrefix != "":
				require.Empty(t, calls)
			case !errors.Is(tt.wantErr, errGuestExecFailed):
				require.Empty(t, calls)
			}

			envs := execEnvs(t, fake.lines())
			for call, want := range tt.wantEnv {
				require.Subset(t, envs[call], want, call)
			}

			for call, notWant := range tt.wantNotEnv {
				require.NotContains(t, envs[call], notWant, call)
			}

			if stamp == nil {
				require.NoFileExists(t, RecipePath())
				return
			}

			got, err := ReadRecipe(RecipePath())
			require.NoError(t, err)
			if tt.wantStamp {
				require.Equal(t, current.Version, got.Version)
				require.Equal(t, current.Parts, got.Parts)
			} else {
				require.NotEqual(t, current.Parts, got.Parts)
			}

			if tt.wantInstalled {
				require.Equal(t, dotclaudeMain, got.Installed.Dotclaude)
			}
		})
	}
}

func TestFilePassPart(t *testing.T) {
	tests := []struct {
		part string
		want bool
	}{
		{part: "keys", want: true},
		{part: "git", want: true},
		{part: "vm/agent/xena-agent", want: true},
		{part: "vm/guard/net-lan.sh", want: true},
		{part: filesDir + "/npmrc", want: true},
		{part: filesDir + "/firstboot.sh", want: false},
		{part: "claude", want: true},
		{part: "dotclaude", want: true},
		{part: "repos", want: true},
		{part: "disk", want: false},
		{part: cloudInitDir + "/user-data.tmpl", want: false},
	}

	for _, tt := range tests {
		t.Run("happy path - "+tt.part, func(t *testing.T) {
			// given
			part := tt.part

			// when
			got := filePassPart(part)

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

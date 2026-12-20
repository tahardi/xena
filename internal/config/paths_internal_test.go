package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

type pathCase struct {
	name string
	env  string
	home string
	want string
}

func runPathCases(t *testing.T, envName string, dir func() string, cases []pathCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			// given
			t.Setenv(envName, tt.env)
			t.Setenv("HOME", tt.home)

			// when
			got := dir()

			// then
			require.Equal(t, tt.want, got)
		})
	}
}

func TestConfigDir(t *testing.T) {
	runPathCases(t, "XENA_CONFIG_DIR", ConfigDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/home/test/.config/xena"},
		{name: "happy path - home unknown", want: "/nonexistent/.config/xena"},
	})
}

func TestStateDir(t *testing.T) {
	runPathCases(t, "XENA_STATE_DIR", StateDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/home/test/.local/state/xena"},
		{name: "happy path - home unknown", want: "/nonexistent/.local/state/xena"},
	})
}

func TestSecretsDir(t *testing.T) {
	runPathCases(t, "XENA_SECRETS_DIR", SecretsDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/home/test/.local/share/xena/secrets"},
		{name: "happy path - home unknown", want: "/nonexistent/.local/share/xena/secrets"},
	})
}

func TestProxyStateDir(t *testing.T) {
	runPathCases(t, "XENA_PROXY_STATE_DIR", ProxyStateDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/var/lib/xena-proxy"},
	})
}

func TestWatchStateDir(t *testing.T) {
	runPathCases(t, "XENA_WATCH_STATE_DIR", WatchStateDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/var/lib/xena-watch"},
	})
}

func TestRepoConfigDir(t *testing.T) {
	runPathCases(t, "XENA_REPO_CONFIG_DIR", RepoConfigDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/usr/local/share/xena/config"},
	})
}

func TestVMDir(t *testing.T) {
	runPathCases(t, "XENA_VM_DIR", VMDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/var/lib/xena-vm"},
	})
}

func TestGatewayLogDir(t *testing.T) {
	runPathCases(t, "XENA_GATEWAY_LOG_DIR", GatewayLogDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/var/lib/xena-desktop"},
	})
}

func TestGuardRunDir(t *testing.T) {
	runPathCases(t, "XENA_GUARD_RUN_DIR", GuardRunDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/run/xena-guard"},
	})
}

func TestExposeStateDir(t *testing.T) {
	runPathCases(t, "XENA_EXPOSE_STATE_DIR", ExposeStateDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/var/lib/xena-expose"},
	})
}

func TestPromptSocket(t *testing.T) {
	runPathCases(t, "XENA_PROMPT_SOCKET", PromptSocket, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/run/xena-proxy/prompt.sock"},
	})
}

func TestTokendSocket(t *testing.T) {
	runPathCases(t, "XENA_TOKEND_SOCKET", TokendSocket, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/run/xena-proxy/tokend.sock"},
	})
}

func TestSecretsSocket(t *testing.T) {
	t.Setenv("XENA_STATE_DIR", "")

	runPathCases(t, "XENA_SECRETS_SOCKET", SecretsSocket, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/home/test/.local/state/xena/secrets.sock"},
	})
}

func TestCutMarker(t *testing.T) {
	runPathCases(t, "XENA_CUT_MARKER", CutMarker, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/var/lib/xena/cut"},
	})
}

func TestTraceMarker(t *testing.T) {
	runPathCases(t, "XENA_TRACE_MARKER", TraceMarker, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/var/lib/xena/trace-mode"},
	})
}

func TestGitleaksPath(t *testing.T) {
	runPathCases(t, "XENA_GITLEAKS", GitleaksPath, []pathCase{
		{name: "happy path - env set", env: "/tmp/gitleaks", home: "/home/test", want: "/tmp/gitleaks"},
		{name: "happy path - default", home: "/home/test", want: "/usr/local/lib/xena/gitleaks"},
	})
}

func TestTokendUnit(t *testing.T) {
	runPathCases(t, "XENA_TOKEND_UNIT", TokendUnit, []pathCase{
		{
			name: "happy path - env set",
			env:  "xena-try-tokend.service",
			home: "/home/test",
			want: "xena-try-tokend.service",
		},
		{name: "happy path - default", home: "/home/test", want: "xena-tokend.service"},
	})
}

func TestPromptSocketGroup(t *testing.T) {
	runPathCases(t, "XENA_PROMPT_SOCKET_GROUP", PromptSocketGroup, []pathCase{
		{name: "happy path - env set", env: "staff", home: "/home/test", want: "staff"},
		{name: "happy path - default", home: "/home/test", want: "xena-prompt"},
		{name: "happy path - dash means no group", env: "-", home: "/home/test", want: ""},
	})
}

func TestTokendSocketGroup(t *testing.T) {
	runPathCases(t, "XENA_TOKEND_SOCKET_GROUP", TokendSocketGroup, []pathCase{
		{name: "happy path - env set", env: "staff", home: "/home/test", want: "staff"},
		{name: "happy path - default", home: "/home/test", want: "xena-tokend"},
		{name: "happy path - dash means no group", env: "-", home: "/home/test", want: ""},
	})
}

func TestMapleConfig(t *testing.T) {
	runPathCases(t, "XENA_MAPLE_CONFIG", MapleConfig, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/home/test/.config/maple/config.json"},
		{name: "happy path - home unknown", want: "/nonexistent/.config/maple/config.json"},
	})
}

func TestMapleVMConfig(t *testing.T) {
	runPathCases(t, "XENA_MAPLE_VM_CONFIG", MapleVMConfig, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/home/test/.config/maple-vm/config.json"},
		{name: "happy path - home unknown", want: "/nonexistent/.config/maple-vm/config.json"},
	})
}

func TestSnapshotDir(t *testing.T) {
	runPathCases(t, "XENA_SNAPSHOT_DIR", SnapshotDir, []pathCase{
		{name: "happy path - env set", env: "/tmp/x", home: "/home/test", want: "/tmp/x"},
		{name: "happy path - default", home: "/home/test", want: "/home/test/.config/maple/snapshots"},
		{name: "happy path - home unknown", want: "/nonexistent/.config/maple/snapshots"},
	})
}

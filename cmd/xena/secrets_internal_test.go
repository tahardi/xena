package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/secrets"
)

func TestRunSecrets(t *testing.T) {
	type call struct {
		args  []string
		stdin string
	}

	tests := []struct {
		name    string
		setup   []call
		args    []string
		want    string
		wantErr error
	}{
		{
			name:  "happy path - put then list",
			setup: []call{{args: []string{"put", "jira-bot-token"}, stdin: "made-up-value"}},
			args:  []string{"list"},
			want:  "jira-bot-token\n",
		},
		{
			name:  "happy path - verify",
			setup: []call{{args: []string{"put", "jira-bot-token"}, stdin: "made-up-value"}},
			args:  []string{"verify", "jira-bot-token"},
			want:  "ok jira-bot-token\n",
		},
		{
			name: "happy path - delete",
			setup: []call{
				{args: []string{"put", "jira-bot-token"}, stdin: "made-up-value"},
				{args: []string{"delete", "jira-bot-token"}},
			},
			args: []string{"list"},
			want: "",
		},
		{name: "error - no subcommand", args: nil, wantErr: errUsage},
		{name: "error - put without name", args: []string{"put"}, wantErr: errUsage},
		{name: "error - put with extra argument", args: []string{"put", "a", "b"}, wantErr: errUsage},
		{name: "error - list with extra argument", args: []string{"list", "a"}, wantErr: errUsage},
		{name: "error - put invalid name", args: []string{"put", "Upper"}, wantErr: secrets.ErrInvalidName},
		{name: "error - delete missing secret", args: []string{"delete", "x"}, wantErr: secrets.ErrNotFound},
		{name: "error - unknown subcommand", args: []string{"show", "x"}, wantErr: errUnknownCommand},
		{name: "error - verify missing secret", args: []string{"verify", "x"}, wantErr: secrets.ErrNotFound},
		{
			name: "happy path - verify with no name checks the bundle",
			setup: []call{
				{args: []string{"put", "jira-bot-token"}, stdin: "made-up-value"},
				{args: []string{"put", "vm-disk-key"}, stdin: "made-up-value"},
			},
			args: []string{"verify"},
			want: "bundle decrypts and holds 2 secrets\n",
		},
		{name: "error - verify with no bundle", args: []string{"verify"}, wantErr: secrets.ErrNotFound},
		{name: "happy path - migrate with nothing to move says so", args: []string{"migrate"}, want: "no old secret files to move\n"},
		{name: "error - migrate with an extra argument", args: []string{"migrate", "a"}, wantErr: errUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			ctx := context.Background()
			store := newSecretsStore(t)

			for _, c := range tt.setup {
				require.NoError(t, runSecrets(ctx, store, c.args, strings.NewReader(c.stdin), &bytes.Buffer{}))
			}

			var out bytes.Buffer

			// when
			err := runSecrets(ctx, store, tt.args, strings.NewReader(""), &out)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, out.String())
			assert.NotContains(t, out.String(), "made-up-value")
		})
	}
}

func TestRunSecrets_Migrate(t *testing.T) {
	t.Run("happy path - migrate moves every old file", func(t *testing.T) {
		// given
		ctx := context.Background()
		store := newSecretsStore(t)
		writeOldSecret(t, store, "jira-bot-token", "made-up-jira")
		writeOldSecret(t, store, "vm-disk-key", "made-up-disk")

		var out bytes.Buffer

		// when
		err := runSecrets(ctx, store, []string{"migrate"}, strings.NewReader(""), &out)

		// then
		require.NoError(t, err)

		want := "moved 2 secrets into one file, delete the old jira-bot-token.age, vm-disk-key.age files when you are happy\n"
		assert.Equal(t, want, out.String())

		got, err := store.Get(ctx, "vm-disk-key")
		require.NoError(t, err)
		assert.Equal(t, "made-up-disk", string(got))

		assert.FileExists(t, filepath.Join(store.Dir, "jira-bot-token.age"))
	})

	t.Run("happy path - migrate leaves the touch check in its own file", func(t *testing.T) {
		// given
		ctx := context.Background()
		store := newSecretsStore(t)
		writeOldSecret(t, store, "touch-check", "made-up-touch")

		var out bytes.Buffer

		// when
		err := runSecrets(ctx, store, []string{"migrate"}, strings.NewReader(""), &out)

		// then
		require.NoError(t, err)
		assert.Equal(t, "no old secret files to move\n", out.String())
		assert.NoFileExists(t, filepath.Join(store.Dir, "secrets.age"))
	})

	t.Run("happy path - migrate keeps names the bundle already holds", func(t *testing.T) {
		// given
		ctx := context.Background()
		store := newSecretsStore(t)
		require.NoError(t, store.Put("jira-bot-token", strings.NewReader("made-up-new")))
		writeOldSecret(t, store, "jira-bot-token", "made-up-old")
		writeOldSecret(t, store, "vm-disk-key", "made-up-disk")

		var out bytes.Buffer

		// when
		err := runSecrets(ctx, store, []string{"migrate"}, strings.NewReader(""), &out)

		// then
		require.NoError(t, err)

		want := "moved 1 secrets into one file, delete the old jira-bot-token.age, vm-disk-key.age files when you are happy\n"
		assert.Equal(t, want, out.String())

		got, err := store.Get(ctx, "jira-bot-token")
		require.NoError(t, err)
		assert.Equal(t, "made-up-new", string(got))
	})

	t.Run("happy path - a second migrate says the old files are already moved", func(t *testing.T) {
		// given
		ctx := context.Background()
		store := newSecretsStore(t)
		writeOldSecret(t, store, "vm-disk-key", "made-up-disk")
		require.NoError(t, runSecrets(ctx, store, []string{"migrate"}, strings.NewReader(""), &bytes.Buffer{}))

		var out bytes.Buffer

		// when
		err := runSecrets(ctx, store, []string{"migrate"}, strings.NewReader(""), &out)

		// then
		require.NoError(t, err)
		assert.Equal(t, "nothing new to move, delete the old vm-disk-key.age files when you are happy\n", out.String())
	})

	t.Run("error - migrate onto a damaged bundle writes nothing", func(t *testing.T) {
		// given
		ctx := context.Background()
		store := newSecretsStore(t)
		writeOldSecret(t, store, "vm-disk-key", "made-up-disk")
		bundle := filepath.Join(store.Dir, "secrets.age")
		require.NoError(t, os.WriteFile(bundle, []byte("damaged"), 0o600))

		var out bytes.Buffer

		// when
		err := runSecrets(ctx, store, []string{"migrate"}, strings.NewReader(""), &out)

		// then
		require.Error(t, err)
		assert.Empty(t, out.String())

		data, err := os.ReadFile(bundle)
		require.NoError(t, err)
		assert.Equal(t, "damaged", string(data))
	})

	t.Run("error - migrate when a file will not decrypt", func(t *testing.T) {
		// given
		ctx := context.Background()
		store := newSecretsStore(t)
		writeOldSecret(t, store, "jira-bot-token", "made-up-jira")
		require.NoError(t, os.WriteFile(filepath.Join(store.Dir, "vm-disk-key.age"), []byte("garbage"), 0o600))

		var out bytes.Buffer

		// when
		err := runSecrets(ctx, store, []string{"migrate"}, strings.NewReader(""), &out)

		// then
		require.Error(t, err)
		assert.Contains(t, err.Error(), "vm-disk-key.age")
		assert.Empty(t, out.String())
		assert.NoFileExists(t, filepath.Join(store.Dir, "secrets.age"))
	})
}

func writeOldSecret(t *testing.T, store secrets.Store, name, value string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(store.Dir, 0o700))

	// #nosec G204 -- test helper: runs the age binary on a temp path the test made, never input from outside.
	cmd := exec.CommandContext(
		t.Context(), "age", "-e", "-R", store.RecipientsFile, "-o", filepath.Join(store.Dir, name+".age"),
	)
	cmd.Stdin = strings.NewReader(value)
	require.NoError(t, cmd.Run())
}

func newSecretsStore(t *testing.T) secrets.Store {
	t.Helper()

	configDir := t.TempDir()
	t.Setenv("XENA_SECRETS_DIR", t.TempDir())
	t.Setenv("XENA_CONFIG_DIR", configDir)

	identity := filepath.Join(configDir, "age-identities.txt")
	require.NoError(t, exec.CommandContext(t.Context(), "age-keygen", "-o", identity).Run())

	out, err := exec.CommandContext(t.Context(), "age-keygen", "-y", identity).Output()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "age-recipients.txt"), out, 0o600))

	store, err := secrets.NewDefaultStore()
	require.NoError(t, err)

	return store
}

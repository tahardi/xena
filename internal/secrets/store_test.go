package secrets_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/secrets"
)

const fakeBundle = `{"a":"c2VjcmV0"}`

var errReadFailed = errors.New("made-up read failure")

func TestStore_Put(t *testing.T) {
	t.Run("happy path - writes encrypted file", func(t *testing.T) {
		// given
		store := newStore(t)

		// when
		err := store.Put("jira-bot-token", strings.NewReader("made-up-value-1"))

		// then
		require.NoError(t, err)

		path := filepath.Join(store.Dir, "secrets.age")
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())

		dirInfo, err := os.Stat(store.Dir)
		require.NoError(t, err)
		assert.Equal(t, fs.FileMode(0o700), dirInfo.Mode().Perm())

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(string(data), "age-encryption.org/v1"))
		assert.NotContains(t, string(data), "made-up-value-1")
	})

	t.Run("happy path - overwrite replaces value", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("one")))

		// when
		err := store.Put("a", strings.NewReader("two"))

		// then
		require.NoError(t, err)

		got, err := store.Get(context.Background(), "a")
		require.NoError(t, err)
		assert.Equal(t, "two", string(got))
	})

	t.Run("happy path - sends age messages to stdout", func(t *testing.T) {
		// given
		store := newStore(t)
		store.Age = fakeAge(t, 0)
		stdout := captureStdout(t)

		// when
		err := store.Put("a", strings.NewReader("made-up"))

		// then
		require.NoError(t, err)

		printed, err := os.ReadFile(stdout.Name())
		require.NoError(t, err)
		assert.Contains(t, string(printed), "age: waiting")

		encrypted, err := os.ReadFile(filepath.Join(store.Dir, "secrets.age"))
		require.NoError(t, err)
		assert.JSONEq(t, fakeBundle, string(encrypted))
	})

	tests := []struct {
		name    string
		secret  string
		wantErr error
	}{
		{name: "error - name with slash", secret: "../escape", wantErr: secrets.ErrInvalidName},
		{name: "error - upper case name", secret: "Upper", wantErr: secrets.ErrInvalidName},
		{name: "error - empty name", secret: "", wantErr: secrets.ErrInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			store := newStore(t)

			// when
			err := store.Put(tt.secret, strings.NewReader("made-up"))

			// then
			require.ErrorIs(t, err, tt.wantErr)

			entries, err := os.ReadDir(filepath.Dir(store.Dir))
			require.NoError(t, err)
			for _, e := range entries {
				assert.NotEqual(t, "escape.age", e.Name())
			}

			_, err = os.Stat(store.Dir)
			assert.ErrorIs(t, err, fs.ErrNotExist)
		})
	}

	t.Run("error - missing recipients file", func(t *testing.T) {
		// given
		store := newStore(t)
		store.RecipientsFile = filepath.Join(t.TempDir(), "missing.txt")

		// when
		err := store.Put("a", strings.NewReader("made-up"))

		// then
		require.Error(t, err)

		entries, err := os.ReadDir(store.Dir)
		require.NoError(t, err)
		assert.Empty(t, entries)
	})

	t.Run("error - value read fails", func(t *testing.T) {
		// given
		store := newStore(t)

		// when
		err := store.Put("a", iotest.ErrReader(errReadFailed))

		// then
		require.Error(t, err)
		assert.NoDirExists(t, store.Dir)
	})

	t.Run("error - failed overwrite keeps old value", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("one")))

		broken := store
		broken.RecipientsFile = filepath.Join(t.TempDir(), "missing.txt")

		// when
		err := broken.Put("a", strings.NewReader("two"))

		// then
		require.Error(t, err)

		got, err := store.Get(context.Background(), "a")
		require.NoError(t, err)
		assert.Equal(t, "one", string(got))
	})
}

func TestStore_Get(t *testing.T) {
	t.Run("happy path - round trip", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up-value-2")))

		// when
		got, err := store.Get(context.Background(), "a")

		// then
		require.NoError(t, err)
		assert.Equal(t, []byte("made-up-value-2"), got)
	})

	t.Run("happy path - sends age messages to stdout", func(t *testing.T) {
		// given
		store := newStore(t)
		store.Age = fakeAge(t, 0)
		require.NoError(t, os.MkdirAll(store.Dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(store.Dir, "secrets.age"), nil, 0o600))
		stdout := captureStdout(t)

		// when
		got, err := store.Get(context.Background(), "a")

		// then
		require.NoError(t, err)
		assert.Equal(t, "secret", string(got))

		printed, err := os.ReadFile(stdout.Name())
		require.NoError(t, err)
		assert.Contains(t, string(printed), "age: waiting")
	})

	t.Run("error - age failure message reaches stdout", func(t *testing.T) {
		// given
		store := newStore(t)
		store.Age = fakeAge(t, 1)
		require.NoError(t, os.MkdirAll(store.Dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(store.Dir, "secrets.age"), nil, 0o600))
		stdout := captureStdout(t)

		// when
		got, err := store.Get(context.Background(), "a")

		// then
		require.Error(t, err)
		assert.Nil(t, got)

		printed, err := os.ReadFile(stdout.Name())
		require.NoError(t, err)
		assert.Contains(t, string(printed), "age: waiting")
	})

	t.Run("happy path - continues when the prompt write fails", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up-value-4")))

		closed, err := os.CreateTemp(t.TempDir(), "prompt")
		require.NoError(t, err)
		require.NoError(t, closed.Close())
		store.Prompt = closed

		// when
		got, err := store.Get(context.Background(), "a")

		// then
		require.NoError(t, err)
		assert.Equal(t, []byte("made-up-value-4"), got)
	})

	t.Run("error - prints touch prompt before running age", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		script := filepath.Join(t.TempDir(), "age")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700))
		store.Age = script

		var buf bytes.Buffer
		store.Prompt = &buf

		// when
		_, err := store.Get(context.Background(), "a")

		// then
		require.Error(t, err)
		assert.Equal(t, "touch your YubiKey to read secret a\n", buf.String())
	})

	t.Run("error - prints no touch prompt when secret is missing", func(t *testing.T) {
		// given
		store := newStore(t)

		var buf bytes.Buffer
		store.Prompt = &buf

		// when
		_, err := store.Get(context.Background(), "a")

		// then
		require.ErrorIs(t, err, secrets.ErrNotFound)
		assert.Empty(t, buf.String())
	})

	t.Run("error - prints no touch prompt for an invalid name", func(t *testing.T) {
		// given
		store := newStore(t)

		var buf bytes.Buffer
		store.Prompt = &buf

		// when
		_, err := store.Get(context.Background(), "../a")

		// then
		require.ErrorIs(t, err, secrets.ErrInvalidName)
		assert.Empty(t, buf.String())
	})

	t.Run("error - missing secret", func(t *testing.T) {
		// given
		store := newStore(t)

		// when
		_, err := store.Get(context.Background(), "a")

		// then
		require.ErrorIs(t, err, secrets.ErrNotFound)
	})

	t.Run("error - invalid name", func(t *testing.T) {
		// given
		store := newStore(t)

		// when
		_, err := store.Get(context.Background(), "../a")

		// then
		require.ErrorIs(t, err, secrets.ErrInvalidName)
	})

	t.Run("error - wrong identity", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up-value-3")))

		other := newStore(t)
		other.Dir = store.Dir

		// when
		got, err := other.Get(context.Background(), "a")

		// then
		require.Error(t, err)
		require.NotErrorIs(t, err, secrets.ErrNotFound)
		assert.NotContains(t, err.Error(), "made-up-value-3")
		assert.Nil(t, got)
	})

	t.Run("error - missing identity file", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		store.IdentityFile = filepath.Join(t.TempDir(), "missing.txt")

		// when
		_, err := store.Get(context.Background(), "a")

		// then
		require.Error(t, err)
		require.NotErrorIs(t, err, secrets.ErrNotFound)
	})

	t.Run("error - timeout stops child processes", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		dir := t.TempDir()
		pidFile := filepath.Join(dir, "child.pid")
		script := filepath.Join(dir, "age")
		body := "#!/bin/sh\nsleep 30 &\necho $! > " + pidFile + "\nwait\n"
		require.NoError(t, os.WriteFile(script, []byte(body), 0o700))
		store.Age = script
		store.KillGroup = true

		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()

		// when
		_, err := store.Get(ctx, "a")

		// then
		require.Error(t, err)

		raw, err := os.ReadFile(pidFile)
		require.NoError(t, err)
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
		}, time.Second, 10*time.Millisecond)
	})
}

func TestStore_List(t *testing.T) {
	t.Run("happy path - missing dir", func(t *testing.T) {
		// given
		store := newStore(t)

		// when
		got, err := store.List(context.Background())

		// then
		require.NoError(t, err)
		assert.Equal(t, []string{}, got)
	})

	t.Run("happy path - includes the touch check kept in its own file", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("b", strings.NewReader("made-up")))
		require.NoError(t, store.Put("touch-check", strings.NewReader("made-up")))

		// when
		got, err := store.List(context.Background())

		// then
		require.NoError(t, err)
		assert.Equal(t, []string{"b", "touch-check"}, got)
	})
}

func TestStore_Bundle(t *testing.T) {
	t.Run("happy path - put then get returns the value", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("vm-disk-key", strings.NewReader("made-up-disk")))

		// when
		got, err := store.Get(context.Background(), "vm-disk-key")

		// then
		require.NoError(t, err)
		assert.Equal(t, "made-up-disk", string(got))
	})

	t.Run("happy path - two names share one file", func(t *testing.T) {
		// given
		store := newStore(t)
		log := countingAge(t)
		require.NoError(t, store.Put("vm-disk-key", strings.NewReader("made-up-disk")))
		require.NoError(t, store.Put("jira-bot-token", strings.NewReader("made-up-jira")))
		require.NoError(t, os.Truncate(log, 0))

		// when
		got, err := store.Get(context.Background(), "jira-bot-token")

		// then
		require.NoError(t, err)
		assert.Equal(t, "made-up-jira", string(got))

		entries, err := os.ReadDir(store.Dir)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, "secrets.age", entries[0].Name())

		calls, err := os.ReadFile(log)
		require.NoError(t, err)
		assert.Equal(t, 1, strings.Count(string(calls), "-d"))
	})

	t.Run("happy path - all returns every name from one decrypt", func(t *testing.T) {
		// given
		store := newStore(t)
		log := countingAge(t)
		require.NoError(t, store.Put("vm-disk-key", strings.NewReader("made-up-disk")))
		require.NoError(t, store.Put("jira-bot-token", strings.NewReader("made-up-jira")))
		require.NoError(t, os.Truncate(log, 0))

		// when
		got, err := store.All(context.Background())

		// then
		require.NoError(t, err)
		assert.Equal(t, map[string][]byte{
			"vm-disk-key":    []byte("made-up-disk"),
			"jira-bot-token": []byte("made-up-jira"),
		}, got)

		calls, err := os.ReadFile(log)
		require.NoError(t, err)
		assert.Equal(t, 1, strings.Count(string(calls), "-d"))
	})

	t.Run("happy path - list returns sorted names", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("b", strings.NewReader("made-up")))
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		// when
		got, err := store.List(context.Background())

		// then
		require.NoError(t, err)
		assert.Equal(t, []string{"a", "b"}, got)
	})

	t.Run("happy path - delete removes one name and keeps the rest", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up-a")))
		require.NoError(t, store.Put("b", strings.NewReader("made-up-b")))

		// when
		err := store.Delete(context.Background(), "a")

		// then
		require.NoError(t, err)

		_, err = store.Get(context.Background(), "a")
		require.ErrorIs(t, err, secrets.ErrNotFound)

		got, err := store.Get(context.Background(), "b")
		require.NoError(t, err)
		assert.Equal(t, "made-up-b", string(got))
	})

	t.Run("happy path - the touch check keeps its own file", func(t *testing.T) {
		// given
		store := newStore(t)

		// when
		err := store.Put("touch-check", strings.NewReader("made-up-touch"))

		// then
		require.NoError(t, err)
		assert.FileExists(t, filepath.Join(store.Dir, "touch-check.age"))
		assert.NoFileExists(t, filepath.Join(store.Dir, "secrets.age"))

		got, err := store.Get(context.Background(), "touch-check")
		require.NoError(t, err)
		assert.Equal(t, "made-up-touch", string(got))
	})

	t.Run("error - the old layout names migrate", func(t *testing.T) {
		// given
		store := newStore(t)
		writeOld(t, store, "a", "made-up")

		// when
		_, getErr := store.Get(context.Background(), "a")
		_, listErr := store.List(context.Background())

		// then
		require.ErrorIs(t, getErr, secrets.ErrNeedsMigrate)
		require.ErrorIs(t, listErr, secrets.ErrNeedsMigrate)
		assert.Contains(t, getErr.Error(), "xena secrets migrate")
	})

	t.Run("happy path - two puts at once keep both names", func(t *testing.T) {
		// given
		store := newStore(t)
		done := make(chan error, 2)

		// when
		go func() { done <- store.Put("a", strings.NewReader("made-up-a")) }()
		go func() { done <- store.Put("b", strings.NewReader("made-up-b")) }()

		// then
		require.NoError(t, <-done)
		require.NoError(t, <-done)

		got, err := store.List(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"a", "b"}, got)
	})

	t.Run("error - write all refuses a file that changed since its stamp", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up-a")))
		stamp, err := store.Stamp()
		require.NoError(t, err)
		require.NoError(t, store.Put("b", strings.NewReader("made-up-b")))

		// when
		_, err = store.WriteAll(context.Background(), map[string][]byte{"a": []byte("made-up")}, stamp)

		// then
		require.ErrorIs(t, err, secrets.ErrChanged)

		got, err := store.Get(context.Background(), "b")
		require.NoError(t, err)
		assert.Equal(t, "made-up-b", string(got))
	})

	t.Run("error - write all with no stamp refuses an existing file", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up-a")))

		// when
		_, err := store.WriteAll(context.Background(), map[string][]byte{}, "")

		// then
		require.ErrorIs(t, err, secrets.ErrChanged)
	})

	t.Run("happy path - write all with no stamp creates the file", func(t *testing.T) {
		// given
		store := newStore(t)

		// when
		stamp, err := store.WriteAll(context.Background(), map[string][]byte{"a": []byte("made-up-a")}, "")

		// then
		require.NoError(t, err)

		want, err := store.Stamp()
		require.NoError(t, err)
		assert.Equal(t, want, stamp)

		got, err := store.Get(context.Background(), "a")
		require.NoError(t, err)
		assert.Equal(t, "made-up-a", string(got))
	})

	t.Run("error - put onto a damaged bundle leaves it unchanged", func(t *testing.T) {
		// given
		store := newStore(t)
		script := filepath.Join(t.TempDir(), "age")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf 'not json'\n"), 0o700))
		store.Age = script
		require.NoError(t, os.MkdirAll(store.Dir, 0o700))
		path := filepath.Join(store.Dir, "secrets.age")
		require.NoError(t, os.WriteFile(path, []byte("damaged"), 0o600))

		// when
		err := store.Put("a", strings.NewReader("made-up"))

		// then
		require.Error(t, err)

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "damaged", string(data))
	})

	t.Run("error - list on a damaged bundle returns the error", func(t *testing.T) {
		// given
		store := newStore(t)
		script := filepath.Join(t.TempDir(), "age")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf 'not json'\n"), 0o700))
		store.Age = script
		require.NoError(t, os.MkdirAll(store.Dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(store.Dir, "secrets.age"), nil, 0o600))

		// when
		got, err := store.List(context.Background())

		// then
		require.Error(t, err)
		assert.Nil(t, got)
	})

	t.Run("error - deleting a name the bundle does not hold leaves the file untouched", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))
		before, err := store.Stamp()
		require.NoError(t, err)

		// when
		err = store.Delete(context.Background(), "b")

		// then
		require.ErrorIs(t, err, secrets.ErrNotFound)

		after, err := store.Stamp()
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})

	t.Run("happy path - the touch check version ignores bundle writes", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("touch-check", strings.NewReader("made-up")))
		before, err := store.Version("touch-check")
		require.NoError(t, err)

		// when
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		// then
		after, err := store.Version("touch-check")
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})

	t.Run("error - a name that is not in the bundle returns ErrNotFound", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		// when
		_, err := store.Get(context.Background(), "b")

		// then
		require.ErrorIs(t, err, secrets.ErrNotFound)
	})

	t.Run("error - a bundle that is not JSON returns a parse error", func(t *testing.T) {
		// given
		store := newStore(t)
		script := filepath.Join(t.TempDir(), "age")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf 'not json'\n"), 0o700))
		store.Age = script
		require.NoError(t, os.MkdirAll(store.Dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(store.Dir, "secrets.age"), nil, 0o600))

		// when
		_, err := store.Get(context.Background(), "a")

		// then
		require.Error(t, err)
		require.NotErrorIs(t, err, secrets.ErrNotFound)
		assert.Contains(t, err.Error(), "parsing secrets bundle")
		assert.NotContains(t, err.Error(), "not json")
	})
}

func TestStore_Delete(t *testing.T) {
	t.Run("happy path - removes file", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		// when
		err := store.Delete(context.Background(), "a")

		// then
		require.NoError(t, err)

		_, err = store.Get(context.Background(), "a")
		require.ErrorIs(t, err, secrets.ErrNotFound)
	})

	tests := []struct {
		name    string
		secret  string
		wantErr error
	}{
		{name: "error - missing secret", secret: "a", wantErr: secrets.ErrNotFound},
		{name: "error - invalid name", secret: "../a", wantErr: secrets.ErrInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			store := newStore(t)

			// when
			err := store.Delete(context.Background(), tt.secret)

			// then
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestStore_Version(t *testing.T) {
	t.Run("happy path - same file, same version", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))
		first, err := store.Version("a")
		require.NoError(t, err)

		// when
		got, err := store.Version("a")

		// then
		require.NoError(t, err)
		assert.Equal(t, first, got)
	})

	t.Run("happy path - a rewritten file has a new version", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))
		first, err := store.Version("a")
		require.NoError(t, err)

		require.NoError(t, store.Put("a", strings.NewReader("made-up")))

		// when
		got, err := store.Version("a")

		// then
		require.NoError(t, err)
		assert.NotEqual(t, first, got)
	})

	t.Run("happy path - every name in the bundle shares its version", func(t *testing.T) {
		// given
		store := newStore(t)
		require.NoError(t, store.Put("a", strings.NewReader("made-up")))
		require.NoError(t, store.Put("b", strings.NewReader("made-up")))
		first, err := store.Version("a")
		require.NoError(t, err)

		// when
		got, err := store.Version("b")

		// then
		require.NoError(t, err)
		assert.Equal(t, first, got)
	})

	tests := []struct {
		name    string
		secret  string
		wantErr error
	}{
		{name: "error - missing secret", secret: "a", wantErr: secrets.ErrNotFound},
		{name: "error - invalid name", secret: "../a", wantErr: secrets.ErrInvalidName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			store := newStore(t)

			// when
			_, err := store.Version(tt.secret)

			// then
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestNewDefaultStore(t *testing.T) {
	t.Run("happy path - builds from paths", func(t *testing.T) {
		// given
		secretsDir := t.TempDir()
		configDir := t.TempDir()
		t.Setenv("XENA_SECRETS_DIR", secretsDir)
		t.Setenv("XENA_CONFIG_DIR", configDir)

		age, err := exec.LookPath("age")
		require.NoError(t, err)

		// when
		got, err := secrets.NewDefaultStore()

		// then
		require.NoError(t, err)
		assert.Equal(t, secrets.Store{
			Dir:            secretsDir,
			RecipientsFile: filepath.Join(configDir, "age-recipients.txt"),
			IdentityFile:   filepath.Join(configDir, "age-identities.txt"),
			Age:            age,
			Prompt:         os.Stdout,
		}, got)
	})

	t.Run("error - age missing", func(t *testing.T) {
		// given
		t.Setenv("PATH", t.TempDir())

		// when
		_, err := secrets.NewDefaultStore()

		// then
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "finding age"))
	})
}

func newStore(t *testing.T) secrets.Store {
	t.Helper()

	dir := t.TempDir()
	identity := filepath.Join(dir, "identity.txt")
	recipients := filepath.Join(dir, "recipients.txt")

	require.NoError(t, exec.CommandContext(t.Context(), "age-keygen", "-o", identity).Run())

	out, err := exec.CommandContext(t.Context(), "age-keygen", "-y", identity).Output()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(recipients, out, 0o600))

	return secrets.Store{
		Dir:            filepath.Join(dir, "secrets"),
		RecipientsFile: recipients,
		IdentityFile:   identity,
		Age:            "age",
	}
}

func writeOld(t *testing.T, store secrets.Store, name, value string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(store.Dir, 0o700))

	// #nosec G204 -- test helper: runs the age binary on a temp path the test made, never input from outside.
	cmd := exec.CommandContext(
		t.Context(), "age", "-e", "-R", store.RecipientsFile, "-o", filepath.Join(store.Dir, name+".age"),
	)
	cmd.Stdin = strings.NewReader(value)
	require.NoError(t, cmd.Run())
}

func countingAge(t *testing.T) string {
	t.Helper()

	ageBin, err := exec.LookPath("age")
	require.NoError(t, err)

	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\nexec %q \"$@\"\n", log, ageBin)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "age"), []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return log
}

func fakeAge(t *testing.T, exitCode int) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "age")
	script := fmt.Sprintf("#!/bin/sh\necho 'age: waiting' >&2\nprintf '%s'\nexit %d\n", fakeBundle, exitCode)
	require.NoError(t, os.WriteFile(path, []byte(script), 0o700))

	return path
}

func captureStdout(t *testing.T) *os.File {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "stdout")
	require.NoError(t, err)

	original := os.Stdout
	os.Stdout = file
	t.Cleanup(func() {
		os.Stdout = original
		_ = file.Close()
	})

	return file
}

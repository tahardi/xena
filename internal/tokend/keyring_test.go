package tokend_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/tokend"
)

var (
	errDecrypt = errors.New("made-up decrypt failure")

	keep = []string{"vm-disk-key", "jira-bot-token"}
)

type fakeSecretStore struct {
	values   map[string]string
	versions map[string]string
	err      error
	stampErr error
	calls    int
	returned [][]byte
	dropped  []byte
}

func (f *fakeSecretStore) Version(name string) (string, error) {
	if f.stampErr != nil {
		return "", f.stampErr
	}

	return f.versions[name], nil
}

func (f *fakeSecretStore) All(_ context.Context) (map[string][]byte, error) {
	f.calls++

	if f.err != nil {
		return nil, f.err
	}

	values := map[string][]byte{}
	for name, value := range f.values {
		values[name] = []byte(value)
		if name == "vm-disk-key" {
			f.returned = append(f.returned, values[name])
		}

		if name == "aws-grant" {
			f.dropped = values[name]
		}
	}

	return values, nil
}

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func TestKeyring_Get(t *testing.T) {
	start := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	ttl := 4 * time.Hour

	tests := []struct {
		name      string
		storeErr  error
		stampErr  error
		reads     []string
		advance   time.Duration
		change    string
		last      string
		wantValue string
		wantCalls int
		wantErr   error
		wantZero  bool
	}{
		{
			name:      "happy path - first read decrypts",
			last:      "vm-disk-key",
			wantValue: "disk",
			wantCalls: 1,
		},
		{
			name:      "happy path - second read inside the window does not decrypt",
			reads:     []string{"vm-disk-key"},
			advance:   ttl - time.Minute,
			last:      "vm-disk-key",
			wantValue: "disk",
			wantCalls: 1,
		},
		{
			name:      "happy path - a different name inside the window does not decrypt",
			reads:     []string{"vm-disk-key", "jira-bot-token", "vm-disk-key"},
			advance:   time.Hour,
			last:      "jira-bot-token",
			wantValue: "jira",
			wantCalls: 1,
		},
		{
			name:      "happy path - a read after four hours decrypts again",
			reads:     []string{"vm-disk-key"},
			advance:   ttl,
			last:      "vm-disk-key",
			wantValue: "disk",
			wantCalls: 2,
			wantZero:  true,
		},
		{
			name:      "happy path - a changed file inside the window decrypts again",
			reads:     []string{"vm-disk-key"},
			advance:   time.Minute,
			change:    "vm-disk-key",
			last:      "vm-disk-key",
			wantValue: "disk",
			wantCalls: 2,
			wantZero:  true,
		},
		{
			name:      "error - a name the keyring does not keep is refused without a decrypt",
			last:      "github-pat",
			wantCalls: 0,
			wantErr:   tokend.ErrNotHeld,
		},
		{
			name:      "error - the store refuses",
			storeErr:  errDecrypt,
			last:      "vm-disk-key",
			wantCalls: 1,
			wantErr:   errDecrypt,
		},
		{
			name:      "error - the file cannot be checked",
			stampErr:  errDecrypt,
			last:      "vm-disk-key",
			wantCalls: 0,
			wantErr:   errDecrypt,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			store := &fakeSecretStore{
				values:   map[string]string{"vm-disk-key": "disk", "jira-bot-token": "jira"},
				err:      tt.storeErr,
				stampErr: tt.stampErr,
			}
			clock := &fakeClock{now: start}
			keyring := tokend.NewKeyring(store, clock.Now, ttl, keep)

			for _, name := range tt.reads {
				_, err := keyring.Get(context.Background(), name)
				require.NoError(t, err)
			}

			clock.now = clock.now.Add(tt.advance)
			if tt.change != "" {
				store.versions = map[string]string{tt.change: "changed"}
			}

			// when
			got, err := keyring.Get(context.Background(), tt.last)

			// then
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantValue, string(got))
			assert.Equal(t, tt.wantCalls, store.calls)

			if tt.wantZero {
				assert.Equal(t, make([]byte, len("disk")), store.returned[0])
			}
		})
	}

	t.Run("happy path - a name read late in the window still ends with the window", func(t *testing.T) {
		// given
		store := &fakeSecretStore{values: map[string]string{"vm-disk-key": "disk", "jira-bot-token": "jira"}}
		clock := &fakeClock{now: start}
		keyring := tokend.NewKeyring(store, clock.Now, ttl, keep)

		_, err := keyring.Get(context.Background(), "vm-disk-key")
		require.NoError(t, err)

		clock.now = start.Add(3 * time.Hour)
		_, err = keyring.Get(context.Background(), "jira-bot-token")
		require.NoError(t, err)

		clock.now = start.Add(ttl)

		// when
		_, err = keyring.Get(context.Background(), "jira-bot-token")

		// then
		require.NoError(t, err)
		assert.Equal(t, 2, store.calls)
	})

	t.Run("happy path - the window ends with no reads at all", func(t *testing.T) {
		// given
		store := &fakeSecretStore{values: map[string]string{"vm-disk-key": "disk"}}
		clock := &fakeClock{now: start}
		keyring := tokend.NewKeyring(store, clock.Now, 10*time.Millisecond, keep)

		_, err := keyring.Get(context.Background(), "vm-disk-key")
		require.NoError(t, err)

		// when
		decryptedAgain := func() bool {
			got, err := keyring.Get(context.Background(), "vm-disk-key")
			require.NoError(t, err)
			require.Equal(t, "disk", string(got))

			return store.calls >= 2
		}

		// then
		require.Eventually(t, decryptedAgain, 5*time.Second, 5*time.Millisecond)
		assert.Equal(t, make([]byte, len("disk")), store.returned[0])
	})

	t.Run("error - a kept name the store lacks does not decrypt again", func(t *testing.T) {
		// given
		store := &fakeSecretStore{values: map[string]string{"vm-disk-key": "disk"}}
		clock := &fakeClock{now: start}
		keyring := tokend.NewKeyring(store, clock.Now, ttl, keep)

		_, err := keyring.Get(context.Background(), "vm-disk-key")
		require.NoError(t, err)

		// when
		_, err = keyring.Get(context.Background(), "jira-bot-token")

		// then
		require.ErrorIs(t, err, tokend.ErrNotHeld)
		assert.Equal(t, 1, store.calls)

		got, err := keyring.Get(context.Background(), "vm-disk-key")
		require.NoError(t, err)
		assert.Equal(t, "disk", string(got))
		assert.Equal(t, 1, store.calls)
	})

	t.Run("happy path - names it does not keep are zeroed and dropped", func(t *testing.T) {
		// given
		store := &fakeSecretStore{values: map[string]string{"vm-disk-key": "disk", "aws-grant": "aws"}}
		clock := &fakeClock{now: start}
		keyring := tokend.NewKeyring(store, clock.Now, ttl, keep)

		// when
		_, err := keyring.Get(context.Background(), "vm-disk-key")

		// then
		require.NoError(t, err)
		assert.Equal(t, make([]byte, len("aws")), store.dropped)
	})

	t.Run("error - a failed read caches nothing", func(t *testing.T) {
		// given
		store := &fakeSecretStore{err: errDecrypt}
		clock := &fakeClock{now: start}
		keyring := tokend.NewKeyring(store, clock.Now, ttl, keep)

		_, err := keyring.Get(context.Background(), "vm-disk-key")
		require.ErrorIs(t, err, errDecrypt)

		store.err = nil
		store.values = map[string]string{"vm-disk-key": "disk"}

		// when
		got, err := keyring.Get(context.Background(), "vm-disk-key")

		// then
		require.NoError(t, err)
		assert.Equal(t, "disk", string(got))
		assert.Equal(t, 2, store.calls)
	})

	t.Run("happy path - a caller changing its copy leaves the cache alone", func(t *testing.T) {
		// given
		store := &fakeSecretStore{values: map[string]string{"vm-disk-key": "disk"}}
		clock := &fakeClock{now: start}
		keyring := tokend.NewKeyring(store, clock.Now, ttl, keep)

		first, err := keyring.Get(context.Background(), "vm-disk-key")
		require.NoError(t, err)
		clear(first)

		// when
		got, err := keyring.Get(context.Background(), "vm-disk-key")

		// then
		require.NoError(t, err)
		assert.Equal(t, "disk", string(got))
	})
}

package main

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/secrets"
)

type fakeBundleStore struct {
	values    map[string]string
	reads     int
	writes    int
	returned  [][]byte
	writeErr  error
	announced int
	stamp     string
}

func (s *fakeBundleStore) Stamp() (string, error) {
	return s.stamp, nil
}

func (s *fakeBundleStore) All(_ context.Context) (map[string][]byte, error) {
	s.reads++

	if s.values == nil {
		return nil, errStore
	}

	out := map[string][]byte{}
	for name, value := range s.values {
		out[name] = []byte(value)
		s.returned = append(s.returned, out[name])
	}

	return out, nil
}

func (s *fakeBundleStore) WriteAll(_ context.Context, bundle map[string][]byte, stamp string) (string, error) {
	s.writes++

	if s.writeErr != nil {
		return "", s.writeErr
	}

	if stamp != s.stamp {
		return "", secrets.ErrChanged
	}

	s.stamp += "+"

	s.values = map[string]string{}
	for name, value := range bundle {
		s.values[name] = string(value)
	}

	return s.stamp, nil
}

func (s *fakeBundleStore) announce(context.Context) {
	s.announced++
}

func newFakePreload(inner *fakeBundleStore) *preloadStore {
	return newPreloadStore(inner, inner.announce)
}

func TestPreloadStore_Load(t *testing.T) {
	tests := []struct {
		name          string
		values        map[string]string
		wantErrPrefix string
		wantErr       error
	}{
		{
			name:   "happy path - one decrypt reads every name",
			values: map[string]string{"jira-bot-token": "token", "vm-disk-key": "key"},
		},
		{
			name:          "error - a name is missing",
			values:        map[string]string{"jira-bot-token": "token"},
			wantErrPrefix: "preloading secrets: ",
			wantErr:       secrets.ErrNotFound,
		},
		{
			name:          "error - the store refuses",
			wantErrPrefix: "preloading secrets: ",
			wantErr:       errStore,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			inner := &fakeBundleStore{values: tt.values}
			store := newFakePreload(inner)

			// when
			err := store.Load(context.Background(), "jira-bot-token", "vm-disk-key")

			// then
			require.Equal(t, 1, inner.reads)
			require.Equal(t, 1, inner.announced)
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}

			require.ErrorIs(t, err, tt.wantErr)
			require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
			for _, value := range inner.returned {
				require.Equal(t, make([]byte, len(value)), value)
			}
		})
	}
}

func TestPreloadStore_Get(t *testing.T) {
	t.Run("happy path - serves a name it was not asked to load without a read", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token", "vm-disk-key": "key"}}
		store := newFakePreload(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))

		// when
		got, err := store.Get(context.Background(), "vm-disk-key")

		// then
		require.NoError(t, err)
		require.Equal(t, "key", string(got))
		require.Equal(t, 1, inner.reads)
	})

	t.Run("error - a name the bundle does not hold", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token"}}
		store := newFakePreload(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))

		// when
		_, err := store.Get(context.Background(), "vm-disk-key")

		// then
		require.ErrorIs(t, err, secrets.ErrNotFound)
	})

	t.Run("happy path - clearing the returned value keeps the held one", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token"}}
		store := newFakePreload(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))

		first, err := store.Get(context.Background(), "jira-bot-token")
		require.NoError(t, err)
		clear(first)

		// when
		got, err := store.Get(context.Background(), "jira-bot-token")

		// then
		require.NoError(t, err)
		require.Equal(t, "token", string(got))
	})
}

func TestPreloadStore_Put(t *testing.T) {
	tests := []struct {
		name          string
		value         string
		failRead      bool
		writeErr      error
		wantErrPrefix string
		wantGet       string
		wantInner     map[string]string
		wantWrites    int
	}{
		{
			name:       "happy path - writes every secret back without a second decrypt",
			wantGet:    "new-key",
			wantInner:  map[string]string{"jira-bot-token": "token", "vm-disk-key": "new-key"},
			wantWrites: 1,
		},
		{
			name:       "error - a failed save keeps the old value",
			writeErr:   errStore,
			wantGet:    "old-key",
			wantInner:  map[string]string{"jira-bot-token": "token", "vm-disk-key": "old-key"},
			wantWrites: 1,
		},
		{
			name:          "error - reading the value fails",
			failRead:      true,
			wantErrPrefix: "reading secret ",
			wantGet:       "old-key",
			wantInner:     map[string]string{"jira-bot-token": "token", "vm-disk-key": "old-key"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			inner := &fakeBundleStore{
				values:   map[string]string{"jira-bot-token": "token", "vm-disk-key": "old-key"},
				writeErr: tt.writeErr,
			}
			store := newFakePreload(inner)
			require.NoError(t, store.Load(context.Background(), "jira-bot-token"))

			var err error

			// when
			if tt.failRead {
				err = store.Put("vm-disk-key", failingReader{})
			} else {
				err = store.Put("vm-disk-key", strings.NewReader("new-key"))
			}

			// then
			switch {
			case tt.wantErrPrefix != "":
				require.ErrorIs(t, err, errFakeRead)
				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
			default:
				require.ErrorIs(t, err, tt.writeErr)
			}

			got, err := store.Get(context.Background(), "vm-disk-key")
			require.NoError(t, err)
			require.Equal(t, tt.wantGet, string(got))
			require.Equal(t, 1, inner.reads)
			require.True(t, maps.Equal(tt.wantInner, inner.values), inner.values)
			require.Equal(t, tt.wantWrites, inner.writes)
		})
	}

	t.Run("happy path - two puts in a row both save", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token"}, stamp: "v1"}
		store := newFakePreload(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))
		require.NoError(t, store.Put("vm-disk-key", strings.NewReader("one")))

		// when
		err := store.Put("vm-disk-key", strings.NewReader("two"))

		// then
		require.NoError(t, err)
		require.Equal(t, "two", inner.values["vm-disk-key"])
	})

	t.Run("error - a change between two saves is not overwritten", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token"}, stamp: "v1"}
		store := newFakePreload(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))
		require.NoError(t, store.Put("vm-disk-key", strings.NewReader("one")))
		inner.stamp = "v2"

		// when
		err := store.Put("vm-disk-key", strings.NewReader("two"))

		// then
		require.ErrorIs(t, err, secrets.ErrChanged)
		require.Equal(t, "one", inner.values["vm-disk-key"])
	})

	t.Run("error - a file changed since the load is not overwritten", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token"}, stamp: "v1"}
		store := newFakePreload(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))
		inner.stamp = "v2"

		// when
		err := store.Put("vm-disk-key", strings.NewReader("new-key"))

		// then
		require.ErrorIs(t, err, secrets.ErrChanged)
		require.NotContains(t, inner.values, "vm-disk-key")
	})

	t.Run("error - a put before any load writes nothing", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token"}}
		store := newFakePreload(inner)

		// when
		err := store.Put("vm-disk-key", strings.NewReader("new-key"))

		// then
		require.ErrorIs(t, err, errNotLoaded)
		require.Equal(t, 0, inner.writes)
	})
}

func TestPreloadStore_Close(t *testing.T) {
	t.Run("happy path - clears the held values", func(t *testing.T) {
		// given
		inner := &fakeBundleStore{values: map[string]string{"jira-bot-token": "token"}}
		store := newFakePreload(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))

		held := store.values["jira-bot-token"]

		// when
		store.Close()

		// then
		require.Equal(t, make([]byte, len("token")), held)
		require.Empty(t, store.values)
	})
}

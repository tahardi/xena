package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeSecretStore struct {
	values   map[string]string
	gets     []string
	returned [][]byte
	puts     int
	putErr   error
}

func (s *fakeSecretStore) Get(_ context.Context, name string) ([]byte, error) {
	s.gets = append(s.gets, name)

	value, ok := s.values[name]
	if !ok {
		return nil, errStore
	}

	data := []byte(value)
	s.returned = append(s.returned, data)

	return data, nil
}

func (s *fakeSecretStore) Put(name string, value io.Reader) error {
	s.puts++

	if s.putErr != nil {
		return s.putErr
	}

	data, err := io.ReadAll(value)
	if err != nil {
		return err
	}

	s.values[name] = string(data)
	return nil
}

func TestPreloadStore_Load(t *testing.T) {
	tests := []struct {
		name          string
		values        map[string]string
		wantGets      []string
		wantErrPrefix string
	}{
		{
			name:     "happy path - reads every name once",
			values:   map[string]string{"jira-bot-token": "token", "vm-disk-key": "key"},
			wantGets: []string{"jira-bot-token", "vm-disk-key"},
		},
		{
			name:          "error - a name is missing",
			values:        map[string]string{"jira-bot-token": "token"},
			wantGets:      []string{"jira-bot-token", "vm-disk-key"},
			wantErrPrefix: "preloading secrets: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			inner := &fakeSecretStore{values: tt.values}
			store := newPreloadStore(inner)

			// when
			err := store.Load(context.Background(), "jira-bot-token", "vm-disk-key")

			// then
			require.Equal(t, tt.wantGets, inner.gets)
			if tt.wantErrPrefix == "" {
				require.NoError(t, err)
				return
			}

			require.ErrorIs(t, err, errStore)
			require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
			for _, value := range inner.returned {
				require.Equal(t, make([]byte, len(value)), value)
			}
		})
	}
}

func TestPreloadStore_Get(t *testing.T) {
	tests := []struct {
		name     string
		get      string
		want     string
		wantGets []string
	}{
		{
			name:     "happy path - serves the preloaded value without a read",
			get:      "jira-bot-token",
			want:     "token",
			wantGets: []string{"jira-bot-token"},
		},
		{
			name:     "happy path - reads an unknown name from the wrapped store",
			get:      "vm-disk-key",
			want:     "key",
			wantGets: []string{"jira-bot-token", "vm-disk-key"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			inner := &fakeSecretStore{values: map[string]string{"jira-bot-token": "token", "vm-disk-key": "key"}}
			store := newPreloadStore(inner)
			require.NoError(t, store.Load(context.Background(), "jira-bot-token"))

			// when
			got, err := store.Get(context.Background(), tt.get)

			// then
			require.NoError(t, err)
			require.Equal(t, tt.want, string(got))
			require.Equal(t, tt.wantGets, inner.gets)
		})
	}

	t.Run("happy path - clearing the returned value keeps the held one", func(t *testing.T) {
		// given
		inner := &fakeSecretStore{values: map[string]string{"jira-bot-token": "token"}}
		store := newPreloadStore(inner)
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
		value         io.Reader
		putErr        error
		wantErrPrefix string
		wantGet       string
		wantGets      []string
		wantInner     string
		wantPuts      int
	}{
		{
			name:      "happy path - serves the saved value without a read",
			wantGet:   "new-key",
			wantGets:  []string{"vm-disk-key"},
			wantInner: "new-key",
			wantPuts:  1,
		},
		{
			name:      "error - a failed save keeps the old value",
			putErr:    errStore,
			wantGet:   "old-key",
			wantGets:  []string{"vm-disk-key"},
			wantInner: "old-key",
			wantPuts:  1,
		},
		{
			name:          "error - reading the value fails",
			value:         failingReader{},
			wantErrPrefix: "reading secret ",
			wantGet:       "old-key",
			wantGets:      []string{"vm-disk-key"},
			wantInner:     "old-key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			inner := &fakeSecretStore{values: map[string]string{"vm-disk-key": "old-key"}, putErr: tt.putErr}
			store := newPreloadStore(inner)
			require.NoError(t, store.Load(context.Background(), "vm-disk-key"))

			value := tt.value
			if value == nil {
				value = strings.NewReader("new-key")
			}

			// when
			err := store.Put("vm-disk-key", value)

			// then
			if tt.wantErrPrefix != "" {
				require.ErrorIs(t, err, errFakeRead)
				require.True(t, strings.HasPrefix(err.Error(), tt.wantErrPrefix), err.Error())
			} else {
				require.ErrorIs(t, err, tt.putErr)
			}

			got, err := store.Get(context.Background(), "vm-disk-key")
			require.NoError(t, err)
			require.Equal(t, tt.wantGet, string(got))
			require.Equal(t, tt.wantGets, inner.gets)
			require.Equal(t, tt.wantInner, inner.values["vm-disk-key"])
			require.Equal(t, tt.wantPuts, inner.puts)
		})
	}
}

func TestPreloadStore_Close(t *testing.T) {
	t.Run("happy path - clears the held values", func(t *testing.T) {
		// given
		inner := &fakeSecretStore{values: map[string]string{"jira-bot-token": "token"}}
		store := newPreloadStore(inner)
		require.NoError(t, store.Load(context.Background(), "jira-bot-token"))

		held := store.values["jira-bot-token"]

		// when
		store.Close()

		// then
		require.Equal(t, make([]byte, len("token")), held)
		require.Empty(t, store.values)
	})
}

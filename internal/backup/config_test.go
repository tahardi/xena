package backup_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/backup"
)

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		missing bool
		want    backup.Config
		wantErr error
	}{
		{
			name: "happy path - absolute mount",
			body: "version: 1\nmount: /media/test/xena-backup\n",
			want: backup.Config{Version: 1, Mount: "/media/test/xena-backup"},
		},
		{name: "error - missing file", missing: true, wantErr: fs.ErrNotExist},
		{name: "error - mount not set", body: "version: 1\n", wantErr: backup.ErrInvalidMount},
		{name: "error - relative mount", body: "version: 1\nmount: media/x\n", wantErr: backup.ErrInvalidMount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "backup.yaml")
			if !tt.missing {
				require.NoError(t, os.WriteFile(path, []byte(tt.body), 0o600))
			}

			// when
			got, err := backup.LoadConfig(path)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, path)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

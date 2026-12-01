package vault

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenNote(t *testing.T) {
	tests := []struct {
		name     string
		rel      string
		want     string
		wantErr  error
		wantFail bool
	}{
		{name: "happy path - regular file", rel: "Projects/A.md", want: "a"},
		{name: "error - missing file", rel: "Projects/Missing.md", wantErr: os.ErrNotExist},
		{name: "error - symlinked file", rel: "Projects/link.md", wantFail: true},
		{name: "error - symlinked folder", rel: "Linked/A.md", wantFail: true},
		{name: "error - folder", rel: "Projects", wantFail: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			root := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(root, "Projects"), 0o700))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "Journal"), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(root, "Projects", "A.md"), []byte("a"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(root, "Journal", "A.md"), []byte("private"), 0o600))
			require.NoError(t, os.Symlink("../Journal/A.md", filepath.Join(root, "Projects", "link.md")))
			require.NoError(t, os.Symlink("Journal", filepath.Join(root, "Linked")))

			// when
			file, err := openNote(root, tt.rel)

			// then
			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			case tt.wantFail:
				require.Error(t, err)
				require.NotErrorIs(t, err, os.ErrNotExist)
			default:
				require.NoError(t, err)
				defer file.Close()

				data, readErr := io.ReadAll(file)
				require.NoError(t, readErr)
				require.Equal(t, tt.want, string(data))
			}
		})
	}
}

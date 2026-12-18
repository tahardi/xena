package vm

import (
	"encoding/base64"
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"
)

const (
	defaultOwner       = "root:root"
	defaultPermissions = "0644"
)

var (
	errAppendFile      = errors.New("append entries cannot be replayed")
	errUnknownEncoding = errors.New("unknown encoding")
)

type writeFile struct {
	Path, Owner, Permissions string
	Content                  []byte
}

type writeFileEntry struct {
	Path        string `yaml:"path"`
	Owner       string `yaml:"owner"`
	Permissions string `yaml:"permissions"`
	Encoding    string `yaml:"encoding"`
	Content     string `yaml:"content"`
	Append      bool   `yaml:"append"`
}

func parseWriteFiles(userData []byte) ([]writeFile, error) {
	var doc struct {
		WriteFiles []writeFileEntry `yaml:"write_files"`
	}
	if err := yaml.Unmarshal(userData, &doc); err != nil {
		return nil, fmt.Errorf("parsing write_files: %w", err)
	}

	files := make([]writeFile, 0, len(doc.WriteFiles))
	for _, entry := range doc.WriteFiles {
		if entry.Append {
			return nil, fmt.Errorf("parsing write_files: %w: %s", errAppendFile, entry.Path)
		}

		content := []byte(entry.Content)
		switch entry.Encoding {
		case "":
		case "b64", "base64":
			decoded, err := base64.StdEncoding.DecodeString(entry.Content)
			if err != nil {
				return nil, fmt.Errorf("decoding %s: %w", entry.Path, err)
			}

			content = decoded
		default:
			return nil, fmt.Errorf("parsing write_files: %w: %s: %s", errUnknownEncoding, entry.Encoding, entry.Path)
		}

		file := writeFile{Path: entry.Path, Owner: entry.Owner, Permissions: entry.Permissions, Content: content}
		if file.Owner == "" {
			file.Owner = defaultOwner
		}

		if file.Permissions == "" {
			file.Permissions = defaultPermissions
		}

		files = append(files, file)
	}

	return files, nil
}

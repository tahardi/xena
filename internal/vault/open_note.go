package vault

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

var errNotRegular = errors.New("note is not a regular file")

func openNote(root, rel string) (*os.File, error) {
	dirFlags := syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open(root, dirFlags, 0)
	if err != nil {
		return nil, fmt.Errorf("opening vault root: %w", err)
	}

	segments := strings.Split(rel, "/")
	for i, segment := range segments {
		flags := dirFlags
		if i == len(segments)-1 {
			flags = syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC | syscall.O_NONBLOCK
		}

		next, err := syscall.Openat(fd, segment, flags, 0)
		syscall.Close(fd)
		if err != nil {
			return nil, fmt.Errorf("opening note: %w", err)
		}
		fd = next
	}

	file := os.NewFile(uintptr(fd), rel)
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("checking note: %w", err)
	}

	if !info.Mode().IsRegular() {
		file.Close()
		return nil, errNotRegular
	}
	return file, nil
}

func readNote(root, rel string) ([]byte, error) {
	file, err := openNote(root, rel)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("reading note: %w", err)
	}
	return data, nil
}

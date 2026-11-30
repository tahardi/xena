package main

import "io"

type escapeWriter struct {
	w io.Writer
}

func (e escapeWriter) Write(p []byte) (int, error) {
	if _, err := e.w.Write(escapeControl(p)); err != nil {
		return 0, err
	}

	return len(p), nil
}

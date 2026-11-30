package main

import (
	"strconv"
	"strings"
	"unicode"
)

type escapedError struct {
	err error
}

func (e escapedError) Error() string {
	var b strings.Builder
	for _, r := range e.err.Error() {
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}

		quoted := strconv.QuoteRune(r)
		b.WriteString(quoted[1 : len(quoted)-1])
	}

	return b.String()
}

func (e escapedError) Unwrap() error {
	return e.err
}

package vm

import "regexp"

var terminalEscape = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|[ -/]*[0-~])`)

func plainText(s string) string {
	return terminalEscape.ReplaceAllString(s, "")
}

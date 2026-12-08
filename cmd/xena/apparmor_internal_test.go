package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/apparmortest"
	"github.com/tahardi/xena/internal/display"
)

const profilePath = "../../deploy/apparmor/xena-display"

func TestDisplayProfile(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T, lines []string)
	}{
		{
			name: "happy path - attaches to the pinned viewer binary",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				attach := "profile xena-display /usr/bin/xtigervncviewer flags=(attach_disconnected) {"
				require.Contains(t, lines, attach)
				require.Contains(t, attach, display.ViewerPath())
			},
		},
		{
			name: "happy path - writes only the forwarded socket, dev null, and its own terminal",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var writes []string
				for _, rule := range apparmortest.FileRules(lines) {
					if strings.ContainsAny(apparmortest.RulePerms(rule), "wakl") {
						writes = append(writes, rule)
					}
				}

				require.Equal(t, []string{
					"owner @{HOME}/.local/state/xena/display/vnc.sock rw,",
					"owner /dev/pts/[0-9]* rw,",
					"/dev/null rw,",
				}, writes)
			},
		},
		{
			name: "happy path - grants nothing in the home folder but the forwarded socket",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, rule := range apparmortest.FileRules(lines) {
					if !strings.Contains(rule, "@{HOME}") || strings.HasPrefix(rule, "deny") {
						continue
					}

					require.Equal(t, "owner @{HOME}/.local/state/xena/display/vnc.sock rw,", rule)
				}
			},
		},
		{
			name: "happy path - grants no rule over every home folder or the whole disk",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, rule := range apparmortest.FileRules(lines) {
					for field := range strings.FieldsSeq(rule) {
						for _, prefix := range []string{"/home", "@{HOMEDIRS}", "/**", "/{"} {
							require.False(
								t,
								strings.HasPrefix(field, prefix),
								"rule reaches every home folder or the whole disk: %s",
								rule,
							)
						}
					}
				}
			},
		},
		{
			name: "happy path - refuses the viewer's own config files",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "deny owner @{HOME}/.vnc/{,**} rwkl,")
				require.Contains(t, lines, "deny owner @{HOME}/.config/tigervnc/{,**} rwkl,")
				require.Contains(t, lines, "deny owner @{HOME}/.local/{share,state}/tigervnc/{,**} rwkl,")
			},
		},
		{
			name: "happy path - uses only unix sockets",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				var networks []string
				for _, line := range lines {
					if strings.HasPrefix(line, "network") {
						networks = append(networks, line)
					}
				}

				require.Equal(t, []string{"network unix stream,"}, networks)
			},
		},
		{
			name: "happy path - runs no child outside the profile",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, rule := range apparmortest.FileRules(lines) {
					require.NotRegexp(t, `[uUpPcC]i?x`, apparmortest.RulePerms(rule), "child escapes the profile: %s", rule)
				}
			},
		},
		{
			name: "happy path - grants no capabilities",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, line := range lines {
					require.False(t, strings.HasPrefix(line, "capability"), "capability rule: %s", line)
				}
			},
		},
		{
			name: "happy path - leaves out the consoles and desktop abstractions",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				for _, include := range []string{
					"include <abstractions/consoles>",
					"include <abstractions/gnome>",
					"include <abstractions/gtk>",
					"include <abstractions/wayland>",
					"include <abstractions/freedesktop.org>",
				} {
					require.NotContains(t, lines, include)
				}
			},
		},
		{
			name: "happy path - maps the cuda opencl library the video decoder links",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/usr/local/cuda-[0-9]*/targets/x86_64-linux/lib/*.so* mr,")
			},
		},
		{
			name: "happy path - refuses the font cache in the home folder",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "deny owner @{HOME}/.cache/fontconfig/{,**} rwkl,")
			},
		},
		{
			name: "happy path - refuses font folders in the home folder",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "deny owner @{HOME}/.fonts/{,**} rwkl,")
				require.Contains(t, lines, "deny owner @{HOME}/.local/share/fonts/{,**} rwkl,")
			},
		},
		{
			name: "happy path - reads the poppler character maps the system font folder links to",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/usr/share/poppler/cMap/{,**} r,")
			},
		},
		{
			name: "happy path - reads the shared fontconfig settings the font config links to",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/usr/share/fontconfig/conf.avail/{,**} r,")
			},
		},
		{
			name: "happy path - reads system icons and cursor themes",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "/usr/share/icons/{,**} r,")
				require.Contains(t, lines, "/usr/share/pixmaps/{,**} r,")
			},
		},
		{
			name: "happy path - refuses cursor themes in the home folder",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "deny owner @{HOME}/.icons/{,**} rwkl,")
				require.Contains(t, lines, "deny owner @{HOME}/.local/share/icons/{,**} rwkl,")
			},
		},
		{
			name: "happy path - reads the numa node list for its decoder threads",
			check: func(t *testing.T, lines []string) {
				t.Helper()

				require.Contains(t, lines, "@{sys}/devices/system/node/ r,")
			},
		},
		{
			name: "happy path - compiles",
			check: func(t *testing.T, _ []string) {
				t.Helper()

				apparmortest.RequireCompiles(t, profilePath)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			lines := apparmortest.ReadLines(t, profilePath)

			// when
			check := tt.check

			// then
			check(t, lines)
		})
	}
}

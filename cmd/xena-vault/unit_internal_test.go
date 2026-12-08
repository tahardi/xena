package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVaultUnit(t *testing.T) {
	// given
	unit, err := os.ReadFile("../../deploy/systemd/xena-vault.service")
	require.NoError(t, err)

	wantLines := []string{
		"Description=Xena vault gateway",
		"ExecStart=/usr/local/bin/xena-vault",
		"Restart=on-failure",
		"UMask=0027",
		"Environment=HF_HUB_OFFLINE=1",
		"Environment=PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin",
		"Environment=TMPDIR=%C/xena/vault",
		"Environment=PYTHONDONTWRITEBYTECODE=1",
		"CacheDirectory=xena/vault",
		"NoNewPrivileges=yes",
		"KeyringMode=private",
		"LockPersonality=yes",
		"RestrictRealtime=yes",
		"RestrictSUIDSGID=yes",
		"RestrictNamespaces=yes",
		"SystemCallArchitectures=native",
		"SystemCallFilter=@system-service",
		"SystemCallFilter=~@privileged @resources",
		"SystemCallFilter=sched_setaffinity mbind",
		"SystemCallErrorNumber=EPERM",
		"RestrictAddressFamilies=AF_UNIX",
		"WantedBy=default.target",
	}
	namespacePrefixes := []string{
		"ProtectSystem=",
		"ProtectHome=",
		"PrivateTmp=",
		"PrivateDevices=",
		"PrivateUsers=",
		"ProtectClock=",
		"ProtectHostname=",
		"ProtectKernelTunables=",
		"ProtectKernelModules=",
		"ProtectKernelLogs=",
		"ProtectControlGroups=",
		"CapabilityBoundingSet=",
		"AmbientCapabilities=",
	}
	writeExecPrefixes := []string{
		"MemoryDenyWriteExecute=",
	}

	// when
	lines := strings.Split(string(unit), "\n")

	var namespaced []string
	var writeExec []string
	for _, line := range lines {
		for _, prefix := range namespacePrefixes {
			if strings.HasPrefix(line, prefix) {
				namespaced = append(namespaced, line)
			}
		}

		for _, prefix := range writeExecPrefixes {
			if strings.HasPrefix(line, prefix) {
				writeExec = append(writeExec, line)
			}
		}
	}

	// then
	for _, want := range wantLines {
		require.Contains(t, lines, want)
	}

	for _, line := range lines {
		require.False(t, strings.HasPrefix(line, "User="), "user services run as the desktop user")
	}

	require.IsIncreasing(
		t,
		[]int{
			slices.Index(lines, "SystemCallFilter=@system-service"),
			slices.Index(lines, "SystemCallFilter=~@privileged @resources"),
			slices.Index(lines, "SystemCallFilter=sched_setaffinity mbind"),
		},
		"systemd applies filter lines in order, so the allow list comes first, then the removal, then the add-back",
	)

	require.Empty(t, namespaced, "user units cannot use namespace sandboxing on hosts that restrict user namespaces")
	require.Empty(
		t,
		writeExec,
		"the interpreter has no stack program header, so every thread stack is mapped write and execute",
	)
}

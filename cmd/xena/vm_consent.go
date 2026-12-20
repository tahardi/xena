package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

var errDeclined = errors.New("declining the vm command")

var consentLines = map[string][]string{
	"build": {
		"use admin access to create the vm and its encrypted disk",
		"touch your YubiKey once, right away, to read the Jira bot token, and keep it in memory until the build ends",
		"keep the new disk key in memory too, so unlocking the new disk needs no touch",
		"ask the GitHub token service to push a token, which asks for a touch when its key is locked or it restarts",
		"open an SSH session to the vm only for the Claude login, which asks for a touch",
		"copy the desktop's Maple config into the vm, with the Maple VM config's keys on top and no remote section",
		"clone the configured repos and the desktop Maple projects' repos into the vm",
	},
	"rebuild": {
		"use admin access to stop and destroy the vm, its disk, and all its snapshots",
		"use admin access to create a new vm and its encrypted disk",
		"touch your YubiKey once, right away, to read the Jira bot token, and keep it in memory until the rebuild ends",
		"keep the new disk key in memory too, so unlocking the new disk needs no touch",
		"ask the GitHub token service to push a token, which asks for a touch when its key is locked or it restarts",
		"open an SSH session to the vm only for the Claude login, which asks for a touch",
		"copy the desktop's Maple config into the vm, with the Maple VM config's keys on top and no remote section",
		"clone the configured repos and the desktop Maple projects' repos into the vm",
	},
	"provision": {
		"use admin access to check the vm is running",
		"touch your YubiKey to read the Jira bot token",
		"ask the GitHub token service to push a token, which asks for a touch when its key is locked or it restarts",
		"open an SSH session to the vm only for the Claude login, which asks for a touch",
		"copy the desktop's Maple config into the vm, with the Maple VM config's keys on top and no remote section",
		"clone the configured repos and the desktop Maple projects' repos into the vm",
	},
	"start": {
		"use admin access to start the vm",
		"touch your YubiKey to unlock the vm disk with a secret from the store",
	},
	"up": {
		"use admin access to start the vm if it is off, resume it if it is paused, " +
			"and nothing at all if it is already running",
		"touch your YubiKey to unlock the vm disk, only when the vm has to start",
		"copy the desktop's Maple config into the vm, with the Maple VM config's keys on top and no remote section",
		"clone the desktop Maple projects' repos the vm does not have yet",
	},
	"stop": {
		"use admin access to shut the vm down, forcing it off after five minutes",
	},
	"destroy": {
		"use admin access to remove the vm, its disk, all its snapshots, and its pinned host key",
	},
	"snapshot": {
		"use admin access to check the vm is off, then take a disk snapshot",
		"touch your YubiKey to unlock the vm disk with a secret from the store",
	},
	"restore": {
		"use admin access to check the vm is off, then revert its disk to a snapshot",
		"touch your YubiKey to unlock the vm disk with a secret from the store",
		"restart the GitHub token service, which asks for a touch",
	},
	"scratch build": {
		"use admin access to replace the scratch vm and its unencrypted disk, leaving the work vm alone",
	},
	"scratch destroy": {
		"use admin access to remove the scratch vm, its disk, and its pinned host key",
	},
	"update": {
		"use admin access to write this checkout's vm setup files through the guest agent",
		"reload the vm services that read those files",
		"copy the desktop's Maple config into the vm over the automation key and clone missing project repos, " +
			"when the vm is running",
	},
	"instructions": {
		"use admin access to swap the vm's Claude instructions and skills through the guest agent",
	},
}

func consent(out io.Writer, in io.Reader, sub string, yes bool) error {
	lines, ok := consentLines[sub]
	if !ok {
		return nil
	}

	_, _ = fmt.Fprintf(out, "xena vm %s will:\n", sub)
	for _, line := range lines {
		_, _ = fmt.Fprintf(out, "- %s\n", line)
	}

	if yes {
		return nil
	}

	_, _ = fmt.Fprint(out, "type y to continue: ")

	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("reading your answer: %w", err)
	}

	if strings.TrimSpace(answer) != "y" {
		return errDeclined
	}

	return nil
}

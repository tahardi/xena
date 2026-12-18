package vm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	guestReadSize        = 4096
	guestTailSize        = 8192
	guestWriteSize       = 48 << 10
	guestExecAttempts    = 360
	guestExecQuickChecks = 10
	guestExecQuickEvery  = 100 * time.Millisecond
	tailLines            = 40
	followSize           = 65536
)

var (
	errGuestExecFailed      = errors.New("command failed in vm")
	errGuestCommandDisabled = errors.New("guest agent command is disabled")
	errGuestExecRunning     = errors.New("command still running in vm")

	guestUpdateCommands = []string{
		"guest-file-open",
		"guest-file-write",
		"guest-file-close",
		"guest-exec",
		"guest-exec-status",
	}
)

type agentCommand struct {
	Execute   string `json:"execute"`
	Arguments any    `json:"arguments,omitempty"`
}

type agentReply struct {
	Return any `json:"return"`
}

type fileOpenArgs struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

type fileHandleArgs struct {
	Handle int `json:"handle"`
	Count  int `json:"count,omitempty"`
}

type fileChunk struct {
	// The guest agent protocol names this field buf-b64.
	BufB64 string `json:"buf-b64"` //nolint:tagliatelle
}

type fileWriteArgs struct {
	Handle int `json:"handle"`
	// The guest agent protocol names this field buf-b64.
	BufB64 string `json:"buf-b64"` //nolint:tagliatelle
}

type execArgs struct {
	Path string   `json:"path"`
	Arg  []string `json:"arg,omitempty"`
	Env  []string `json:"env,omitempty"`
	// The guest agent protocol names this field capture-output.
	CaptureOutput bool `json:"capture-output"` //nolint:tagliatelle
}

type execPID struct {
	PID int `json:"pid"`
}

type execState struct {
	Exited   bool `json:"exited"`
	ExitCode int  `json:"exitcode"`
	// The guest agent protocol names these fields out-data and err-data.
	OutData string `json:"out-data"` //nolint:tagliatelle
	ErrData string `json:"err-data"` //nolint:tagliatelle
}

type guestCommand struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type agentInfo struct {
	// The guest agent protocol names this field supported_commands.
	Commands []guestCommand `json:"supported_commands"` //nolint:tagliatelle
}

type fileSeekArgs struct {
	Handle int    `json:"handle"`
	Offset int    `json:"offset"`
	Whence string `json:"whence"`
}

func (m *Machine) readGuestFile(ctx context.Context, path string) ([]byte, error) {
	handle, err := m.openGuestFile(ctx, path)
	if err != nil {
		return nil, err
	}

	var chunk fileChunk
	err = m.agent(ctx, "guest-file-read", fileHandleArgs{Handle: handle, Count: guestReadSize}, &chunk)
	closeErr := m.closeGuestFile(ctx, handle)
	if err != nil {
		return nil, err
	}

	data, err := base64.StdEncoding.DecodeString(chunk.BufB64)
	if err != nil {
		return nil, err
	}

	return data, closeErr
}

func (m *Machine) openGuestFile(ctx context.Context, path string) (int, error) {
	return m.openGuestFileMode(ctx, path, "r")
}

func (m *Machine) openGuestFileMode(ctx context.Context, path, mode string) (int, error) {
	var handle int
	err := m.agent(ctx, "guest-file-open", fileOpenArgs{Path: path, Mode: mode}, &handle)

	return handle, err
}

func (m *Machine) writeGuestFile(ctx context.Context, path string, data []byte) error {
	handle, err := m.openGuestFileMode(ctx, path, "w")
	if err != nil {
		return fmt.Errorf("opening %s in vm: %w", path, err)
	}

	for start := 0; start < len(data) && err == nil; start += guestWriteSize {
		chunk := data[start:min(start+guestWriteSize, len(data))]
		args := fileWriteArgs{Handle: handle, BufB64: base64.StdEncoding.EncodeToString(chunk)}
		err = m.agent(ctx, "guest-file-write", args, nil)
	}

	closeErr := m.closeGuestFile(ctx, handle)
	if err = errors.Join(err, closeErr); err != nil {
		return fmt.Errorf("writing %s in vm: %w", path, err)
	}

	return nil
}

const npmLogMarker = "A complete log of this run can be found in"

func (m *Machine) guestExec(ctx context.Context, env []string, path string, args ...string) error {
	var started execPID
	err := m.agent(ctx, "guest-exec", execArgs{Path: path, Arg: args, Env: env, CaptureOutput: true}, &started)
	if err != nil {
		return fmt.Errorf("running %s in vm: %w", path, err)
	}

	status, err := m.waitExec(ctx, path, started)
	if err != nil {
		return fmt.Errorf("running %s in vm: %w", path, err)
	}

	if status.ExitCode != 0 {
		return fmt.Errorf(
			"running %s in vm: %w: exit %d: %s",
			path,
			errGuestExecFailed,
			status.ExitCode,
			failureLine(decodeOutput(status)),
		)
	}

	return nil
}

func failureLine(output []byte) string {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) < 2 || !strings.Contains(lines[len(lines)-1], npmLogMarker) {
		return lastLine(output)
	}

	var npm []string
	for _, line := range lines[:len(lines)-1] {
		if strings.HasPrefix(line, "npm error") {
			npm = append(npm, strings.TrimSpace(line))
		}
	}

	joined := strings.Join(npm, "; ")

	return joined[:min(len(joined), stderrLimit)]
}

func decodeOutput(status execState) []byte {
	for _, data := range []string{status.ErrData, status.OutData} {
		decoded, err := base64.StdEncoding.DecodeString(data)
		if err == nil && strings.TrimSpace(string(decoded)) != "" {
			return decoded
		}
	}

	return nil
}

func (m *Machine) waitExec(ctx context.Context, path string, started execPID) (execState, error) {
	var status execState
	check := func() error {
		status = execState{}
		if err := m.agent(ctx, "guest-exec-status", started, &status); err != nil {
			return err
		}

		if !status.Exited {
			return errGuestExecRunning
		}

		return nil
	}

	for range guestExecQuickChecks {
		if check() == nil {
			return status, nil
		}

		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(min(m.pollEvery, guestExecQuickEvery)):
		}
	}

	err := m.poll(ctx, path+" in vm", guestExecAttempts, check, nil)

	return status, err
}

func (m *Machine) checkGuestAgent(ctx context.Context) error {
	var info agentInfo
	if err := m.agent(ctx, "guest-info", nil, &info); err != nil {
		return fmt.Errorf("checking guest agent: %w", err)
	}

	for _, name := range guestUpdateCommands {
		enabled := slices.ContainsFunc(info.Commands, func(c guestCommand) bool {
			return c.Name == name && c.Enabled
		})
		if !enabled {
			return fmt.Errorf("checking guest agent: %w: %s", errGuestCommandDisabled, name)
		}
	}

	return nil
}

func (m *Machine) closeGuestFile(ctx context.Context, handle int) error {
	return m.agent(ctx, "guest-file-close", fileHandleArgs{Handle: handle}, nil)
}

func (m *Machine) agent(ctx context.Context, execute string, args, result any) error {
	payload, err := json.Marshal(agentCommand{Execute: execute, Arguments: args})
	if err != nil {
		return err
	}

	out, err := m.virt.AgentCommand(ctx, m.config.Name, string(payload))
	if err != nil {
		return err
	}

	return json.Unmarshal([]byte(out), &agentReply{Return: result})
}

func (m *Machine) guestFileTail(ctx context.Context, path string) ([]string, error) {
	handle, err := m.openGuestFile(ctx, path)
	if err != nil {
		return nil, err
	}

	_ = m.agent(ctx, "guest-file-seek", fileSeekArgs{Handle: handle, Offset: -guestTailSize, Whence: "end"}, nil)

	var chunk fileChunk
	err = m.agent(ctx, "guest-file-read", fileHandleArgs{Handle: handle, Count: guestTailSize}, &chunk)
	closeErr := m.closeGuestFile(ctx, handle)
	if err != nil {
		return nil, err
	}

	data, err := base64.StdEncoding.DecodeString(chunk.BufB64)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")

	return lines[max(0, len(lines)-tailLines):], closeErr
}

func (m *Machine) CloudInitLog(ctx context.Context) ([]string, error) {
	lines, err := m.guestFileTail(ctx, cloudOutput)
	if err != nil {
		return nil, fmt.Errorf("reading first-boot log: %w", err)
	}

	return lines, nil
}

func (m *Machine) followCloudInit(ctx context.Context, offset int) int {
	handle, err := m.openGuestFile(ctx, cloudOutput)
	if err != nil {
		return offset
	}

	var chunk fileChunk
	err = m.agent(ctx, "guest-file-seek", fileSeekArgs{Handle: handle, Offset: offset, Whence: "set"}, nil)
	if err == nil {
		err = m.agent(ctx, "guest-file-read", fileHandleArgs{Handle: handle, Count: followSize}, &chunk)
	}

	_ = m.closeGuestFile(ctx, handle)
	if err != nil {
		return offset
	}

	data, err := base64.StdEncoding.DecodeString(chunk.BufB64)
	if err != nil {
		return offset
	}

	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return offset
	}

	for line := range strings.Lines(string(data[:end+1])) {
		m.logger.Info("cloud-init", "line", plainText(strings.TrimRight(line, "\r\n")))
	}

	return offset + end + 1
}

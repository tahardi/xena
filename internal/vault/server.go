package vault

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/tahardi/xena/internal/logs"
)

const (
	MaxMessage = 64 * 1024
	MaxNote    = 1024 * 1024
	MaxConns   = 16

	initialBuffer = 4096

	maxQueryBytes   = 512
	maxBodyBytes    = 32 * 1024
	maxLogPathBytes = 256
	maxLogToolBytes = 64
	defaultLimit    = 10
	maxLimit        = 20
	overFetch       = 5
	maxFetch        = 100
	defaultProtocol = "2025-06-18"

	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeRateLimited    = -32000
)

var (
	supportedProtocols = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}
	errPathMismatch    = errors.New("path mismatch")
	errPeerUID         = errors.New("peer uid differs")
)

type recordWriter interface {
	Write(record logs.Record) error
}

type Server struct {
	Policy    *Policy
	Notes     Notes
	Recall    *Recall
	Log       recordWriter
	Limit     *Bucket
	LogLimit  *Bucket
	Now       func() time.Time
	Version   string
	Logger    *slog.Logger
	Snapshots string
	Budget    Budget

	writeMu sync.Mutex
}

func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()

	slots := make(chan struct{}, MaxConns)

	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			return nil
		}

		if err != nil {
			return fmt.Errorf("accepting connection: %w", err)
		}

		if unixConn, ok := conn.(*net.UnixConn); ok {
			if err := checkPeer(unixConn); err != nil {
				s.Logger.Warn("refusing connection", "error", err)
				conn.Close()
				continue
			}
		}

		select {
		case slots <- struct{}{}:
		default:
			s.logFlood("", "", logs.DecisionRefuseConns)
			conn.Close()
			continue
		}

		go func() {
			defer func() { <-slots }()

			s.Handle(ctx, conn)
		}()
	}
}

func (s *Server) Handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, initialBuffer), MaxMessage+1)

	for scanner.Scan() {
		reply := s.dispatch(ctx, scanner.Bytes())
		if reply != nil && s.reply(conn, *reply) != nil {
			return
		}
	}

	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		s.logFlood("", "", logs.DecisionRefuseSize)
		_ = s.reply(conn, errorReply(nil, codeInvalidRequest, "message too large"))
	}
}

func (s *Server) dispatch(ctx context.Context, line []byte) *response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		reply := errorReply(nil, codeParse, "parse error")
		return &reply
	}

	if len(req.ID) == 0 {
		return nil
	}

	var reply response
	switch {
	case req.Method == "tools/call":
		reply = resultReply(req.ID, s.callTool(ctx, req.Params))
	case !s.Limit.Allow():
		s.logFlood("", "", logs.DecisionRefuseRate)
		reply = errorReply(req.ID, codeRateLimited, "rate limited")
	case req.Method == "initialize":
		reply = resultReply(req.ID, s.initialize(req.Params))
	case req.Method == "ping":
		reply = resultReply(req.ID, map[string]any{})
	case req.Method == "tools/list":
		reply = resultReply(req.ID, map[string]any{"tools": toolList})
	default:
		reply = errorReply(req.ID, codeMethodNotFound, "method not found")
	}
	return &reply
}

func (s *Server) initialize(params json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)

	version := defaultProtocol
	if slices.Contains(supportedProtocols, p.ProtocolVersion) {
		version = p.ProtocolVersion
	}

	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "xena-vault", "version": s.Version},
	}
}

func (s *Server) callTool(ctx context.Context, params json.RawMessage) toolResult {
	var call toolCall
	callErr := json.Unmarshal(params, &call)

	if len(call.Arguments) == 0 {
		call.Arguments = json.RawMessage("{}")
	}

	var target struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(call.Arguments, &target)

	if !s.Limit.Allow() {
		s.logFlood(call.Name, target.Path, logs.DecisionRefuseRate)
		return textResult("refused: "+logs.DecisionRefuseRate, true)
	}

	if callErr != nil {
		return s.refuse("", "", logs.DecisionRefuseScope)
	}

	switch call.Name {
	case logs.ToolSearch:
		return s.search(ctx, call.Arguments)
	case logs.ToolGetNote:
		return s.getNote(ctx, call.Arguments)
	case logs.ToolWriteNote:
		return s.writeNote(ctx, call.Arguments)
	case logs.ToolRecall:
		return s.recall(ctx, call.Arguments)
	case logs.ToolRecallReset:
		return s.recallReset(call.Arguments)
	default:
		return s.refuse(call.Name, "", logs.DecisionRefuseScope)
	}
}

func (s *Server) search(ctx context.Context, raw json.RawMessage) toolResult {
	var args struct {
		Query *string `json:"query"`
		Limit *int    `json:"limit"`
	}
	if json.Unmarshal(raw, &args) != nil || args.Query == nil || len(*args.Query) > maxQueryBytes {
		return s.refuse(logs.ToolSearch, "", logs.DecisionRefuseScope)
	}

	limit := defaultLimit
	if args.Limit != nil {
		limit = *args.Limit
	}

	if limit < 1 || limit > maxLimit {
		return s.refuse(logs.ToolSearch, "", logs.DecisionRefuseScope)
	}

	s.log(logs.ToolSearch, "", logs.DecisionAllow)

	results, err := s.Notes.Search(ctx, *args.Query, min(limit*overFetch, maxFetch))
	if err != nil {
		s.Logger.Warn("searching notes", "error", err)
		return textResult("anchorhold failed", true)
	}

	kept := FilterResults(s.Policy, results, func(r SearchResult) string { return r.Path })
	return jsonResult(kept[:min(limit, len(kept))])
}

func (s *Server) getNote(ctx context.Context, raw json.RawMessage) toolResult {
	var args struct {
		Path *string `json:"path"`
		Raw  bool    `json:"raw"`
	}
	if json.Unmarshal(raw, &args) != nil || args.Path == nil {
		return s.refuse(logs.ToolGetNote, "", logs.DecisionRefuseScope)
	}

	rel := *args.Path
	if err := s.Policy.CheckRead(rel); err != nil {
		return s.refuse(logs.ToolGetNote, rel, decision(err))
	}

	if args.Raw {
		s.log(logs.ToolGetNote, rel, logs.DecisionAllow)
		return s.noteBody(rel)
	}

	note, err := s.Notes.Get(ctx, rel)
	if err == nil && note.Path != rel {
		return s.refuse(logs.ToolGetNote, rel, decision(errPathMismatch))
	}

	s.log(logs.ToolGetNote, rel, logs.DecisionAllow)

	switch {
	case errors.Is(err, ErrNoteNotFound):
		return textResult("note not found", true)
	case err != nil:
		s.Logger.Warn("getting note", "error", err)
		return textResult("anchorhold failed", true)
	default:
		return jsonResult(note)
	}
}

func (s *Server) noteBody(rel string) toolResult {
	file, err := openNote(s.Policy.Root(), rel)
	if errors.Is(err, os.ErrNotExist) {
		return textResult("note not found", true)
	}

	if err != nil {
		s.Logger.Warn("opening note body", "error", err)
		return textResult("reading note failed", true)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxBodyBytes+1))
	switch {
	case err != nil:
		s.Logger.Warn("reading note body", "error", err)
		return textResult("reading note failed", true)
	case len(data) > maxBodyBytes:
		return textResult("note is too large", true)
	}
	return jsonResult(map[string]string{"path": rel, "text": stripFrontmatter(string(data))})
}

func (s *Server) writeNote(ctx context.Context, raw json.RawMessage) toolResult {
	var args struct {
		Path    *string `json:"path"`
		Content *string `json:"content"`
		Mode    *string `json:"mode"`
	}
	if json.Unmarshal(raw, &args) != nil || args.Path == nil || args.Content == nil {
		return s.refuse(logs.ToolWriteNote, "", logs.DecisionRefuseScope)
	}

	rel := *args.Path
	mode := modeCreate
	if args.Mode != nil {
		mode = *args.Mode
	}

	if mode != modeCreate && mode != modeOverwrite && mode != modeAppend {
		return s.refuse(logs.ToolWriteNote, rel, logs.DecisionRefuseScope)
	}

	if err := s.Policy.CheckWrite(rel); err != nil {
		return s.refuse(logs.ToolWriteNote, rel, decision(err))
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	existing, err := readNote(s.Policy.Root(), rel)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		s.log(logs.ToolWriteNote, rel, logs.DecisionAllow)
		s.Logger.Warn("reading note for write", "error", err)
		return textResult("anchorhold failed", true)
	}

	content := *args.Content
	switch {
	case mode == modeAppend && missing:
		mode = modeCreate
	case mode == modeAppend:
		content = joinAppend(string(existing), content)
		mode = modeOverwrite
	}

	stamped := WithSource(content, string(existing), rel)
	if len(stamped) > MaxNote {
		return s.refuse(logs.ToolWriteNote, rel, logs.DecisionRefuseNoteSize)
	}

	if err := s.Budget.Charge(len(stamped), s.Now()); err != nil {
		s.Logger.Warn("charging the write budget", "path", rel, "error", err)
		return s.refuse(logs.ToolWriteNote, rel, logs.DecisionRefuseBudget)
	}

	s.log(logs.ToolWriteNote, rel, logs.DecisionAllow)

	if err := s.snapshot(rel); err != nil {
		s.Logger.Warn("snapshotting note", "path", rel, "error", err)
	}

	if err := s.Notes.Write(ctx, rel, stamped, mode); err != nil {
		s.Logger.Warn("writing note", "error", err)
		return textResult("anchorhold failed", true)
	}
	return textResult("written", false)
}

func (s *Server) recall(ctx context.Context, raw json.RawMessage) toolResult {
	var args struct {
		Prompt    *string `json:"prompt"`
		SessionID *string `json:"session_id"`
	}
	if json.Unmarshal(raw, &args) != nil || args.Prompt == nil || !validSession(args.SessionID) {
		return s.refuse(logs.ToolRecall, "", logs.DecisionRefuseScope)
	}

	s.log(logs.ToolRecall, "", logs.DecisionAllow)

	context, err := s.Recall.Find(ctx, *args.Prompt, *args.SessionID)
	if err != nil {
		s.Logger.Warn("recalling notes", "error", err)
		return textResult("{}", false)
	}

	if context == "" {
		return textResult("{}", false)
	}
	return jsonResult(map[string]any{
		"hookSpecificOutput": map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": context},
	})
}

func (s *Server) recallReset(raw json.RawMessage) toolResult {
	var args struct {
		SessionID *string `json:"session_id"`
	}
	if json.Unmarshal(raw, &args) != nil || !validSession(args.SessionID) {
		return s.refuse(logs.ToolRecallReset, "", logs.DecisionRefuseScope)
	}

	s.log(logs.ToolRecallReset, "", logs.DecisionAllow)
	s.Recall.Reset(*args.SessionID)
	return textResult("{}", false)
}

func validSession(id *string) bool {
	return id != nil && *id != "" && len(*id) <= maxSessionBytes
}

func (s *Server) refuse(tool, rel, decision string) toolResult {
	s.log(tool, rel, decision)
	return textResult("refused: "+decision, true)
}

func (s *Server) logFlood(tool, rel, decision string) {
	if s.LogLimit != nil && !s.LogLimit.Allow() {
		return
	}

	s.log(tool, rel, decision)
}

func (s *Server) log(tool, rel, decision string) {
	entry := logs.GatewayEntry{
		Time:     s.Now(),
		Tool:     clip(tool, maxLogToolBytes),
		Path:     clip(rel, maxLogPathBytes),
		Decision: decision,
	}
	if err := s.Log.Write(entry); err != nil {
		s.Logger.Error("writing gateway log", "error", err)
	}
}

func (s *Server) reply(conn net.Conn, reply response) error {
	line, err := json.Marshal(reply)
	if err != nil {
		return fmt.Errorf("encoding reply: %w", err)
	}

	if _, err := conn.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("writing reply: %w", err)
	}
	return nil
}

func decision(err error) string {
	switch {
	case err == nil:
		return logs.DecisionAllow
	case errors.Is(err, ErrTraversal):
		return logs.DecisionRefuseTraversal
	case errors.Is(err, ErrSymlink):
		return logs.DecisionRefuseSymlink
	case errors.Is(err, ErrAbsolute):
		return logs.DecisionRefuseAbsolute
	default:
		return logs.DecisionRefuseScope
	}
}

func checkPeer(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("reading peer: %w", err)
	}

	var cred *syscall.Ucred
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil {
		return fmt.Errorf("reading peer: %w", err)
	}

	if credErr != nil {
		return fmt.Errorf("reading peer: %w", credErr)
	}

	if int(cred.Uid) != os.Getuid() {
		return errPeerUID
	}
	return nil
}

func joinAppend(existing, addition string) string {
	if existing == "" || strings.HasSuffix(existing, "\n") {
		return existing + addition
	}
	return existing + "\n" + addition
}

func clip(s string, limit int) string {
	if !utf8.ValidString(s) {
		return "<invalid>"
	}

	if len(s) <= limit {
		return s
	}

	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

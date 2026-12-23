package vault_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/tahardi/xena/internal/logs"
	"github.com/tahardi/xena/internal/vault"
)

const (
	budgetLimit = 1 << 20
	socketRate  = 100
	pingRequest = `{"jsonrpc":"2.0","id":1,"method":"ping","params":{}}` + "\n"
)

var (
	errUnexpectedRecord = errors.New("unexpected record")
	errAnchorhold       = errors.New("stderr with secrets")
)

type writeCall struct {
	rel     string
	content string
	mode    string
}

type fakeNotes struct {
	mu          sync.Mutex
	results     []vault.SearchResult
	semantic    []vault.SearchResult
	note        vault.Note
	searchErr   error
	getErr      error
	writeErr    error
	searchLimit int
	semanticErr error
	queries     []string
	gets        []string
	writes      []writeCall
}

func (f *fakeNotes) Search(_ context.Context, _ string, limit int) ([]vault.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.searchLimit = limit
	return f.results, f.searchErr
}

func (f *fakeNotes) Semantic(_ context.Context, query string, limit int) ([]vault.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.queries = append(f.queries, query)
	f.searchLimit = limit
	return f.semantic, f.semanticErr
}

func (f *fakeNotes) Get(_ context.Context, rel string) (vault.Note, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.gets = append(f.gets, rel)
	if f.getErr != nil {
		return vault.Note{}, f.getErr
	}

	note := f.note
	if note.Path == "" {
		note.Path = rel
	}
	return note, nil
}

func (f *fakeNotes) Write(_ context.Context, rel, content, mode string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.writes = append(f.writes, writeCall{rel: rel, content: content, mode: mode})
	return f.writeErr
}

type fakeLog struct {
	mu      sync.Mutex
	entries []logs.GatewayEntry
}

func (f *fakeLog) Write(record logs.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := record.(logs.GatewayEntry)
	if !ok {
		return errUnexpectedRecord
	}

	f.entries = append(f.entries, entry)
	return nil
}

func (f *fakeLog) decisions() []logs.GatewayEntry {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]logs.GatewayEntry, 0, len(f.entries))
	for _, e := range f.entries {
		out = append(out, logs.GatewayEntry{Tool: e.Tool, Path: e.Path, Decision: e.Decision})
	}
	return out
}

type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type toolReply struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

type harness struct {
	root      string
	snapshots string
	budget    string
	logged    *bytes.Buffer
	notes     *fakeNotes
	log       *fakeLog
	server    *vault.Server
	client    net.Conn
	reader    *bufio.Reader
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	root := t.TempDir()
	files := map[string]string{
		"Projects/A.md": "---\ntitle: a\n---\nold",
		"Projects/C.md": "old\n",
		"Learning/Security/xss.md": "---\nclass: xss\ncomfortable: true\ngrades:\n  - score: 3\n---\n" +
			marker + "\nold",
		"Journal/x.md": "private",
	}
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o600))
	}

	require.NoError(t, os.Symlink("../Journal/x.md", filepath.Join(root, "Projects", "link.md")))

	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	h := &harness{
		root:      root,
		snapshots: t.TempDir(),
		budget:    filepath.Join(t.TempDir(), "vault-budget.json"),
		logged:    &bytes.Buffer{},
		notes:     &fakeNotes{},
		log:       &fakeLog{},
	}
	policy := vault.NewPolicy(root)
	server := &vault.Server{
		Policy:    policy,
		Notes:     h.notes,
		Recall:    vault.NewRecall(h.notes, policy, "tech", vault.RecallSettings{Enabled: true, MinSimilarity: 0.5}),
		Log:       h.log,
		Limit:     vault.NewBucket(10, 10, clock),
		LogLimit:  vault.NewBucket(10, 10, clock),
		Now:       clock,
		Version:   "v-test",
		Logger:    slog.New(slog.NewTextHandler(h.logged, nil)),
		Snapshots: h.snapshots,
		Budget:    vault.Budget{Path: h.budget, Limit: budgetLimit},
	}

	serverConn, client := net.Pipe()
	t.Cleanup(func() { client.Close() })
	go server.Handle(t.Context(), serverConn)

	h.server = server

	h.client = client
	h.reader = bufio.NewReader(client)
	return h
}

func (h *harness) send(t *testing.T, line string) {
	t.Helper()

	_, err := h.client.Write([]byte(line + "\n"))
	require.NoError(t, err)
}

func (h *harness) read(t *testing.T) rpcReply {
	t.Helper()

	line, err := h.reader.ReadBytes('\n')
	require.NoError(t, err)

	var reply rpcReply
	require.NoError(t, json.Unmarshal(line, &reply))
	return reply
}

func (h *harness) call(t *testing.T, id int, method string, params any) rpcReply {
	t.Helper()

	request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	require.NoError(t, err)

	h.send(t, string(request))
	return h.read(t)
}

func (h *harness) tool(t *testing.T, name string, args any) toolReply {
	t.Helper()

	reply := h.call(t, 1, "tools/call", map[string]any{"name": name, "arguments": args})
	require.Nil(t, reply.Error)

	var result toolReply
	require.NoError(t, json.Unmarshal(reply.Result, &result))
	require.Len(t, result.Content, 1)
	require.Equal(t, "text", result.Content[0].Type)
	return result
}

func stampedFor(name string) string {
	return "---\ntitle: 'xena-vm: " + name + "'\nsource: xena-vm\n---\n" + marker + "\n"
}

func clipped(path string) string {
	return path[:min(len(path), 256)]
}

func entry(tool, path, decision string) logs.GatewayEntry {
	return logs.GatewayEntry{Tool: tool, Path: path, Decision: decision}
}

func TestServer_Handle(t *testing.T) {
	t.Run("happy path - initialize", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		reply := h.call(t, 1, "initialize", map[string]any{"protocolVersion": "2025-06-18"})

		// then
		var result struct {
			ProtocolVersion string                     `json:"protocolVersion"`
			Capabilities    map[string]json.RawMessage `json:"capabilities"`
			ServerInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		}
		require.NoError(t, json.Unmarshal(reply.Result, &result))
		require.JSONEq(t, "1", string(reply.ID))
		require.Equal(t, "2025-06-18", result.ProtocolVersion)
		require.Equal(t, "xena-vault", result.ServerInfo.Name)
		require.Equal(t, "v-test", result.ServerInfo.Version)
		require.Contains(t, result.Capabilities, "tools")
		require.Empty(t, h.log.decisions())
	})

	t.Run("happy path - initialize unknown version", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		reply := h.call(t, 1, "initialize", map[string]any{"protocolVersion": "1999-01-01"})

		// then
		var result struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		require.NoError(t, json.Unmarshal(reply.Result, &result))
		require.Equal(t, "2025-06-18", result.ProtocolVersion)
	})

	t.Run("happy path - notification", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)

		// when
		reply := h.call(t, 7, "ping", map[string]any{})

		// then
		require.JSONEq(t, "7", string(reply.ID))
		require.Nil(t, reply.Error)
	})

	t.Run("happy path - tools list", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		reply := h.call(t, 1, "tools/list", map[string]any{})

		// then
		var result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Type string `json:"type"`
				} `json:"inputSchema"`
			} `json:"tools"`
		}
		require.NoError(t, json.Unmarshal(reply.Result, &result))
		require.Len(t, result.Tools, 5)

		names := make([]string, 0, len(result.Tools))
		for _, tool := range result.Tools {
			names = append(names, tool.Name)
			require.Equal(t, "object", tool.InputSchema.Type)
		}
		require.Equal(t, []string{"search", "get_note", "write_note", "recall", "recall_reset"}, names)
	})

	t.Run("happy path - search filters", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.results = []vault.SearchResult{
			{Path: "Projects/A.md", Snippet: "a"},
			{Path: "Journal/x.md", Snippet: "j"},
			{Path: "Projects/link.md", Snippet: "private"},
		}

		// when
		result := h.tool(t, "search", map[string]any{"query": "x", "limit": 10})

		// then
		var hits []vault.SearchResult
		require.False(t, result.IsError)
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &hits))
		require.Equal(t, []vault.SearchResult{h.notes.results[0], h.notes.results[1]}, hits)
		require.Equal(t, 50, h.notes.searchLimit)
		require.Equal(t, []logs.GatewayEntry{entry("search", "", "allow")}, h.log.decisions())
	})

	t.Run("happy path - search limit", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.results = []vault.SearchResult{{Path: "Projects/A.md"}, {Path: "Ideas.md"}}

		// when
		result := h.tool(t, "search", map[string]any{"query": "x", "limit": 1})

		// then
		var hits []vault.SearchResult
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &hits))
		require.Len(t, hits, 1)
		require.Equal(t, 5, h.notes.searchLimit)
	})

	t.Run("happy path - recall returns context", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.semantic = []vault.SearchResult{
			{Path: "Learning/Security/xss.md", Heading: "XSS", Snippet: "escape output", Similarity: new(0.9)},
		}

		// when
		result := h.tool(t, "recall", map[string]any{"prompt": "how do I stop xss", "session_id": "s1"})

		// then
		var reply struct {
			HookSpecificOutput struct {
				HookEventName     string `json:"hookEventName"`
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		require.False(t, result.IsError)
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &reply))
		require.Equal(t, "UserPromptSubmit", reply.HookSpecificOutput.HookEventName)
		require.Contains(
			t,
			reply.HookSpecificOutput.AdditionalContext,
			"[tech:Learning/Security/xss.md > XSS]\nescape output",
		)
		require.Equal(t, []string{"how do I stop xss"}, h.notes.queries)
		require.Equal(t, []logs.GatewayEntry{entry("recall", "", "allow")}, h.log.decisions())
	})

	t.Run("happy path - recall with nothing found", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		result := h.tool(t, "recall", map[string]any{"prompt": "how do I stop xss", "session_id": "s1"})

		// then
		require.False(t, result.IsError)
		require.Equal(t, "{}", result.Content[0].Text)
	})

	t.Run("happy path - recall failure adds nothing", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.semanticErr = errAnchorhold

		// when
		result := h.tool(t, "recall", map[string]any{"prompt": "how do I stop xss", "session_id": "s1"})

		// then
		require.False(t, result.IsError)
		require.Equal(t, "{}", result.Content[0].Text)
		require.Contains(t, h.logged.String(), "recalling notes")
	})

	t.Run("happy path - recall reset shows a section again", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.semantic = []vault.SearchResult{{Path: "Learning/Security/xss.md", Snippet: "s", Similarity: new(0.9)}}
		args := map[string]any{"prompt": "how do I stop xss", "session_id": "s1"}
		require.NotEqual(t, "{}", h.tool(t, "recall", args).Content[0].Text)
		require.Equal(t, "{}", h.tool(t, "recall", args).Content[0].Text)

		// when
		reset := h.tool(t, "recall_reset", map[string]any{"session_id": "s1"})

		// then
		require.False(t, reset.IsError)
		require.Equal(t, "{}", reset.Content[0].Text)
		require.NotEqual(t, "{}", h.tool(t, "recall", args).Content[0].Text)
	})

	t.Run("error - recall refused when rate limited", func(t *testing.T) {
		// given
		h := newHarness(t)
		for range 10 {
			require.False(t, h.tool(t, "recall_reset", map[string]any{"session_id": "s1"}).IsError)
		}

		// when
		result := h.tool(t, "recall", map[string]any{"prompt": "how do I stop xss", "session_id": "s1"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-rate", result.Content[0].Text)
		require.Empty(t, h.notes.queries)
	})

	t.Run("happy path - get", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.note = vault.Note{Path: "Projects/A.md", Title: "A", Sections: []vault.Section{{Text: "old"}}}

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})

		// then
		var note vault.Note
		require.False(t, result.IsError)
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &note))
		require.Equal(t, h.notes.note, note)
		require.Equal(t, []logs.GatewayEntry{entry("get_note", "Projects/A.md", "allow")}, h.log.decisions())
	})

	refusals := []struct {
		name     string
		path     string
		decision string
	}{
		{name: "error - get not markdown", path: "Projects/A.txt", decision: "refuse-scope"},
		{name: "error - get traversal", path: "Projects/../Journal/x.md", decision: "refuse-traversal"},
		{name: "error - get absolute", path: "/etc/passwd", decision: "refuse-absolute"},
		{name: "error - get symlink", path: "Projects/link.md", decision: "refuse-symlink"},
		{name: "error - get dot segment", path: "Projects/.hidden.md", decision: "refuse-scope"},
		{name: "error - get oversize path", path: "Projects/" + strings.Repeat("a", 1024) + ".md", decision: "refuse-scope"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t)

			// when
			result := h.tool(t, "get_note", map[string]any{"path": tt.path})

			// then
			require.True(t, result.IsError)
			require.Equal(t, "refused: "+tt.decision, result.Content[0].Text)
			require.Empty(t, h.notes.gets)
			require.Equal(t, []logs.GatewayEntry{entry("get_note", clipped(tt.path), tt.decision)}, h.log.decisions())
		})
	}

	for _, tt := range refusals {
		name := strings.Replace(tt.name, "error - get", "error - get raw", 1)
		t.Run(name, func(t *testing.T) {
			// given
			h := newHarness(t)

			// when
			result := h.tool(t, "get_note", map[string]any{"path": tt.path, "raw": true})

			// then
			require.True(t, result.IsError)
			require.Equal(t, "refused: "+tt.decision, result.Content[0].Text)
			require.Empty(t, h.notes.gets)
			require.Equal(t, []logs.GatewayEntry{entry("get_note", clipped(tt.path), tt.decision)}, h.log.decisions())
		})
	}

	lessonBody := "# Lesson\n\n\n## Answer\n\n```go\n---\nx := 1\n```\n\n  indented  \n"
	rawReads := []struct {
		name     string
		path     string
		file     string
		wantText string
	}{
		{
			name:     "happy path - get raw strips frontmatter",
			path:     "Learning/Security/command-injection.md",
			file:     "---\nclass: command-injection\ncomfortable: true\n---\n" + lessonBody,
			wantText: lessonBody,
		},
		{name: "happy path - get raw without frontmatter", path: "Projects/C.md", wantText: "old\n"},
		{
			name:     "happy path - get raw keeps odd line breaks",
			path:     "Projects/Odd.md",
			file:     "a\rb\u2028c\fd\n",
			wantText: "a\rb\u2028c\fd\n",
		},
		{
			name:     "happy path - get raw keeps odd line breaks after frontmatter",
			path:     "Projects/Odd.md",
			file:     "---\nkind: x\n---\na\rb\u2028c\r\nd",
			wantText: "a\rb\u2028c\r\nd",
		},
		{
			name:     "happy path - get raw crlf frontmatter",
			path:     "Projects/Crlf.md",
			file:     "---\r\nkind: x\r\n---\r\na\r\nb\r\n",
			wantText: "a\r\nb\r\n",
		},
		{
			name:     "happy path - get raw dots close frontmatter",
			path:     "Projects/Dots.md",
			file:     "---\nkind: x\n...\n# Plan\n---\n",
			wantText: "# Plan\n---\n",
		},
		{
			name:     "happy path - get raw unclosed frontmatter kept",
			path:     "Projects/Open.md",
			file:     "---\nkind: x\nbody",
			wantText: "---\nkind: x\nbody",
		},
		{
			name:     "happy path - get raw at size cap",
			path:     "Projects/Cap.md",
			file:     strings.Repeat("a", 32*1024),
			wantText: strings.Repeat("a", 32*1024),
		},
	}
	for _, tt := range rawReads {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t)
			if tt.file != "" {
				full := filepath.Join(h.root, filepath.FromSlash(tt.path))
				require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
				require.NoError(t, os.WriteFile(full, []byte(tt.file), 0o600))
			}

			// when
			result := h.tool(t, "get_note", map[string]any{"path": tt.path, "raw": true})

			// then
			var body struct {
				Path string `json:"path"`
				Text string `json:"text"`
			}
			require.False(t, result.IsError)
			require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &body))
			require.Equal(t, tt.path, body.Path)
			require.Equal(t, tt.wantText, body.Text)
			require.Empty(t, h.notes.gets)
			require.Equal(t, []logs.GatewayEntry{entry("get_note", tt.path, "allow")}, h.log.decisions())
		})
	}

	t.Run("happy path - get raw false uses the index", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.note = vault.Note{Path: "Projects/A.md", Title: "A", Sections: []vault.Section{{Text: "old"}}}

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md", "raw": false})

		// then
		var note vault.Note
		require.False(t, result.IsError)
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &note))
		require.Equal(t, h.notes.note, note)
		require.Equal(t, []string{"Projects/A.md"}, h.notes.gets)
	})

	t.Run("error - get raw too large", func(t *testing.T) {
		// given
		h := newHarness(t)
		big := strings.Repeat("a", 32*1024+1)
		require.NoError(t, os.WriteFile(filepath.Join(h.root, "Projects", "Big.md"), []byte(big), 0o600))

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/Big.md", "raw": true})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "note is too large", result.Content[0].Text)
		require.Equal(t, []logs.GatewayEntry{entry("get_note", "Projects/Big.md", "allow")}, h.log.decisions())
	})

	t.Run("error - get raw unreadable", func(t *testing.T) {
		// given
		h := newHarness(t)
		require.NoError(t, os.WriteFile(filepath.Join(h.root, "Projects", "Locked.md"), []byte("secret"), 0o000))

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/Locked.md", "raw": true})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "reading note failed", result.Content[0].Text)
		require.Empty(t, h.notes.gets)
		require.Equal(t, []logs.GatewayEntry{entry("get_note", "Projects/Locked.md", "allow")}, h.log.decisions())
	})

	t.Run("error - get raw not found", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/Missing.md", "raw": true})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "note not found", result.Content[0].Text)
		require.Equal(t, []logs.GatewayEntry{entry("get_note", "Projects/Missing.md", "allow")}, h.log.decisions())
	})

	t.Run("happy path - get raw then write keeps the note", func(t *testing.T) {
		// given
		h := newHarness(t)
		rel := "Projects/command-injection.md"
		fields := "class: command-injection\ncomfortable: true\ngrades:\n  - score: 3\n"
		full := filepath.Join(h.root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
		require.NoError(t, os.WriteFile(full, []byte("---\n"+fields+"---\n"+lessonBody), 0o600))

		read := h.tool(t, "get_note", map[string]any{"path": rel, "raw": true})
		var body struct {
			Text string `json:"text"`
		}
		require.NoError(t, json.Unmarshal([]byte(read.Content[0].Text), &body))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": rel, "content": body.Text, "mode": "overwrite"})

		// then
		want := "---\n" + fields + "title: 'xena-vm: command-injection'\nsource: xena-vm\n---\n" + marker + "\n" + lessonBody
		require.False(t, result.IsError)
		require.Equal(t, []writeCall{{rel: rel, content: want, mode: "overwrite"}}, h.notes.writes)
	})

	for _, tt := range refusals {
		name := strings.Replace(tt.name, "error - get", "error - write", 1)
		t.Run(name, func(t *testing.T) {
			// given
			h := newHarness(t)

			// when
			result := h.tool(t, "write_note", map[string]any{"path": tt.path, "content": "x", "mode": "overwrite"})

			// then
			require.True(t, result.IsError)
			require.Equal(t, "refused: "+tt.decision, result.Content[0].Text)
			require.Empty(t, h.notes.writes)
			require.Equal(t, []logs.GatewayEntry{entry("write_note", clipped(tt.path), tt.decision)}, h.log.decisions())
		})
	}

	t.Run("error - get suffix mismatch", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.note = vault.Note{Path: "Archive/Projects/A.md", Title: "secret"}

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-scope", result.Content[0].Text)
		require.Equal(t, []logs.GatewayEntry{entry("get_note", "Projects/A.md", "refuse-scope")}, h.log.decisions())
	})

	t.Run("error - get not found", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.getErr = vault.ErrNoteNotFound

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "note not found", result.Content[0].Text)
		require.Equal(t, []logs.GatewayEntry{entry("get_note", "Projects/A.md", "allow")}, h.log.decisions())
	})

	t.Run("error - get anchorhold failed", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.getErr = errAnchorhold

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "anchorhold failed", result.Content[0].Text)
	})

	t.Run("error - search anchorhold failed", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.searchErr = errAnchorhold

		// when
		result := h.tool(t, "search", map[string]any{"query": "x"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "anchorhold failed", result.Content[0].Text)
		require.Equal(t, []logs.GatewayEntry{entry("search", "", "allow")}, h.log.decisions())
	})

	t.Run("error - write anchorhold failed", func(t *testing.T) {
		// given
		h := newHarness(t)
		h.notes.writeErr = errAnchorhold

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/New.md", "content": "x"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "anchorhold failed", result.Content[0].Text)
		require.Equal(t, []logs.GatewayEntry{entry("write_note", "Projects/New.md", "allow")}, h.log.decisions())

		got, err := os.ReadFile(h.budget)
		require.NoError(t, err)

		want := `{"day":"2026-11-17","bytes":` + strconv.Itoa(len(h.notes.writes[0].content)) + `}`
		require.JSONEq(t, want, string(got))
	})

	t.Run("error - append to an unreadable note", func(t *testing.T) {
		// given
		h := newHarness(t)
		note := filepath.Join(h.root, "Projects", "A.md")
		require.NoError(t, os.Chmod(note, 0o000))
		t.Cleanup(func() { _ = os.Chmod(note, 0o600) })

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/A.md", "content": "x", "mode": "append"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "anchorhold failed", result.Content[0].Text)
		require.Empty(t, h.notes.writes)
		require.Equal(t, []logs.GatewayEntry{entry("write_note", "Projects/A.md", "allow")}, h.log.decisions())
		require.NoFileExists(t, h.budget)
	})

	searchLimits := []struct {
		name      string
		args      map[string]any
		wantFetch int
	}{
		{name: "happy path - search default limit", args: map[string]any{"query": "x"}, wantFetch: 50},
		{name: "happy path - search fetch cap", args: map[string]any{"query": "x", "limit": 20}, wantFetch: 100},
	}
	for _, tt := range searchLimits {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t)

			// when
			result := h.tool(t, "search", tt.args)

			// then
			require.False(t, result.IsError)
			require.Equal(t, tt.wantFetch, h.notes.searchLimit)
		})
	}

	writes := []struct {
		name string
		args map[string]any
		want writeCall
	}{
		{
			name: "happy path - write create",
			args: map[string]any{"path": "Projects/New.md", "content": "body"},
			want: writeCall{rel: "Projects/New.md", content: stampedFor("New") + "body", mode: "create"},
		},
		{
			name: "happy path - write overwrite",
			args: map[string]any{"path": "Projects/A.md", "content": "---\nsource: desktop\n---\nb", "mode": "overwrite"},
			want: writeCall{rel: "Projects/A.md", content: stampedFor("A") + "b", mode: "overwrite"},
		},
		{
			name: "happy path - write append",
			args: map[string]any{"path": "Projects/A.md", "content": "new", "mode": "append"},
			want: writeCall{
				rel:     "Projects/A.md",
				content: stampedFor("A") + "old\nnew",
				mode:    "overwrite",
			},
		},
		{
			name: "happy path - write append after newline",
			args: map[string]any{"path": "Projects/C.md", "content": "new", "mode": "append"},
			want: writeCall{rel: "Projects/C.md", content: stampedFor("C") + "old\nnew", mode: "overwrite"},
		},
		{
			name: "happy path - write append missing",
			args: map[string]any{"path": "Projects/B.md", "content": "new", "mode": "append"},
			want: writeCall{rel: "Projects/B.md", content: stampedFor("B") + "new", mode: "create"},
		},
	}
	for _, tt := range writes {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t)

			// when
			result := h.tool(t, "write_note", tt.args)

			// then
			require.False(t, result.IsError)
			require.Equal(t, "written", result.Content[0].Text)
			require.Equal(t, []writeCall{tt.want}, h.notes.writes)
			require.Equal(t, []logs.GatewayEntry{entry("write_note", tt.want.rel, "allow")}, h.log.decisions())
		})
	}

	t.Run("happy path - write snapshots the prior note", func(t *testing.T) {
		// given
		h := newHarness(t)
		session := "11111111-2222-3333-4444-555555555555"
		require.NoError(t, os.WriteFile(filepath.Join(h.snapshots, "session"), []byte(session+"\n"), 0o600))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/A.md", "content": "b", "mode": "overwrite"})

		// then
		require.False(t, result.IsError)
		require.Equal(t, "written", result.Content[0].Text)

		got, err := os.ReadFile(filepath.Join(h.snapshots, session, "Projects", "A.md"))
		require.NoError(t, err)
		require.Equal(t, "---\ntitle: a\n---\nold", string(got))
		require.Equal(t, []logs.GatewayEntry{entry("write_note", "Projects/A.md", "allow")}, h.log.decisions())
	})

	t.Run("happy path - write without a session keeps writing", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/A.md", "content": "b", "mode": "overwrite"})

		// then
		require.False(t, result.IsError)
		require.Equal(t, "written", result.Content[0].Text)
		require.Len(t, h.notes.writes, 1)

		entries, err := os.ReadDir(h.snapshots)
		require.NoError(t, err)
		require.Empty(t, entries)
	})

	t.Run("happy path - failed snapshot warns without content", func(t *testing.T) {
		// given
		h := newHarness(t)
		session := "11111111-2222-3333-4444-555555555555"
		require.NoError(t, os.WriteFile(filepath.Join(h.snapshots, "session"), []byte(session+"\n"), 0o600))
		require.NoError(t, os.MkdirAll(filepath.Join(h.snapshots, session), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(h.snapshots, session, "Projects"), nil, 0o600))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/A.md", "content": "fresh", "mode": "overwrite"})

		// then
		require.False(t, result.IsError)
		require.Len(t, h.notes.writes, 1)

		logged := h.logged.String()
		require.Contains(t, logged, "level=WARN")
		require.Contains(t, logged, `msg="snapshotting note"`)
		require.Contains(t, logged, "path=Projects/A.md")
		require.Contains(t, logged, "creating snapshot folder")
		require.NotContains(t, logged, "title: a")
		require.NotContains(t, logged, "fresh")
	})

	t.Run("error - refused write makes no snapshot", func(t *testing.T) {
		// given
		h := newHarness(t)
		session := "11111111-2222-3333-4444-555555555555"
		require.NoError(t, os.WriteFile(filepath.Join(h.snapshots, "session"), []byte(session+"\n"), 0o600))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Journal/x.md", "content": "b", "mode": "overwrite"})

		// then
		require.True(t, result.IsError)

		entries, err := os.ReadDir(h.snapshots)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.Equal(t, "session", entries[0].Name())
	})

	t.Run("happy path - write at the note cap", func(t *testing.T) {
		// given
		h := newHarness(t)
		n := vault.MaxNote - len(vault.WithSource("", "", "Projects/Big.md")) - len("\nx")
		big := filepath.Join(h.root, "Projects", "Big.md")
		require.NoError(t, os.WriteFile(big, []byte(strings.Repeat("a", n)), 0o600))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/Big.md", "content": "x", "mode": "append"})

		// then
		require.False(t, result.IsError)
		require.Equal(t, "written", result.Content[0].Text)
		require.Len(t, h.notes.writes, 1)
		require.Len(t, h.notes.writes[0].content, vault.MaxNote)
		require.Equal(t, []logs.GatewayEntry{entry("write_note", "Projects/Big.md", "allow")}, h.log.decisions())
	})

	t.Run("error - write over the note cap", func(t *testing.T) {
		// given
		h := newHarness(t)
		session := "11111111-2222-3333-4444-555555555555"
		require.NoError(t, os.WriteFile(filepath.Join(h.snapshots, "session"), []byte(session+"\n"), 0o600))

		n := vault.MaxNote - len(vault.WithSource("", "", "Projects/Big.md")) - len("\nx") + 1
		big := filepath.Join(h.root, "Projects", "Big.md")
		require.NoError(t, os.WriteFile(big, []byte(strings.Repeat("a", n)), 0o600))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/Big.md", "content": "x", "mode": "append"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-note-size", result.Content[0].Text)
		require.Empty(t, h.notes.writes)
		require.Equal(
			t,
			[]logs.GatewayEntry{entry("write_note", "Projects/Big.md", "refuse-note-size")},
			h.log.decisions(),
		)

		entries, err := os.ReadDir(h.snapshots)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.NoFileExists(t, h.budget)
	})

	t.Run("error - write over the daily budget", func(t *testing.T) {
		// given
		h := newHarness(t)
		session := "11111111-2222-3333-4444-555555555555"
		require.NoError(t, os.WriteFile(filepath.Join(h.snapshots, "session"), []byte(session+"\n"), 0o600))

		state := []byte(`{"day":"2026-11-17","bytes":` + strconv.Itoa(budgetLimit-1) + `}`)
		require.NoError(t, os.WriteFile(h.budget, state, 0o600))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/A.md", "content": "b", "mode": "overwrite"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-budget", result.Content[0].Text)
		require.Empty(t, h.notes.writes)
		require.Equal(t, []logs.GatewayEntry{entry("write_note", "Projects/A.md", "refuse-budget")}, h.log.decisions())

		entries, err := os.ReadDir(h.snapshots)
		require.NoError(t, err)
		require.Len(t, entries, 1)

		got, err := os.ReadFile(h.budget)
		require.NoError(t, err)
		require.Equal(t, state, got)
	})

	t.Run("happy path - the budget counts the stamped note", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/New.md", "content": "body"})

		// then
		require.False(t, result.IsError)
		require.Len(t, h.notes.writes, 1)

		got, err := os.ReadFile(h.budget)
		require.NoError(t, err)

		want := `{"day":"2026-11-17","bytes":` + strconv.Itoa(len(h.notes.writes[0].content)) + `}`
		require.JSONEq(t, want, string(got))
	})

	t.Run("happy path - a refused write charges nothing", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Journal/x.md", "content": "b", "mode": "overwrite"})

		// then
		require.True(t, result.IsError)
		require.NoFileExists(t, h.budget)
	})

	t.Run("error - write with an unusable budget file", func(t *testing.T) {
		// given
		h := newHarness(t)
		require.NoError(t, os.Mkdir(h.budget, 0o700))

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/A.md", "content": "secret", "mode": "overwrite"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-budget", result.Content[0].Text)
		require.Empty(t, h.notes.writes)
		require.Equal(t, []logs.GatewayEntry{entry("write_note", "Projects/A.md", "refuse-budget")}, h.log.decisions())

		logged := h.logged.String()
		require.Contains(t, logged, "level=WARN")
		require.Contains(t, logged, `msg="charging the write budget"`)
		require.Contains(t, logged, "path=Projects/A.md")
		require.NotContains(t, logged, "secret")
		require.NotContains(t, logged, "bytes")
	})

	t.Run("error - write lesson refused", func(t *testing.T) {
		// given
		h := newHarness(t)
		path := "Learning/Security/xss.md"

		// when
		result := h.tool(t, "write_note", map[string]any{"path": path, "content": "new", "mode": "append"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-scope", result.Content[0].Text)
		require.Empty(t, h.notes.writes)
		require.Equal(t, []logs.GatewayEntry{entry("write_note", path, "refuse-scope")}, h.log.decisions())
	})

	t.Run("error - write unknown mode", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		result := h.tool(t, "write_note", map[string]any{"path": "Projects/A.md", "content": "x", "mode": "delete"})

		// then
		require.True(t, result.IsError)
		require.Empty(t, h.notes.writes)
		require.Equal(t, []logs.GatewayEntry{entry("write_note", "Projects/A.md", "refuse-scope")}, h.log.decisions())
	})

	t.Run("error - oversize", func(t *testing.T) {
		// given
		h := newHarness(t)
		line := strings.Repeat("a", vault.MaxMessage+1) + "\n"
		go func() { _, _ = h.client.Write([]byte(line)) }()

		// when
		reply := h.read(t)

		// then
		require.Equal(t, -32600, reply.Error.Code)
		require.JSONEq(t, "null", string(reply.ID))
		require.Equal(t, []logs.GatewayEntry{entry("", "", "refuse-size")}, h.log.decisions())

		_, err := h.reader.ReadBytes('\n')
		require.Error(t, err)
	})

	t.Run("error - oversize flood logs only up to the cap", func(t *testing.T) {
		// given
		h := newHarness(t)
		line := strings.Repeat("a", vault.MaxMessage+1) + "\n"

		// when
		for range 15 {
			serverConn, client := net.Pipe()
			go h.server.Handle(t.Context(), serverConn)
			go func() { _, _ = client.Write([]byte(line)) }()

			reply, err := bufio.NewReader(client).ReadBytes('\n')
			require.NoError(t, err)
			require.Contains(t, string(reply), "message too large")
			client.Close()
		}

		// then
		want := make([]logs.GatewayEntry, 0, 10)
		for range 10 {
			want = append(want, entry("", "", "refuse-size"))
		}
		require.Equal(t, want, h.log.decisions())
	})

	t.Run("happy path - message at size cap", func(t *testing.T) {
		// given
		h := newHarness(t)
		prefix := `{"jsonrpc":"2.0","id":3,"method":"ping","params":{"pad":"`
		suffix := `"}}`
		line := prefix + strings.Repeat("a", vault.MaxMessage-len(prefix)-len(suffix)) + suffix
		require.Len(t, line, vault.MaxMessage)

		// when
		h.send(t, line)
		reply := h.read(t)

		// then
		require.Nil(t, reply.Error)
		require.JSONEq(t, "3", string(reply.ID))
	})

	t.Run("happy path - tool call without id", func(t *testing.T) {
		// given
		h := newHarness(t)
		for range 11 {
			h.send(t, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"write_note",`+
				`"arguments":{"path":"Projects/New.md","content":"x"}}}`)
		}

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})

		// then
		require.False(t, result.IsError)
		require.Empty(t, h.notes.writes)
		require.Equal(t, []logs.GatewayEntry{entry("get_note", "Projects/A.md", "allow")}, h.log.decisions())
	})

	t.Run("error - rate", func(t *testing.T) {
		// given
		h := newHarness(t)
		for range 10 {
			require.False(t, h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"}).IsError)
		}

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-rate", result.Content[0].Text)

		want := make([]logs.GatewayEntry, 0, 11)
		for range 10 {
			want = append(want, entry("get_note", "Projects/A.md", "allow"))
		}
		want = append(want, entry("get_note", "Projects/A.md", "refuse-rate"))
		require.Equal(t, want, h.log.decisions())
	})

	t.Run("error - rate flood logs only up to the cap", func(t *testing.T) {
		// given
		h := newHarness(t)
		for range 10 {
			require.False(t, h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"}).IsError)
		}

		// when
		for range 15 {
			result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})
			require.Equal(t, "refused: refuse-rate", result.Content[0].Text)
			require.Equal(t, -32000, h.call(t, 2, "ping", map[string]any{}).Error.Code)
		}

		// then
		want := make([]logs.GatewayEntry, 0, 20)
		for range 10 {
			want = append(want, entry("get_note", "Projects/A.md", "allow"))
		}
		for range 5 {
			want = append(want, entry("get_note", "Projects/A.md", "refuse-rate"), entry("", "", "refuse-rate"))
		}
		require.Equal(t, want, h.log.decisions())
	})

	t.Run("error - rate malformed calls", func(t *testing.T) {
		// given
		h := newHarness(t)
		for range 10 {
			h.send(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":7}}`)
			h.read(t)
		}

		// when
		result := h.tool(t, "get_note", map[string]any{"path": "Projects/A.md"})

		// then
		require.Equal(t, "refused: refuse-rate", result.Content[0].Text)
		require.Empty(t, h.notes.gets)
	})

	t.Run("error - rate other method", func(t *testing.T) {
		// given
		h := newHarness(t)
		for range 10 {
			require.Nil(t, h.call(t, 1, "ping", map[string]any{}).Error)
		}

		// when
		reply := h.call(t, 1, "ping", map[string]any{})

		// then
		require.Equal(t, -32000, reply.Error.Code)
		require.Equal(t, "rate limited", reply.Error.Message)
		require.Equal(t, []logs.GatewayEntry{entry("", "", "refuse-rate")}, h.log.decisions())
	})

	t.Run("error - unknown method", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		reply := h.call(t, 1, "resources/list", map[string]any{})

		// then
		require.Equal(t, -32601, reply.Error.Code)
	})

	t.Run("error - bad json", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		h.send(t, `{"jsonrpc":`)
		reply := h.read(t)

		// then
		require.Equal(t, -32700, reply.Error.Code)
		require.JSONEq(t, "null", string(reply.ID))
	})

	t.Run("error - unknown tool", func(t *testing.T) {
		// given
		h := newHarness(t)
		name := "delete_" + strings.Repeat("x", 100)

		// when
		result := h.tool(t, name, map[string]any{})

		// then
		require.True(t, result.IsError)
		require.Equal(t, "refused: refuse-scope", result.Content[0].Text)
		require.Equal(t, []logs.GatewayEntry{entry(name[:64], "", "refuse-scope")}, h.log.decisions())
	})

	badArgs := []struct {
		name string
		tool string
		args map[string]any
	}{
		{name: "error - bad arguments", tool: "get_note", args: map[string]any{"path": 7}},
		{name: "error - search oversize query", tool: "search", args: map[string]any{"query": strings.Repeat("q", 513)}},
		{name: "error - search missing query", tool: "search", args: map[string]any{}},
		{name: "error - search limit zero", tool: "search", args: map[string]any{"query": "q", "limit": 0}},
		{name: "error - search limit too high", tool: "search", args: map[string]any{"query": "q", "limit": 21}},
		{name: "error - write missing content", tool: "write_note", args: map[string]any{"path": "Projects/A.md"}},
		{name: "error - recall missing prompt", tool: "recall", args: map[string]any{"session_id": "s1"}},
		{name: "error - recall missing session", tool: "recall", args: map[string]any{"prompt": "how do I stop xss"}},
		{
			name: "error - recall oversize session",
			tool: "recall",
			args: map[string]any{"prompt": "how do I stop xss", "session_id": strings.Repeat("s", 65)},
		},
		{name: "error - recall reset missing session", tool: "recall_reset", args: map[string]any{}},
	}
	for _, tt := range badArgs {
		t.Run(tt.name, func(t *testing.T) {
			// given
			h := newHarness(t)

			// when
			result := h.tool(t, tt.tool, tt.args)

			// then
			require.True(t, result.IsError)
			require.Equal(t, "refused: refuse-scope", result.Content[0].Text)
			require.Len(t, h.log.decisions(), 1)
			require.Equal(t, tt.tool, h.log.decisions()[0].Tool)
			require.Equal(t, "refuse-scope", h.log.decisions()[0].Decision)
		})
	}

	t.Run("happy path - log path cut", func(t *testing.T) {
		// given
		h := newHarness(t)
		long := "Projects/" + strings.Repeat(strings.Repeat("a", 60)+"/", 5) + "n.md"

		// when
		h.tool(t, "get_note", map[string]any{"path": long})

		// then
		require.Equal(t, []logs.GatewayEntry{entry("get_note", long[:256], "allow")}, h.log.decisions())
	})

	t.Run("happy path - log never holds content", func(t *testing.T) {
		// given
		h := newHarness(t)

		// when
		h.tool(t, "write_note", map[string]any{"path": "Projects/New.md", "content": "made-up-content"})
		h.tool(t, "search", map[string]any{"query": "made-up-query"})

		// then
		h.log.mu.Lock()
		defer h.log.mu.Unlock()
		for _, e := range h.log.entries {
			line, err := json.Marshal(e)
			require.NoError(t, err)
			require.NotContains(t, string(line), "made-up-content")
			require.NotContains(t, string(line), "made-up-query")
		}
	})
}

func newSocketServer(t *testing.T) (string, *fakeLog) {
	t.Helper()

	socket := filepath.Join(t.TempDir(), "vault.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", socket)
	require.NoError(t, err)

	now := func() time.Time { return time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC) }
	log := &fakeLog{}
	server := &vault.Server{
		Policy:   vault.NewPolicy(t.TempDir()),
		Notes:    &fakeNotes{},
		Log:      log,
		Limit:    vault.NewBucket(socketRate, socketRate, now),
		LogLimit: vault.NewBucket(socketRate, socketRate, now),
		Now:      now,
		Version:  "v-test",
		Logger:   slog.New(slog.DiscardHandler),
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, ln) }()

	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})

	return socket, log
}

func TestServer_Serve(t *testing.T) {
	t.Run("happy path - answers a request on the socket", func(t *testing.T) {
		// given
		socket, _ := newSocketServer(t)
		var dialer net.Dialer

		// when
		conn, err := dialer.DialContext(t.Context(), "unix", socket)
		require.NoError(t, err)
		defer conn.Close()

		_, err = conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"))
		require.NoError(t, err)
		line, err := bufio.NewReader(conn).ReadBytes('\n')

		// then
		require.NoError(t, err)
		require.Contains(t, string(line), `"xena-vault"`)
	})

	t.Run("happy path - accepts a new connection after one closes", func(t *testing.T) {
		// given
		socket, _ := newSocketServer(t)
		first, _ := dialAndPing(t, socket)
		for range vault.MaxConns - 1 {
			dialAndPing(t, socket)
		}

		// when
		require.NoError(t, first.Close())

		// then
		require.Eventually(t, func() bool {
			var dialer net.Dialer
			conn, err := dialer.DialContext(t.Context(), "unix", socket)
			if err != nil {
				return false
			}
			defer conn.Close()

			if conn.SetDeadline(time.Now().Add(time.Second)) != nil {
				return false
			}

			if _, err := conn.Write([]byte(pingRequest)); err != nil {
				return false
			}

			line, err := bufio.NewReader(conn).ReadBytes('\n')
			return err == nil && strings.Contains(string(line), `"result"`)
		}, 5*time.Second, 50*time.Millisecond)
	})

	t.Run("error - refuses a connection over the cap", func(t *testing.T) {
		// given
		socket, log := newSocketServer(t)
		var dialer net.Dialer
		first, firstReader := dialAndPing(t, socket)
		for range vault.MaxConns - 1 {
			dialAndPing(t, socket)
		}

		// when
		extra, err := dialer.DialContext(t.Context(), "unix", socket)
		require.NoError(t, err)
		defer extra.Close()

		require.NoError(t, extra.SetReadDeadline(time.Now().Add(2*time.Second)))
		_, readErr := bufio.NewReader(extra).ReadBytes('\n')

		// then
		require.ErrorIs(t, readErr, io.EOF)
		require.Equal(t, []logs.GatewayEntry{entry("", "", "refuse-conns")}, log.decisions())
		require.Contains(t, ping(t, first, firstReader), `"result"`)
	})
}

func dialAndPing(t *testing.T, socket string) (net.Conn, *bufio.Reader) {
	t.Helper()

	var dialer net.Dialer
	conn, err := dialer.DialContext(t.Context(), "unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	reader := bufio.NewReader(conn)
	require.Contains(t, ping(t, conn, reader), `"result"`)

	return conn, reader
}

func ping(t *testing.T, conn net.Conn, reader *bufio.Reader) string {
	t.Helper()

	_, err := conn.Write([]byte(pingRequest))
	require.NoError(t, err)

	line, err := reader.ReadBytes('\n')
	require.NoError(t, err)

	return string(line)
}

// Package mcp is a small Model Context Protocol server over newline-delimited
// JSON-RPC 2.0 (stdio transport). It implements initialize, ping, tools/list
// and tools/call, which is all a read-only tool server needs.
//
// Stdout is the protocol channel: the server writes only protocol frames to
// the writer it is given, and handlers must log to stderr.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"sync"
)

// ProtocolVersion is the MCP revision this server speaks. Clients that ask
// for another revision are answered with this one, per the spec.
const ProtocolVersion = "2025-06-18"

// JSON-RPC error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

const (
	jsonRPCVersion = "2.0"
	contentText    = "text"
	keyType        = "type"
	typeObject     = "object"
)

// maxLine bounds one request so a hostile client cannot exhaust memory.
const maxLine = 1 << 20

// Result is what a tool returns: text for humans and optional structured data.
type Result struct {
	Text string
	Data any
}

// Handler runs one tool call.
type Handler func(ctx context.Context, args Args) (Result, error)

// Tool describes one callable tool. Schema is a JSON Schema object for the arguments.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	Handler     Handler
}

// Server dispatches JSON-RPC requests to registered tools.
type Server struct {
	Name, Version string
	Redactor      *Redactor

	mu    sync.Mutex
	tools map[string]Tool
}

// NewServer returns a Server. A nil redactor leaves output untouched.
func NewServer(name, version string, r *Redactor) *Server {
	return &Server{Name: name, Version: version, Redactor: r, tools: map[string]Tool{}}
}

// Register adds a tool, replacing any with the same name.
func (s *Server) Register(t Tool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[t.Name] = t
}

// ToolNames returns the registered tool names, sorted.
func (s *Server) ToolNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.tools))
	for n := range s.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve reads requests from r and writes responses to w until r is exhausted
// or ctx is canceled. Requests are handled one at a time, in order.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	lines := make(chan []byte)
	scanErr := make(chan error, 1)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), maxLine)
		for sc.Scan() {
			b := bytes.TrimSpace(sc.Bytes())
			if len(b) == 0 {
				continue
			}
			select {
			case lines <- append([]byte(nil), b...):
			case <-ctx.Done():
				return
			}
		}
		scanErr <- sc.Err()
	}()

	enc := &frameWriter{w: w}
	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-lines:
			if !ok {
				select {
				case err := <-scanErr:
					return err
				default:
					return nil
				}
			}
			if resp := s.handle(ctx, line); resp != nil {
				if err := enc.write(resp); err != nil {
					return err
				}
			}
		}
	}
}

// frameWriter writes one JSON object per line.
type frameWriter struct{ w io.Writer }

func (f *frameWriter) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = f.w.Write(append(b, '\n'))
	return err
}

// handle returns the response for one frame, or nil for notifications.
func (s *Server) handle(ctx context.Context, line []byte) *response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return errResp(nil, codeParse, "parse error")
	}
	if req.JSONRPC != jsonRPCVersion || req.Method == "" {
		return errResp(req.ID, codeInvalidRequest, "invalid request")
	}
	isNotification := len(req.ID) == 0
	var (
		result any
		rerr   *rpcError
	)
	switch req.Method {
	case "initialize":
		result = s.initialize(req.Params)
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = s.list()
	case "tools/call":
		result, rerr = s.call(ctx, req.Params)
	default:
		if isNotification { // notifications/initialized, notifications/cancel, ...
			return nil
		}
		rerr = &rpcError{Code: codeMethodNotFound, Message: "method not found: " + req.Method}
	}
	if isNotification {
		return nil
	}
	if rerr != nil {
		return &response{JSONRPC: jsonRPCVersion, ID: req.ID, Error: rerr}
	}
	return &response{JSONRPC: jsonRPCVersion, ID: req.ID, Result: result}
}

func errResp(id json.RawMessage, code int, msg string) *response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &response{JSONRPC: jsonRPCVersion, ID: id, Error: &rpcError{Code: code, Message: msg}}
}

func (s *Server) initialize(params json.RawMessage) map[string]any {
	_ = params // we always answer with our own version; clients adapt or disconnect
	return map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
	}
}

func (s *Server) list() map[string]any {
	names := s.ToolNames()
	tools := make([]map[string]any, 0, len(names))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range names {
		t := s.tools[n]
		schema := t.Schema
		if schema == nil {
			schema = map[string]any{keyType: typeObject, "properties": map[string]any{}}
		}
		tools = append(tools, map[string]any{
			"name": t.Name, "description": t.Description, "inputSchema": schema,
			"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": true},
		})
	}
	return map[string]any{"tools": tools}
}

type callParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func (s *Server) call(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	var p callParams
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "tools/call needs a tool name"}
	}
	s.mu.Lock()
	t, ok := s.tools[p.Name]
	s.mu.Unlock()
	if !ok {
		return nil, &rpcError{Code: codeInvalidParams, Message: "unknown tool: " + p.Name}
	}
	res, err := t.Handler(ctx, Args(p.Arguments))
	if err != nil {
		msg := err.Error()
		if s.Redactor != nil {
			msg = s.Redactor.Text(msg)
		}
		// Tool failures are results with isError set, not protocol errors, so
		// the model can read the message and react.
		return map[string]any{"isError": true, "content": []map[string]any{{"type": contentText, "text": msg}}}, nil
	}
	text, data := res.Text, res.Data
	if s.Redactor != nil {
		text, data = s.Redactor.Apply(res.Text, res.Data)
	}
	out := map[string]any{"content": []map[string]any{{"type": contentText, "text": text}}}
	if data != nil {
		out["structuredContent"] = data
	}
	return out, nil
}

// Args are a tool call's arguments with typed, validating accessors.
type Args map[string]any

// String returns a string argument, or def when absent. A value of the wrong type is an error.
func (a Args) String(name, def string) (string, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return def, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("argument %q must be a string", name)
	}
	return s, nil
}

// Int returns an integer argument, or def when absent. JSON numbers must be whole.
func (a Args) Int(name string, def int) (int, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return def, nil
	}
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) {
		return 0, fmt.Errorf("argument %q must be a whole number", name)
	}
	return int(f), nil
}

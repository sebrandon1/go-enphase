package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"testing"
	"time"
)

// rpc runs the given request lines through a server and returns each response frame.
func rpc(t *testing.T, s *Server, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var frames []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("stdout line is not a JSON frame: %q (%v)", l, err)
		}
		frames = append(frames, m)
	}
	return frames
}

func echoServer() *Server {
	s := NewServer("test", "1.2.3", NewRedactor(false, "supersecretkey"))
	s.Register(Tool{
		Name: "echo", Description: "echoes", Schema: schema([]string{"msg"}, map[string]any{"msg": prop("string", "text")}),
		Handler: func(_ context.Context, a Args) (Result, error) {
			msg, err := a.String("msg", "")
			if err != nil {
				return Result{}, err
			}
			return Result{Text: msg, Data: map[string]any{"msg": msg, "serialNumber": "ABCDEFGH1234", "access_token": "x"}}, nil
		},
	})
	s.Register(Tool{Name: "boom", Handler: func(context.Context, Args) (Result, error) {
		return Result{}, errors.New("upstream said supersecretkey is bad")
	}})
	s.Register(Tool{Name: "chatty", Handler: func(context.Context, Args) (Result, error) {
		log.Print("handler log line") // default logger writes to stderr
		return Result{Text: "ok"}, nil
	}})
	return s
}

func TestInitializeListAndCall(t *testing.T) {
	frames := rpc(t, echoServer(),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":"abc","method":"tools/call","params":{"name":"echo","arguments":{"msg":"hi"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`,
	)
	if len(frames) != 4 { // the notification gets no response
		t.Fatalf("got %d frames, want 4: %v", len(frames), frames)
	}
	init := frames[0]["result"].(map[string]any)
	if init["protocolVersion"] != ProtocolVersion || init["serverInfo"].(map[string]any)["version"] != "1.2.3" {
		t.Errorf("initialize = %v", init)
	}
	if _, ok := init["capabilities"].(map[string]any)["tools"]; !ok {
		t.Error("tools capability missing")
	}

	list := frames[1]["result"].(map[string]any)["tools"].([]any)
	if len(list) != 3 || list[0].(map[string]any)["name"] != "boom" { // sorted
		t.Errorf("tools/list = %v", list)
	}
	for _, x := range list {
		tool := x.(map[string]any)
		if tool["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("%v: schema must be an object", tool["name"])
		}
		if tool["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Errorf("%v: must be marked read-only", tool["name"])
		}
	}

	if frames[2]["id"] != "abc" {
		t.Errorf("string ids must be echoed, got %v", frames[2]["id"])
	}
	res := frames[2]["result"].(map[string]any)
	if text := res["content"].([]any)[0].(map[string]any)["text"]; text != "hi" {
		t.Errorf("text = %v", text)
	}
	structured := res["structuredContent"].(map[string]any)
	if structured["msg"] != "hi" || structured["serialNumber"] != "********1234" || structured["access_token"] != "[redacted]" {
		t.Errorf("structuredContent not redacted: %v", structured)
	}
	if len(frames[3]["result"].(map[string]any)) != 0 {
		t.Errorf("ping = %v", frames[3])
	}
}

func TestProtocolErrors(t *testing.T) {
	frames := rpc(t, echoServer(),
		`{not json`,
		`{"jsonrpc":"1.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"nope"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{}}`,
		`{"jsonrpc":"2.0","method":"unknown/notification"}`,
	)
	if len(frames) != 5 {
		t.Fatalf("got %d frames: %v", len(frames), frames)
	}
	wantCodes := []float64{codeParse, codeInvalidRequest, codeMethodNotFound, codeInvalidParams, codeInvalidParams}
	for i, want := range wantCodes {
		e, ok := frames[i]["error"].(map[string]any)
		if !ok || e["code"] != want {
			t.Errorf("frame %d = %v, want error code %v", i, frames[i], want)
		}
	}
	if frames[0]["id"] != nil {
		t.Errorf("parse error id must be null, got %v", frames[0]["id"])
	}
}

func TestToolErrorsAreResultsAndScrubbed(t *testing.T) {
	frames := rpc(t, echoServer(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"boom"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"msg":5}}}`,
	)
	for i, f := range frames {
		if f["error"] != nil {
			t.Errorf("frame %d: a tool failure must not be a protocol error: %v", i, f)
		}
		res := f["result"].(map[string]any)
		if res["isError"] != true {
			t.Errorf("frame %d: isError not set: %v", i, res)
		}
	}
	text := frames[0]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "supersecretkey") || !strings.Contains(text, "[redacted]") {
		t.Errorf("secret leaked in error: %q", text)
	}
}

// Handlers that log must not put anything but frames on the protocol writer.
func TestStdoutOnlyContainsFramesWhenHandlerLogs(t *testing.T) {
	origOut := log.Writer()
	log.SetOutput(io.Discard) // keep test output clean; the point is that frames are the only writer output
	defer log.SetOutput(origOut)
	r, w, _ := os.Pipe()
	oldErr := os.Stderr
	os.Stderr = w
	frames := rpc(t, echoServer(), `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"chatty"}}`)
	os.Stderr = oldErr
	w.Close()
	_, _ = io.Copy(io.Discard, r)
	if len(frames) != 1 { // rpc() fails the test if any output line is not a JSON frame
		t.Errorf("frames = %v", frames)
	}
}

func TestServeStopsOnContextCancel(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- echoServer().Serve(ctx, pr, io.Discard) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve ignored cancellation")
	}
}

func TestOversizedLineIsAnError(t *testing.T) {
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":"` + strings.Repeat("x", maxLine) + `"}`
	var out bytes.Buffer
	err := echoServer().Serve(context.Background(), strings.NewReader(big+"\n"), &out)
	if err == nil {
		t.Error("expected a scanner error for an oversized request")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestWriteFailureStopsServe(t *testing.T) {
	err := echoServer().Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), failWriter{})
	if err == nil {
		t.Error("expected write error")
	}
}

func TestArgs(t *testing.T) {
	a := Args{"s": "x", "n": float64(3), "frac": 1.5, "bad": true, "nil": nil}
	if v, err := a.String("s", "d"); v != "x" || err != nil {
		t.Errorf("String = %q %v", v, err)
	}
	if v, err := a.String("missing", "d"); v != "d" || err != nil {
		t.Errorf("default = %q %v", v, err)
	}
	if v, _ := a.String("nil", "d"); v != "d" {
		t.Errorf("null should use default, got %q", v)
	}
	if _, err := a.String("n", ""); err == nil {
		t.Error("number as string must fail")
	}
	if v, err := a.Int("n", 0); v != 3 || err != nil {
		t.Errorf("Int = %d %v", v, err)
	}
	if v, _ := a.Int("missing", 9); v != 9 {
		t.Errorf("Int default = %d", v)
	}
	if _, err := a.Int("frac", 0); err == nil {
		t.Error("fractional must fail")
	}
	if _, err := a.Int("bad", 0); err == nil {
		t.Error("bool as int must fail")
	}
}

func TestRegisterReplacesAndNamesSorted(t *testing.T) {
	s := NewServer("t", "1", nil)
	s.Register(Tool{Name: "b"})
	s.Register(Tool{Name: "a"})
	s.Register(Tool{Name: "a", Description: "second"})
	if got := strings.Join(s.ToolNames(), ","); got != "a,b" {
		t.Errorf("names = %s", got)
	}
	// A nil redactor passes output through and a nil schema becomes an empty object.
	frames := rpc(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	first := frames[0]["result"].(map[string]any)["tools"].([]any)[0].(map[string]any)
	if first["description"] != "second" || first["inputSchema"].(map[string]any)["type"] != "object" {
		t.Errorf("tool = %v", first)
	}
}

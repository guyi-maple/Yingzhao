package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func testClient(t *testing.T) *client {
	t.Helper()
	c, err := newClient("test", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.shutdown)
	return c
}

func mustCall(t *testing.T, c *client, cmd string, a arguments) any {
	t.Helper()
	result, err := c.invoke(t.Context(), cmd, a)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestHTTP(t *testing.T) {
	c := testClient(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Error(r.URL)
		}
		io.WriteString(w, "ok")
	}))
	defer server.Close()
	a := grantTest(t, c, "http", httpParams(server.URL))
	if got := mustCall(t, c, "open", a).(object); got["status"] != 200 || got["body"] != "ok" || len(c.sessions) != 0 {
		t.Fatal(got)
	}
}

func TestHTTPDynamicBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if string(data) != "payload" || r.Method != "POST" || r.Header.Get("X-Test") != "fixed" {
			t.Error(r.Method, r.Header, string(data))
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(409)
		w.Write([]byte{0, 1})
	}))
	defer server.Close()
	cfg := httpParams(server.URL)
	cfg["method"] = "POST"
	cfg["allowedParams"] = []any{"body"}
	cfg["headers"] = object{"X-Test": "fixed"}
	peer := dialRPC(t, startRPC(t, fixture("http", cfg)))
	for _, params := range []any{1, nil, object{"body": false}} {
		peer.send("invalid", "open", object{"resourceId": "sample", "params": params})
		peer.expect("invalid", -32602)
	}
	peer.send("post", "open", object{"resourceId": "sample", "params": object{"body": "payload"}})
	got := peer.expect("post", 0)
	if got["status"] != float64(409) || got["body"] != "AAE=" || got["base64"] != true {
		t.Fatal(got)
	}
}

func TestHTTPRevoke(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Error("request not canceled")
		}
	}))
	defer srv.Close()
	c := testClient(t)
	a := grantTest(t, c, "http", httpParams(srv.URL))
	done := make(chan error, 1)
	go func() { _, err := c.invoke(t.Context(), "open", a); done <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	c.replaceResources([]resource{})
	if err := <-done; err != denied {
		t.Fatal(err)
	}
}

func TestTCP(t *testing.T) {
	c := testClient(t)
	if err := c.replaceResources([]resource{fixture("tcp", object{"host": "localhost", "port": float64(65536)})}); err == nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	id := mustCall(t, c, "open", grantTest(t, c, "tcp", object{"host": "127.0.0.1", "port": float64(ln.Addr().(*net.TCPAddr).Port)})).(object)["sessionId"].(string)
	peer, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(3 * time.Second))
	got := mustCall(t, c, "output", arguments{Session: id, Operation: "send", Params: object{"data": "YQ=="}})
	if len(got.(object)) != 0 {
		t.Fatal(got)
	}
	buf := make([]byte, 1)
	if _, err := peer.Read(buf); err != nil || buf[0] != 'a' {
		t.Fatal(err, buf)
	}
	if _, err := peer.Write([]byte("b")); err != nil {
		t.Fatal(err)
	}
	read := arguments{Session: id, Operation: "receive", Params: object{"timeoutMs": float64(1000)}}
	if got := mustCall(t, c, "input", read).(object)["data"]; got != "Yg==" {
		t.Fatal(got)
	}
	mustCall(t, c, "close", arguments{Session: id})
	mustCall(t, c, "close", arguments{Session: id})
	if _, err := c.invoke(t.Context(), "input", read); err == nil {
		t.Fatal("closed session still readable")
	}
}

func TestMCP(t *testing.T) {
	c := testClient(t)
	target := mcp.NewServer(&identity, nil)
	target.AddTool(&mcp.Tool{Name: "hello", InputSchema: object{"type": "object"}}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if !strings.Contains(string(req.Params.Arguments), "A1") {
			t.Error("missing arguments")
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	target.AddTool(&mcp.Tool{Name: "hidden", InputSchema: object{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		t.Error("unauthorized tool invoked")
		return &mcp.CallToolResult{}, nil
	})
	server := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return target }, nil))
	defer server.Close()
	list := fixture("mcp", object{"url": server.URL, "operation": "listTools", "toolNames": []any{"hello"}, "allowedParams": []any{}})
	list.ID = "list"
	call := fixture("mcp", mcpParams(server.URL))
	if err := c.replaceResources([]resource{list, call}); err != nil {
		t.Fatal(err)
	}
	tools := mustCall(t, c, "open", arguments{Resource: "list"}).(object)["tools"].([]*mcp.Tool)
	if len(tools) != 1 || tools[0].Name != "hello" {
		t.Fatal(tools)
	}
	for _, a := range []arguments{{Resource: "list", Params: object{"arguments": object{}}}, {Resource: "sample", Params: object{"name": "hidden"}}} {
		if _, err := c.invoke(t.Context(), "open", a); err != denied {
			t.Fatal(err)
		}
	}
	got := mustCall(t, c, "open", arguments{Resource: "sample", Params: object{"arguments": object{"sku": "A1"}}}).(*mcp.CallToolResult)
	if got.Content[0].(*mcp.TextContent).Text != "ok" || len(c.sessions) != 0 {
		t.Fatal(got)
	}
}

func TestExtensionDisconnect(t *testing.T) {
	c := testClient(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	registerExtensions(srv, c, map[string]string{"test.echo": "secret"})
	go srv.Serve(ln)
	defer srv.Stop()
	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, "/yingzhao.Extension/Connect")
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SendMsg(wrapperspb.String(`{"type":"Register","protocolId":"test.echo","token":"secret","apiVersion":"v1","name":"Echo","openParams":{"type":"object"},"input":[],"operations":[{"operation":"echo","paramsSchema":{"type":"object"}}]}`)); err != nil {
		t.Fatal(err)
	}
	var msg wrapperspb.StringValue
	if err := stream.RecvMsg(&msg); err != nil {
		t.Fatal(err)
	}
	report, _ := json.Marshal(c.snapshot())
	if strings.Contains(string(report), "secret") || !strings.Contains(string(report), "test.echo") {
		t.Fatal(string(report))
	}
	done := make(chan error, 1)
	a := grantTest(t, c, "test.echo", object{})
	go func() { _, err := c.invoke(ctx, "open", a); done <- err }()
	if err := stream.RecvMsg(&msg); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatal(err)
	}
	if len(c.snapshot()["capabilities"].([]object)) != 5 {
		t.Fatal("stale extension")
	}
}

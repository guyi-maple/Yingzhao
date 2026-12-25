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
	id := mustCall(t, c, "open", arguments{Protocol: "http", Params: object{"baseUrl": server.URL}}).(object)["sessionId"].(string)
	a := arguments{Session: id, Operation: "request", Params: object{"method": "GET", "path": "/health"}}
	if got := mustCall(t, c, "output", a).(object); got["status"] != 200 || got["body"] != "ok" {
		t.Fatal(got)
	}
	if _, err := c.invoke(t.Context(), "input", a); err == nil {
		t.Fatal("unexpected input")
	}
}

func TestTCP(t *testing.T) {
	c := testClient(t)
	if _, err := c.call(t.Context(), "open", []byte(`{"protocolId":"tcp","params":{"host":"localhost","port":65536}}`)); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	id := mustCall(t, c, "open", arguments{Protocol: "tcp", Params: object{"host": "127.0.0.1", "port": float64(ln.Addr().(*net.TCPAddr).Port)}}).(object)["sessionId"].(string)
	peer, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(3 * time.Second))
	got := mustCall(t, c, "output", arguments{Session: id, Operation: "send", Params: object{"data": "YQ=="}})
	if got.(object)["accepted"] != true {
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
	target.AddTool(&mcp.Tool{Name: "hello", InputSchema: object{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	server := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return target }, nil))
	defer server.Close()
	id := mustCall(t, c, "open", arguments{Protocol: "mcp", Params: object{"url": server.URL}}).(object)["sessionId"].(string)
	tools := mustCall(t, c, "output", arguments{Session: id, Operation: "listTools"}).(object)["tools"].([]*mcp.Tool)
	if len(tools) != 1 || tools[0].Name != "hello" {
		t.Fatal(tools)
	}
	response := mustCall(t, c, "output", arguments{Session: id, Operation: "callTool", Params: object{"name": "hello"}}).(*mcp.CallToolResult)
	if response.Content[0].(*mcp.TextContent).Text != "ok" {
		t.Fatal(response)
	}
	mustCall(t, c, "close", arguments{Session: id})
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
	go func() { _, err := c.invoke(ctx, "open", arguments{Protocol: "test.echo"}); done <- err }()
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

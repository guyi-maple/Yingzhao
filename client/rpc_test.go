package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func startRPC(t *testing.T, resources ...resource) string {
	t.Helper()
	c := testClient(t)
	if resources != nil {
		if err := c.replaceResources(resources); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.serveTCP(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
	})
	return ln.Addr().String()
}

type peerRPC struct {
	net.Conn
	*bufio.Reader
	t *testing.T
}

func dialRPC(t *testing.T, addr string) *peerRPC {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	return &peerRPC{conn, bufio.NewReader(conn), t}
}
func (p *peerRPC) send(id, method string, params object) {
	p.t.Helper()
	if err := json.NewEncoder(p.Conn).Encode(object{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		p.t.Fatal(err)
	}
}
func (p *peerRPC) read() object {
	p.t.Helper()
	line, err := p.ReadBytes('\n')
	if err != nil {
		p.t.Fatal(err)
	}
	var msg object
	if json.Unmarshal(line, &msg) != nil || msg["jsonrpc"] != "2.0" {
		p.t.Fatalf("bad reply: %s", line)
	}
	_, result := msg["result"]
	_, failure := msg["error"]
	if result == failure {
		p.t.Fatal(msg)
	}
	return msg
}
func (p *peerRPC) expect(id any, code int) object {
	p.t.Helper()
	msg := p.read()
	if msg["id"] != id {
		p.t.Fatal(msg)
	}
	if code != 0 {
		e, _ := msg["error"].(object)
		if e["code"] != float64(code) || e["message"] == nil {
			p.t.Fatal(msg)
		}
		return nil
	}
	result, ok := msg["result"].(object)
	if !ok {
		p.t.Fatal(msg)
	}
	return result
}

func TestRPCFraming(t *testing.T) {
	p := dialRPC(t, startRPC(t))
	fmt.Fprint(p.Conn, "{bad}\n[]\n")
	p.expect(nil, -32700)
	p.expect(nil, -32600)
	fmt.Fprint(p.Conn, `{"jsonrpc":"2.0","id":"a","meth`)
	fmt.Fprintln(p.Conn, `od":"capabilities","params":{}}
{"jsonrpc":"2.0","id":"b","method":"unknown","params":{}}
{"jsonrpc":"2.0","id":"c","method":"open","params":{}}`)
	seen := map[any]bool{}
	for range 3 {
		msg := p.read()
		id := msg["id"]
		if seen[id] {
			t.Fatal("duplicate", id)
		}
		seen[id] = true
		switch id {
		case "a":
			if len(msg["result"].(object)["capabilities"].([]any)) != 5 {
				t.Fatal(msg)
			}
		case "b", "c":
			if msg["error"].(object)["code"] != map[any]float64{"b": -32601, "c": -32602}[id] {
				t.Fatal(msg)
			}
		default:
			t.Fatal(msg)
		}
	}
}

func TestRPCSession(t *testing.T) {

	target, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	addr := startRPC(t, fixture("tcp", object{"host": "127.0.0.1", "port": float64(target.Addr().(*net.TCPAddr).Port)}))
	a, b := dialRPC(t, addr), dialRPC(t, addr)
	target.SetDeadline(time.Now().Add(5 * time.Second))
	open := func(p *peerRPC) (string, net.Conn) {
		p.send("open", "open", object{"resourceId": "sample"})
		id := p.expect("open", 0)["sessionId"].(string)
		conn, err := target.Accept()
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		t.Cleanup(func() { conn.Close() })
		return id, conn
	}
	id, first := open(a)
	other, second := open(b)
	closeArgs := object{"sessionId": id, "params": object{}}
	b.send("close", "close", closeArgs)
	b.expect("close", -32001)
	read := object{"sessionId": id, "operation": "receive", "params": object{"timeoutMs": 5}}
	a.send("read", "input", read)
	a.expect("read", -32002)
	read["params"] = object{}
	a.send("read", "input", read)
	a.send("read", "input", read)
	a.expect("read", -32600)
	a.send("write", "output", object{"sessionId": id, "operation": "send", "params": object{"data": "YQ=="}})
	if len(a.expect("write", 0)) != 0 {
		t.Fatal("expected empty confirmation")
	}
	buf := make([]byte, 1)
	if _, err := io.ReadFull(first, buf); err != nil || buf[0] != 'a' {
		t.Fatal(err, buf)
	}
	a.send("close", "close", closeArgs)
	for range 2 {
		msg := a.read()
		switch msg["id"] {
		case "read":
			if msg["error"] == nil {
				t.Fatal(msg)
			}
		case "close":
			if len(msg["result"].(object)) != 0 {
				t.Fatal(msg)
			}
		default:
			t.Fatal(msg)
		}
	}
	a.send("read", "input", read)
	a.expect("read", -32001)
	_, third := open(a)
	a.Close()
	if _, err := third.Read(buf); err != io.EOF {
		t.Fatal("target not closed on disconnect", err)
	}
	second.Write([]byte("b"))
	read["sessionId"] = other
	b.send("read", "input", read)
	if b.expect("read", 0)["data"] != "Yg==" {
		t.Fatal("other session affected")
	}
}

func TestRPCPort(t *testing.T) {
	for _, port := range []string{"", "0", "65536", "abc"} {
		t.Setenv("TCP_PORT", port)
		if ln, err := listenRPC(); err == nil {
			ln.Close()
			t.Fatal("accepted", port)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("TCP_PORT", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	if extra, err := listenRPC(); err == nil {
		extra.Close()
		t.Fatal("accepted occupied port")
	}
}

func TestDisconnectedDuringExtensionOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := &extension{requests: make(chan request), done: make(chan struct{})}
	defer close(e.done)
	result := make(chan error, 1)
	go func() {
		_, err := e.open(ctx, "session", object{})
		result <- err
	}()
	req := <-e.requests
	cancel()
	if err := <-result; err != context.Canceled {
		t.Fatal(err)
	}
	req.reply <- extensionMessage{}
	select {
	case cleanup := <-e.requests:
		cleanup.reply <- extensionMessage{}
		if cleanup.Type != "Close" || cleanup.Session != "session" {
			t.Fatal(cleanup)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("late session leaked")
	}
}

func TestRPCDirectCLI(t *testing.T) {
	r := fixture("cli", object{"argv": []any{"echo", "123456789"}})
	p := dialRPC(t, startRPC(t, r))
	p.send("1", "open", object{"resourceId": "sample"})
	got := p.expect("1", 0)
	if len(got) != 3 || got["stdout"] != "123456789\n" || got["stderr"] != "" || got["exitCode"] != float64(0) {
		t.Fatal(got)
	}
}

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCLIHelper(t *testing.T) {
	if os.Getenv("YZ_TEST_CHILD") != "1" {
		return
	}
	fmt.Fprintln(os.Stderr, "ready")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fmt.Println(scanner.Text())
		if scanner.Text() == "end" {
			os.Exit(0)
		}
	}
	os.Exit(0)
}

func TestCLISession(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	conf, _ := json.Marshal(programList{"helper": {path, "-test.run=^TestCLIHelper$"}})
	t.Setenv("CLI_PROGRAMS", string(conf))
	t.Setenv("YZ_TEST_CHILD", "1")
	c := testClient(t)
	if _, err := c.invoke(t.Context(), "open", arguments{Protocol: "cli", Params: object{"program": path}}); err == nil {
		t.Fatal("unregistered executable accepted")
	}
	a := arguments{Protocol: "cli", Params: object{"program": "helper"}}
	id := mustCall(t, c, "open", a).(object)["sessionId"].(string)
	read := arguments{Session: id, Operation: "read", Params: object{"timeoutMs": float64(5000)}}
	ready := mustCall(t, c, "input", read).(object)
	if ready["stream"] != "stderr" || ready["text"] != "ready\n" {
		t.Fatal(ready)
	}
	short := read
	short.Params = object{"timeoutMs": float64(5)}
	if _, err := c.invoke(t.Context(), "input", short); err == nil {
		t.Fatal("expected timeout")
	}
	for _, text := range []string{"你好\n", "end\n"} {
		write := arguments{Session: id, Operation: "write", Params: object{"text": text}}
		if mustCall(t, c, "output", write).(object)["accepted"] != true {
			t.Fatal("write not accepted")
		}
		msg := mustCall(t, c, "input", read).(object)
		if msg["stream"] != "stdout" || msg["text"] != text {
			t.Fatal(msg)
		}
	}
	if _, err := c.invoke(t.Context(), "input", read); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	mustCall(t, c, "close", arguments{Session: id})
	id = mustCall(t, c, "open", a).(object)["sessionId"].(string)
	proc := c.sessions[id].channel.(*process)
	mustCall(t, c, "close", arguments{Session: id})
	if proc.cmd.ProcessState == nil {
		t.Fatal("process not reaped")
	}
}

func TestForward(t *testing.T) {
	c := testClient(t)
	target, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	port := float64(target.Addr().(*net.TCPAddr).Port)
	for _, ip := range []string{"0.0.0.0", "::", "not-an-ip"} {
		if _, err := c.invoke(t.Context(), "open", arguments{Protocol: "port-forward", Params: object{"host": "127.0.0.1", "port": port, "listenIp": ip}}); err == nil {
			t.Fatal(ip)
		}
	}
	id := mustCall(t, c, "open", arguments{Protocol: "port-forward", Params: object{"host": "127.0.0.1", "port": port}}).(object)["sessionId"].(string)
	read := arguments{Session: id, Operation: "address"}
	endpoint := mustCall(t, c, "input", read).(object)
	if endpoint["type"] != "endpoint" || endpoint["ip"] != "127.0.0.1" || endpoint["port"] != mustCall(t, c, "input", read).(object)["port"] {
		t.Fatal(endpoint)
	}
	if _, err := c.invoke(t.Context(), "output", read); err == nil {
		t.Fatal("unexpected output")
	}
	addr := net.JoinHostPort(endpoint["ip"].(string), fmt.Sprint(endpoint["port"]))
	deadline := time.Now().Add(3 * time.Second)
	target.SetDeadline(deadline)
	var peers []net.Conn
	for i := 0; i < 2; i++ {
		external, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer external.Close()
		internal, err := target.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer internal.Close()
		peers = append(peers, external, internal)
		external.SetDeadline(deadline)
		internal.SetDeadline(deadline)
		for _, pair := range [][2]net.Conn{{external, internal}, {internal, external}} {
			text := strings.Repeat("x", 8193)
			if _, err := io.WriteString(pair[0], text); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, len(text))
			if _, err := io.ReadFull(pair[1], buf); err != nil || string(buf) != text {
				t.Fatal(err)
			}
		}
	}
	mustCall(t, c, "close", arguments{Session: id})
	for _, peer := range peers {
		if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	}
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Fatal("listener still open")
	}
}

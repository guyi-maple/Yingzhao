package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCLIHelper(t *testing.T) {
	if os.Getenv("YZ_TEST_CHILD") != "1" {
		return
	}
	if marker := os.Getenv("YZ_MARKER"); marker != "" {
		if os.WriteFile(marker, []byte("started"), 0600) != nil {
			os.Exit(1)
		}
		time.Sleep(time.Minute)
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil || len(data) != 0 || os.Getenv("PLATFORM_TOKEN") != "" || os.Getenv("EXTENSION_TOKENS") != "" {
		os.Exit(2)
	}
	fmt.Print("你好\nsecond\n")
	fmt.Fprintln(os.Stderr, "warning")
	os.Exit(7)
}

func helperCommand(t *testing.T) object {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("YZ_TEST_CHILD", "1")
	return object{"argv": []any{path, "-test.run=^TestCLIHelper$"}}
}

func TestCLIDirectResult(t *testing.T) {
	c := testClient(t)
	t.Setenv("PLATFORM_TOKEN", "private")
	t.Setenv("EXTENSION_TOKENS", "private")
	a := grantTest(t, c, "cli", helperCommand(t))
	result := mustCall(t, c, "open", a).(object)
	if result["stdout"] != "你好\nsecond\n" || result["stderr"] != "warning\n" || result["exitCode"] != 7 || len(result) != 3 || len(c.sessions) != 0 {
		t.Fatal(result)
	}
}

func TestCLIRevocation(t *testing.T) {
	c := testClient(t)
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv("YZ_MARKER", marker)
	a := grantTest(t, c, "cli", helperCommand(t))
	done := make(chan error, 1)
	go func() { _, err := c.invoke(t.Context(), "open", a); done <- err }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child not started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	grantTest(t, c, "cli", object{"argv": []any{"echo", "changed"}})
	select {
	case err := <-done:
		if err != denied {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("revoked child still running")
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
		if err := c.replaceResources([]resource{fixture("port-forward", object{"host": "127.0.0.1", "port": port, "listenIp": ip})}); err == nil {
			t.Fatal(ip)
		}
	}
	endpoint := mustCall(t, c, "open", grantTest(t, c, "port-forward", object{"host": "127.0.0.1", "port": port})).(object)
	id := endpoint["sessionId"].(string)
	if id == "" || endpoint["ip"] != "127.0.0.1" || endpoint["port"] == nil {
		t.Fatal(endpoint)
	}
	if _, err := c.invoke(t.Context(), "input", arguments{Session: id, Operation: "address"}); err != denied {
		t.Fatal(err)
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

func TestCLIFixedCommand(t *testing.T) {
	c := testClient(t)
	r := fixture("cli", object{"argv": []any{"echo", "123456"}})
	legacy := fixture("cli", object{"program": "alias"})
	if c.replaceResources([]resource{legacy}) == nil {
		t.Fatal("legacy alias accepted")
	}
	legacy = r
	legacy.Rules = []rule{{"input", "read", object{}, []string{}}}
	if c.replaceResources([]resource{legacy}) == nil {
		t.Fatal("legacy operation accepted")
	}
	missing := fixture("cli", object{"argv": []any{"yingzhao-missing-command-for-test"}})
	missing.ID = "missing"
	if err := c.replaceResources([]resource{r, missing}); err != nil {
		t.Fatal(err)
	}
	if len(c.sessions) != 0 {
		t.Fatal("delivery started a process")
	}
	if _, err := c.invoke(t.Context(), "open", arguments{Resource: "missing"}); err == nil {
		t.Fatal("missing executable opened")
	}
	if _, err := c.dispatch(t.Context(), nil, "open", object{"resourceId": "sample", "argv": []any{"other"}}); err == nil {
		t.Fatal("command override accepted")
	}
	msg := mustCall(t, c, "open", arguments{Resource: "sample"}).(object)
	if msg["stdout"] != "123456\n" || msg["stderr"] != "" || msg["exitCode"] != 0 || len(c.sessions) != 0 {
		t.Fatal(msg)
	}
}

func TestCLIArguments(t *testing.T) {
	c := testClient(t)
	for _, args := range [][]any{{}, {" "}, {"../echo"}, {"sh", "-c", "echo"}, {"echo", "a\nb"}, {"echo", "a\x00b"}, {"echo", 1}} {
		if err := c.replaceResources([]resource{fixture("cli", object{"argv": args})}); err == nil {
			t.Fatal("accepted", args)
		}
	}
	a := grantTest(t, c, "cli", object{"argv": []any{"printf", "<%s><%s><%s>", "a b", "", "$HOME"}})
	msg := mustCall(t, c, "open", a).(object)
	if msg["stdout"] != "<a b><><$HOME>" {
		t.Fatal(msg)
	}
}

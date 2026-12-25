package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestReportLatestAfterAcknowledgement(t *testing.T) {
	c, err := newClient("edge-01", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	sockets := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/devices/edge-01" || r.Header.Get("Authorization") != "Bearer demo" {
			t.Error("unexpected handshake")
			return
		}
		socket, err := new(websocket.Upgrader).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		sockets <- socket
	}))
	defer server.Close()
	t.Setenv("PLATFORM_URL", "ws"+strings.TrimPrefix(server.URL, "http"))
	t.Setenv("PLATFORM_TOKEN", "demo")
	stop := c.startReporting()
	defer stop()
	var socket *websocket.Conn
	select {
	case socket = <-sockets:
	case <-time.After(3 * time.Second):
		t.Fatal("missing connection")
	}
	defer socket.Close()
	socket.SetReadDeadline(time.Now().Add(3 * time.Second))
	read := func(want int) {
		t.Helper()
		var report struct {
			ClientID      string
			FormatVersion string
			Capabilities  []object
		}
		if err := socket.ReadJSON(&report); err != nil {
			t.Fatal(err)
		}
		if report.ClientID != "edge-01" || report.FormatVersion != "1.0" || len(report.Capabilities) != want {
			t.Fatal("unexpected snapshot")
		}
	}
	read(5)
	c.remove(c.protocols["http"], false)
	c.remove(c.protocols["tcp"], false)
	if err := socket.WriteJSON(object{"status": "accepted"}); err != nil {
		t.Fatal(err)
	}
	read(3)
	list := object{"type": "resourceList", "clientId": "edge-01", "formatVersion": "1.0", "revision": 1, "resources": []resource{fixture("mcp", mcpParams("https://example.com"))}}
	for _, revision := range []int{1, 1, 2, 3} {
		list["revision"] = revision
		if revision == 2 {
			list["resources"] = []resource{}
		}
		if revision == 3 {
			list["resources"] = []resource{fixture("mcp", mcpParams("https://example.com"))}
		}
		if err := socket.WriteJSON(list); err != nil {
			t.Fatal(err)
		}
		var ack object
		if err := socket.ReadJSON(&ack); err != nil || ack["type"] != "resourceAck" || ack["status"] != "applied" || ack["revision"] != float64(revision) {
			t.Fatal(err, ack)
		}
		if (len(c.catalog()) == 0) != (revision == 2) {
			t.Fatal(c.catalog())
		}
	}
	socket.Close()
	for i := 0; i < 100 && len(c.catalog()) != 0; i++ {
		time.Sleep(time.Millisecond)
	}
	if len(c.catalog()) != 0 {
		t.Fatal("disconnect retained grants")
	}
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func (c *client) startReporting() func() {
	base, token := os.Getenv("PLATFORM_URL"), os.Getenv("PLATFORM_TOKEN")
	if base == "" {
		return func() {}
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "wss" && u.Scheme != "ws") ||
		!regexp.MustCompile(`^[a-zA-Z0-9_-]+$`).MatchString(c.id) || c.id == "local" || strings.TrimSpace(token) == "" {
		fmt.Fprintln(os.Stderr, "Platform reporting disabled: check PLATFORM_URL, CLIENT_ID and PLATFORM_TOKEN")
		return func() {}
	}
	address := strings.TrimRight(base, "/") + "/ws/devices/" + c.id
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			conn, resp, err := websocket.DefaultDialer.DialContext(ctx, address, http.Header{"Authorization": {"Bearer " + token}})
			if err == nil {
				c.publish(ctx, conn)
				conn.Close()
			} else if resp != nil && (resp.StatusCode == 401 || resp.StatusCode == 403) {
				fmt.Fprintln(os.Stderr, "Platform authentication failed: check CLIENT_ID and PLATFORM_TOKEN")
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
	return func() { cancel(); <-done }
}

type platformMessage struct {
	Type          string
	Status        string
	Code          string
	ClientID      string
	FormatVersion string
	Revision      int64
	Resources     json.RawMessage
}

func (c *client) apply(msg platformMessage) object {
	ack := object{"type": "resourceAck", "clientId": c.id, "revision": msg.Revision, "status": "applied"}
	var list []resource
	var code string
	switch {
	case msg.ClientID != c.id:
		code = "CLIENT_ID_MISMATCH"
	case msg.FormatVersion != "1.0":
		code = "UNSUPPORTED_VERSION"
	case json.Unmarshal(msg.Resources, &list) != nil:
		code = "INVALID_RESOURCE_LIST"
	default:
		if err := c.replaceResources(list); err != nil {
			code = err.Error()
		}
	}
	if code != "" {
		c.replaceResources([]resource{})
		ack["status"] = "rejected"
		ack["code"] = code
		ack["message"] = map[string]string{"CLIENT_ID_MISMATCH": "设备标识不匹配", "UNSUPPORTED_VERSION": "版本不兼容", "INVALID_RESOURCE_LIST": "资源定义无效", "RESOURCE_UNAVAILABLE": "设备缺少所需协议或操作"}[code]
	}
	return ack
}

func (c *client) publish(ctx context.Context, conn *websocket.Conn) {
	defer c.replaceResources([]resource{})
	messages := make(chan platformMessage)
	done := make(chan struct{})
	defer close(done)
	ping := conn.PingHandler()
	conn.SetReadDeadline(time.Now().Add(time.Minute))
	conn.SetPingHandler(func(data string) error {
		conn.SetReadDeadline(time.Now().Add(time.Minute))
		return ping(data)
	})
	go func() {
		defer close(messages)
		for {
			var msg platformMessage
			kind, data, err := conn.ReadMessage()
			if err != nil || kind != websocket.TextMessage || json.Unmarshal(data, &msg) != nil {
				return
			}
			select {
			case messages <- msg:
			case <-done:
				return
			}
		}
	}()
	write := func(v any) error {
		conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return conn.WriteJSON(v)
	}
	// Only this loop writes frames. Resource messages never consume a report acknowledgement.
	var revision int64
	var lastAck object
	var timeout, retry <-chan time.Time
	var changes <-chan struct{}
	send := true
	for {
		if send {
			select {
			case <-c.changed:
			default:
			}
			if write(c.snapshot()) != nil {
				return
			}
			send = false
			timeout = time.After(15 * time.Second)
			changes = nil
			retry = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-timeout:
			return
		case <-retry:
			send = true
		case <-changes:
			send = true
		case msg, ok := <-messages:
			if !ok {
				return
			}
			if msg.Type == "resourceList" {
				if msg.Revision <= 0 || msg.ClientID == "" {
					return
				}
				if msg.Revision < revision {
					continue
				}
				if msg.Revision > revision {
					lastAck = c.apply(msg)
					revision = msg.Revision
				}
				if write(lastAck) != nil {
					return
				}
				continue
			}
			if msg.Type != "" || timeout == nil {
				return
			}
			timeout = nil
			changes = c.changed
			switch msg.Status {
			case "accepted":
			case "rejected":
				fmt.Fprintln(os.Stderr, "Platform rejected snapshot:", msg.Code)
				if msg.Code == "SAVE_FAILED" {
					retry = time.After(5 * time.Second)
				}
			default:
				return
			}
		}
	}
}

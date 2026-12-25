package main

import (
	"context"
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

type acknowledgement struct {
	Status string `json:"status"`
	Code   string `json:"code"`
}

func (c *client) publish(ctx context.Context, conn *websocket.Conn) {
	// Keep reading even when the catalog is idle so WebSocket Ping is answered.
	replies := make(chan acknowledgement)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(replies)
		for {
			var reply acknowledgement
			if conn.ReadJSON(&reply) != nil {
				return
			}
			select {
			case replies <- reply:
			case <-done:
				return
			}
		}
	}()
	for {
		select {
		case <-c.changed:
		default:
		}
		deadline := time.Now().Add(15 * time.Second)
		conn.SetWriteDeadline(deadline)
		if conn.WriteJSON(c.snapshot()) != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(deadline)):
			return
		case reply, ok := <-replies:
			if !ok {
				return
			}
			switch reply.Status {
			case "accepted":
			case "rejected":
				fmt.Fprintln(os.Stderr, "Platform rejected snapshot:", reply.Code)
				if reply.Code == "SAVE_FAILED" {
					select {
					case <-ctx.Done():
						return
					case <-replies:
						return
					case <-time.After(5 * time.Second):
						continue
					}
				}
			default:
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-replies:
			return
		case <-c.changed:
		}
	}
}

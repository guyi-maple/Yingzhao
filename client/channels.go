package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type httpChannel struct {
	base   string
	client http.Client
}

func openHTTP(_ context.Context, _ string, p object) (channel, error) {
	base := p["baseUrl"].(string)
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid baseUrl")
	}
	return &httpChannel{strings.TrimSuffix(base, "/"), http.Client{
		Transport:     http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (h *httpChannel) invoke(ctx context.Context, _, _ string, p object) (any, error) {
	body, _ := p["body"].(string)
	req, err := http.NewRequestWithContext(ctx, p["method"].(string), h.base+p["path"].(string), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	headers, _ := p["headers"].(object)
	for key, value := range headers {
		req.Header.Set(key, value.(string))
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	typ := strings.ToLower(resp.Header.Get("Content-Type"))
	if typ == "" {
		typ = http.DetectContentType(data)
	}
	binary := !strings.HasPrefix(typ, "text/") && !strings.Contains(typ, "json") && !strings.Contains(typ, "xml")
	if binary {
		body = base64.StdEncoding.EncodeToString(data)
	} else {
		body = string(data)
	}
	return object{"status": resp.StatusCode, "headers": resp.Header, "body": body, "base64": binary}, nil
}
func (h *httpChannel) close() error { h.client.CloseIdleConnections(); return nil }

type tcpChannel struct {
	net.Conn
	read sync.Mutex
}

func openTCP(ctx context.Context, _ string, p object) (channel, error) {
	addr := net.JoinHostPort(p["host"].(string), fmt.Sprint(p["port"]))
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	return &tcpChannel{Conn: conn}, nil
}
func (t *tcpChannel) invoke(ctx context.Context, _, op string, p object) (any, error) {
	if op == "send" {
		data, err := base64.StdEncoding.DecodeString(p["data"].(string))
		if err != nil {
			return nil, err
		}
		_, err = t.Write(data)
		return nil, err
	}
	t.read.Lock()
	defer t.read.Unlock()
	var deadline time.Time
	if ms, _ := p["timeoutMs"].(float64); ms > 0 {
		deadline = time.Now().Add(time.Duration(ms) * time.Millisecond)
	}
	if err := t.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	buf := make([]byte, 8192)
	n, err := t.Read(buf)
	if n == 0 {
		return nil, err
	}
	return object{"data": base64.StdEncoding.EncodeToString(buf[:n])}, nil
}
func (t *tcpChannel) close() error { return t.Close() }

type mcpChannel struct{ *mcp.ClientSession }

func openMCP(ctx context.Context, _ string, p object) (channel, error) {
	cl := mcp.NewClient(&identity, nil)
	session, err := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: p["url"].(string), DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, err
	}
	return &mcpChannel{session}, nil
}
func (m *mcpChannel) invoke(ctx context.Context, _, op string, p object) (any, error) {
	if op == "listTools" {
		tools := []*mcp.Tool{}
		for tool, err := range m.Tools(ctx, nil) {
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
		}
		return object{"tools": tools}, nil
	}
	return m.CallTool(ctx, &mcp.CallToolParams{Name: p["name"].(string), Arguments: p["arguments"]})
}
func (m *mcpChannel) close() error { return m.Close() }

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"sync"
	"unicode/utf8"
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

var errSession = &rpcError{-32001, "unknown sessionId"}

func invalidParams(msg string) *rpcError { return &rpcError{-32602, msg} }

func (c *client) serveTCP(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer cancel()
	context.AfterFunc(ctx, func() { ln.Close() })
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		clients.Add(1)
		go func() {
			defer clients.Done()
			c.serveConn(ctx, conn)
		}()
	}
}

func (c *client) serveConn(ctx context.Context, conn net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	context.AfterFunc(ctx, func() { conn.Close() })
	reader := bufio.NewReader(conn)
	encoder := json.NewEncoder(conn)
	var calls sync.WaitGroup
	var pending sync.Map
	var write sync.Mutex
	reply := func(id any, result any, err error, finish bool) {
		response := object{"jsonrpc": "2.0", "id": id}
		if err == nil {
			response["result"] = result
		} else {
			var rpc *rpcError
			if !errors.As(err, &rpc) {
				rpc = &rpcError{-32003, err.Error()}
			}
			response["error"] = rpc
		}
		write.Lock()
		defer write.Unlock()
		if finish {
			pending.Delete(id)
		}
		if encoder.Encode(response) != nil {
			cancel()
		}
	}
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			break
		}
		var value any
		if !utf8.Valid(line) || json.Unmarshal(line, &value) != nil {
			reply(nil, nil, &rpcError{-32700, "invalid JSON"}, false)
			continue
		}
		req, _ := value.(object)
		id, _ := req["id"].(string)
		method, ok := req["method"].(string)
		params, hasParams := req["params"].(object)
		if id == "" {
			reply(nil, nil, &rpcError{-32600, "non-empty string id required"}, false)
			continue
		}
		if req["jsonrpc"] != "2.0" || !ok || !hasParams {
			reply(id, nil, &rpcError{-32600, "invalid request"}, false)
			continue
		}
		if _, duplicate := pending.LoadOrStore(id, true); duplicate {
			reply(id, nil, &rpcError{-32600, "duplicate request id"}, false)
			continue
		}
		calls.Add(1)
		go func() {
			defer calls.Done()
			result, err := c.dispatch(ctx, conn, method, params)
			reply(id, result, err, true)
		}()
	}
	cancel()
	// Closing channels wakes blocked reads before we wait for their replies.
	c.closeSessions(conn)
	calls.Wait()
}

func (c *client) dispatch(ctx context.Context, conn net.Conn, method string, p object) (any, error) {
	a := arguments{owner: conn}
	a.Resource, _ = p["resourceId"].(string)
	a.Session, _ = p["sessionId"].(string)
	a.Operation, _ = p["operation"].(string)
	a.Params, _ = p["params"].(object)
	switch method {
	case "capabilities", "resources":
		if len(p) != 0 {
			return nil, invalidParams("expected empty params")
		}
	case "open":
		if a.Resource == "" || (len(p) != 1 && (len(p) != 2 || a.Params == nil)) {
			return nil, invalidParams("expected resourceId and optional params object")
		}
	case "close":
		if len(p) != 2 || a.Session == "" || a.Params == nil {
			return nil, invalidParams("expected sessionId and params")
		}
	case "input", "output":
		if len(p) != 3 || a.Session == "" || a.Operation == "" || a.Params == nil {
			return nil, invalidParams("expected sessionId, operation and params")
		}
	default:
		return nil, &rpcError{-32601, "unknown method"}
	}
	result, err := c.invoke(ctx, method, a)
	if method == "input" && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded)) {
		return nil, &rpcError{-32002, err.Error()}
	}
	return result, err
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
)

var identity = mcp.Implementation{Name: "yingzhao", Version: "1.0"}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 2 || len(os.Args) == 2 && os.Args[1] != "mcp" {
		return errors.New("usage: client [mcp]")
	}
	id := os.Getenv("CLIENT_ID")
	if id == "" {
		id = "local"
	}
	c, err := newClient(id, os.Stderr)
	if err != nil {
		return err
	}
	port := os.Getenv("GRPC_PORT")
	if port == "" {
		port = "50051"
	}
	var tokens map[string]string
	if raw := os.Getenv("EXTENSION_TOKENS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &tokens); err != nil {
			return fmt.Errorf("EXTENSION_TOKENS: %w", err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	registerExtensions(server, c, tokens)
	defer server.Stop()
	defer c.shutdown()
	c.report()
	stopReporting := c.startReporting()
	defer stopReporting()
	go server.Serve(listener)
	return serveMCP(c)
}

func (c *client) call(ctx context.Context, cmd string, raw []byte) (any, error) {
	var a arguments
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
	}
	return c.invoke(ctx, cmd, a)
}

func serveMCP(c *client) error {
	server := mcp.NewServer(&identity, nil)
	ioFields := []string{"sessionId", "operation", "params"}
	commands := map[string][]string{"capabilities": {}, "open": {"protocolId", "params"}, "close": {"sessionId", "params"}, "input": ioFields, "output": ioFields}
	for cmd, fields := range commands {
		props := object{}
		for _, key := range fields {
			typ := "string"
			if key == "params" {
				typ = "object"
			}
			props[key] = object{"type": typ}
		}
		tool := &mcp.Tool{Name: cmd, Description: cmd + " (see capabilities for protocol schemas)", InputSchema: object{
			"type": "object", "properties": props, "required": fields, "additionalProperties": false,
		}}
		server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			value, err := c.call(ctx, cmd, req.Params.Arguments)
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
			}
			data, err := json.Marshal(value)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, err
		})
	}
	return server.Run(context.Background(), &mcp.StdioTransport{})
}

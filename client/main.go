package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"google.golang.org/grpc"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 1 {
		return errors.New("usage: client")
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
	rpc, err := listenRPC()
	if err != nil {
		return err
	}
	defer rpc.Close()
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return c.serveTCP(ctx, rpc)
}

func listenRPC() (net.Listener, error) {
	port, ok := os.LookupEnv("TCP_PORT")
	if !ok {
		port = "50052"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, fmt.Errorf("invalid TCP_PORT %q: expected 1-65535", port)
	}
	return net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", n))
}

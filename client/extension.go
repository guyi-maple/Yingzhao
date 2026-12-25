package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type extensionMessage struct {
	registration
	Type       string
	Token      string
	APIVersion string
	RequestID  string
	Result     any
	Error      string
}

type request struct {
	Type      string `json:"type"`
	ID        string `json:"requestId"`
	Session   string `json:"sessionId"`
	Operation string `json:"operation"`
	Params    object `json:"params"`
	reply     chan extensionMessage
}

type extension struct {
	requests chan request
	done     chan struct{}
}

func registerExtensions(server *grpc.Server, c *client, tokens map[string]string) {
	server.RegisterService(&grpc.ServiceDesc{
		ServiceName: "yingzhao.Extension", HandlerType: (*interface{})(nil),
		Streams: []grpc.StreamDesc{{
			StreamName: "Connect", ServerStreams: true, ClientStreams: true,
			Handler: func(_ any, stream grpc.ServerStream) error { return connect(stream, c, tokens) },
		}},
	}, c)
}

func receive(stream grpc.ServerStream) (extensionMessage, error) {
	var value wrapperspb.StringValue
	var m extensionMessage
	if err := stream.RecvMsg(&value); err != nil {
		return m, err
	}
	if err := json.Unmarshal([]byte(value.Value), &m); err != nil {
		return m, status.Error(codes.InvalidArgument, "invalid JSON")
	}
	return m, nil
}

func connect(stream grpc.ServerStream, c *client, tokens map[string]string) error {
	first, err := receive(stream)
	if err != nil {
		return err
	}
	if first.Type != "Register" || first.APIVersion != "v1" || !regexp.MustCompile(`^[\w-]+\.[\w.-]+$`).MatchString(first.ID) {
		return status.Error(codes.InvalidArgument, "expected v1 Register with namespaced protocolId")
	}
	if first.Token == "" || tokens[first.ID] != first.Token {
		return status.Error(codes.PermissionDenied, "unauthorized protocolId")
	}
	e := &extension{make(chan request), make(chan struct{})}
	p, err := c.register(first.registration, e.open)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	pending := map[string]request{}
	defer func() {
		c.remove(p, true)
		for _, r := range pending {
			r.reply <- extensionMessage{Error: "disconnected"}
		}
		close(e.done)
	}()
	if err = stream.SendMsg(wrapperspb.String(`{"type":"Registered"}`)); err != nil {
		return err
	}
	c.report()

	incoming := make(chan extensionMessage)
	go func() {
		defer close(incoming)
		for {
			m, err := receive(stream)
			if err != nil {
				return
			}
			select {
			case incoming <- m:
			case <-e.done:
				return
			}
		}
	}()
	// Only this loop sends on the stream and owns the outstanding request table.
	active := 0
	draining := false
	for !draining || active > 0 {
		select {
		case r := <-e.requests:
			if r.Type == "Open" {
				if draining {
					r.reply <- extensionMessage{Error: "extension unavailable"}
					continue
				}
				active++
			}
			pending[r.ID] = r
			data, err := json.Marshal(r)
			if err != nil {
				return err
			}
			if err := stream.SendMsg(wrapperspb.String(string(data))); err != nil {
				return err
			}
		case m, ok := <-incoming:
			if !ok {
				return nil
			}
			switch m.Type {
			case "Unregister":
				draining = true
				c.remove(p, false)
			case "Reply":
				r, ok := pending[m.RequestID]
				if !ok {
					continue
				}
				delete(pending, m.RequestID)
				if r.Type == "Close" || r.Type == "Open" && m.Error != "" {
					active--
				}
				r.reply <- m
			default:
				return status.Error(codes.InvalidArgument, "expected Reply or Unregister")
			}
		}
	}
	return nil
}

func (c *client) remove(p *protocol, disconnected bool) {
	c.mu.Lock()
	changed := c.protocols[p.ID] == p
	if changed {
		delete(c.protocols, p.ID)
		for id, g := range c.grants {
			if g.Protocol == p.ID {
				g.cancel()
				delete(c.grants, id)
			}
		}
	}
	closing := c.detachRevoked()
	c.mu.Unlock()
	// The stream loop must stay available to handle Close replies.
	if !disconnected {
		go func() {
			for _, s := range closing {
				s.close()
			}
		}()
	}
	if changed {
		c.report()
	}
}

type remote struct {
	*extension
	id string
}

func (e *extension) open(ctx context.Context, id string, p object) (channel, error) {
	r := &remote{e, id}
	_, err := r.call(ctx, "Open", "", p)
	return r, err
}
func (r *remote) invoke(ctx context.Context, direction, op string, p object) (any, error) {
	if direction == "input" {
		return r.call(ctx, "Input", op, p)
	}
	return r.call(ctx, "Output", op, p)
}
func (r *remote) close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := r.call(ctx, "Close", "", object{})
	return err
}
func (r *remote) call(ctx context.Context, kind, op string, params object) (any, error) {
	req := request{kind, uuid.NewString(), r.id, op, params, make(chan extensionMessage, 1)}

	select {
	case r.requests <- req:
	case <-r.done:
		return nil, errors.New("extension disconnected")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case m := <-req.reply:
		if m.Error != "" {
			return nil, fmt.Errorf("extension: %s", m.Error)
		}
		return m.Result, nil
	case <-ctx.Done():
		// The extension may finish opening after the caller disconnects.
		if kind == "Open" {
			go func() {
				if reply := <-req.reply; reply.Error == "" {
					r.close()
				}
			}()
		}
		return nil, ctx.Err()
	}
}

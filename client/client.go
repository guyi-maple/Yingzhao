package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed protocols.json
var builtins []byte

type object = map[string]any

type operation struct {
	Name        string `json:"operation"`
	Description string `json:"description,omitempty"`
	Params      object `json:"paramsSchema"`
	Result      object `json:"resultSchema,omitzero"`
	Message     object `json:"messageSchema,omitzero"`
	validator   *jsonschema.Schema
}

type registration struct {
	ID     string      `json:"protocolId"`
	Name   string      `json:"name"`
	Open   object      `json:"openParams"`
	Input  []operation `json:"input"`
	Output []operation `json:"operations"`
}

type channel interface {
	invoke(context.Context, string, string, object) (any, error)
	close() error
}
type opener func(context.Context, string, object) (channel, error)
type protocol struct {
	registration
	validator    *jsonschema.Schema
	open         opener
	disconnected bool
}
type session struct {
	*protocol
	channel
}
type client struct {
	mu        sync.Mutex
	id        string
	protocols map[string]*protocol
	sessions  map[string]session
	reports   io.Writer
	changed   chan struct{}
}

func newClient(id string, reports io.Writer) (*client, error) {
	c := &client{id: id, protocols: map[string]*protocol{}, sessions: map[string]session{}, reports: reports, changed: make(chan struct{}, 1)}
	var defs []registration
	if err := json.Unmarshal(builtins, &defs); err != nil {
		return nil, err
	}
	var programs programList
	if raw := os.Getenv("CLI_PROGRAMS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &programs); err != nil {
			return nil, fmt.Errorf("CLI_PROGRAMS: %w", err)
		}
	}
	factories := map[string]opener{"http": openHTTP, "tcp": openTCP, "mcp": openMCP,
		"cli": programs.open, "port-forward": openForward}
	for _, d := range defs {
		if _, err := c.register(d, factories[d.ID]); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Schemas are self-contained. Never resolve references from the filesystem or network.
type localOnly struct{}

func (localOnly) Load(url string) (any, error) { return nil, fmt.Errorf("external schema: %s", url) }

func compile(schema object, params bool) (*jsonschema.Schema, error) {
	if params && schema["type"] != "object" {
		return nil, errors.New("parameter schema must have type object")
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(localOnly{})
	const uri = "urn:yingzhao:schema"
	if err := compiler.AddResource(uri, schema); err != nil {
		return nil, err
	}
	return compiler.Compile(uri)
}

func (c *client) register(d registration, open opener) (*protocol, error) {
	if d.ID == "" || d.Name == "" || d.Input == nil || d.Output == nil || len(d.Input)+len(d.Output) == 0 || open == nil {
		return nil, errors.New("incomplete registration")
	}
	v, err := compile(d.Open, true)
	if err != nil {
		return nil, err
	}
	for direction, ops := range map[string][]operation{"input": d.Input, "output": d.Output} {
		names := map[string]bool{}
		for i := range ops {
			op := &ops[i]
			if op.Name == "" || names[op.Name] {
				return nil, errors.New("empty or duplicate operation")
			}
			names[op.Name] = true
			if op.validator, err = compile(op.Params, true); err != nil {
				return nil, err
			}
			if direction == "input" && op.Result != nil || direction == "output" && op.Message != nil {
				return nil, errors.New("invalid schema for " + direction)
			}
			for _, s := range []object{op.Result, op.Message} {
				if s != nil {
					if _, err := compile(s, false); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.protocols[d.ID] != nil {
		return nil, fmt.Errorf("duplicate protocolId: %s", d.ID)
	}
	p := &protocol{registration: d, validator: v, open: open}
	c.protocols[d.ID] = p
	return p, nil
}

func (c *client) snapshot() object {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.protocols))
	for id := range c.protocols {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	capabilities := make([]object, 0, len(ids))
	for _, id := range ids {
		p := c.protocols[id]
		capabilities = append(capabilities, object{
			"protocolId": id, "name": p.Name, "input": p.Input, "output": p.Output,
			"open":  object{"paramsSchema": p.Open},
			"close": object{"paramsSchema": object{"type": "object", "properties": object{}, "additionalProperties": false}},
		})
	}
	return object{"formatVersion": "1.0", "clientId": c.id, "capabilities": capabilities}
}

func (c *client) report() {
	json.NewEncoder(c.reports).Encode(c.snapshot())
	// Coalesce directory changes while a report is awaiting acknowledgement.
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

type arguments struct {
	Protocol  string `json:"protocolId"`
	Session   string `json:"sessionId"`
	Operation string `json:"operation"`
	Params    object `json:"params"`
}

func (c *client) invoke(ctx context.Context, cmd string, a arguments) (any, error) {
	if a.Params == nil {
		a.Params = object{}
	}
	switch cmd {
	case "capabilities":
		return c.snapshot(), nil
	case "open":
		c.mu.Lock()
		p := c.protocols[a.Protocol]
		c.mu.Unlock()
		if p == nil {
			return nil, fmt.Errorf("unknown protocolId: %s", a.Protocol)
		}
		if err := p.validator.Validate(a.Params); err != nil {
			return nil, err
		}
		id := uuid.NewString()
		ch, err := p.open(ctx, id, a.Params)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if p.disconnected {
			c.mu.Unlock()
			return nil, errors.New("extension disconnected")
		}
		c.sessions[id] = session{p, ch}
		c.mu.Unlock()
		return object{"sessionId": id}, nil
	case "close", "output", "input":
		if a.Session == "" {
			return nil, errors.New("sessionId required")
		}
	default:
		return nil, fmt.Errorf("unknown command: %s", cmd)
	}
	if cmd == "close" && len(a.Params) != 0 {
		return nil, errors.New("close expects empty params")
	}
	c.mu.Lock()
	s, ok := c.sessions[a.Session]
	if cmd == "close" {
		delete(c.sessions, a.Session)
	}
	c.mu.Unlock()
	if cmd == "close" {
		if ok {
			if err := s.close(); err != nil {
				return nil, err
			}
		}
		return object{"closed": true}, nil
	}
	if !ok {
		return nil, errors.New("unknown sessionId")
	}
	ops := s.Output
	if cmd == "input" {
		ops = s.Input
	}
	for _, op := range ops {
		if op.Name != a.Operation {
			continue
		}
		if err := op.validator.Validate(a.Params); err != nil {
			return nil, err
		}
		value, err := s.invoke(ctx, cmd, op.Name, a.Params)
		if err == nil && cmd == "output" && op.Result == nil {
			return object{"accepted": true}, nil
		}
		return value, err
	}
	return nil, fmt.Errorf("unsupported %s: %s", cmd, a.Operation)
}

func (c *client) shutdown() {
	c.mu.Lock()
	sessions := c.sessions
	c.sessions = map[string]session{}
	c.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
}

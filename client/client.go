package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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
	ID         string      `json:"protocolId"`
	Name       string      `json:"name"`
	Open       object      `json:"openParams"`
	OpenResult object      `json:"openResultSchema,omitempty"`
	Input      []operation `json:"input"`
	Output     []operation `json:"operations"`
}

type channel interface {
	invoke(context.Context, string, string, object) (any, error)
	close() error
}
type opener func(context.Context, string, object) (channel, error)
type protocol struct {
	registration
	validator *jsonschema.Schema
	open      opener
}
type session struct {
	access *grant
	owner  net.Conn
	*protocol
	channel
}
type client struct {
	grants    map[string]*grant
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
	factories := map[string]opener{"tcp": openTCP, "port-forward": openForward}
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
	oneShot := d.ID == "cli" || d.ID == "http" || d.ID == "mcp"
	if d.ID == "" || d.Name == "" || d.Input == nil || d.Output == nil || (open == nil && !oneShot) {
		return nil, errors.New("incomplete registration")
	}
	if oneShot || d.ID == "port-forward" {
		if len(d.Input)+len(d.Output) != 0 {
			return nil, errors.New("direct open cannot declare session operations")
		}
		if _, err := compile(d.OpenResult, true); err != nil {
			return nil, err
		}
	} else if len(d.Input)+len(d.Output) == 0 || d.OpenResult != nil {
		return nil, errors.New("invalid session operations")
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
		open := object{"paramsSchema": p.Open}
		if p.OpenResult != nil {
			open["resultSchema"] = p.OpenResult
		}
		capabilities = append(capabilities, object{
			"protocolId": id, "name": p.Name, "input": p.Input, "output": p.Output,
			"open":  open,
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
	owner     net.Conn
	Resource  string `json:"resourceId"`
	Session   string `json:"sessionId"`
	Operation string `json:"operation"`
	Params    object `json:"params"`
}

func (c *client) invoke(ctx context.Context, cmd string, a arguments) (any, error) {
	if a.Params == nil && cmd != "open" {
		a.Params = object{}
	}
	switch cmd {
	case "capabilities":
		return c.snapshot(), nil
	case "resources":
		return c.catalog(), nil
	case "open":
		c.mu.Lock()
		g := c.grants[a.Resource]
		if g == nil {
			c.mu.Unlock()
			return nil, denied
		}
		p := c.protocols[g.Protocol]
		c.mu.Unlock()
		opening, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(g.ctx, cancel)
		defer cancel()
		defer stop()
		if g.ctx.Err() != nil {
			return nil, denied
		}
		if a.Params != nil && g.Protocol != "http" && g.Protocol != "mcp" {
			return nil, invalidParams("expected resourceId only")
		}
		if p.open == nil {
			result, err := g.execute(opening, a.Params)
			if g.ctx.Err() != nil {
				return nil, denied
			}
			return result, err
		}
		id := uuid.NewString()
		if g.Protocol == "port-forward" {
			opening = g.ctx
		}
		ch, err := p.open(opening, id, g.Open)
		if err != nil && g.ctx.Err() != nil {
			return nil, errors.New("resource revoked or extension disconnected")
		}
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.grants[a.Resource] != g || ctx.Err() != nil {
			c.mu.Unlock()
			ch.close()
			return nil, denied
		}
		c.sessions[id] = session{g, a.owner, p, ch}
		c.mu.Unlock()
		if f, ok := ch.(*forward); ok {
			return f.endpoint(id), nil
		}
		return object{"sessionId": id}, nil
	case "close", "output", "input":
		if a.Session == "" {
			return nil, errors.New("sessionId required")
		}
	default:
		return nil, fmt.Errorf("unknown command: %s", cmd)
	}
	if cmd == "close" && len(a.Params) != 0 {
		return nil, invalidParams("close expects empty params")
	}
	c.mu.Lock()
	s, ok := c.sessions[a.Session]
	if ok && s.owner != a.owner {
		c.mu.Unlock()
		return nil, errSession
	}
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
		return object{}, nil
	}
	if !ok {
		return nil, errSession
	}
	params, err := s.access.params(cmd, a.Operation, a.Params)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.access.ctx, cancel)
	defer stop()
	if s.access.ctx.Err() != nil {
		return nil, errSession
	}
	ops := s.Output
	if cmd == "input" {
		ops = s.Input
	}
	for _, op := range ops {
		if op.Name != a.Operation {
			continue
		}
		if err := op.validator.Validate(params); err != nil {
			return nil, invalidParams(err.Error())
		}
		value, err := s.invoke(ctx, cmd, op.Name, params)
		if s.access.ctx.Err() != nil {
			return nil, errSession
		}
		if err == nil && cmd == "output" && op.Result == nil {
			return object{}, nil
		}
		return value, err
	}
	return nil, invalidParams(fmt.Sprintf("unsupported %s: %s", cmd, a.Operation))
}

func (c *client) shutdown() { c.closeSessions(nil) }

func (c *client) closeSessions(owner net.Conn) {
	var closing []session
	c.mu.Lock()
	for id, s := range c.sessions {
		if owner == nil || s.owner == owner {
			delete(c.sessions, id)
			closing = append(closing, s)
		}
	}
	c.mu.Unlock()
	for _, s := range closing {
		s.close()
	}
}

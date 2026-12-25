package main

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
)

var denied = &rpcError{-32004, "resource not authorized"}
var unavailable = errors.New("RESOURCE_UNAVAILABLE")
var invalidList = errors.New("INVALID_RESOURCE_LIST")

type rule struct {
	Direction string   `json:"direction"`
	Name      string   `json:"name"`
	Fixed     object   `json:"fixed"`
	Allowed   []string `json:"allowedParams"`
}
type resource struct {
	ID       string `json:"resourceId"`
	Name     string `json:"name"`
	Protocol string `json:"protocolId"`
	Open     object `json:"openParams"`
	Rules    []rule `json:"operations"`
}

// A grant survives identical snapshots. Revocation cancels pending opens and calls.
type grant struct {
	resource
	ctx    context.Context
	cancel context.CancelFunc
}

func (c *client) catalog() []object {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := []object{}
	for _, id := range slices.Sorted(maps.Keys(c.grants)) {
		r := c.grants[id]
		ops := []object{}
		for _, op := range r.Rules {
			item := object{"direction": op.Direction, "name": op.Name, "allowedParams": op.Allowed}
			ops = append(ops, item)
		}
		summary := object{"resourceId": id, "name": r.Name, "protocolId": r.Protocol, "operations": ops}
		if r.Protocol == "http" || r.Protocol == "mcp" {
			summary["allowedParams"] = r.Open["allowedParams"]
		}
		if r.Protocol == "mcp" {
			summary["operation"] = r.Open["operation"]
			if r.Open["operation"] == "callTool" {
				summary["toolName"] = r.Open["name"]
			}
		}
		result = append(result, summary)
	}
	return result
}

// Extension routing fields must remain part of the platform definition.
func fixedTarget(protocol, key string) bool {
	if strings.Contains(protocol, ".") {
		switch strings.ToLower(key) {
		case "host", "port", "url", "baseurl", "path", "method", "program", "command", "address", "endpoint":
			return true
		}
	}
	return false
}

func (c *client) validateResource(r resource) error {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.Name) == "" || strings.TrimSpace(r.Protocol) == "" || r.Open == nil || r.Rules == nil {
		return invalidList
	}
	p := c.protocols[r.Protocol]
	if p == nil {
		return unavailable
	}
	if (p.OpenResult != nil && len(r.Rules) > 0) || p.validator.Validate(r.Open) != nil {
		return invalidList
	}
	switch r.Protocol {
	case "cli":
		if _, err := cliArgs(r.Open); err != nil {
			return err
		}
	case "http", "mcp":
		key := "baseUrl"
		if r.Protocol == "mcp" {
			key = "url"
			if r.Open["operation"] == "callTool" && strings.TrimSpace(r.Open["name"].(string)) == "" {
				return invalidList
			}
			if names, ok := r.Open["toolNames"].([]any); ok {
				for _, name := range names {
					if strings.TrimSpace(name.(string)) == "" {
						return invalidList
					}
				}
			}
		} else {
			if strings.TrimSpace(r.Open["method"].(string)) == "" {
				return invalidList
			}
			headers, _ := r.Open["headers"].(object)
			for key := range headers {
				switch strings.ToLower(key) {
				case "cookie", "authorization", "proxy-authorization", "x-api-key":
					return invalidList
				}
			}
		}
		u, err := url.Parse(r.Open[key].(string))
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (r.Protocol == "http" && (u.RawQuery != "" || u.ForceQuery)) {
			return invalidList
		}
	case "port-forward":
		if _, err := listenIP(r.Open); err != nil {
			return invalidList
		}
	}
	seen := map[[2]string]bool{}
	for _, op := range r.Rules {
		ops := p.Output
		if op.Direction == "input" {
			ops = p.Input
		} else if op.Direction != "output" {
			return invalidList
		}
		i := slices.IndexFunc(ops, func(o operation) bool { return o.Name == op.Name })
		if i < 0 {
			return unavailable
		}
		if op.Fixed == nil || op.Allowed == nil {
			return invalidList
		}
		key := [2]string{op.Direction, op.Name}
		if seen[key] {
			return invalidList
		}
		seen[key] = true
		schema := ops[i].Params
		fields, _ := schema["properties"].(object)
		allowed := map[string]bool{}
		for _, k := range op.Allowed {
			if _, fixed := op.Fixed[k]; fixed || allowed[k] || fields[k] == nil || fixedTarget(r.Protocol, k) {
				return invalidList
			}
			allowed[k] = true
		}
		// Only caller-supplied required fields may be missing from the fixed part.
		partial := maps.Clone(schema)
		required, _ := schema["required"].([]any)
		missing := []any{}
		for _, k := range required {
			if !allowed[k.(string)] {
				missing = append(missing, k)
			}
		}
		partial["required"] = missing
		v, err := compile(partial, true)
		if err != nil || v.Validate(op.Fixed) != nil {
			return invalidList
		}
	}
	return nil
}

// Validate and replace under the same lock as session creation.
func (c *client) replaceResources(list []resource) error {
	c.mu.Lock()
	next := map[string]*grant{}
	var err error
	if list == nil {
		err = invalidList
	}
	for _, r := range list {
		if next[r.ID] != nil {
			err = invalidList
			break
		}
		if err = c.validateResource(r); err != nil {
			break
		}
		if old := c.grants[r.ID]; old != nil && reflect.DeepEqual(old.resource, r) {
			next[r.ID] = old
			continue
		}
		next[r.ID] = &grant{resource: r}
	}
	if err != nil {
		clear(next)
	}
	for id, g := range c.grants {
		if next[id] != g {
			g.cancel()
		}
	}
	for _, g := range next {
		if g.ctx == nil {
			g.ctx, g.cancel = context.WithCancel(context.Background())
		}
	}
	c.grants = next
	closing := c.detachRevoked()
	c.mu.Unlock()
	for _, s := range closing {
		s.close()
	}
	return err
}

func (c *client) detachRevoked() []session {
	var closing []session
	for id, s := range c.sessions {
		if s.access.ctx.Err() != nil {
			delete(c.sessions, id)
			closing = append(closing, s)
		}
	}
	return closing
}

func (r resource) params(direction, name string, provided object) (object, error) {
	for _, op := range r.Rules {
		if op.Direction != direction || op.Name != name {
			continue
		}
		params := maps.Clone(op.Fixed)
		for k, v := range provided {
			if !slices.Contains(op.Allowed, k) {
				return nil, denied
			}
			params[k] = v
		}
		return params, nil
	}
	return nil, denied
}

// Never change the shared grant when two calls supply different business data.
func (r resource) execute(ctx context.Context, provided object) (any, error) {
	if r.Protocol == "cli" {
		return runCLI(ctx, r.Open)
	}
	params := maps.Clone(r.Open)
	allowed := r.Open["allowedParams"].([]any)
	for key, value := range provided {
		if !slices.Contains(allowed, any(key)) {
			return nil, denied
		}
		params[key] = value
	}
	if r.Protocol == "http" {
		if v, ok := params["body"]; ok {
			if _, ok := v.(string); !ok {
				return nil, invalidParams("body must be a string")
			}
		}
		return runHTTP(ctx, params)
	}
	if v, ok := params["arguments"]; ok {
		if _, ok := v.(object); !ok {
			return nil, invalidParams("arguments must be an object")
		}
	}
	return runMCP(ctx, params)
}

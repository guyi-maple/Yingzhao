package main

import "testing"

func httpParams(url string) object {
	return object{"baseUrl": url, "method": "GET", "path": "/health", "allowedParams": []any{}}
}
func mcpParams(url string) object {
	return object{"url": url, "operation": "callTool", "name": "hello", "allowedParams": []any{"arguments"}}
}

func fixture(protocol string, open object) resource {
	ops := map[string][]rule{
		"http":         {},
		"tcp":          {{"input", "receive", object{}, []string{"timeoutMs"}}, {"output", "send", object{}, []string{"data"}}},
		"cli":          {},
		"mcp":          {},
		"port-forward": {},
		"test.echo":    {{"output", "echo", object{}, []string{}}},
	}
	return resource{"sample", "Sample", protocol, open, ops[protocol]}
}

func grantTest(t *testing.T, c *client, protocol string, open object) arguments {
	t.Helper()
	if err := c.replaceResources([]resource{fixture(protocol, open)}); err != nil {
		t.Fatal(err)
	}
	return arguments{Resource: "sample"}
}

func TestResourceScope(t *testing.T) {
	c := testClient(t)
	if _, err := c.dispatch(t.Context(), nil, "open", object{"protocolId": "http", "params": object{}}); err == nil {
		t.Fatal("legacy open")
	}
	if _, err := c.dispatch(t.Context(), nil, "open", object{"resourceId": "sample"}); err != denied {
		t.Fatal(err)
	}
	r := fixture("http", httpParams("http://localhost"))
	grantTest(t, c, "http", r.Open)
	for _, params := range []object{{"path": "/admin"}, {"method": "GET"}, {"headers": object{"Host": "other"}}, {"body": "text"}} {
		if _, err := c.dispatch(t.Context(), nil, "open", object{"resourceId": "sample", "params": params}); err != denied {
			t.Fatal(err)
		}
	}
	if err := c.replaceResources([]resource{r, r}); err == nil || len(c.catalog()) != 0 {
		t.Fatal("invalid list retained permissions")
	}
}

func TestInvalidResourceMessageClearsPreviousGrant(t *testing.T) {
	c := testClient(t)
	for _, tt := range []struct{ client, version, payload, code string }{
		{"other", "1.0", "[]", "CLIENT_ID_MISMATCH"},
		{"test", "2.0", "[]", "UNSUPPORTED_VERSION"},
		{"test", "1.0", "null", "INVALID_RESOURCE_LIST"},
		{"test", "1.0", "{}", "INVALID_RESOURCE_LIST"},
		{"test", "1.0", `[{"resourceId":"id","name":"example","protocolId":"missing","openParams":{},"operations":[]}]`, "RESOURCE_UNAVAILABLE"},
	} {
		grantTest(t, c, "http", httpParams("https://example.org"))
		ack := c.apply(platformMessage{ClientID: tt.client, FormatVersion: tt.version, Revision: 2, Resources: []byte(tt.payload)})
		if ack["status"] != "rejected" || ack["code"] != tt.code || len(c.catalog()) != 0 {
			t.Fatal(ack, c.catalog())
		}
	}
}

func TestRejectDynamicTargets(t *testing.T) {
	c := testClient(t)
	for _, key := range []string{"method", "path", "headers"} {
		r := fixture("http", httpParams("https://example.org"))
		r.Open["allowedParams"] = []any{key}
		if c.replaceResources([]resource{r}) == nil {
			t.Fatal(key)
		}
	}
}

func TestInvalidDirectDefinitions(t *testing.T) {
	c := testClient(t)
	h := httpParams("https://example.org")
	h["body"] = "fixed"
	h["allowedParams"] = []any{"body"}
	m := mcpParams("https://example.org")
	m["toolNames"] = []any{"other"}
	old := fixture("http", httpParams("https://example.org"))
	old.Rules = []rule{{"output", "request", object{}, []string{}}}
	for _, r := range []resource{old, fixture("http", h), fixture("mcp", m), fixture("mcp", object{"url": "https://example.org", "operation": "listTools", "toolNames": []any{}, "allowedParams": []any{}})} {
		if c.replaceResources([]resource{r}) == nil {
			t.Fatal("invalid grant accepted", r)
		}
	}
}

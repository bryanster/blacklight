package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/bryanster/blacklight/internal/authz"
	"github.com/bryanster/blacklight/internal/httpapi/gen"
	"github.com/bryanster/blacklight/internal/store/identity"
)

// The MCP endpoint through the real chain, spoken to by a real client. What is
// under test is that a tool call is held to everything an API request is.

const initializeMessage = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",` +
	`"capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`

func mcpRequest(message string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, MCPPath, strings.NewReader(message))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	return request
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (s *authServer) mcpClient(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	server := httptest.NewServer(s.handler)
	t.Cleanup(server.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             server.URL + MCPPath,
		HTTPClient:           &http.Client{Transport: bearerTransport{token: token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, arguments any) (string, bool) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("calling %s: %v", name, err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("%s answered %d pieces of content, want 1", name, len(result.Content))
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s answered a %T", name, result.Content[0])
	}
	return text.Text, result.IsError
}

func toolNames(t *testing.T, session *mcp.ClientSession) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for tool, err := range session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatalf("listing tools: %v", err)
		}
		names[tool.Name] = true
	}
	return names
}

func TestMCPTakesAServiceTokenAndNothingElse(t *testing.T) {
	t.Parallel()
	server := newAuthServer(t)
	server.seedUser(t)
	sess := server.signIn(t)

	withCookie := mcpRequest(initializeMessage)
	server.attachCSRF(withCookie, sess)
	withCookie.AddCookie(sess)

	badTokenGoodCookie := mcpRequest(initializeMessage)
	badTokenGoodCookie.AddCookie(sess)
	badTokenGoodCookie.Header.Set("Authorization", "Bearer bl_0000000000_"+strings.Repeat("B", 52))

	for name, request := range map[string]*http.Request{
		"no credential":                 mcpRequest(initializeMessage),
		"a session cookie":              withCookie,
		"a bad token and a good cookie": badTokenGoodCookie,
	} {
		recorder := do(server.handler, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401\nbody: %s", name, recorder.Code, recorder.Body)
			continue
		}
		if got := decodeProblemCode(t, recorder); got != gen.ProblemCodeUnauthenticated {
			t.Errorf("%s answered code %q", name, got)
		}
		if recorder.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: no WWW-Authenticate header", name)
		}
	}
}

func TestMCPWorksAnEngagementEndToEnd(t *testing.T) {
	t.Parallel()
	server := newAuthServer(t)
	server.seedUser(t)
	created := server.createToken(t, server.signIn(t),
		authz.TokenScopeEngagementsRead, authz.TokenScopeEngagementsWrite)
	session := server.mcpClient(t, created.Token)

	const id = "0192f1a0-0000-7000-8000-00000000e0ab"
	seedEngagementOnly(t, server.db, id)
	if text, failed := callTool(t, session, "createScenario", map[string]any{
		"engagementId": id, "body": map[string]any{"name": "Initial access"},
	}); failed {
		t.Fatalf("createScenario: %s", text)
	}
	if text, failed := callTool(t, session, "listScenarios", map[string]any{"engagementId": id}); failed ||
		!strings.Contains(text, "Initial access") {
		t.Errorf("listScenarios (failed=%v): %s", failed, text)
	}
	// The validator's answer reaches the model as something it can read.
	if text, failed := callTool(t, session, "createScenario", map[string]any{
		"engagementId": id, "body": map[string]any{},
	}); !failed || !strings.Contains(text, "name") {
		t.Errorf("an invalid body (failed=%v): %s", failed, text)
	}
}

func TestMCPScopesBoundBothTheListAndTheCall(t *testing.T) {
	t.Parallel()
	server := newAuthServer(t)
	server.seedUser(t) // An administrator: only the scope stands in the way.
	created := server.createToken(t, server.signIn(t), authz.TokenScopeContentRead)
	session := server.mcpClient(t, created.Token)

	names := toolNames(t, session)
	if !names["listContentTechniques"] || !names["getCurrentUser"] {
		t.Errorf("a content:read token is offered %v", names)
	}
	for _, name := range []string{"createEngagement", "createCustomNote", "listReports", "deleteEngagement", "createServiceToken"} {
		if names[name] {
			t.Errorf("a content:read token is offered %s", name)
		}
	}

	text, failed := callTool(t, session, "createEngagement", map[string]any{
		"body": map[string]any{"name": "x", "attackVersion": "17.0"},
	})
	if !failed || !strings.Contains(text, string(gen.ProblemCodeForbidden)) {
		t.Errorf("createEngagement without the scope (failed=%v): %s", failed, text)
	}
}

func TestMCPOffersABoundTokenOnlyWhatABoundTokenCanDo(t *testing.T) {
	t.Parallel()
	server := newAuthServer(t)
	server.seedUser(t)
	const id = "0192f1a0-0000-7000-8000-00000000e0ac"
	seedEngagementOnly(t, server.db, id)

	body, err := json.Marshal(map[string]any{
		"name": "bound", "engagementId": id, "scopes": []string{"engagements:write", "content:read"},
		"expiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder := server.post(tokensPath, string(body), server.signIn(t))
	if recorder.Code != http.StatusCreated {
		t.Fatalf("creating the token = %d: %s", recorder.Code, recorder.Body)
	}
	session := server.mcpClient(t, decodeJSON[gen.CreatedServiceToken](t, recorder).Token)

	names := toolNames(t, session)
	for _, name := range []string{"createScenario", "createFinding", "getCurrentUser"} {
		if !names[name] {
			t.Errorf("a bound token is not offered %s", name)
		}
	}
	for _, name := range []string{"createEngagement", "listContentTechniques"} {
		if names[name] {
			t.Errorf("a bound token is offered %s", name)
		}
	}
	// What was offered works, and what was withheld really is refused.
	if text, failed := callTool(t, session, "createScenario", map[string]any{
		"engagementId": id, "body": map[string]any{"name": "x"},
	}); failed {
		t.Errorf("createScenario: %s", text)
	}
	if text, failed := callTool(t, session, "listContentTechniques", nil); !failed {
		t.Errorf("listContentTechniques was allowed: %s", text)
	}
}

// TestMCPHidesAnEngagementFromANonMember: the concealing 404, not a 403.
func TestMCPHidesAnEngagementFromANonMember(t *testing.T) {
	t.Parallel()
	server := newAuthServer(t)
	user := server.seedUser(t)
	created := server.createToken(t, server.signIn(t), authz.TokenScopeEngagementsRead)

	const id = "0192f1a0-0000-7000-8000-00000000e0aa"
	seedEngagementOnly(t, server.db, id)
	session := server.mcpClient(t, created.Token)

	if text, failed := callTool(t, session, "getEngagement", map[string]any{"engagementId": id}); failed {
		t.Fatalf("as an administrator: %s", text)
	}
	server.setPlatformRole(t, user.ID, authz.PlatformRoleMember)
	text, failed := callTool(t, session, "getEngagement", map[string]any{"engagementId": id})
	if !failed || !strings.Contains(text, string(gen.ProblemCodeNotFound)) {
		t.Errorf("after the owner was demoted (failed=%v): %s", failed, text)
	}
}

func TestMCPStopsWhenTheOwnerIsDisabled(t *testing.T) {
	t.Parallel()
	server := newAuthServer(t)
	user := server.seedUser(t)
	created := server.createToken(t, server.signIn(t), authz.TokenScopeEngagementsRead)
	session := server.mcpClient(t, created.Token)

	server.setStatus(t, user.ID, identity.StatusDisabled)
	if _, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "listEngagements"}); err == nil {
		t.Error("a disabled owner's token still calls tools")
	}
}

// TestMCPToolCallsAreLoggedAsTheirOperation: the log is how a leaked token's use
// is reconstructed, and "POST /mcp" says nothing about what was done.
func TestMCPToolCallsAreLoggedAsTheirOperation(t *testing.T) {
	t.Parallel()
	server := newAuthServer(t)
	server.seedUser(t)
	created := server.createToken(t, server.signIn(t), authz.TokenScopeEngagementsRead)

	request := mcpRequest(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"listEngagements","arguments":{}}}`)
	request.Header.Set("Authorization", "Bearer "+created.Token)
	request.Header.Set(RequestIDHeader, "pairs-the-lines")
	request.RemoteAddr = "203.0.113.9:4444"
	if recorder := do(server.handler, request); recorder.Code != http.StatusOK {
		t.Fatalf("tools/call = %d: %s", recorder.Code, recorder.Body)
	}

	paths, lines := map[string]bool{}, 0
	for _, line := range strings.Split(strings.TrimSpace(server.logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if message, ok := entry["msg"].(string); ok &&
			(strings.HasPrefix(message, "server ") || strings.HasPrefix(message, "session ")) {
			t.Errorf("the SDK's session narration is in the log: %s", line)
		}
		if entry["msg"] == "request" && entry["request_id"] == "pairs-the-lines" {
			if entry["client_ip"] != "203.0.113.9" {
				t.Errorf("client_ip = %v", entry["client_ip"])
			}
			path, ok := entry["path"].(string)
			if !ok {
				t.Fatalf("path = %v", entry["path"])
			}
			paths[path] = true
			lines++
		}
	}
	if lines != 2 || !paths[MCPPath] || !paths[BasePath+"/engagements"] {
		t.Errorf("logged %d request lines for %v, want one each for the message and the operation", lines, paths)
	}
	if strings.Contains(server.logs.String(), created.Token) {
		t.Error("the token is in the log")
	}
}

// TestAnMCPClientNeverGetsTheSPA: a page where a client probes for a stream or
// for OAuth metadata is a 200 it cannot parse.
func TestAnMCPClientNeverGetsTheSPA(t *testing.T) {
	t.Parallel()
	server := newAuthServerDeps(t, func(d *Deps) {
		d.UI = fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	})
	server.seedUser(t)
	created := server.createToken(t, server.signIn(t), authz.TokenScopeEngagementsRead)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		const metadata = "/.well-known/oauth-protected-resource"
		if got := do(server.handler, httptest.NewRequest(method, metadata, nil)).Code; got != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", method, metadata, got)
		}
		if got := do(server.handler, httptest.NewRequest(method, MCPPath, nil)).Code; got != http.StatusUnauthorized {
			t.Errorf("%s /mcp without a token = %d, want 401", method, got)
		}
		if got := server.withToken(method, MCPPath, created.Token).Code; got != http.StatusMethodNotAllowed {
			t.Errorf("%s /mcp = %d, want 405", method, got)
		}
	}
	if got := server.withToken(http.MethodDelete, MCPPath, created.Token).Code; got != http.StatusMethodNotAllowed {
		t.Errorf("DELETE /mcp = %d, want 405", got)
	}
}

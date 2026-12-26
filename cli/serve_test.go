package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/radarr-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

const (
	testToken  = "s3cret"
	testListen = ":8080"
)

// serving is how this tool serves with the settings given: under its own name, with its own variables named in a refusal.
func serving(o server.Options) server.Options {
	f := configureFlags(&cobra.Command{Use: toolName})
	o.Name, o.EnvPrefix = f.Serve.Name, f.Serve.EnvPrefix

	return o
}

// The health probe has to stay outside the auth check, or a container with a token configured never becomes healthy; the MCP endpoint is behind it,
// and a client sent away is told whose token it lacks.
func TestServeRoutes(t *testing.T) {
	t.Parallel()

	srv := mcp.NewServer(&mcp.Implementation{Name: toolName, Version: "test"}, nil)
	routes := server.Handler(srv, serving(server.Options{AuthToken: testToken}))

	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, server.HealthPath, http.NoBody))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Errorf("%s with a token configured = %d %q, want 200 ok", server.HealthPath, rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, server.Path, strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("%s without a token = %d, want 401", server.Path, rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") || !strings.Contains(got, toolName) {
		t.Errorf("WWW-Authenticate = %q, want a Bearer challenge naming radarr-mcp", got)
	}
}

// A client that connects is told what holds for every server in the family, which is go-kt's to say, and then what holds between this one's tools.
func TestServeInstructions(t *testing.T) {
	t.Parallel()

	told := server.Instructions(tools.Instructions...)
	if !strings.HasPrefix(told, server.DefaultInstructions) {
		t.Errorf("the instructions do not open with go-kt's: %q", told)
	}
	for _, own := range tools.Instructions {
		if !strings.Contains(told, own) {
			t.Errorf("the instructions leave out %q", own)
		}
	}
}

// --listen with no bearer token is an open port, so it is refused unless the operator said so in as many words, and the refusal names this tool's own
// variables.
func TestServeNeedsAnAuthToken(t *testing.T) {
	t.Parallel()

	if err := server.CheckAuth(serving(server.Options{Listen: testListen})); err == nil {
		t.Error("no token and no --allow-no-auth was not refused")
	} else if !strings.Contains(err.Error(), "RADARR_AUTH_TOKEN") || !strings.Contains(err.Error(), "RADARR_ALLOW_NO_AUTH") {
		t.Errorf("the refusal does not say how to fix it: %v", err)
	}
	if err := server.CheckAuth(serving(server.Options{Listen: testListen, AllowNoAuth: true})); err != nil {
		t.Errorf("--allow-no-auth was refused: %v", err)
	}
	if err := server.CheckAuth(serving(server.Options{Listen: testListen, AuthToken: testToken})); err != nil {
		t.Errorf("a token was refused: %v", err)
	}
}

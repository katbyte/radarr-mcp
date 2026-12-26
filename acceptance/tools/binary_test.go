//go:build acceptance

package tools_test

// The binary itself. Everything else in this suite drives the tools through an in-memory session, which runs the same server code but not the command
// around it: these start radarr-mcp as a client does, over stdio and over HTTP, and check what only the process can get wrong. Its flags, environment
// and settings file reaching the server, a stray line on stdout breaking the stdio stream, the bearer check on the endpoint, shutting down cleanly,
// and refusing to start with a message that says why.

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/radarr-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// binary is radarr-mcp built from this checkout, once for the run. runSuite gives it the secrets it must never write.
var binary = &acctest.Binary{Root: "../..", Name: "radarr-mcp", CoverPkg: "./tools/...,./sdk/...,./lib/...,./cli/..."}

// bearerToken is the token the HTTP test serves behind.
const bearerToken = "acceptance-bearer-not-a-real-token"

// radarrEnv is the environment a client would give the binary: the Radarr under test and its key, and nothing else of ours.
func radarrEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return acctest.BareEnv(t, append([]string{"RADARR_SERVER=" + os.Getenv("RADARR_SERVER"), "RADARR_TOKEN=" + os.Getenv("RADARR_TOKEN")}, extra...)...)
}

// toolsFor is what the server should list for a set of options, sorted.
func toolsFor(t *testing.T, opts tools.Options) []string {
	t.Helper()

	infos, err := tools.Describe(opts)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(infos))
	for _, info := range infos {
		names = append(names, info.Name)
	}
	slices.Sort(names)

	return names
}

// callOn calls a tool on a session and returns its structured result, checked against what the tool says it answers, as the suite's own calls are.
func callOn(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()

	out, err := acctest.Over(t.Context(), cs).Invoke(name, args)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func TestTheBinary(t *testing.T) {
	skipUnlessReady(t)

	t.Run("version and info", func(t *testing.T) {
		if out, stderr, err := binary.Run(t, "", acctest.BareEnv(t), "version"); err != nil || !strings.HasPrefix(out, "radarr-mcp ") {
			t.Errorf("version = %q, %v\n%s", out, err, stderr)
		}
		if out, stderr, err := binary.Run(t, "", radarrEnv(t), "info"); err != nil || !strings.HasPrefix(out, "Radarr ") || !strings.Contains(out, `root folder "`+messyRoot+`"`) {
			t.Errorf("info = %q, %v\n%s", out, err, stderr)
		}
	})

	t.Run("stdio", func(t *testing.T) {
		for _, c := range []struct {
			name string
			env  []string
			args []string
			want tools.Options
		}{
			{"the default", nil, nil, tools.Options{Toolsets: []string{"core"}}},
			{"toolsets from the environment", []string{"RADARR_TOOLSETS=all", "RADARR_ENABLE_WRITE=true", "RADARR_ENABLE_DELETE=true"}, nil, tools.Options{Toolsets: []string{"all"}, EnableWrite: true, EnableDelete: true}},
			{"writes from a flag", nil, []string{"--toolsets", "all", "--enable-write"}, tools.Options{Toolsets: []string{"all"}, EnableWrite: true}},
		} {
			t.Run(c.name, func(t *testing.T) {
				cs, _, stderr := binary.Stdio(t, "", radarrEnv(t, c.env...), append([]string{"serve"}, c.args...)...)
				if got, want := acctest.ToolNamesOf(t, cs), toolsFor(t, c.want); !slices.Equal(got, want) {
					t.Errorf("tools = %v\nwant %v\n%s", got, want, stderr)
				}
				// a real answer came back over stdout, uncorrupted
				if out := callOn(t, cs, "server_info", nil); acctest.Str(out["app"]) != "Radarr" || acctest.Num(t, out["movies"], "movies") == 0 {
					t.Errorf("server_info = %v", out)
				}
			})
		}

		t.Run("a write", func(t *testing.T) {
			cs, _, _ := binary.Stdio(t, "", radarrEnv(t, "RADARR_TOOLSETS=curation", "RADARR_ENABLE_WRITE=true"), "serve")
			t.Cleanup(func() { _, _ = suite.Invoke("movie_edit", map[string]any{"movie": "Arrival", "monitored": true}) })
			monitored := func(on bool) bool {
				callOn(t, cs, "movie_edit", map[string]any{"movie": "Arrival", "monitored": on})
				return acctest.BoolOf(callOn(t, cs, "movie_get", map[string]any{"movie": "Arrival"})["monitored"])
			}
			if monitored(false) || !monitored(true) {
				t.Error("movie_edit through the binary did not change whether Arrival is monitored")
			}
		})
	})

	t.Run("http", func(t *testing.T) {
		base, wrote, stop := binary.HTTP(t, "", radarrEnv(t, "RADARR_TOOLSETS=curation", "RADARR_AUTH_TOKEN="+bearerToken), "serve")

		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("/mcp without the token = HTTP %d, want 401", resp.StatusCode)
		}

		cs, err := mcp.NewClient(&mcp.Implementation{Name: "acceptance", Version: "0"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: acctest.Bearer(bearerToken)}}, nil)
		if err != nil {
			t.Fatalf("connecting to radarr-mcp: %v\n%s", err, wrote)
		}
		if got, want := acctest.ToolNamesOf(t, cs), toolsFor(t, tools.Options{Toolsets: []string{"curation"}}); !slices.Equal(got, want) {
			t.Errorf("tools = %v\nwant %v", got, want)
		}
		if got := findings(t, callOn(t, cs, "audit_year_mismatch", map[string]any{"root_folder": messyRoot})); !slices.Equal(got, []string{"Dune (1984)"}) {
			t.Errorf("audit_year_mismatch over HTTP = %v, want [Dune (1984)]", got)
		}
		_ = cs.Close()

		// asked to stop as a service manager does, it drains and exits cleanly
		if err := stop(15 * time.Second); err != nil {
			t.Errorf("stopping the server: %v\n%s", err, wrote)
		}
	})

	// the settings file is the one in the home folder, or the one --config names; one in the folder the binary is started in is not read
	t.Run("the settings file", func(t *testing.T) {
		named := filepath.Join(t.TempDir(), "settings")
		if err := os.WriteFile(named, []byte("SERVER="+os.Getenv("RADARR_SERVER")+"\nTOKEN="+os.Getenv("RADARR_TOKEN")+"\n"), 0o600); err != nil { //nolint:gosec // G703: a file in the test's own temporary folder
			t.Fatal(err)
		}
		if out, stderr, err := binary.Run(t, "", acctest.BareEnv(t), "info", "--config", named); err != nil || !strings.HasPrefix(out, "Radarr ") {
			t.Errorf("info with only --config = %q, %v\n%s", out, err, stderr)
		}

		home := t.TempDir()
		if err := os.Rename(named, filepath.Join(home, ".radarr-mcp")); err != nil {
			t.Fatal(err)
		}
		if out, stderr, err := binary.Run(t, "", []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}, "info"); err != nil || !strings.HasPrefix(out, "Radarr ") {
			t.Errorf("info with only the home folder's file = %q, %v\n%s", out, err, stderr)
		}
		if _, stderr, err := binary.Run(t, home, acctest.BareEnv(t), "info"); err == nil || !strings.Contains(stderr, "no Radarr to reach") {
			t.Errorf("info started beside a settings file, with none in home, ended %v having written %q; want it to have no Radarr", err, stderr)
		}
	})

	t.Run("refuses to start", func(t *testing.T) {
		for _, c := range []struct {
			name string
			env  []string
			args []string
			want string
		}{
			{"without an API key", acctest.BareEnv(t, "RADARR_SERVER="+os.Getenv("RADARR_SERVER")), []string{"serve"}, "no API key"},
			{"on a port without a bearer token", radarrEnv(t), []string{"serve", "--listen", "127.0.0.1:0"}, "--listen needs --auth-token"},
			{"asked to delete with writes off", radarrEnv(t, "RADARR_ENABLE_DELETE=true"), []string{"serve"}, "--enable-delete needs --enable-write"},
			{"with a flag long gone", radarrEnv(t), []string{"serve", "--read-only"}, "unknown flag: --read-only"},
			{"with plain http allowed two ways", radarrEnv(t, "RADARR_ALLOW_HTTP=true", "RADARR_ALLOW_HTTP_FOR=nas:7878"), []string{"serve"}, "narrows nothing"},
		} {
			t.Run(c.name, func(t *testing.T) {
				out, stderr, err := binary.Run(t, "", c.env, c.args...)
				if err == nil || !strings.Contains(stderr, c.want) {
					t.Errorf("exit %v, stderr %q: want a failure saying %q", err, stderr, c.want)
				}
				if out != "" {
					t.Errorf("a refused start wrote to stdout, which carries the protocol: %q", out)
				}
			})
		}
	})
}

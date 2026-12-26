package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/settings"
	"github.com/katbyte/pandorest/client"
	"github.com/spf13/cobra"
)

const (
	testServer = "https://nas:9898"
	testKey    = "Q_CFNjTuj7aj-not-a-real-key"
	testTool   = "movie_get"
	coreSet    = "core"
	listTool   = "tag_list"
	rescanTool = "movie_rescan"
	deleteTool = "movie_delete"
	// plainServer is a Radarr over plain http on another machine
	plainServer = "http://nas:7878"
	// plainPlace is where it is, as --allow-http-for takes it
	plainPlace = "nas:7878"
	// on is how a switch is turned on outside the command line
	on = "true"
)

// load reads a command line as the binary does and fills the rest of the settings from the environment given and the settings file in home. Reading
// the settings is go-kt's and tested there; what is tested here is that every setting of this tool is read that way.
func load(t *testing.T, home string, env map[string]string, args ...string) (*FlagData, error) {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	f.from.Home = home
	f.from.Getenv = func(name string) (string, bool) {
		value, set := env[name]

		return value, set
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}

	err := f.load(root)

	return f, err
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// A flag beats the environment, and the environment the settings file, for this tool's own settings and the ones every server shares.
func TestSettingsComeFromFlagsTheEnvironmentAndTheHomeFile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	write(t, home, ".radarr-mcp", "SERVER=https://from-file\nTOKEN="+testKey+"\nallow-http=true\nALLOW_HTTP_FOR="+plainPlace+", http://box:7878\nENABLE_WRITE=true\nTOOLSETS=curation, acquire\nLISTEN=:1\nAUTH_TOKEN=from-file\n")

	f, err := load(t, home, map[string]string{"RADARR_SERVER": "https://from-env", "RADARR_AUTH_TOKEN": "from-env", "RADARR_ENABLE_DELETE": on, "RADARR_ASK": on, "RADARR_DENY_TOOLS": "*_delete", "RADARR_ALLOW_NO_AUTH": on}, "--server", testServer, "--allow-tools", testTool)
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != testServer || f.Token != testKey || !f.Plain.Allow || !slices.Equal(f.Plain.For, []string{plainPlace, "http://box:7878"}) {
		t.Errorf("this tool's settings: server %q, key from the file %t, plain http %t, for %q", f.Server, f.Token == testKey, f.Plain.Allow, f.Plain.For)
	}
	if !f.Tools.EnableWrite || !f.Tools.EnableDelete || !f.Tools.Ask || !slices.Equal(f.Tools.Toolsets, []string{"curation", "acquire"}) || !slices.Equal(f.Tools.Allow, []string{testTool}) || !slices.Equal(f.Tools.Deny, []string{"*_delete"}) {
		t.Errorf("which tools = %+v", f.Tools)
	}
	if f.Serve.Listen != ":1" || f.Serve.AuthToken != "from-env" || !f.Serve.AllowNoAuth || f.Serve.Name != toolName || f.Serve.EnvPrefix != envPrefix {
		t.Errorf("how it serves = %+v", f.Serve)
	}
}

// With no settings file and nothing in the environment, nothing is set: the tool only reads, over stdio.
func TestNothingIsSetByDefault(t *testing.T) {
	t.Parallel()

	f, err := load(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != "" || f.Token != "" || f.Plain.Allow || len(f.Plain.For) != 0 || f.Tools.EnableWrite || f.Tools.EnableDelete || f.Tools.Ask || len(f.Tools.Toolsets) != 0 || f.Serve.Listen != "" || f.Serve.AllowNoAuth {
		t.Errorf("flags = %+v, want nothing set", f)
	}
}

// --config names a settings file to read in place of the one in home, and a name in either that is no setting stops the start, as a LOG that is no
// level does. --read-only was a setting once: a file that still holds it is told so, not left to do nothing. A line that is no NAME=value is never
// repeated: it may hold the key.
func TestTheSettingsFile(t *testing.T) {
	t.Parallel()

	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, home, ".radarr-mcp", "SERVER=https://from-home\nTOKEN=from-home\n")
	named := write(t, elsewhere, "work", "SERVER=https://from-named\n")

	for name, how := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"the flag":     {nil, []string{"--config", named}},
		"the variable": {map[string]string{"RADARR_CONFIG": named}, nil},
	} {
		if f, err := load(t, home, how.env, how.args...); err != nil || f.Server != "https://from-named" || f.Token != "" {
			t.Errorf("a file named by %s: server %q, key set %t, %v; want the named file alone", name, f.Server, f.Token != "", err)
		}
	}

	for name, body := range map[string]string{"READ_ONLY": "SERVER=" + testServer + "\nREAD_ONLY=true\n", "ENABLE_WRITES": "ENABLE_WRITES=true\nTOKEN=" + testKey + "\n"} {
		wrong := t.TempDir()
		path := write(t, wrong, ".radarr-mcp", body)
		if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), name+" in "+path+" names no setting") || strings.Contains(err.Error(), testKey) {
			t.Errorf("a file holding %s: %v, want the start stopped naming it and the file", name, err)
		}
	}

	// how much is logged is a setting like any other, and a word that is no level stops the start; warn is the level tests already log at
	logs := t.TempDir()
	write(t, logs, ".radarr-mcp", "LOG=warn\n")
	if _, err := load(t, logs, nil); err != nil {
		t.Errorf("a LOG line = %v, want it read", err)
	}
	write(t, logs, ".radarr-mcp", "LOG=loud\n")
	if _, err := load(t, logs, nil); err == nil || !strings.Contains(err.Error(), "is not a value --log takes") {
		t.Errorf("LOG=loud = %v, want the start stopped", err)
	}

	wrong := t.TempDir()
	write(t, wrong, ".radarr-mcp", "SERVER="+testServer+"\n"+testKey+"\n")
	if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), "each line is NAME=value") || strings.Contains(err.Error(), testKey) {
		t.Errorf("a line with no name = %v, want it refused without the line", err)
	}
}

// NewClient is where a missing server or API key is caught, before anything tries to talk to Radarr.
func TestNewClientValidation(t *testing.T) {
	t.Parallel()

	if _, err := (&FlagData{}).NewClient(); err == nil {
		t.Error("a client with no server should be refused")
	}
	if _, err := (&FlagData{Server: testServer}).NewClient(); err == nil {
		t.Error("a client with no API key should be refused")
	}
	if _, err := (&FlagData{Server: "nas:7878", Token: "t"}).NewClient(); err == nil {
		t.Error("a server with no scheme should be refused")
	}
	if _, err := (&FlagData{Server: testServer, Token: "t"}).NewClient(); err != nil {
		t.Errorf("a complete configuration was refused: %v", err)
	}
}

// A Radarr over plain http is refused, as the API key would cross the network where anything on the way can read it, and the refusal says how to
// allow that one or any; one on this machine needs nothing said. --allow-http-for allows the Radarr it names, whatever its path, and no other.
func TestPlainHTTPIsRefusedUnlessAllowed(t *testing.T) {
	t.Parallel()

	reach := func(server string, plain settings.PlainHTTP) error {
		_, err := (&FlagData{Server: server, Token: testKey, Plain: plain, from: settings.From{Prefix: envPrefix}}).NewClient()

		return err
	}

	err := reach(plainServer, settings.PlainHTTP{})
	if !errors.Is(err, client.ErrPlainHTTP) || !strings.Contains(err.Error(), "--allow-http-for "+plainPlace+" (RADARR_ALLOW_HTTP_FOR)") || !strings.Contains(err.Error(), "--allow-http (RADARR_ALLOW_HTTP=true)") || strings.Contains(err.Error(), testKey) {
		t.Errorf("plain http = %v, want it refused, saying how to allow it", err)
	}
	if err := reach(plainServer, settings.PlainHTTP{Allow: true}); err != nil {
		t.Errorf("plain http with --allow-http = %v", err)
	}
	if err := reach("http://127.0.0.1:7878", settings.PlainHTTP{}); err != nil {
		t.Errorf("plain http on this machine = %v", err)
	}

	if err := reach(plainServer+"/radarr", settings.PlainHTTP{For: []string{"box:7878", plainServer}}); err != nil {
		t.Errorf("plain http to a Radarr --allow-http-for names = %v", err)
	}
	if err := reach(plainServer, settings.PlainHTTP{For: []string{"nas:7879"}}); !errors.Is(err, client.ErrPlainHTTP) {
		t.Errorf("plain http to a Radarr --allow-http-for leaves out = %v, want it refused", err)
	}
}

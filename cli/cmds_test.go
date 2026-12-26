package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	coreTool  = "movie_get"
	auditTool = "audit_runtime"
	cmdServe  = "serve"
	cmdInfo   = "info"
	deletes   = "--enable-delete"
)

// isolate keeps a developer's own settings out of a run: with a real server configured in ~/.radarr-mcp or the environment, info would connect to it.
func isolate(t *testing.T, home string) {
	t.Helper()

	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())

	// a variable set to nothing is one not set
	f := configureFlags(&cobra.Command{Use: toolName})
	f.flags.VisitAll(func(flag *pflag.Flag) { t.Setenv(f.from.EnvName(flag.Name), "") })
}

// run executes the command tree the binary builds, beside an empty home folder, and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	return runAt(t, t.TempDir(), args...)
}

// runAt is run beside a home folder of the test's own, for one with a settings file in it.
func runAt(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()

	isolate(t, home)

	return execute(t, args...)
}

// execute runs the command tree where the test already is.
func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()

	root := Make()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestMakeBuildsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{cmdServe, cmdInfo, "version", "tools", "--config"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from --help:\n%s", want, out)
		}
	}

	out, err = run(t)
	if err != nil || !strings.Contains(out, "radarr-mcp help") {
		t.Errorf("bare invocation = %q, %v", out, err)
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "radarr-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A command that talks to Radarr refuses to start without a server and key, before any connection is attempted, and says what is missing; and one
// that could only serve what it should not is refused as well, as is plain http asked for in a way that contradicts itself. No refusal repeats the
// key.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestCommandsNeedARadarr(t *testing.T) {
	reach := []string{"--server", testServer, "--token", testKey}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"info with nothing":              {[]string{cmdInfo}, "no Radarr to reach"},
		"serve with no key":              {[]string{cmdServe, "--server", testServer}, "no API key"},
		"serve over http with no bearer": {slices.Concat([]string{cmdServe}, reach, []string{"--listen", "127.0.0.1:0"}), "RADARR_AUTH_TOKEN"},
		"serve deleting without writing": {slices.Concat([]string{cmdServe}, reach, []string{deletes}), deletes + " needs --enable-write"},
		"serve asking without writing":   {slices.Concat([]string{cmdServe}, reach, []string{"--ask"}), "--ask needs --enable-write"},
		"serve with a flag long gone":    {slices.Concat([]string{cmdServe}, reach, []string{"--read-only"}), "unknown flag: --read-only"},
		"info with both plain http ways": {slices.Concat([]string{cmdInfo}, reach, []string{"--allow-http", "--allow-http-for", plainPlace}), "narrows nothing"},
		"info with https as plain http":  {slices.Concat([]string{cmdInfo}, reach, []string{"--allow-http-for", testServer}), "lists an address that is not plain http"},
	} {
		_, err := run(t, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s = %v, want an error saying %q", name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), testKey) {
			t.Errorf("%s repeats the key given: %v", name, err)
		}
	}
}

// `radarr-mcp tools` needs no server, so it has to work with nothing configured - which is also what makes it the one command a test can drive end to
// end.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommand(t *testing.T) {
	out, err := run(t, "tools")
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// the default is core, so those are listed and nothing else is
	for _, want := range []string{"core", "server_info", "movie_list", coreTool} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from `tools`:\n%s", want, out)
		}
	}
	if strings.Contains(out, auditTool) {
		t.Error("an audit tool is listed by default; the default is core")
	}
	// and it says how to get more
	for _, want := range []string{"toolsets:", "families:", "--toolsets all", "--enable-write", "--enable-delete"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from the footer:\n%s", want, out)
		}
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandToolsets(t *testing.T) {
	out, err := run(t, "tools", "--toolsets", "curation", "-q")
	if err != nil {
		t.Fatalf("tools --toolsets curation: %v", err)
	}
	lines := strings.Fields(out)
	if len(lines) < 20 {
		t.Errorf("curation listed %d tools, want the whole set", len(lines))
	}
	if !slices.Contains(lines, auditTool) || !slices.Contains(lines, coreTool) {
		t.Errorf("curation, with core beside it, listed %v", lines)
	}

	// -q prints names only, so nothing should carry a description
	if strings.Contains(out, "read ") || strings.Contains(out, "Find ") {
		t.Errorf("-q printed more than names:\n%s", out)
	}

	out, err = run(t, "tools", "--toolsets", "all")
	if err != nil {
		t.Fatalf("tools --toolsets all: %v", err)
	}
	if strings.Contains(out, "movie_edit") || !strings.Contains(out, auditTool) {
		t.Errorf("--toolsets all without --enable-write did not list only the reads:\n%s", out)
	}

	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", deletes)
	if err != nil {
		t.Fatalf("tools --toolsets all --enable-write --enable-delete: %v", err)
	}
	if !strings.Contains(out, "movie_edit") || !strings.Contains(out, "movie_delete") || strings.Contains(out, "are hidden") {
		t.Errorf("--enable-write --enable-delete did not list the writes and deletes:\n%s", out)
	}

	if _, err := run(t, "tools", deletes); err == nil || !strings.Contains(err.Error(), deletes+" needs --enable-write") {
		t.Errorf("--enable-delete alone = %v, want it refused", err)
	}
}

// --ask marks the writes it loads, loads no delete without --enable-delete, and needs --enable-write.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandAsk(t *testing.T) {
	out, err := run(t, "tools", "--toolsets", "acquire", "--enable-write", "--ask")
	if err != nil {
		t.Fatalf("tools --ask: %v", err)
	}
	if !strings.Contains(out, "(asks first)") || strings.Contains(out, "movie_delete") {
		t.Errorf("--ask did not mark the writes, or loaded a delete:\n%s", out)
	}

	if _, err := run(t, "tools", "--ask"); err == nil || !strings.Contains(err.Error(), "--ask needs --enable-write") {
		t.Errorf("--ask alone = %v, want it refused", err)
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandRejectsAnUnknownToolset(t *testing.T) {
	_, err := run(t, "tools", "--toolsets", "nope")
	if err == nil {
		t.Fatal("an unknown toolset should fail the command")
	}
	if !strings.Contains(err.Error(), "curation") {
		t.Errorf("the error should name the valid sets: %v", err)
	}
}

// Every command that reads a setting reads the one in the home folder, and never one in the folder it is started in, which anything left in a project
// could fill. A name there that is no setting stops each of them, with no list of flags after it, but not version, which reads none.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestCommandsReadTheSettingsFile(t *testing.T) {
	home := t.TempDir()
	write(t, home, ".radarr-mcp", "TOOLSETS=curation\n")
	if out, err := runAt(t, home, "tools", "-q"); err != nil || !slices.Contains(strings.Fields(out), auditTool) {
		t.Errorf("tools beside a file naming the curation set listed %q, %v", out, err)
	}

	// runAt starts in an empty folder, so a file is written there to show it is not read
	isolate(t, t.TempDir())
	write(t, ".", ".radarr-mcp", "TOOLSETS=curation\n")
	if out, err := execute(t, "tools", "-q"); err != nil || slices.Contains(strings.Fields(out), auditTool) {
		t.Errorf("a settings file in the folder started in was read: %v\n%s", err, out)
	}

	wrong := t.TempDir()
	path := write(t, wrong, ".radarr-mcp", "SERVER="+testServer+"\nREAD_ONLY=true\n")
	for _, args := range [][]string{{"tools"}, {cmdInfo}, {cmdServe}} {
		if out, err := runAt(t, wrong, args...); err == nil || !strings.Contains(err.Error(), "READ_ONLY in "+path+" names no setting") || strings.Contains(out, "Usage:") {
			t.Errorf("%v beside a file with a name that is no setting = %v, want the start stopped, said alone:\n%s", args, err, out)
		}
	}
	if out, err := runAt(t, wrong, "version"); err != nil || !strings.HasPrefix(out, "radarr-mcp ") {
		t.Errorf("version beside a wrong settings file = %q, %v", out, err)
	}
}

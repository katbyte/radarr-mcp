package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/radarr-mcp/tools"
)

// names is the tools the binary would register for a choice of tools, as the flags give it.
func names(t *testing.T, sel registry.Selection) []string {
	t.Helper()

	opts, err := (&FlagData{Tools: sel}).ToolOptions()
	if err != nil {
		t.Fatal(err)
	}
	got, err := tools.Describe(opts)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(got))
	for _, ti := range got {
		out = append(out, ti.Name)
	}

	return out
}

// The binary registers core and nothing else unless asked, so a client that just points radarr-mcp at a server does not spend thousands of tokens of
// context on tools it will not call, and none of them changes anything.
func TestDefaultToolsetsIsCore(t *testing.T) {
	t.Parallel()

	opts, err := (&FlagData{}).ToolOptions()
	if err != nil || !slices.Equal(opts.Toolsets, []string{coreSet}) || opts.EnableWrite {
		t.Errorf("default options = %+v, %v, want core, reads only", opts, err)
	}

	want := slices.Clone(tools.Toolsets[coreSet])
	slices.Sort(want)
	if got := names(t, registry.Selection{}); !slices.Equal(got, want) {
		t.Errorf("default registered %v, want %v", got, want)
	}
}

// An allow list asks for tools as toolsets do. On its own it is only the tools it names: the default set is for a binary told nothing, and would
// otherwise be added to every allow list. Beside toolsets it adds to them, "these sets and this tool as well". It gets nothing past the gates.
func TestAnAllowListAsksForTools(t *testing.T) {
	t.Parallel()

	if got := names(t, registry.Selection{EnableWrite: true, Allow: []string{rescanTool}}); !slices.Equal(got, []string{rescanTool}) {
		t.Errorf("--allow-tools movie_rescan registered %v, want that tool alone", got)
	}

	core := slices.Clone(tools.Toolsets[coreSet])
	slices.Sort(core)
	want := slices.Sorted(slices.Values(append(slices.Clone(core), rescanTool)))
	if got := names(t, registry.Selection{EnableWrite: true, Toolsets: []string{coreSet}, Allow: []string{rescanTool}}); !slices.Equal(got, want) {
		t.Errorf("--toolsets core --allow-tools movie_rescan registered %v, want core and the rescan", got)
	}

	// and what narrows a set is a deny list
	if got := names(t, registry.Selection{Toolsets: []string{coreSet}, Deny: []string{"movie_*"}}); len(got) == 0 || len(got) >= len(core) || slices.ContainsFunc(got, func(n string) bool { return strings.HasPrefix(n, "movie_") }) {
		t.Errorf("--toolsets core --deny-tools 'movie_*' registered %v, want core without its film tools", got)
	}

	if got := names(t, registry.Selection{Allow: []string{deleteTool, rescanTool, listTool}}); !slices.Equal(got, []string{listTool}) {
		t.Errorf("an allow list, with writes off, registered %v, want the one read tool it names", got)
	}
	if got := names(t, registry.Selection{EnableWrite: true, Allow: []string{deleteTool, listTool}}); !slices.Equal(got, []string{listTool}) {
		t.Errorf("an allow list naming a delete tool, with deletes off, registered %v", got)
	}
	if got := names(t, registry.Selection{EnableWrite: true, EnableDelete: true, Allow: []string{deleteTool, listTool}}); !slices.Equal(got, []string{deleteTool, listTool}) {
		t.Errorf("an allow list naming a delete tool, with deletes on, registered %v", got)
	}
}

// An explicit --toolsets replaces the default rather than adding to it, the other flags reach the options, and deletes or asking with writes off are
// refused in this tool's words.
func TestToolOptions(t *testing.T) {
	t.Parallel()

	f := FlagData{Tools: registry.Selection{Toolsets: []string{"all"}, EnableWrite: true, EnableDelete: true, Ask: true, Allow: []string{"a"}, Deny: []string{"b"}}}
	opts, err := f.ToolOptions()
	if err != nil || !slices.Equal(opts.Toolsets, []string{"all"}) || !opts.EnableWrite || !opts.EnableDelete || !opts.Ask || len(opts.Allow) != 1 || len(opts.Deny) != 1 {
		t.Errorf("options lost a flag: %+v, %v", opts, err)
	}

	for alone, sel := range map[string]registry.Selection{deletes: {EnableDelete: true}, "--ask": {Ask: true}} {
		if _, err := (&FlagData{Tools: sel}).ToolOptions(); err == nil || !strings.Contains(err.Error(), alone+" needs --enable-write (RADARR_ENABLE_WRITE=true)") {
			t.Errorf("%s with writes off = %v", alone, err)
		}
	}
}

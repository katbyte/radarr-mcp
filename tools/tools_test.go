package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/radarr-mcp/sdk/radarr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestClient(t *testing.T) *radarr.Client {
	t.Helper()

	c, err := radarr.New("http://127.0.0.1:1", "test")
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func register(t *testing.T, opts Options) []string {
	t.Helper()

	names, err := RegisterAll(testServer(), newTestClient(t), opts)
	if err != nil {
		t.Fatal(err)
	}

	return names
}

func TestRegisterAllKinds(t *testing.T) {
	t.Parallel()

	all := register(t, Options{EnableWrite: true, EnableDelete: true})
	writes := register(t, Options{EnableWrite: true})
	reads := register(t, Options{})

	if len(all) <= len(writes) || len(writes) <= len(reads) || len(reads) == 0 {
		t.Fatalf("counts all=%d writes=%d reads=%d", len(all), len(writes), len(reads))
	}
	for _, name := range []string{"movie_delete", "moviefile_delete"} {
		if slices.Contains(writes, name) {
			t.Errorf("%s registered without --enable-delete", name)
		}
		if !slices.Contains(all, name) {
			t.Errorf("%s missing with --enable-delete", name)
		}
	}
	for _, name := range reads {
		for _, suffix := range []string{"_add", "_edit", "_delete", "_create", "_rename", "_remove", "_refresh", "_rescan", "_run", "_grab", "_download", "_apply", "_mark_failed"} {
			if strings.HasSuffix(name, suffix) && name != "audit_naming" {
				t.Errorf("%s registered without --enable-write", name)
			}
		}
	}
	for _, name := range EssentialTools {
		if !slices.Contains(writes, name) {
			t.Errorf("essential tool %s does not exist", name)
		}
	}
	if !slices.IsSorted(writes) {
		t.Error("registered names not sorted")
	}

	if _, err := RegisterAll(testServer(), newTestClient(t), Options{EnableDelete: true}); err == nil || !strings.Contains(err.Error(), "--enable-delete needs --enable-write") {
		t.Errorf("deletes without writes = %v, want them refused", err)
	}
}

func TestRegisterAllFilters(t *testing.T) {
	t.Parallel()

	got := register(t, Options{EnableWrite: true, Allow: []string{"essential"}})
	want := slices.Clone(EssentialTools)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("essential = %v", got)
	}

	got = register(t, Options{EnableWrite: true, Allow: []string{"movie_*,tag_list"}, Deny: []string{"*_rescan"}})
	for _, name := range got {
		if !strings.HasPrefix(name, "movie_") && name != "tag_list" {
			t.Errorf("unexpected %s", name)
		}
		if name == "movie_rescan" {
			t.Error("denied tool registered")
		}
	}
	if !slices.Contains(got, "movie_list") || !slices.Contains(got, "tag_list") {
		t.Errorf("allow list not honoured: %v", got)
	}

	// movie_* stops at the underscore: a film's file is another resource
	if slices.Contains(got, "moviefile_edit") {
		t.Errorf("movie_* reached moviefile_edit: %v", got)
	}

	// the documented way to turn every deleting tool off has to reach both
	got = register(t, Options{EnableWrite: true, EnableDelete: true, Deny: []string{"*_delete"}})
	for _, name := range []string{"movie_delete", "moviefile_delete", "tag_delete", "rootfolder_delete"} {
		if slices.Contains(got, name) {
			t.Errorf("%s registered with *_delete denied", name)
		}
	}

	if _, err := RegisterAll(testServer(), newTestClient(t), Options{Allow: []string{"bogus_*"}}); err == nil {
		t.Error("unknown allow pattern accepted")
	}
	if _, err := RegisterAll(testServer(), newTestClient(t), Options{Deny: []string{"nope"}}); err == nil {
		t.Error("unknown deny pattern accepted")
	}
}

// Each tool's schemas are built on its first call, so one only building can fault would fail a caller: every tool is built here instead.
func TestSchemasBuild(t *testing.T) {
	t.Parallel()

	if err := queuedFor(newTestClient(t), Options{}).queued().CheckSchemas(); err != nil {
		t.Fatal(err)
	}
}

// Beside toolsets an allow list adds the tools it names to them, these sets and these tools as well, whatever set holds them; on its own it is only
// the tools it names, with no core put beside it. It gets nothing past the read-only switch or the delete gate, and a set is narrowed with a deny
// list.
func TestAnAllowListBesideToolsets(t *testing.T) {
	t.Parallel()

	with := func(base []string, more ...string) []string {
		out := slices.Clone(base)
		for _, name := range more {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		slices.Sort(out)

		return out
	}
	core := register(t, Options{Toolsets: []string{"core"}})

	// core and the essential five, two of which no part of core is
	if got, want := register(t, Options{EnableWrite: true, Toolsets: []string{"core"}, Allow: []string{"essential"}}), with(core, EssentialTools...); !slices.Equal(got, want) || !slices.Contains(got, "movie_add") || !slices.Contains(got, "queue_list") {
		t.Errorf("essential beside core = %v, want %v", got, want)
	}
	// a pattern adds every tool it names, and nothing else comes with them
	if got, want := register(t, Options{EnableWrite: true, Toolsets: []string{"core"}, Allow: []string{"tag_*"}}), with(core, "tag_create", "tag_delete", "tag_list", "tag_rename"); !slices.Equal(got, want) {
		t.Errorf("tag_* beside core = %v, want %v", got, want)
	}
	// a tool of another set's, by name
	if got, want := register(t, Options{EnableWrite: true, Toolsets: []string{"acquire"}, Allow: []string{"task_list"}}), with(register(t, Options{EnableWrite: true, Toolsets: []string{"acquire"}}), "task_list"); !slices.Equal(got, want) {
		t.Errorf("task_list beside acquire = %v, want %v", got, want)
	}

	// naming a tool does not get it past the delete gate or the write switch
	if got := register(t, Options{EnableWrite: true, Toolsets: []string{"core"}, Allow: []string{"movie_delete"}}); !slices.Equal(got, core) {
		t.Errorf("movie_delete beside core, deletes not enabled = %v, want core alone", got)
	}
	if got := register(t, Options{Toolsets: []string{"core"}, Allow: []string{"movie_delete"}, EnableWrite: true, EnableDelete: true}); !slices.Equal(got, with(core, "movie_delete")) {
		t.Errorf("movie_delete beside core, deletes enabled = %v", got)
	}
	if got := register(t, Options{Toolsets: []string{"core"}, Allow: []string{"movie_rescan"}}); !slices.Equal(got, core) {
		t.Errorf("movie_rescan beside core, writes not enabled = %v, want core alone", got)
	}

	// on its own an allow list is the whole of what loads
	if got := register(t, Options{Allow: []string{"task_list"}}); !slices.Equal(got, []string{"task_list"}) {
		t.Errorf("task_list alone = %v", got)
	}
	// and a set is narrowed by denying, which takes from whatever asked
	narrowed := register(t, Options{EnableWrite: true, Toolsets: []string{"acquire"}, Allow: []string{"task_list"}, Deny: []string{"exclusion_*", "task_*"}})
	if slices.ContainsFunc(narrowed, func(n string) bool { return strings.HasPrefix(n, "exclusion_") || strings.HasPrefix(n, "task_") }) || !slices.Contains(narrowed, "release_search") {
		t.Errorf("acquire and task_list, exclusion_* and task_* denied = %v", narrowed)
	}
}

// Every tool belongs to exactly one toolset, every toolset names only real tools, and core comes along with whatever else is asked for.
func TestToolsetsPartition(t *testing.T) {
	t.Parallel()

	all := register(t, Options{EnableWrite: true, EnableDelete: true})
	seen := map[string]string{}
	for set, members := range Toolsets {
		for _, m := range members {
			if !slices.Contains(all, m) {
				t.Errorf("toolset %s names %s, which is not a tool", set, m)
			}
			if prev, dup := seen[m]; dup {
				t.Errorf("%s is in both %s and %s", m, prev, set)
			}
			seen[m] = set
		}
	}
	for _, name := range all {
		if seen[name] == "" {
			t.Errorf("%s belongs to no toolset", name)
		}
	}

	got := register(t, Options{EnableWrite: true, Toolsets: []string{"organise"}})
	for _, core := range Toolsets["core"] {
		if !slices.Contains(got, core) {
			t.Errorf("core tool %s missing when only organise was asked for", core)
		}
	}
	for _, name := range got {
		if seen[name] != "core" && seen[name] != "organise" {
			t.Errorf("%s (%s) registered for --toolsets organise", name, seen[name])
		}
	}

	// a resource family is every tool with that prefix, plus core
	got = register(t, Options{EnableWrite: true, Toolsets: []string{"tag"}})
	for _, name := range got {
		if !strings.HasPrefix(name, "tag_") && seen[name] != "core" {
			t.Errorf("%s registered for the tag family", name)
		}
	}
	if !slices.Contains(got, "tag_list") {
		t.Errorf("the tag family lacks tag_list: %v", got)
	}

	// all is everything the kind gates allow
	if got = register(t, Options{EnableWrite: true, Toolsets: []string{"all"}}); len(got) != len(register(t, Options{EnableWrite: true})) {
		t.Errorf("all registered %d tools, want %d", len(got), len(register(t, Options{EnableWrite: true})))
	}

	if _, err := RegisterAll(testServer(), newTestClient(t), Options{Toolsets: []string{"nope"}}); err == nil {
		t.Error("unknown toolset accepted")
	} else if !strings.Contains(err.Error(), "curation") || !strings.Contains(err.Error(), "rootfolder") {
		t.Errorf("the error should name the sets and families: %v", err)
	}
}

// The default set is read-only and small: a client that just points radarr-mcp at a server spends its context on finding films, not on tools it will
// not call.
func TestCoreIsReadOnly(t *testing.T) {
	t.Parallel()

	infos, err := Describe(Options{Toolsets: []string{"core"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, ti := range infos {
		if ti.Kind != "read" {
			t.Errorf("%s is a %s tool in core", ti.Name, ti.Kind)
		}
	}
	if len(infos) != len(Toolsets["core"]) {
		t.Errorf("core registered %d tools, want %d", len(infos), len(Toolsets["core"]))
	}
}

// A session reads the tools it loaded and follows where they point, so a tool names only tools that load with it: its own set's, or core's, which
// comes with every set. A core tool loads on its own by default, so it names only core tools.
func TestToolsetsNameOnlyWhatTheyLoad(t *testing.T) {
	t.Parallel()

	all := register(t, Options{EnableWrite: true, EnableDelete: true})
	set := map[string]string{}
	for name, members := range Toolsets {
		for _, m := range members {
			set[m] = name
		}
	}
	res, err := session(t, newFakeRadarr(t), Options{EnableWrite: true, EnableDelete: true}).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	word := regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)
	for _, tool := range res.Tools {
		// the description and the input and output schemas' own descriptions
		raw, err := json.Marshal(tool)
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range word.FindAllString(string(raw), -1) {
			if ref == tool.Name || !slices.Contains(all, ref) {
				continue
			}
			if set[ref] != "core" && set[ref] != set[tool.Name] {
				t.Errorf("%s (%s) names %s, which only %s loads", tool.Name, set[tool.Name], ref, set[ref])
			}
		}
	}
}

// Every tool tells a client what it changes, without the client reading the text: a read tool says it changes nothing, every write tool says whether
// it can take away what was there and whether a repeat changes more, from its own entry rather than its kind, and every delete is destructive. The
// ones that can remove or overwrite, and would read as harmless marked like the rest, are named.
func TestEveryWriteToolIsHinted(t *testing.T) {
	t.Parallel()

	listed, err := session(t, newFakeRadarr(t), Options{EnableWrite: true, EnableDelete: true}).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	described, err := Describe(Options{Toolsets: []string{"all"}, EnableWrite: true, EnableDelete: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, ti := range described {
		kinds[ti.Name] = ti.Kind
	}
	seen := map[string]bool{}
	for _, tool := range listed.Tools {
		a := tool.Annotations
		if a == nil || a.DestructiveHint == nil {
			t.Errorf("%s has no annotations", tool.Name)
			continue
		}
		switch kinds[tool.Name] {
		case "read":
			if !a.ReadOnlyHint || *a.DestructiveHint {
				t.Errorf("%s: read-only %v, destructive %v", tool.Name, a.ReadOnlyHint, *a.DestructiveHint)
			}
		case "write":
			seen[tool.Name] = true
			h, ok := toolHints[tool.Name]
			if !ok {
				t.Errorf("%s is a write tool with no hints of its own", tool.Name)
				continue
			}
			if a.ReadOnlyHint || *a.DestructiveHint == h.Additive || a.IdempotentHint != h.Idempotent || h.WritesHere {
				t.Errorf("%s: read-only %v, destructive %v, idempotent %v; want %+v", tool.Name, a.ReadOnlyHint, *a.DestructiveHint, a.IdempotentHint, h)
			}
		case "delete":
			if a.ReadOnlyHint || !*a.DestructiveHint {
				t.Errorf("%s deletes: read-only %v, destructive %v", tool.Name, a.ReadOnlyHint, *a.DestructiveHint)
			}
		default:
			t.Errorf("%s has no kind", tool.Name)
		}
		if tool.OutputSchema == nil {
			t.Errorf("%s has no output schema", tool.Name)
		}
	}
	for name := range toolHints {
		if !seen[name] {
			t.Errorf("toolHints names %s, which is no write tool", name)
		}
	}
	for _, name := range []string{"movie_edit", "movie_rescan", "movie_rename", "movie_download", "release_grab", "import_apply", "queue_remove", "tag_delete", "rootfolder_delete", "task_run"} {
		if h, ok := toolHints[name]; !ok || h.Additive {
			t.Errorf("%s can remove or overwrite what was there, and is marked additive", name)
		}
	}
	for _, name := range []string{"movie_add", "tag_create", "exclusion_add", "rootfolder_add", "server_backup_create"} {
		if !toolHints[name].Additive {
			t.Errorf("%s only ever adds, and no longer says so", name)
		}
	}
}

// Describe reports the same selection RegisterAll makes, with its kinds and sets, and needs no server.
func TestDescribe(t *testing.T) {
	t.Parallel()

	list, err := Describe(Options{Toolsets: []string{"curation"}, EnableWrite: true, EnableDelete: true})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(list))
	kinds := map[string]string{}
	for _, ti := range list {
		names = append(names, ti.Name)
		kinds[ti.Name] = ti.Kind
		if ti.Toolset != "core" && ti.Toolset != "curation" {
			t.Errorf("%s reported in %s", ti.Name, ti.Toolset)
		}
		if ti.Description == "" {
			t.Errorf("%s has no description", ti.Name)
		}
	}
	want := register(t, Options{Toolsets: []string{"curation"}, EnableWrite: true, EnableDelete: true})
	if !slices.Equal(names, want) {
		t.Errorf("Describe = %v\nRegisterAll = %v", names, want)
	}
	if kinds["audit_all"] != "read" || kinds["movie_edit"] != "write" {
		t.Errorf("kinds = %v", kinds)
	}
	if _, err := Describe(Options{Allow: []string{"nope"}}); err == nil {
		t.Error("Describe accepted a pattern that matches nothing")
	}

	if fam := FamilyNames(); !slices.Contains(fam, "audit") || !slices.Contains(fam, "movie") {
		t.Errorf("families = %v", fam)
	}
	if sets := ToolsetNames(); !slices.Contains(sets, "core") || !slices.IsSorted(sets) {
		t.Errorf("toolset names = %v", sets)
	}
}

// A handler that panics answers its call with an error naming the tool and logs the stack, rather than ending the session: the next call is served.
func TestAPanicInAToolIsAnErrorNotACrash(t *testing.T) {
	t.Parallel()

	var (
		mu     sync.Mutex
		logged strings.Builder
	)
	r := &registry{client: newTestClient(t), errorLog: func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintf(&logged, format, args...)
	}}
	// the server's own tools too, as the registry's say over their questions names them
	queueTools(r)

	type none struct{}
	add(r, writeTool, &mcp.Tool{Name: "zzyzx_panic"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, none, error) {
		var found map[int]*radarr.MovieResource

		return nil, none{}, errors.New(found[9].Title) // a nil dereference
	})
	add(r, readTool, &mcp.Tool{Name: "zzyzx_fine"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, none, error) {
		return nil, none{}, nil
	})
	cs := hostRegistry(t, r)

	_, msg := run(t, cs, "zzyzx_panic", map[string]any{})
	if !strings.Contains(msg, "internal error in zzyzx_panic") || !strings.Contains(msg, "nil pointer") {
		t.Errorf("the refusal = %q, want the tool and the panic named", msg)
	}
	mu.Lock()
	log := logged.String()
	mu.Unlock()
	if !strings.Contains(log, "internal error in zzyzx_panic") || !strings.Contains(log, "goroutine") {
		t.Errorf("the log = %q, want the panic and its stack", log)
	}
	mustCall(t, cs, "zzyzx_fine", map[string]any{})
}

func film(id int, title string, year int) radarr.MovieResource {
	return radarr.MovieResource{Id: radarr.MovieID(id), Title: title, Year: year, TmdbId: radarr.TmdbID(id * 10), Monitored: new(true), Path: "/m/" + titleYear(title, year)}
}

func TestMatchMovie(t *testing.T) {
	t.Parallel()

	library := []radarr.MovieResource{
		film(1, "Alien", 1979), film(2, "Dune", 1984), film(3, "Dune", 2021),
		{Id: 4, Title: "Spirited Away", OriginalTitle: "Sen to Chihiro no Kamikakushi", Year: 2001, TmdbId: 129, ImdbId: "tt0245429"},
	}
	for _, tc := range []struct {
		ref    string
		wantID int
		err    string
	}{
		{"1", 1, ""},
		{"alien", 1, ""},
		{"  ALIEN  ", 1, ""},
		{"Dune (1984)", 2, ""},
		{"dune(2021)", 3, ""},
		{"tmdb:129", 4, ""},
		{"TMDB: 129", 4, ""},
		{"imdb:TT0245429", 4, ""},
		{"Sen to Chihiro no Kamikakushi", 4, ""},
		{"spirited-away", 4, ""},
		{"Dune", 0, `"Dune" matches 2 films: Dune (1984) id 2, Dune (2021) id 3`},
		{"99", 0, "no film in the library has id 99"},
		{"tmdb:x", 0, "a tmdb id is a number"},
		{"tmdb:1", 0, "no film in the library has tmdb id 1"},
		{"imdb:tt1", 0, "no film in the library has imdb id tt1"},
		{"Heat", 0, `no film in the library is titled "Heat"`},
		{"Alien (1986)", 0, "no film in the library is titled"},
		{"", 0, "no film named"},
	} {
		m, err := matchMovie(library, tc.ref)
		switch {
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("matchMovie(%q) = %v, %v; want an error containing %q", tc.ref, m, err, tc.err)
		case tc.err == "" && (err != nil || int(m.Id) != tc.wantID):
			t.Errorf("matchMovie(%q) = %v, %v; want id %d", tc.ref, m, err, tc.wantID)
		}
	}
}

func TestSmallParsers(t *testing.T) {
	t.Parallel()

	for s, want := range map[string]float64{"1:57:00": 117, "0:40:30": 40.5, "45:00": 45, "": 0, "soon": 0, "1:2:3:4": 0} {
		if got := runtimeMinutes(s); got != want {
			t.Errorf("runtimeMinutes(%q) = %v, want %v", s, got, want)
		}
	}
	if got := splitList(" eng/ jpn //"); !slices.Equal(got, []string{"eng", "jpn"}) {
		t.Errorf("splitList = %v", got)
	}
	for _, tc := range []struct {
		w, h, want int
	}{{3840, 2160, 2160}, {3840, 1600, 2160}, {1920, 1080, 1080}, {1920, 800, 1080}, {1280, 720, 720}, {1280, 536, 720}, {720, 480, 480}, {0, 0, 0}} {
		if got := resolutionClass(tc.w, tc.h); got != tc.want {
			t.Errorf("resolutionClass(%d, %d) = %d, want %d", tc.w, tc.h, got, tc.want)
		}
	}
	for name, want := range map[string]int{
		"Blade Runner 2049 (2017) Bluray-2160p.mkv": 2160, "film.4K.HDR.mkv": 2160, "the.matrix.1999.1080p.bluray.x264-GRP.mkv": 1080,
		"Heat (1995) HDTV-720p.mkv": 720, "old.576p.mkv": 480, "Spirited Away (2001) DVDRip XviD.avi": 0, "a1080pb.mkv": 0,
	} {
		if got := nameClass(name); got != want {
			t.Errorf("nameClass(%q) = %d, want %d", name, got, want)
		}
	}
	for s, want := range map[string][2]int{"1920x1080": {1920, 1080}, "720X480": {720, 480}} {
		if w, h, ok := probeResolution(s); !ok || w != want[0] || h != want[1] {
			t.Errorf("probeResolution(%q) = %d, %d, %v", s, w, h, ok)
		}
	}
	if _, _, ok := probeResolution("unknown"); ok {
		t.Error("probeResolution read a resolution out of nothing")
	}
	for path, want := range map[string]int{"/m/Dune (2021)": 2021, "/m/Dune (2021)/": 2021, "/m/2001 A Space Odyssey (1968)": 1968, "/m/Dune": 0, "/m/Film (9999)": 0} {
		if got, _ := pathYear(path); got != want {
			t.Errorf("pathYear(%q) = %d, want %d", path, got, want)
		}
	}
	for name, want := range map[string]struct {
		title string
		year  int
		rest  string
	}{
		"Alien (1979) Directors Cut": {"Alien", 1979, "Directors Cut"},
		"Ronin (1998)":               {"Ronin", 1998, ""},
		"Untitled Home Video":        {"Untitled Home Video", 0, ""},
	} {
		title, year, rest := parseFolder(name)
		if title != want.title || year != want.year || rest != want.rest {
			t.Errorf("parseFolder(%q) = %q, %d, %q", name, title, year, rest)
		}
	}
	if got := truncate("one two three four", 9); got != "one two..." {
		t.Errorf("truncate = %q", got)
	}
	if got := firstLines("a\nb\nc", 2); !slices.Equal(got, []string{"a", "b", "..."}) {
		t.Errorf("firstLines = %q", got)
	}
	if got := firstLines(" \n", 2); got != nil {
		t.Errorf("firstLines of nothing = %q", got)
	}
	if got := lastLines("a\nb\nc\n", 2); !slices.Equal(got, []string{"b", "c"}) {
		t.Errorf("lastLines = %q", got)
	}
	if got := baseName("/media/movies/Alien (1979)/"); got != "Alien (1979)" {
		t.Errorf("baseName = %q", got)
	}
	if !inFolder("/media/movies/Alien (1979)", "/media/movies/") || inFolder("/media/movies2/Alien", "/media/movies") {
		t.Error("inFolder matches a sibling folder, or misses a child")
	}
	for name, want := range map[string]string{"Rss Sync": "RssSync", "rsssync": "RssSync", "Refresh Monitored Downloads": "RefreshMonitoredDownloads"} {
		if got, ok := canonicalTask(name); !ok || got != want {
			t.Errorf("canonicalTask(%q) = %q, %v", name, got, ok)
		}
	}
	// a restart and a shutdown are not tasks: they have tools of their own, which ask first
	for _, name := range []string{"Restart", "Shutdown", ""} {
		if _, ok := canonicalTask(name); ok {
			t.Errorf("task_run would start %q", name)
		}
	}
	if !slices.Equal(codesFor("Japanese"), []string{"jpn"}) || !slices.Equal(codesFor("French"), []string{"fre", "fra"}) || !slices.Equal(codesFor("KOR"), []string{"kor"}) {
		t.Error("codesFor maps a language wrong")
	}
}

// profile builds a quality profile the way Radarr answers one: items worst first, a group among them, the cutoff by quality or group id.
func profile() *radarr.QualityProfileResource {
	q := func(id int, name string, allowed bool) radarr.QualityProfileQualityItemResource {
		return radarr.QualityProfileQualityItemResource{Allowed: new(allowed), Quality: &radarr.Quality{Id: id, Name: name}}
	}
	return &radarr.QualityProfileResource{
		Id: 4, Name: "HD-1080p", Cutoff: 7, UpgradeAllowed: new(true),
		Items: []radarr.QualityProfileQualityItemResource{
			q(2, "DVD", false),
			q(4, "HDTV-720p", true),
			{Id: 1001, Name: "WEB 1080p", Allowed: new(true), Items: []radarr.QualityProfileQualityItemResource{q(3, "WEBDL-1080p", true), q(15, "WEBRip-1080p", true)}},
			q(7, "Bluray-1080p", true),
			q(19, "Bluray-2160p", false),
		},
	}
}

func TestProfileQualities(t *testing.T) {
	t.Parallel()

	p := profile()
	allowed, cutoff := profileQualities(p)
	if !slices.Equal(allowed, []string{"Bluray-1080p", "WEBRip-1080p", "WEBDL-1080p", "HDTV-720p"}) || cutoff != "Bluray-1080p" {
		t.Errorf("allowed %v, cutoff %q", allowed, cutoff)
	}
	p.Cutoff = 1001
	if _, cutoff := profileQualities(p); cutoff != "WEB 1080p" {
		t.Errorf("a group cutoff = %q", cutoff)
	}
	if id, err := cutoffID(p, "web 1080p"); err != nil || id != 1001 {
		t.Errorf("cutoffID(group) = %d, %v", id, err)
	}
	if id, err := cutoffID(p, "Bluray-1080p"); err != nil || id != 7 {
		t.Errorf("cutoffID(quality) = %d, %v", id, err)
	}
	if _, err := cutoffID(p, "Bluray-2160p"); err == nil || !strings.Contains(err.Error(), "does not allow") {
		t.Errorf("a quality the profile does not allow became the cutoff: %v", err)
	}
}

// withMedia gives a film a file with media info.
func withMedia(m *radarr.MovieResource, relativePath, quality string, resolution int, mi radarr.MediaInfoResource, size int64) *radarr.MovieResource {
	m.HasFile = new(true)
	m.MovieFile = &radarr.MovieFileResource{
		Id: radarr.MovieFileID(m.Id * 100), RelativePath: relativePath, Size: size, MediaInfo: &mi,
		Quality: &radarr.QualityModel{Quality: &radarr.Quality{Name: quality, Resolution: resolution}},
	}

	return m
}

// check runs one film check against a hand-built film.
func check(t *testing.T, c filmCheck, e *auditEnv, m *radarr.MovieResource) (detail string, suspect bool) {
	t.Helper()

	detail, suspect, _, err := c(context.Background(), e, m)
	if err != nil {
		t.Fatal(err)
	}

	return detail, suspect
}

func TestFileChecks(t *testing.T) {
	t.Parallel()

	e := newAuditEnv(nil)
	alien := new(film(1, "Alien", 1979))
	withMedia(alien, "Alien (1979) Bluray-1080p.mkv", "Bluray-1080p", 1080, radarr.MediaInfoResource{Resolution: "1920x1080", RunTime: "1:57:00", VideoCodec: "x264", AudioLanguages: "eng", AudioStreamCount: 1}, 30000)
	alien.Runtime = 117
	alien.OriginalLanguage = &radarr.Language{Name: "English"}

	t.Run("runtime", func(t *testing.T) {
		t.Parallel()

		if _, bad := check(t, runtimeCheck(0), e, alien); bad {
			t.Error("a file running the film's length flagged")
		}
		short := *alien
		short.MovieFile = &radarr.MovieFileResource{MediaInfo: &radarr.MediaInfoResource{RunTime: "0:40:00"}}
		detail, bad := check(t, runtimeCheck(0), e, &short)
		if !bad || !strings.Contains(detail, "40 minutes, the film 117") || !strings.Contains(detail, "shorter") {
			t.Errorf("a 40 minute file of a 117 minute film = %q, %v", detail, bad)
		}
		nearly := *alien
		nearly.MovieFile = &radarr.MovieFileResource{MediaInfo: &radarr.MediaInfoResource{RunTime: "1:53:00"}}
		if _, bad := check(t, runtimeCheck(0), e, &nearly); bad {
			t.Error("four minutes off flagged: under the five minute floor")
		}
		if _, bad := check(t, runtimeCheck(50), e, &short); !bad {
			t.Error("66% off not flagged at a 50% tolerance")
		}
		if _, bad := check(t, runtimeCheck(70), e, &short); bad {
			t.Error("66% off flagged at a 70% tolerance")
		}
		none := film(9, "Nothing", 2000)
		if _, suspect, examined, _ := runtimeCheck(0)(context.Background(), e, &none); suspect || examined {
			t.Error("a film with no file was examined")
		}
	})

	t.Run("resolution", func(t *testing.T) {
		t.Parallel()

		if _, bad := check(t, resolutionCheck, e, alien); bad {
			t.Error("an honest 1080p file flagged")
		}
		fake := withMedia(new(film(2, "Blade Runner 2049", 2017)), "Blade Runner 2049 (2017) Bluray-2160p.mkv", "Bluray-720p", 720,
			radarr.MediaInfoResource{Resolution: "1280x720"}, 1)
		detail, bad := check(t, resolutionCheck, e, fake)
		if !bad || !strings.Contains(detail, "named 2160p") || !strings.Contains(detail, "1280x720 (720p)") || strings.Contains(detail, "and graded") {
			t.Errorf("a 720p file named 2160p = %q, %v", detail, bad)
		}
		if detail, bad := check(t, resolutionCheck, e, withMedia(new(film(3, "Contact", 1997)), "Contact (1997).mkv", "Bluray-2160p", 2160, radarr.MediaInfoResource{Resolution: "1920x1080"}, 1)); !bad || !strings.Contains(detail, "graded Bluray-2160p") || strings.Count(detail, "Bluray-2160p") != 1 {
			t.Errorf("a 1080p file graded 2160p = %q, %v", detail, bad)
		}
		if _, bad := check(t, resolutionCheck, e, withMedia(new(film(4, "Scope", 2010)), "Scope (2010) Bluray-1080p.mkv", "Bluray-1080p", 1080, radarr.MediaInfoResource{Resolution: "1920x800"}, 1)); bad {
			t.Error("a widescreen 1920x800 file flagged as not 1080p")
		}
	})

	t.Run("quality", func(t *testing.T) {
		t.Parallel()

		if _, bad := check(t, qualityCheck(0, 0), e, alien); bad {
			t.Error("a 1080p h264 file flagged")
		}
		dvd := withMedia(new(film(5, "Spirited Away", 2001)), "Spirited Away (2001) DVDRip XviD.avi", "DVD", 0,
			radarr.MediaInfoResource{Resolution: "720x480", VideoCodec: "XviD", RunTime: "2:05:00"}, 196304)
		detail, bad := check(t, qualityCheck(0, 0), e, dvd)
		if !bad || !strings.Contains(detail, "480 lines (720x480), below 720") || !strings.Contains(detail, "a legacy codec (XviD)") {
			t.Errorf("an XviD DVD rip = %q, %v", detail, bad)
		}
		if _, bad := check(t, qualityCheck(480, 0), e, withMedia(new(film(6, "Old", 1990)), "old.mkv", "DVD", 0, radarr.MediaInfoResource{Resolution: "720x480", VideoCodec: "x264"}, 1)); bad {
			t.Error("a 480 line h264 file flagged at a 480 minimum")
		}
		// the bitrate comes from the file's size over its runtime when the probe recorded none: 30 kB over two hours is nothing
		if detail, bad := check(t, qualityCheck(0, 1000), e, alien); !bad || !strings.Contains(detail, "kbps, below 1000") {
			t.Errorf("a two hour file of 30 kB at a 1000 kbps floor = %q, %v", detail, bad)
		}
	})

	t.Run("language", func(t *testing.T) {
		t.Parallel()

		if _, bad := check(t, languageCheck(nil), e, alien); bad {
			t.Error("an English film with English audio flagged")
		}
		dub := new(film(7, "Akira", 1988))
		withMedia(dub, "Akira (1988) Bluray-1080p.mkv", "Bluray-1080p", 1080, radarr.MediaInfoResource{AudioLanguages: "eng", AudioStreamCount: 1}, 1)
		dub.OriginalLanguage = &radarr.Language{Name: "Japanese"}
		detail, bad := check(t, languageCheck(nil), e, dub)
		if !bad || !strings.Contains(detail, "audio is eng, none in Japanese (the film's original language)") {
			t.Errorf("a dub-only copy = %q, %v", detail, bad)
		}
		if _, bad := check(t, languageCheck([]string{"English", "jpn"}), e, dub); bad {
			t.Error("English audio flagged when English was one of the languages asked for")
		}
		untagged := *dub
		untagged.MovieFile = &radarr.MovieFileResource{MediaInfo: &radarr.MediaInfoResource{AudioLanguages: "eng", AudioStreamCount: 2}}
		if _, bad := check(t, languageCheck(nil), e, &untagged); bad {
			t.Error("a file with an untagged track said to lack a language")
		}
		unknown := *dub
		unknown.MovieFile = &radarr.MovieFileResource{MediaInfo: &radarr.MediaInfoResource{AudioLanguages: "und", AudioStreamCount: 1}}
		if detail, bad := check(t, languageCheck(nil), e, &unknown); bad {
			t.Errorf("a file whose only track is tagged as of no known language said to lack one: %q", detail)
		}
	})
}

func TestFilmAudits(t *testing.T) {
	t.Parallel()

	byName := map[string]filmCheck{}
	for _, a := range filmAudits {
		byName[a.name] = a.check
	}
	e := &auditEnv{profiles: map[radarr.QualityProfileID]*radarr.QualityProfileResource{4: profile()}}

	missing := film(1, "Alien³", 1992)
	missing.IsAvailable = new(true)
	if detail, bad := check(t, byName["audit_missing_files"], e, &missing); !bad || !strings.Contains(detail, "never searched") {
		t.Errorf("a monitored, available film with no file = %q, %v", detail, bad)
	}
	missing.IsAvailable = new(false)
	if _, bad := check(t, byName["audit_missing_files"], e, &missing); bad {
		t.Error("a film not yet available counted as missing")
	}

	unmonitored := film(2, "Alien Resurrection", 1997)
	unmonitored.Monitored = new(false)
	if _, bad := check(t, byName["audit_unmonitored"], e, &unmonitored); !bad {
		t.Error("an unmonitored film with no file not flagged")
	}

	below := withMedia(new(film(3, "Heat", 1995)), "Heat (1995) HDTV-720p.mkv", "HDTV-720p", 720, radarr.MediaInfoResource{}, 1)
	below.QualityProfileId = 4
	below.MovieFile.QualityCutoffNotMet = new(true)
	if detail, bad := check(t, byName["audit_cutoff_unmet"], e, below); !bad || detail != "HDTV-720p is below HD-1080p's cutoff of Bluray-1080p" {
		t.Errorf("cutoff unmet = %q, %v", detail, bad)
	}

	outside := withMedia(new(film(4, "Contact", 1997)), "Contact (1997) Bluray-2160p.mkv", "Bluray-2160p", 2160, radarr.MediaInfoResource{}, 1)
	outside.QualityProfileId = 4
	if detail, bad := check(t, byName["audit_profile_mismatch"], e, outside); !bad || !strings.Contains(detail, "Bluray-2160p is not a quality HD-1080p allows") {
		t.Errorf("profile mismatch = %q, %v", detail, bad)
	}
	if _, bad := check(t, byName["audit_profile_mismatch"], e, below); bad {
		t.Error("an allowed quality flagged as outside its profile")
	}

	wrong := film(5, "Dune", 1984)
	wrong.Path = "/m/Dune (2021)"
	if detail, bad := check(t, byName["audit_year_mismatch"], e, &wrong); !bad || detail != "the folder says 2021, the film is 1984" {
		t.Errorf("year mismatch = %q, %v", detail, bad)
	}
	near := film(6, "Arrival", 2016)
	near.Path = "/m/Arrival (2017)"
	if _, bad := check(t, byName["audit_year_mismatch"], e, &near); bad {
		t.Error("a year apart flagged: that is a release-date quibble")
	}

	gone := film(7, "Merged", 2001)
	gone.Status = radarr.MovieStatusTypeDeleted
	if _, bad := check(t, byName["audit_removed"], e, &gone); !bad {
		t.Error("a film TMDB deleted not flagged")
	}

	stub := film(8, "Stub", 2020)
	if detail, bad := check(t, metadataCheck(defaultMetadataFields), e, &stub); !bad || !strings.Contains(detail, "no overview") || !strings.Contains(detail, "no poster") {
		t.Errorf("missing metadata = %q, %v", detail, bad)
	}
	if _, err := metadataFieldsFor("colour"); err == nil {
		t.Error("an unknown metadata field accepted")
	}
}

func TestSizeCheck(t *testing.T) {
	t.Parallel()

	floor := 1.0
	e := &auditEnv{definitions: map[string]definitionRow{
		"WEBDL-1080p":  {Quality: "WEBDL-1080p", MinSize: floor},
		"Bluray-1080p": {Quality: "Bluray-1080p", MaxSize: new(10.0)},
	}}
	tiny := withMedia(new(film(1, "Gattaca", 1997)), "Gattaca (1997) WEBDL-1080p.mkv", "WEBDL-1080p", 1080, radarr.MediaInfoResource{}, 30000)
	tiny.Runtime = 107
	if detail, bad := check(t, sizeCheck, e, tiny); !bad || !strings.Contains(detail, "below WEBDL-1080p's minimum of 1") {
		t.Errorf("a tiny file = %q, %v", detail, bad)
	}
	huge := withMedia(new(film(2, "Bloat", 2000)), "Bloat (2000) Bluray-1080p.mkv", "Bluray-1080p", 1080, radarr.MediaInfoResource{}, 100*20<<20)
	huge.Runtime = 100
	if detail, bad := check(t, sizeCheck, e, huge); !bad || !strings.Contains(detail, "20.00 MB a minute, above Bluray-1080p's maximum of 10") {
		t.Errorf("a bloated file = %q, %v", detail, bad)
	}
	fine := withMedia(new(film(3, "Fine", 2000)), "Fine (2000) Bluray-1080p.mkv", "Bluray-1080p", 1080, radarr.MediaInfoResource{}, 100*5<<20)
	fine.Runtime = 100
	if _, bad := check(t, sizeCheck, e, fine); bad {
		t.Error("a file inside its limits flagged")
	}
}

func TestStuck(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		q    radarr.QueueResource
		want bool
	}{
		{radarr.QueueResource{Status: radarr.QueueStatusDownloading, TrackedDownloadState: radarr.TrackedDownloadStateDownloading, TrackedDownloadStatus: radarr.TrackedDownloadStatusOk}, false},
		{radarr.QueueResource{Status: radarr.QueueStatusCompleted, TrackedDownloadState: radarr.TrackedDownloadStateImportPending}, false},
		{radarr.QueueResource{Status: radarr.QueueStatusCompleted, TrackedDownloadState: radarr.TrackedDownloadStateImportBlocked}, true},
		{radarr.QueueResource{Status: radarr.QueueStatusFailed}, true},
		{radarr.QueueResource{Status: radarr.QueueStatusDownloading, TrackedDownloadStatus: radarr.TrackedDownloadStatusWarning}, true},
	} {
		if got := stuck(&tc.q); got != tc.want {
			t.Errorf("stuck(%s/%s/%s) = %v", tc.q.Status, tc.q.TrackedDownloadState, tc.q.TrackedDownloadStatus, got)
		}
	}
}

// A video in a folder a media server keeps extras in is not a second copy of the film, wherever in the film's folder that is and however it is cased.
func TestAVideoInAnExtrasFolderIsNotUntracked(t *testing.T) {
	t.Parallel()

	for path, want := range map[string]bool{"backdrops/theme.mp4": true, "Trailers/Alien (1979).mkv": true, `extras\making of.mkv`: true, "disc 2/Featurettes/a.mkv": true, "Alien (1979).mkv": false, "backdrops.mkv": false, "trailers of 1979/a.mkv": false} {
		if got := inExtrasFolder(path); got != want {
			t.Errorf("%s is in an extras folder: %v, want %v", path, got, want)
		}
	}
}

// A folder finds the film it is by any title the film goes by, and by a year TMDB puts one either side of the release's.
func TestAFolderFindsItsFilmByAnyTitle(t *testing.T) {
	t.Parallel()

	utopia := film(1, "Utopia", 1951)
	utopia.AlternateTitles = []radarr.AlternativeTitleResource{{Title: "Atoll K"}}
	avalon := film(2, "Avalon High", 2011)
	astral := film(3, "The Astral Factor", 1978)
	dune, dune2 := film(4, "Dune", 1984), film(5, "Dune", 2021)
	byTitle := titleIndex([]radarr.MovieResource{utopia, avalon, astral, dune, dune2})

	for _, tc := range []struct {
		folder string
		want   radarr.MovieID
	}{
		{"Atoll K (1951)", 1},
		{"Avalon High (2010)", 2},
		{"The Astral Factor (1976)", 0},
		{"Dune (2021)", 5},
		{"Dune (1984)", 4},
		{"Brazil (1985)", 0},
	} {
		title, year, _ := parseFolder(tc.folder)
		got := radarr.MovieID(0)
		if m := sameFilm(byTitle[cleanTitle(title)], year); m != nil {
			got = m.Id
		}
		if got != tc.want {
			t.Errorf("%s is film %d, want %d", tc.folder, got, tc.want)
		}
	}
}

// A name that claims HDR or Dolby Vision the video lacks is flagged, as is Dolby Vision with nothing under it; HDRip is not a claim.
func TestDynamicRangeCheck(t *testing.T) {
	t.Parallel()

	e := newAuditEnv(nil)
	for _, tc := range []struct {
		name, kind string
		want       string
	}{
		{"Dune (2021) Bluray-2160p HDR.mkv", "", "named HDR, but the video is SDR"},
		{"Dune (2021) Bluray-2160p HDR10.mkv", "HDR10", ""},
		{"Dune (2021) Bluray-2160p DV.mkv", "HDR10", "named Dolby Vision, but the video is HDR10"},
		{"Dune (2021) Bluray-2160p DV HDR10.mkv", "DV HDR10", ""},
		{"Dune (2021) WEBDL-2160p.mkv", "DV", "Dolby Vision with no HDR10 layer under it"},
		{"Dune (2021) Bluray-2160p HDR.mkv", "DV SDR", "named HDR, but the video is SDR"},
		{"Dune.2021.HDRip.x264.mkv", "", ""},
		{"Dune (2021) Bluray-1080p.mkv", "", ""},
	} {
		m := withMedia(new(film(1, "Dune", 2021)), tc.name, "Bluray-2160p", 2160, radarr.MediaInfoResource{Resolution: "3840x2160", VideoDynamicRangeType: tc.kind}, 1)
		detail, bad := check(t, rangeCheck, e, m)
		if bad != (tc.want != "") || !strings.Contains(detail, tc.want) {
			t.Errorf("%s with %q video = %q, %v; want %q", tc.name, tc.kind, detail, bad, tc.want)
		}
	}
}

// A film is flagged for subtitles when its audio is in none of the languages and its subtitles are in none either; with all, whenever its subtitles
// are in none.
func TestSubtitleCheck(t *testing.T) {
	t.Parallel()

	e := newAuditEnv(nil)
	akira := func(audio, subs string) *radarr.MovieResource {
		return withMedia(new(film(1, "Akira", 1988)), "Akira (1988) Bluray-1080p.mkv", "Bluray-1080p", 1080, radarr.MediaInfoResource{AudioLanguages: audio, AudioStreamCount: len(splitList(audio)), Subtitles: subs}, 1)
	}
	english := []string{"English"}
	for _, tc := range []struct {
		audio, subs string
		all         bool
		want        string
	}{
		{"jpn", "", false, "audio is jpn, no subtitles in English"},
		{"jpn", "fre", false, "audio is jpn, subtitles fre, none in English"},
		{"jpn", "eng", false, ""},
		{"jpn/eng", "", false, ""},
		{"und", "", false, ""},
		{"", "", false, ""},
		{"eng", "", false, ""},
		{"eng", "", true, "audio is eng, no subtitles in English"},
	} {
		detail, bad := check(t, subtitleCheck(english, tc.all, false), e, akira(tc.audio, tc.subs))
		if bad != (tc.want != "") || !strings.Contains(detail, tc.want) {
			t.Errorf("audio %q, subtitles %q, all %v = %q, %v; want %q", tc.audio, tc.subs, tc.all, detail, bad, tc.want)
		}
	}

	for name, want := range map[string]bool{"Akira (1988).en.srt": true, "Akira (1988).eng.forced.srt": true, "Akira (1988).english.srt": true, "Akira (1988).fr.srt": false, "Akira (1988).srt": false} {
		if got := subtitleFileIn(name, english); got != want {
			t.Errorf("%s is in English: %v, want %v", name, got, want)
		}
	}
}

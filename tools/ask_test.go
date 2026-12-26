package tools

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/radarr-mcp/sdk/radarr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// With --ask each call of a write tool waits for the person at the client: yes runs it, no or a dismissal does not, and a client that cannot ask
// its user is refused.
func TestAskBeforeAWrite(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		// what the person says; empty is a client that cannot ask its user
		answer string
		sent   int
		want   string
	}{
		{"yes", "accept", 1, ""},
		{"no", "decline", 0, "did not say yes"},
		{"dismissed", "cancel", 0, "did not say yes"},
		{"cannot ask", "", 0, "this client cannot ask its user"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := newFakeRadarr(t)
			f.answer("GET /api/v3/tag/detail", http.StatusOK, []any{})
			f.answer("POST /api/v3/tag", http.StatusCreated, map[string]any{"id": 3, "label": "new"})

			asked := make(chan string, 4)
			cs := askingSession(t, f, tc.answer, asked)
			out, msg := run(t, cs, "tag_create", map[string]any{"label": "new"})
			close(asked)

			if tc.want == "" && msg != "" || tc.want != "" && !strings.Contains(msg, tc.want) {
				t.Errorf("tag_create = %v %q, want an error containing %q", out, msg, tc.want)
			}
			if n := len(f.requests(http.MethodPost, "/api/v3/tag")); n != tc.sent {
				t.Errorf("the tag was sent %d times, want %d", n, tc.sent)
			}

			questions := asks(asked)
			if tc.answer == "" {
				if len(questions) != 0 {
					t.Errorf("a client that cannot ask was asked %v", questions)
				}
				return
			}
			if len(questions) != 1 || !strings.Contains(questions[0], "tag_create") || !strings.Contains(questions[0], "new") {
				t.Errorf("the person was asked %q", questions)
			}
		})
	}
}

// --ask loads nothing the other options leave out: every write it loads asks, and every delete when deletes are on, but never a read. Without
// --enable-write there is nothing to ask about, so it is refused.
func TestAskCoversWhatIsLoaded(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		opts    Options
		deletes bool
	}{{Options{EnableWrite: true, Ask: true}, false}, {Options{Ask: true, EnableWrite: true, EnableDelete: true}, true}} {
		tc.opts.Toolsets = []string{"all"}
		list, err := Describe(tc.opts)
		if err != nil {
			t.Fatal(err)
		}

		kinds := map[string]int{}
		for _, tool := range list {
			kinds[tool.Kind]++
			if tool.Asks != (tool.Kind != "read") {
				t.Errorf("%+v: %s, a %s tool, asks %v", tc.opts, tool.Name, tool.Kind, tool.Asks)
			}
		}
		if kinds["write"] == 0 || (kinds["delete"] > 0) != tc.deletes {
			t.Errorf("%+v loaded %v, want the writes, and the deletes only with EnableDelete", tc.opts, kinds)
		}
	}

	if _, err := Describe(Options{Toolsets: []string{"all"}, Ask: true}); err == nil || !strings.Contains(err.Error(), "--ask needs --enable-write") {
		t.Errorf("Ask without EnableWrite = %v, want it refused", err)
	}
}

// The person is shown the settings a write would set, but not a credential kept under a name that does not say so: a webhook's address, a
// Pushover user key, a webhook's headers.
func TestAskHidesCredentials(t *testing.T) {
	t.Parallel()

	asked := make(chan string, 4)
	cs := askingSession(t, newFakeRadarr(t), "decline", asked)
	settings := map[string]any{"webHookUrl": "https://discord.example/api/webhooks/1/hook-secret", "userKey": "user-secret", "key": "simplepush-secret", "headers": []any{map[string]any{"key": "X-Token", "value": "header-secret"}}, "username": "radarr"}
	mustFail(t, cs, "notification_edit", map[string]any{"name": "Discord", "settings": settings}, "did not say yes")
	close(asked)

	question := <-asked
	if !strings.Contains(question, "radarr") {
		t.Errorf("the person was not shown the settings: %q", question)
	}
	for _, secret := range []string{"hook-secret", "user-secret", "simplepush-secret", "header-secret"} {
		if strings.Contains(question, secret) {
			t.Errorf("the person was shown %s: %q", secret, question)
		}
	}
}

// A rename or a delete that only shows what it would do changes nothing, so it runs without a question; the one that renames or deletes is
// asked about.
func TestAskSkipsAPreview(t *testing.T) {
	t.Parallel()

	f := newFakeRadarr(t)
	f.library(movie(1, "Alien", 1979, "", "", ""))
	f.answer("GET /api/v3/config/naming", http.StatusOK, map[string]any{"renameMovies": true})
	f.answer("GET /api/v3/rename", http.StatusOK, []any{})

	asked := make(chan string, 4)
	cs := askingSession(t, f, "decline", asked)
	mustCall(t, cs, "movie_rename", map[string]any{"movies": []any{"Alien"}})
	mustCall(t, cs, "movie_rename", map[string]any{"movies": []any{"Alien"}, "preview": true})
	mustFail(t, cs, "movie_rename", map[string]any{"movies": []any{"Alien"}, "preview": false}, "did not say yes")
	mustCall(t, cs, "movie_delete", map[string]any{"movie": "Alien"})
	mustFail(t, cs, "movie_delete", map[string]any{"movie": "Alien", "confirm": true}, "did not say yes")
	close(asked)

	questions := asks(asked)
	if len(questions) != 2 || !strings.Contains(questions[0], "preview: false") || !strings.Contains(questions[1], "movie_delete") {
		t.Errorf("the person was asked %q, want only the rename that renames and the delete that deletes", questions)
	}
	if n := len(f.requests(http.MethodGet, "/api/v3/rename")); n != 2 {
		t.Errorf("Radarr was asked for renames %d times, want twice, for the previews", n)
	}
	if n := len(f.requests(http.MethodDelete, "/api/v3/movie/1")); n != 0 {
		t.Errorf("the film was deleted %d times", n)
	}
}

// A settings change without confirm changes nothing only when every setting it names decides how Radarr is reached, so only then is it not
// asked about.
func TestAskAboutASettingsChange(t *testing.T) {
	t.Parallel()

	f := newFakeRadarr(t)
	f.answer("GET /api/v3/config/host", http.StatusOK, map[string]any{"id": 1, "port": 7878, "logLevel": "info"})

	asked := make(chan string, 4)
	cs := askingSession(t, f, "decline", asked)
	out := mustCall(t, cs, "server_settings_edit", map[string]any{"section": "host", "settings": map[string]any{"Port": 7879}})
	mustFail(t, cs, "server_settings_edit", map[string]any{"section": "host", "settings": map[string]any{"port": 7879, "logLevel": "debug"}}, "did not say yes")
	mustFail(t, cs, "server_settings_edit", map[string]any{"section": "host", "settings": map[string]any{"port": 7879}, "confirm": true}, "did not say yes")
	close(asked)

	if out["would_change"] == nil {
		t.Errorf("the change of port without confirm = %v, want what it would change", out)
	}
	if questions := asks(asked); len(questions) != 2 {
		t.Errorf("the person was asked %q, want the two changes that would be made", questions)
	}
	if n := len(f.requests(http.MethodPut, "/api/v3/config/host/1")); n != 0 {
		t.Errorf("the settings were written %d times", n)
	}
}

// A film edit warns that folders move on disk only when the call moves them.
func TestAskSaysWhenFoldersMove(t *testing.T) {
	t.Parallel()

	asked := make(chan string, 4)
	cs := askingSession(t, newFakeRadarr(t), "decline", asked)
	for _, args := range []map[string]any{
		{"movie": "Alien", "add_tags": []any{"4k"}},
		{"movie": "Alien", "root_folder": "/media/movies", "move_files": false},
		{"movie": "Alien", "root_folder": "/media/movies"},
	} {
		mustFail(t, cs, "movie_edit", args, "did not say yes")
	}
	close(asked)

	questions := asks(asked)
	for i, moves := range []bool{false, false, true} {
		if i >= len(questions) || strings.Contains(questions[i], "on disk") != moves {
			t.Errorf("question %d of %q warns of a move %v, want %v", i, questions, !moves, moves)
		}
	}
}

// A person cannot tell a film from a queue, blocklist or history id, or a release from its guid, so each is said after it in the question. An id
// the tool would refuse after a yes is refused before anyone is asked.
func TestAskSaysWhatAnIDIs(t *testing.T) {
	t.Parallel()

	primer := map[string]any{"title": "Primer", "year": 2004}
	f := newFakeRadarr(t)
	f.library(movie(1, "Primer", 2004, "", "", ""))
	f.answer("GET /api/v3/queue", http.StatusOK, map[string]any{"totalRecords": 1, "records": []any{
		map[string]any{"id": 4182, "movieId": 1, "title": "Primer.2004.1080p.WEB-DL-GRP", "movie": primer},
	}})
	f.answer("GET /api/v3/blocklist", http.StatusOK, map[string]any{"totalRecords": 1, "records": []any{
		map[string]any{"id": 3, "movieId": 1, "sourceTitle": "Primer.2004.CAM-BAD", "movie": primer},
	}})
	grab := map[string]any{"id": 11, "eventType": "grabbed", "movieId": 1, "sourceTitle": "Primer.2004.720p.HDTV.x264-GRP", "movie": primer}
	f.answer("GET /api/v3/history", http.StatusOK, map[string]any{"totalRecords": 1, "records": []any{grab}})
	f.answer("GET /api/v3/history/movie", http.StatusOK, []any{grab})
	f.answer("GET /api/v3/release", http.StatusOK, []any{map[string]any{"guid": "g-1", "indexerId": 7, "title": "Primer.2004.720p.HDTV.x264-GRP", "approved": false}})

	asked := make(chan string, 8)
	cs := askingSession(t, f, "decline", asked)
	mustCall(t, cs, "release_search", map[string]any{"movie": "Primer"})
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"queue_remove", map[string]any{"ids": []any{4182}, "blocklist": true}},
		{"blocklist_remove", map[string]any{"ids": []any{3, 9}}},
		{"history_mark_failed", map[string]any{"id": 11}},
		{"history_mark_failed", map[string]any{"movie": "Primer"}},
		{"release_grab", map[string]any{"guid": "g-1", "indexer_id": 7}},
		{"release_grab", map[string]any{"guid": "g-9", "indexer_id": 7}},
	} {
		mustFail(t, cs, call.tool, call.args, "did not say yes")
	}
	mustFail(t, cs, "queue_remove", map[string]any{"ids": []any{9}}, "no queue item 9 in the queue")
	close(asked)

	questions := asks(asked)
	for i, want := range []string{
		"\nids: [4182] (Primer (2004), Primer.2004.1080p.WEB-DL-GRP)\n",
		"\nids: [3,9] (Primer (2004), Primer.2004.CAM-BAD; 9 is not on the blocklist)\n",
		"\nid: 11 (Primer (2004), Primer.2004.720p.HDTV.x264-GRP)\n",
		"\nmovie: Primer (its latest grab, Primer.2004.720p.HDTV.x264-GRP)\n",
		"\nguid: g-1 (Primer.2004.720p.HDTV.x264-GRP, for Primer (2004))\n",
		"\nguid: g-9\n",
	} {
		if i >= len(questions) || !strings.Contains(questions[i], want) {
			t.Errorf("question %d of %q, want it to hold %q", i, questions, want)
		}
	}
	if len(questions) != 6 {
		t.Errorf("the person was asked %d questions, want 6: a queue id not in the queue is refused unasked", len(questions))
	}
}

// asks is every question put on asked, which is closed.
func asks(asked <-chan string) []string {
	questions := []string{}
	for q := range asked {
		questions = append(questions, q)
	}

	return questions
}

// askingSession is a session over every tool, with --ask, for a client whose user gives answer to every question, and is sent each question's
// words on asked. An empty answer is a client that cannot ask its user.
func askingSession(t *testing.T, f *fakeRadarr, answer string, asked chan<- string) *mcp.ClientSession {
	t.Helper()

	client, err := radarr.New(f.srv.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	srv := testServer()
	if _, err := RegisterAll(srv, client, Options{Toolsets: []string{"all"}, Ask: true, EnableWrite: true, EnableDelete: true}); err != nil {
		t.Fatal(err)
	}

	opts := &mcp.ClientOptions{}
	if answer != "" {
		opts.ElicitationHandler = func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked <- req.Params.Message
			return &mcp.ElicitResult{Action: answer}, nil
		}
	}

	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, opts).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	return cs
}

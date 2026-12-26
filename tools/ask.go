package tools

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/radarr-mcp/sdk/radarr"
)

// beforeAsk is, by tool, what --ask makes of one call where the tool's arguments say more than preview and confirm alone: whether it changes
// anything, what is at stake, and which film and release an id names, which a person cannot tell from the id.
func (r *registry) beforeAsk() map[string]func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	return map[string]func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error){
		"movie_rename":         renameAsked,
		"movie_edit":           editAsked,
		"movie_batch_edit":     editAsked,
		"server_settings_edit": settingsAsked,
		"queue_remove":         r.queueAsked,
		"blocklist_remove":     r.blocklistAsked,
		"history_mark_failed":  r.markFailedAsked,
		"release_grab":         r.grabAsked,
	}
}

// askedIDs is the ids a call names, or none when it names none.
func askedIDs(call mcpregistry.AskedCall) []int {
	var sent struct {
		IDs []int `json:"ids"`
	}
	_ = json.Unmarshal(call.Arguments, &sent) // which fails only for arguments the tool will refuse anyway

	return sent.IDs
}

// either is the film and the release, or whichever of them is known.
func either(film, release string) string {
	if film == "" || release == "" {
		return film + release
	}

	return film + ", " + release
}

// queueAsked says which film and release each queue id is, and refuses an id not in the queue, as the tool would after a yes.
func (r *registry) queueAsked(ctx context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	ids := askedIDs(call)
	if len(ids) == 0 {
		return call, nil
	}

	byID, err := queueByID(ctx, r.client, ids)
	if err != nil {
		return call, err
	}
	what := make([]string, 0, len(ids))
	for _, id := range ids {
		row := queueOf(byID[id])
		what = append(what, either(row.Movie, row.Title))
	}
	call.About = map[string]string{"ids": strings.Join(what, "; ")}

	return call, nil
}

// blocklistAsked says which film and release each blocklist id is, or that it is not on the blocklist.
func (r *registry) blocklistAsked(ctx context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	ids := askedIDs(call)
	if len(ids) == 0 {
		return call, nil
	}

	res, err := r.client.GetBlocklistComplete(ctx, radarr.GetBlocklistOptions{})
	if err != nil {
		return call, err
	}
	byID := map[int]*radarr.BlocklistResource{}
	for i := range res.Items {
		byID[res.Items[i].Id] = &res.Items[i]
	}

	what := make([]string, 0, len(ids))
	for _, id := range ids {
		if b := byID[id]; b != nil {
			row := blocklistOf(b)
			what = append(what, either(row.Movie, row.SourceTitle))
			continue
		}
		what = append(what, strconv.Itoa(id)+" is not on the blocklist")
	}
	call.About = map[string]string{"ids": strings.Join(what, "; ")}

	return call, nil
}

// markFailedAsked says which grab is to be marked: the one the id names, or the film's latest. A grab not found is refused, as the tool would after
// a yes.
func (r *registry) markFailedAsked(ctx context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var sent struct {
		ID    int    `json:"id"`
		Movie string `json:"movie"`
	}
	_ = json.Unmarshal(call.Arguments, &sent) // which fails only for arguments the tool will refuse anyway
	if sent.ID == 0 && sent.Movie == "" {
		return call, nil
	}

	grab, err := findGrab(ctx, r.client, sent.ID, sent.Movie)
	if err != nil {
		return call, err
	}
	row := historyOf(grab)
	if sent.ID != 0 {
		call.About = map[string]string{"id": either(row.Movie, row.SourceTitle)}
	} else {
		call.About = map[string]string{"movie": "its latest grab, " + row.SourceTitle}
	}

	return call, nil
}

// grabAsked says which release a guid is, when this server's release_search found it.
func (r *registry) grabAsked(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var sent struct {
		GUID      string `json:"guid"`
		IndexerID int    `json:"indexer_id"`
	}
	if json.Unmarshal(call.Arguments, &sent) == nil {
		if name := r.releases.of(sent.GUID, sent.IndexerID); name != "" {
			call.About = map[string]string{"guid": name}
		}
	}

	return call, nil
}

// releasesHeld is the most releases releaseNames holds before it starts over: several searches' worth.
const releasesHeld = 2000

// releaseNames is what release_search found, so a question about a grab can say which release a guid is: Radarr has no way to look one up by it.
type releaseNames struct {
	mu    sync.Mutex
	names map[string]string
}

// note keeps what a release is, by its guid and indexer.
func (n *releaseNames) note(guid string, indexer int, what string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.names == nil || len(n.names) >= releasesHeld {
		n.names = map[string]string{}
	}
	n.names[guid+"\x00"+strconv.Itoa(indexer)] = what
}

// of is what a release is, or "" for one no search here found.
func (n *releaseNames) of(guid string, indexer int) string {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.names[guid+"\x00"+strconv.Itoa(indexer)]
}

// renameAsked lets a rename that only previews run unasked: one without preview previews too.
func renameAsked(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var sent struct {
		Preview *bool `json:"preview"`
	}
	if json.Unmarshal(call.Arguments, &sent) == nil {
		call.Preview = sent.Preview == nil || *sent.Preview
	}

	return call, nil
}

// editAsked keeps a film edit's warning that folders move on disk for the calls that move them only.
func editAsked(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var sent struct {
		RootFolder string `json:"root_folder"`
		MoveFiles  *bool  `json:"move_files"`
	}
	if json.Unmarshal(call.Arguments, &sent) == nil && (sent.RootFolder == "" || sent.MoveFiles != nil && !*sent.MoveFiles) {
		call.Risk = ""
	}

	return call, nil
}

// settingsAsked has a settings change without confirm asked about unless every setting it names waits for confirm: only then does it change
// nothing.
func settingsAsked(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var sent struct {
		Settings map[string]json.RawMessage `json:"settings"`
	}
	guarded := json.Unmarshal(call.Arguments, &sent) == nil
	for name := range sent.Settings {
		guarded = guarded && reachSetting(name)
	}
	call.Preview = call.Preview && guarded

	return call, nil
}

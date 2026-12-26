package tools

import (
	"context"
	"encoding/json"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
)

// beforeAsk is, by tool, what --ask makes of one call where the tool's arguments say more than preview and confirm alone: whether it changes
// anything, and what is at stake.
var beforeAsk = map[string]func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error){
	"movie_rename":         renameAsked,
	"movie_edit":           editAsked,
	"movie_batch_edit":     editAsked,
	"server_settings_edit": settingsAsked,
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

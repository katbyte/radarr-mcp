package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/go-kt/outside"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/radarr-mcp/sdk/radarr"
)

// Everything Radarr is set up with that comes in kinds - an indexer, a download client, an import list, a notification, a metadata consumer, a
// condition of a custom format or of an auto tagging rule - keeps its settings as a list of named fields (baseUrl, apiKey, categories...), each
// marked with how private its value is. The tools show and take them as a map by name.

// secretNames are the settings that hold a credential and are not named for what they are: a webhook's address is itself the key, and so are the
// addresses Apprise is told to send to, which carry each service's token.
var secretNames = []string{"pass", "signinurl", "webhookurl", "statelessurls"}

// askedSecrets are the settings holding a credential whose names go-kt does not read as one, so a question put to the person (--ask) blanks them too:
// those above, the ones Radarr marks private and the ones ending in key, as Radarr's schemas name them, and a webhook's headers.
var askedSecrets = append([]string{"configurationKey", "consumerKey", "headers", "key", "senderNumber", "userKey"}, secretNames...)

// secretName reports whether a setting's name says it holds a credential. Radarr does not mark every one that does: its list that reads another
// Radarr keeps that Radarr's API key in a field it marks as nothing in particular.
func secretName(name string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "password") || slices.Contains(secretNames, lower) {
		return true
	}

	return slices.ContainsFunc([]string{"key", "token", "secret", "passphrase", "cookie"}, func(end string) bool { return strings.HasSuffix(lower, end) })
}

// secret reports whether a field holds a credential: an API key, a password, a token, a webhook address that is itself the key.
func secret(f *radarr.Field) bool {
	// a user name is marked private too, for Radarr's logs: it is who a thing signs in as, not what it signs in with, and Radarr shows it
	if f.Privacy == radarr.PrivacyLevelPassword || f.Privacy == radarr.PrivacyLevelApiKey {
		return true
	}

	// a list of names and values is a webhook's own headers, which is where its token goes, and Radarr marks it as nothing in particular
	return strings.EqualFold(f.Type, "password") || strings.EqualFold(f.Type, "keyValueList") || secretName(f.Name)
}

// shownFields are fields as a map by name, without the credentials and without the empty ones. A credential that is set is listed by name in
// credentials, so a caller can see that a key is there without seeing it. The notes a kind writes to its user (info fields) are left out.
func shownFields(fields []radarr.Field) (shown map[string]any, credentials []string) {
	shown = map[string]any{}
	for i := range fields {
		f := &fields[i]
		if strings.EqualFold(f.Type, "info") || unset(f.Value) {
			continue
		}
		if secret(f) {
			credentials = append(credentials, f.Name)
			continue
		}
		shown[f.Name] = outsideValue(f.Value)
	}
	slices.Sort(credentials)

	return shown, credentials
}

// outsideValue is a setting's value with an address in it shown without what it may carry a credential in: a webhook's or a tracker's can have a key
// after its "?". It is cleaned first, as every answer is later, so a character that does not show cannot hide an address.
func outsideValue(v any) any {
	if s, ok := v.(string); ok {
		return outside.BlankAddresses(outside.Text(s, answerLength))
	}

	return v
}

// unset reports whether a field value is not set: null, "", or an empty list.
func unset(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []any:
		return len(x) == 0
	}

	return false
}

// fieldDoc is what a field is, for a caller choosing a value for it.
type fieldDoc struct {
	Name        string   `json:"name"`
	Label       string   `json:"label,omitempty"`
	Type        string   `json:"type,omitempty"         jsonschema:"textbox, number, checkbox, select, password, path, tag..."`
	Help        string   `json:"help,omitempty"`
	Default     any      `json:"default,omitempty"      jsonschema:"the value it has when left alone; a credential's is not shown"`
	Options     []string `json:"options,omitempty"      jsonschema:"what a select takes, by name"`
	OptionsFrom string   `json:"options_from,omitempty" jsonschema:"its choices come from the service the kind talks to - an indexer's categories, another Radarr's profiles - and provider_options lists them"`
	Advanced    bool     `json:"advanced,omitempty"`
	Secret      bool     `json:"secret,omitempty"       jsonschema:"a credential: taken, and never shown again"`
}

// fieldDocs describes fields for a caller that has to fill them in.
func fieldDocs(fields []radarr.Field) []fieldDoc {
	out := make([]fieldDoc, 0, len(fields))
	for i := range fields {
		f := &fields[i]
		if strings.EqualFold(f.Type, "info") {
			continue
		}
		doc := fieldDoc{Name: f.Name, Label: f.Label, Type: f.Type, Help: f.HelpText, OptionsFrom: f.SelectOptionsProviderAction, Advanced: isTrue(f.Advanced), Secret: secret(f)}
		if !doc.Secret && !unset(f.Value) {
			doc.Default = f.Value
		}
		for _, o := range f.SelectOptions {
			doc.Options = append(doc.Options, o.Name)
		}
		out = append(out, doc)
	}

	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	return keys
}

// sameJSON reports whether two values are the same once written as JSON, which is how 30 and 30.0 are one number.
func sameJSON(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)

	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

// Records are read and written back whole, and what a caller names in one is named the way Radarr's API names it (enableRss, preferredProtocol,
// backupRetention). So a record is handled as a map of those names, and put back through the client's own type before it is sent, which refuses a
// name the record does not have and a value of the wrong kind.

// fromMap is a record made of a map, refusing a name the record does not have and a value of the wrong kind. what names the record in the error.
func fromMap[T any](values map[string]any, what string) (T, error) {
	v, err := client.FromMap[T](values)
	if err != nil {
		return v, fmt.Errorf("%s: %w", what, err)
	}

	return v, nil
}

// isSet reports whether a value of a record read as a map is the switch true.
func isSet(v any) bool {
	b, ok := v.(bool)

	return ok && b
}

// idOf is the id a record read as a map carries, or 0.
func idOf(values map[string]any) int {
	id, ok := values["id"].(float64)
	if !ok {
		return 0
	}

	return int(id)
}

// textOf is a value of a record read as a map, as text; "" when it is not there.
func textOf(values map[string]any, name string) string {
	switch v := values[name].(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

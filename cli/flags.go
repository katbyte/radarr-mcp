package cli

import (
	"errors"
	"fmt"

	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/settings"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/radarr-mcp/sdk/radarr"
	"github.com/katbyte/radarr-mcp/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	toolName = "radarr-mcp"
	// envPrefix starts every environment variable the tool reads: RADARR_SERVER for --server
	envPrefix = "RADARR"
)

// FlagData is every setting the tool takes. The command line fills what was typed, and load the rest from the environment and the settings file.
type FlagData struct {
	Server string
	Token  string

	// Plain is how far Radarr may be reached over plain http: not at all off this machine unless --allow-http or --allow-http-for says so
	Plain settings.PlainHTTP

	// Tools is which tools a session gets and Serve is how the server is reached: the settings every server shares, declared by go-kt
	Tools registry.Selection
	Serve server.Options

	// flags holds every setting, and from says where one not typed comes from
	flags *pflag.FlagSet
	from  settings.From
}

func configureFlags(root *cobra.Command) *FlagData {
	pflags := root.PersistentFlags()
	f := &FlagData{Plain: settings.PlainHTTP{Server: "Radarr", Secret: "the API key"}, Serve: server.Options{Name: toolName, EnvPrefix: envPrefix}, flags: pflags, from: settings.From{Prefix: envPrefix, File: "." + toolName}}

	pflags.StringVarP(&f.Server, "server", "s", "", "Radarr's url, e.g. https://nas:9898 (with its URL base, if it has one)")
	pflags.StringVarP(&f.Token, "token", "t", "", "the Radarr API key (consider exporting to RADARR_TOKEN instead)")
	settings.PlainHTTPFlags(pflags, &f.Plain)

	registry.Flags(pflags, &f.Tools, "groups of tools to register: all, core (default), curation, acquire, organise, setup, admin, or a resource family like movie (core is always included)")
	server.Flags(pflags, &f.Serve)
	settings.Flags(pflags, f.from)

	return f
}

// load fills every setting not typed on the command line from the environment, or else from the settings file. A command that reads a setting calls
// it first; one that reads none, as version, still runs beside a settings file that is wrong. A setting that is wrong is said alone, with no list of
// every flag after it.
func (f *FlagData) load(cmd *cobra.Command) error {
	if err := settings.Load(f.flags, f.from); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	return nil
}

// connection fills the settings, and refuses a start with no Radarr to reach, no key to reach it with, or plain http asked for in a way that
// contradicts itself, before anything is asked of it.
func (f *FlagData) connection(cmd *cobra.Command) error {
	if err := f.load(cmd); err != nil {
		return err
	}

	if f.Server == "" {
		return errors.New("no Radarr to reach: give --server (RADARR_SERVER), its address, as https://nas:9898")
	}
	if f.Token == "" {
		return errors.New("no API key: give --token (RADARR_TOKEN), from Radarr's Settings, General, Security")
	}

	return f.Plain.Check(f.from)
}

// NewClient is a client for the configured server, which says what it sends to the process's log at the level --log sets, with the API key hidden. A
// server over plain http off this machine is refused unless --allow-http says so, or --allow-http-for names it.
func (f *FlagData) NewClient() (*radarr.Client, error) {
	opts := []client.Option{client.WithLog(clog.Log)}
	if f.Plain.Allow {
		opts = append(opts, client.WithPlainHTTP())
	}
	if len(f.Plain.For) > 0 {
		opts = append(opts, client.WithPlainHTTPFor(f.Plain.For...))
	}

	c, err := radarr.New(f.Server, f.Token, opts...)
	if errors.Is(err, client.ErrPlainHTTP) {
		return nil, fmt.Errorf("%w; %s", err, f.Plain.Hint(f.from, f.Server))
	}

	return c, err
}

// DefaultToolsets is what the binary registers when neither --toolsets nor --allow-tools is given: enough to find things and read them, and nothing
// that writes. The whole surface is thousands of tokens of tool definitions before a question is asked, which is a poor thing to spend a client's
// context on by default. Ask for more with --toolsets, or --toolsets all for everything.
var DefaultToolsets = []string{"core"}

// ToolOptions maps the flags onto the tool registration options, refusing deletes or asking with writes off. The default toolsets are for a binary
// told nothing about which tools it is to serve: an allow list with no toolsets beside it is only the tools it names.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	if err := f.Tools.Check(envPrefix); err != nil {
		return tools.Options{}, err
	}
	sel := f.Tools.WithDefaultSets(DefaultToolsets...)

	return tools.Options{
		EnableWrite:  sel.EnableWrite,
		EnableDelete: sel.EnableDelete,
		Ask:          sel.Ask,
		Toolsets:     sel.Toolsets,
		Allow:        sel.Allow,
		Deny:         sel.Deny,
	}, nil
}

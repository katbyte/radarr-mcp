package cli

import (
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/radarr-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

func serveCmd(f *FlagData) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the MCP server (stdio by default, HTTP with --listen)",
		Long: `Runs the MCP server for AI clients such as Claude Code.

Without --listen it speaks MCP over stdio: register it in .mcp.json with the RADARR_*
environment variables set. With --listen (RADARR_LISTEN, e.g. :8080) it serves the
Streamable HTTP transport at /mcp instead, for an always-on deployment such as the
docker-compose.yml in this repo. --auth-token (RADARR_AUTH_TOKEN) is then required, and
clients must send "Authorization: Bearer <token>"; to serve with no token at all, which
lets anyone who can reach the port use every tool, say so with --allow-no-auth
(RADARR_ALLOW_NO_AUTH=true).

Every tool only reads unless --enable-write (RADARR_ENABLE_WRITE=true) is given; the
tools that delete need --enable-delete as well.

--ask (RADARR_ASK) has each call of a tool that writes, or deletes with --enable-delete,
ask the person at the client first. It loads no tool the other flags leave out, so it
needs --enable-write. A client that cannot ask its user is refused those tools; over
HTTP, so is one older than the 2026-07-28 protocol.

A setting not given as a flag is read from its RADARR_* environment variable, or else from
~/.radarr-mcp, or the one file --config names.`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.connection(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true

			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}
			// an open port is refused before Radarr is asked anything; stdio has no port to guard
			if f.Serve.Listen != "" {
				if err := server.CheckAuth(f.Serve); err != nil {
					return err
				}
			}

			client, err := f.NewClient()
			if err != nil {
				return err
			}

			// tools that take or answer the same type share its schema once they have been called
			srv := mcp.NewServer(&mcp.Implementation{
				Name:    "radarr",
				Title:   "Radarr Library Curator",
				Version: version.Version,
			}, &mcp.ServerOptions{Instructions: server.Instructions(tools.Instructions...), Capabilities: server.FixedTools(), SchemaCache: mcp.NewSchemaCache()})

			registered, err := tools.RegisterAll(srv, client, opts)
			if err != nil {
				return err
			}
			clog.Log.Infof("registered %d tools", len(registered))

			return server.Run(cmd.Context(), srv, f.Serve)
		},
	}
}

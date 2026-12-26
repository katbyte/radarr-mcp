// Package cli implements the radarr-mcp command line interface: the cobra commands, the settings each takes, and the MCP server exposing Radarr
// library tools to AI clients.
package cli

import (
	"fmt"
	"strings"

	"github.com/katbyte/go-kt/text"
	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/radarr-mcp/tools"
	"github.com/spf13/cobra"
)

// toolsetOrder is how `radarr-mcp tools` lists the sets: the base first, then the job most sessions are for.
var toolsetOrder = []string{"core", "curation", "acquire", "organise", "setup", "admin"}

func Make() *cobra.Command {
	root := &cobra.Command{
		Use:   "radarr-mcp [command]",
		Short: "radarr-mcp is an MCP server and CLI for curating a Radarr movie library",
		Long: `An MCP server (and CLI) for curating a Radarr movie library: audit it for the
things that go wrong in a real collection - wrong matches, truncated or mislabelled files,
films on disk Radarr does not know about, downloads that will never finish - and fix what
the audits find, from an AI client such as Claude Code.
Complete documentation is available at https://github.com/katbyte/radarr-mcp`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Run \"radarr-mcp help\" for more information about available radarr-mcp commands.")
			return nil
		},
	}

	f := configureFlags(root)

	root.AddCommand(&cobra.Command{
		Use:           "version",
		Short:         "Print the version number of radarr-mcp",
		Long:          `Print the version number of radarr-mcp`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		Run: func(cmd *cobra.Command, _ []string) {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "radarr-mcp "+version.Version)
		},
	})

	root.AddCommand(toolsCmd(f))
	root.AddCommand(infoCmd(f))
	root.AddCommand(serveCmd(f))

	return root
}

func toolsCmd(f *FlagData) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tools",
		Short: "List the tools and toolsets, and what the current flags would register",
		Long: `Lists every tool radarr-mcp would register with the current flags, grouped by toolset,
with its kind (read, write or delete) and what it does.

Needs no server: it reports what would be registered, not what a server accepts.

  radarr-mcp tools                                       # the default set (core), which only reads
  radarr-mcp tools --toolsets all                        # every tool that reads
  radarr-mcp tools --toolsets all --enable-write         # and every one that writes, but the deletes
  radarr-mcp tools --toolsets curation --enable-write    # audits and the tools that fix what they find
  radarr-mcp tools --toolsets setup --enable-write       # indexers, download clients, lists, notifications, profiles, settings
  radarr-mcp tools --toolsets all --enable-write --ask   # each write asked about first
  radarr-mcp tools -q                                    # names only`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.load(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()
			quiet, _ := cmd.Flags().GetBool("quiet")

			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}
			list, err := tools.Describe(opts)
			if err != nil {
				return err
			}

			if quiet {
				for _, t := range list {
					_, _ = fmt.Fprintln(out, t.Name)
				}
				return nil
			}

			byset := map[string][]tools.ToolInfo{}
			for _, t := range list {
				byset[t.Toolset] = append(byset[t.Toolset], t)
			}
			counts := map[string]int{}
			asks := 0
			for _, t := range list {
				counts[t.Kind]++
				if t.Asks {
					asks++
				}
			}

			for _, set := range toolsetOrder {
				in := byset[set]
				if len(in) == 0 {
					continue
				}
				_, _ = fmt.Fprintf(out, "\n%s (%d)\n", set, len(in))
				for _, t := range in {
					what := text.FirstSentence(t.Description)
					if t.Asks {
						what = "(asks first) " + what
					}
					_, _ = fmt.Fprintf(out, "  %-32s %-6s %s\n", t.Name, t.Kind, what)
				}
			}
			_, _ = fmt.Fprintf(out, "\n%d tools: %d read, %d write, %d delete\n", len(list), counts["read"], counts["write"], counts["delete"])
			if asks > 0 {
				_, _ = fmt.Fprintf(out, "%d ask the person at the client before each call, and are refused to a client that cannot ask\n", asks)
			}
			switch {
			case !opts.EnableWrite:
				_, _ = fmt.Fprintln(out, "tools that write or delete are hidden; --enable-write registers the writes, and --enable-delete beside it the deletes")
			case !opts.EnableDelete:
				_, _ = fmt.Fprintln(out, "delete tools are hidden; --enable-delete registers them")
			}
			_, _ = fmt.Fprintf(out, "\ntoolsets: all, %s\n", strings.Join(tools.ToolsetNames(), ", "))
			_, _ = fmt.Fprintf(out, "families: %s\n", strings.Join(tools.FamilyNames(), ", "))
			_, _ = fmt.Fprintf(out, "select with --toolsets / RADARR_TOOLSETS; core is always included. Default is %s - use --toolsets all for every tool.\n", strings.Join(DefaultToolsets, ","))

			return nil
		},
	}
	cmd.Flags().BoolP("quiet", "q", false, "print tool names only")

	return cmd
}

func infoCmd(f *FlagData) *cobra.Command {
	return &cobra.Command{
		Use:           "info",
		Short:         "Check connectivity and print Radarr's version and root folders",
		Long:          `Connects to the configured Radarr and prints its version, operating system and the root folders it keeps films in, with their free space.`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.connection(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()

			client, err := f.NewClient()
			if err != nil {
				return err
			}

			status, err := client.GetSystemStatus(cmd.Context())
			if err != nil {
				return err
			}
			folders, err := client.GetRootFolder(cmd.Context())
			if err != nil {
				return err
			}

			s := status.Answer
			_, _ = fmt.Fprintf(out, "%s %s (%s %s) at %s\n", s.AppName, s.Version, s.OsName, s.OsVersion, client.Client.BaseURL)
			for _, folder := range folders.Answer {
				_, _ = fmt.Fprintf(out, "  root folder %q, %s free\n", folder.Path, humanBytes(val(folder.FreeSpace)))
			}
			return nil
		},
	}
}

// val is what a nullable field holds, its zero value when it is null.
func val[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}

	return *p
}

// humanBytes renders a byte count the way a disk reports it.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

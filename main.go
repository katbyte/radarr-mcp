// Package main implements radarr-mcp, an MCP server and CLI for curating a Radarr film library.
package main

import (
	"os"

	"github.com/gookit/color"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/radarr-mcp/cli"
)

func main() {
	if err := cli.Make().Execute(); err != nil {
		clog.Log.Error(color.Sprintf("<red>radarr-mcp:</> %v", err))

		os.Exit(1)
	}

	os.Exit(0)
}

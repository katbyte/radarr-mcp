package tools

import (
	"context"
	"errors"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/radarr-mcp/sdk/radarr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type rootFolderRow struct {
	ID              int      `json:"id"`
	Path            string   `json:"path"`
	Accessible      bool     `json:"accessible"         jsonschema:"whether Radarr can reach it now"`
	FreeSpace       int64    `json:"free_space"         jsonschema:"bytes"`
	Movies          int      `json:"movies"             jsonschema:"films kept in it"`
	UnmappedFolders int      `json:"unmapped_folders"   jsonschema:"folders in it no film is in the library for"`
	Unmapped        []string `json:"unmapped,omitempty" jsonschema:"those folders by name, when asked for"`
}

// rootFolderRows lists the root folders with how many films each holds, and with named the folders in each no film is in.
func rootFolderRows(ctx context.Context, c *radarr.Client, named bool) ([]rootFolderRow, error) {
	folders, err := c.GetRootFolder(ctx)
	if err != nil {
		return nil, err
	}
	movies, err := allMovies(ctx, c)
	if err != nil {
		return nil, err
	}
	out := make([]rootFolderRow, 0, len(folders.Answer))
	for _, f := range folders.Answer {
		row := rootFolderRow{ID: int(f.Id), Path: f.Path, Accessible: isTrue(f.Accessible), FreeSpace: val(f.FreeSpace), UnmappedFolders: len(f.UnmappedFolders)}
		if named {
			for _, u := range f.UnmappedFolders {
				row.Unmapped = append(row.Unmapped, u.Name)
			}
			slices.Sort(row.Unmapped)
		}
		for i := range movies {
			if inFolder(movies[i].Path, f.Path) {
				row.Movies++
			}
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b rootFolderRow) int { return strings.Compare(a.Path, b.Path) })

	return out, nil
}

// inFolder reports whether path is inside folder.
func inFolder(path, folder string) bool {
	folder = strings.TrimRight(folder, "/") + "/"

	return strings.HasPrefix(path, folder)
}

func registerRootFolderTools(r *registry) {
	client := r.client

	type rootFolderListIn struct {
		mcpregistry.PageIn
		Unmapped bool `json:"unmapped,omitempty" jsonschema:"also name the folders in each that no film is in the library for"`
	}
	type rootFolderListOut struct {
		RootFolders []rootFolderRow `json:"root_folders"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "rootfolder_list",
		Description: "List the root folders Radarr keeps films in, as paths Radarr sees: whether each is reachable, its free space, how many films it holds and how many folders in it no film is in the library for, with unmapped those folders by name.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in rootFolderListIn) (*mcp.CallToolResult, rootFolderListOut, error) {
		rows, err := rootFolderRows(ctx, client, in.Unmapped)
		if err != nil {
			return nil, rootFolderListOut{}, err
		}

		out := rootFolderListOut{}
		out.RootFolders, out.PageOut = mcpregistry.Page(rows, in.PageIn)

		return nil, out, nil
	})

	type rootFolderAddIn struct {
		Path string `json:"path" jsonschema:"the folder, as Radarr sees it (the path inside its container, when it runs in one)"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "rootfolder_add",
		Description: "Add a root folder for Radarr to keep films in. Radarr checks it can reach and write it; the folders already in it show up as unmapped until films are added for them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in rootFolderAddIn) (*mcp.CallToolResult, rootFolderRow, error) {
		path := strings.TrimSpace(in.Path)
		if path == "" {
			return nil, rootFolderRow{}, errors.New("no path")
		}
		res, err := client.PostRootFolder(ctx, radarr.RootFolderResource{Path: path})
		if err != nil {
			return nil, rootFolderRow{}, err
		}
		f := res.Answer

		return nil, rootFolderRow{ID: int(f.Id), Path: f.Path, Accessible: isTrue(f.Accessible), FreeSpace: val(f.FreeSpace), UnmappedFolders: len(f.UnmappedFolders)}, nil
	})

	type rootFolderDeleteIn struct {
		RootFolder string `json:"root_folder" jsonschema:"the root folder: its path or id"`
	}
	add(r, writeTool, &mcp.Tool{
		Name: "rootfolder_delete",
		Description: "Stop using a root folder: nothing on disk is touched, and films already in it stay in the library with their paths. " +
			"Answers with how many films were still in it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in rootFolderDeleteIn) (*mcp.CallToolResult, rootFolderRow, error) {
		f, err := resolveRootFolder(ctx, client, in.RootFolder)
		if err != nil {
			return nil, rootFolderRow{}, err
		}
		if in.RootFolder == "" {
			return nil, rootFolderRow{}, errors.New("name the root folder to remove")
		}
		rows, err := rootFolderRows(ctx, client, false)
		if err != nil {
			return nil, rootFolderRow{}, err
		}
		if _, err := client.DeleteRootFolderById(ctx, f.Id); err != nil {
			return nil, rootFolderRow{}, err
		}
		for _, row := range rows {
			if row.ID == int(f.Id) {
				return nil, row, nil
			}
		}

		return nil, rootFolderRow{ID: int(f.Id), Path: f.Path}, nil
	})
}

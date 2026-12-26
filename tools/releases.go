package tools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/radarr-mcp/sdk/radarr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// releaseRow is one release an indexer offers for a film.
type releaseRow struct {
	GUID              string   `json:"guid"                          jsonschema:"what release_grab takes, with indexer_id"`
	IndexerID         int      `json:"indexer_id"`
	Indexer           string   `json:"indexer"`
	Title             string   `json:"title"`
	Quality           string   `json:"quality,omitempty"`
	Size              int64    `json:"size"                          jsonschema:"bytes"`
	AgeDays           int      `json:"age_days"`
	Protocol          string   `json:"protocol"                      jsonschema:"usenet or torrent"`
	Seeders           int      `json:"seeders,omitempty"`
	Leechers          int      `json:"leechers,omitempty"`
	Languages         []string `json:"languages,omitempty"`
	ReleaseGroup      string   `json:"release_group,omitempty"`
	CustomFormats     []string `json:"custom_formats,omitempty"`
	CustomFormatScore int      `json:"custom_format_score,omitempty"`
	Approved          bool     `json:"approved"                      jsonschema:"Radarr would grab it on its own"`
	Rejections        []string `json:"rejections,omitempty"          jsonschema:"why it would not"`
}

func releaseOf(r *radarr.ReleaseResource) releaseRow {
	row := releaseRow{
		GUID:              r.Guid,
		IndexerID:         int(r.IndexerId),
		Indexer:           r.Indexer,
		Title:             r.Title,
		Quality:           qualityName(r.Quality),
		Size:              r.Size,
		AgeDays:           r.Age,
		Protocol:          string(r.Protocol),
		Seeders:           val(r.Seeders),
		Leechers:          val(r.Leechers),
		Languages:         languageNames(r.Languages),
		ReleaseGroup:      r.ReleaseGroup,
		CustomFormatScore: r.CustomFormatScore,
		Approved:          isTrue(r.Approved),
		Rejections:        r.Rejections,
	}
	for _, cf := range r.CustomFormats {
		row.CustomFormats = append(row.CustomFormats, cf.Name)
	}

	return row
}

// parsedRow is what Radarr makes of a release or file name.
type parsedRow struct {
	Title             string    `json:"title"                         jsonschema:"the name parsed"`
	MovieTitles       []string  `json:"movie_titles,omitempty"        jsonschema:"the titles Radarr read out of it"`
	Year              int       `json:"year,omitempty"`
	Quality           string    `json:"quality,omitempty"`
	Edition           string    `json:"edition,omitempty"`
	ReleaseGroup      string    `json:"release_group,omitempty"`
	Languages         []string  `json:"languages,omitempty"`
	TmdbID            int       `json:"tmdb_id,omitempty"`
	ImdbID            string    `json:"imdb_id,omitempty"`
	CustomFormats     []string  `json:"custom_formats,omitempty"`
	CustomFormatScore int       `json:"custom_format_score,omitempty"`
	Movie             *movieRow `json:"movie,omitempty"               jsonschema:"the film in the library it matches, when it matches one"`
}

func registerReleaseTools(r *registry) {
	client := r.client

	type releaseSearchIn struct {
		Movie    string `json:"movie"              jsonschema:"the film: its Radarr id, tmdb:<id>, imdb:<tt id>, or its title"`
		Limit    int    `json:"limit,omitempty"    jsonschema:"releases to return, default 20"`
		Approved bool   `json:"approved,omitempty" jsonschema:"only the releases Radarr would grab on its own"`
	}
	type releaseSearchOut struct {
		Total    int          `json:"total"    jsonschema:"releases the indexers offered"`
		Releases []releaseRow `json:"releases" jsonschema:"in Radarr's order of preference"`
	}
	add(r, readTool, &mcp.Tool{
		Name: "release_search",
		Description: "Search the indexers for a film's releases without grabbing anything (Radarr's interactive search): each with its quality, size, age, seeders, custom formats and score, whether Radarr would take it, and why not. " +
			"release_grab takes the one chosen.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in releaseSearchIn) (*mcp.CallToolResult, releaseSearchOut, error) {
		m, err := resolveMovie(ctx, client, in.Movie)
		if err != nil {
			return nil, releaseSearchOut{}, err
		}
		res, err := client.GetRelease(ctx, m.Id)
		if err != nil {
			return nil, releaseSearchOut{}, err
		}
		film := titleYear(m.Title, m.Year)
		for i := range res.Answer {
			r.releases.note(res.Answer[i].Guid, int(res.Answer[i].IndexerId), res.Answer[i].Title+", for "+film)
		}

		out := releaseSearchOut{Total: len(res.Answer)}
		for i := range res.Answer {
			if len(out.Releases) == mcpregistry.LimitOr(in.Limit, 20) {
				break
			}
			if in.Approved && !isTrue(res.Answer[i].Approved) {
				continue
			}
			out.Releases = append(out.Releases, releaseOf(&res.Answer[i]))
		}

		return nil, out, nil
	})

	type releaseGrabIn struct {
		GUID      string `json:"guid"       jsonschema:"the release's guid, from release_search"`
		IndexerID int    `json:"indexer_id" jsonschema:"the indexer_id release_search gave with it"`
	}
	type releaseGrabOut struct {
		GUID      string      `json:"guid"`
		IndexerID int         `json:"indexer_id"`
		Grabbed   *historyRow `json:"grabbed,omitempty" jsonschema:"the grab as Radarr recorded it in its history: the release's name, the film, the quality, the indexer and download client"`
		Queue     []queueRow  `json:"queue"             jsonschema:"the film's downloads in the queue after the grab; a download client that reports only finished downloads shows nothing yet"`
		Import    string      `json:"import,omitempty"  jsonschema:"set when Radarr is likely to refuse the download when it comes in, and why, or when that could not be told: it imports only an upgrade on the film's file, and only with room on the disk"`
	}
	add(r, writeTool, &mcp.Tool{
		Name: "release_grab",
		Description: "Grab a release release_search found: Radarr sends it to its download client, even one it rejected on its own (that is the point of choosing by hand). " +
			"Answers with the grab as Radarr recorded it, the film's downloads in the queue afterwards, and why Radarr is likely to refuse the download when it comes in, if it is.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in releaseGrabIn) (*mcp.CallToolResult, releaseGrabOut, error) {
		if in.GUID == "" || in.IndexerID == 0 {
			return nil, releaseGrabOut{}, errors.New("guid and indexer_id are both required: release_search gives them")
		}
		if _, err := client.PostRelease(ctx, radarr.ReleaseResource{Guid: in.GUID, IndexerId: radarr.IndexerID(in.IndexerID)}); err != nil {
			if strings.Contains(err.Error(), "404") || strings.Contains(strings.ToLower(err.Error()), "cache") {
				return nil, releaseGrabOut{}, fmt.Errorf("Radarr no longer has that release from a search; run release_search again first: %w", err) //nolint:staticcheck // Radarr is a name
			}
			return nil, releaseGrabOut{}, err
		}
		// Radarr answers a grab with no more than it was sent; the history it writes before answering has the rest
		out := releaseGrabOut{GUID: in.GUID, IndexerID: in.IndexerID}
		grab, err := grabOf(ctx, client, in.GUID)
		if err != nil || grab == nil {
			return nil, out, err
		}
		row := historyOf(grab)
		out.Grabbed = &row
		if out.Queue, err = queueFor(ctx, client, []radarr.MovieID{grab.MovieId}); err != nil {
			return nil, out, err
		}

		// the grab went through, so not knowing about the import is said in the answer: a failed call would have it grabbed again
		if out.Import, err = importDoubt(ctx, client, grab); err != nil {
			out.Import = "unknown: Radarr could not be asked about the film's file, its profile or its disk"
		}

		return nil, out, nil
	})

	type parseIn struct {
		Title string `json:"title" jsonschema:"a release or file name, e.g. The.Matrix.1999.1080p.BluRay.x264-GRP"`
	}
	add(r, readTool, &mcp.Tool{
		Name: "release_parse",
		Description: "Parse a release or file name the way Radarr does: the title and year it reads, quality, edition, release group, languages, the custom formats it would match and their score, and the film in the library it maps to. " +
			"How to tell why Radarr grabbed, rejected or mismatched something.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in parseIn) (*mcp.CallToolResult, parsedRow, error) {
		if strings.TrimSpace(in.Title) == "" {
			return nil, parsedRow{}, errors.New("no title to parse")
		}
		res, err := client.GetParse(ctx, in.Title)
		if err != nil {
			return nil, parsedRow{}, err
		}
		p := res.Answer
		out := parsedRow{Title: in.Title, CustomFormatScore: p.CustomFormatScore}
		for _, cf := range p.CustomFormats {
			out.CustomFormats = append(out.CustomFormats, cf.Name)
		}
		if pi := p.ParsedMovieInfo; pi != nil {
			out.MovieTitles = pi.MovieTitles
			out.Year = pi.Year
			out.Quality = qualityName(pi.Quality)
			out.Edition = pi.Edition
			out.ReleaseGroup = pi.ReleaseGroup
			out.Languages = languageNames(pi.Languages)
			out.TmdbID = int(pi.TmdbId)
			out.ImdbID = pi.ImdbId
		}
		if p.Movie != nil && p.Movie.Id != 0 {
			lk, err := loadLookups(ctx, client)
			if err != nil {
				return nil, out, err
			}
			row := rowOf(p.Movie, lk)
			out.Movie = &row
		}

		return nil, out, nil
	})
}

// grabOf finds the history Radarr wrote for the grab of a release, by the release's guid: the newest grab carrying it.
func grabOf(ctx context.Context, c *radarr.Client, guid string) (*radarr.HistoryResource, error) {
	res, err := c.GetHistory(ctx, radarr.GetHistoryOptions{
		Page: new(1), PageSize: new(50), SortKey: "date", SortDirection: radarr.SortDirectionDescending, IncludeMovie: new(true),
	})
	if err != nil {
		return nil, err
	}
	if res.Answer == nil {
		return nil, nil
	}
	for i := range res.Answer.Records {
		h := &res.Answer.Records[i]
		if h.EventType == radarr.MovieHistoryEventTypeGrabbed && h.Data["guid"] == guid {
			return h, nil
		}
	}

	return nil, nil
}

// importDoubt is why Radarr will likely refuse a grab's download when it comes in, or "" when nothing says so. A grab by hand gets past Radarr's
// judgement of the release, but its import judges again: it takes only an upgrade on the film's file, and only with room on the disk.
func importDoubt(ctx context.Context, c *radarr.Client, grab *radarr.HistoryResource) (string, error) {
	held, err := c.GetMovieById(ctx, grab.MovieId)
	if err != nil || held.Answer == nil {
		return "", err
	}
	m := held.Answer

	media, err := c.GetConfigMediaManagement(ctx)
	if err != nil || media.Answer == nil {
		return "", err
	}

	if m.MovieFile != nil {
		profiles, err := c.GetQualityProfile(ctx)
		if err != nil {
			return "", err
		}
		for i := range profiles.Answer {
			if p := &profiles.Answer[i]; p.Id == m.QualityProfileId {
				if why := notAnUpgrade(p, m.MovieFile, grab, media.Answer.DownloadPropersAndRepacks); why != "" {
					return "unlikely: " + why + ", and Radarr imports only an upgrade; delete the file first, or grab something better", nil
				}
			}
		}
	}

	return noRoom(ctx, c, m, grab, media.Answer)
}

// notAnUpgrade is why Radarr's import would take a grab as no better than the film's file, or "": as Radarr judges it, a lower quality in the film's
// profile, or the same with an earlier revision while propers count, or the same with a lower custom format score.
func notAnUpgrade(p *radarr.QualityProfileResource, file *radarr.MovieFileResource, grab *radarr.HistoryResource, propers radarr.ProperDownloadTypes) string {
	if file.Quality == nil || file.Quality.Quality == nil || grab.Quality == nil || grab.Quality.Quality == nil {
		return ""
	}
	had, got := file.Quality, grab.Quality

	hadRank, gotRank := qualityRank(p, had.Quality.Id), qualityRank(p, got.Quality.Id)
	if hadRank < 0 || gotRank < 0 || gotRank > hadRank {
		return ""
	}
	if gotRank < hadRank {
		return fmt.Sprintf("the film's file is %s, which %s ranks above %s", had.Quality.Name, p.Name, got.Quality.Name)
	}

	same := "the film's file is " + had.Quality.Name + " too"
	if had.Quality.Id != got.Quality.Id {
		same = fmt.Sprintf("the film's file is %s, which %s ranks with %s", had.Quality.Name, p.Name, got.Quality.Name)
	}
	switch {
	case propers != radarr.ProperDownloadTypesDoNotPrefer && revisionBelow(got.Revision, had.Revision):
		return same + ", in a later revision (a proper or repack)"
	case grab.CustomFormatScore < val(file.CustomFormatScore):
		return fmt.Sprintf("%s, with a custom format score of %d against this release's %d", same, val(file.CustomFormatScore), grab.CustomFormatScore)
	}

	return ""
}

// qualityRank is a quality's place in a profile, worst first, as Radarr ranks it on import: every quality in a group has the group's place. It is -1
// for a quality the profile does not hold.
func qualityRank(p *radarr.QualityProfileResource, id int) int {
	for i, item := range p.Items {
		if item.Quality != nil && item.Quality.Id == id {
			return i
		}
		for _, child := range item.Items {
			if child.Quality != nil && child.Quality.Id == id {
				return i
			}
		}
	}

	return -1
}

// revisionBelow reports whether one revision is older than another, as Radarr orders them: a real one counts first, then a proper or repack.
func revisionBelow(a, b *radarr.Revision) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Real != b.Real {
		return a.Real < b.Real
	}

	return a.Version < b.Version
}

// noRoom is why Radarr's import would refuse a grab for want of space, or "": the film's root folder has less free than the release's size and the
// room Radarr keeps free, unless Radarr is set to skip that check.
func noRoom(ctx context.Context, c *radarr.Client, m *radarr.MovieResource, grab *radarr.HistoryResource, media *radarr.MediaManagementConfigResource) (string, error) {
	size, err := strconv.ParseInt(grab.Data["size"], 10, 64)
	if err != nil || size <= 0 || isTrue(media.SkipFreeSpaceCheckWhenImporting) {
		return "", nil //nolint:nilerr // a grab whose size Radarr did not record is one whose room cannot be judged
	}

	roots, err := c.GetRootFolder(ctx)
	if err != nil {
		return "", err
	}
	keep := int64(media.MinimumFreeSpaceWhenImporting) << 20
	for _, rf := range roots.Answer {
		if strings.TrimRight(rf.Path, `/\`) != strings.TrimRight(m.RootFolderPath, `/\`) || rf.FreeSpace == nil || *rf.FreeSpace >= size+keep {
			continue
		}

		need := "this " + gb(size) + " release"
		if keep > 0 {
			need += " and the " + gb(keep) + " Radarr keeps free"
		}

		return fmt.Sprintf("unlikely: %s has %s free, too little for %s; make room first", rf.Path, gb(*rf.FreeSpace), need), nil
	}

	return "", nil
}

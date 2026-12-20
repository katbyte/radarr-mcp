//go:build acceptance

package tools_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/radarr-mcp/lib/testenv"
)

// finding is one audit finding, by the film's "Title (Year)".
func finding(t *testing.T, out map[string]any, name string) map[string]any {
	t.Helper()

	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if titleYear(acctest.Str(f["title"]), acctest.NumOr0(f["year"])) == name {
			return f
		}
	}
	t.Fatalf("no finding for %s in %v", name, out["findings"])

	return nil
}

// details are the details of an audit's findings, sorted.
func details(t *testing.T, out map[string]any) []string {
	t.Helper()

	rows := acctest.Rows(t, out["findings"], "findings")
	ds := make([]string, 0, len(rows))
	for _, f := range rows {
		ds = append(ds, acctest.Str(f["detail"]))
	}
	slices.Sort(ds)

	return ds
}

// filmAudits are the audits that check each film, and what each finds in the
// fixtures. The clean films are clean: every one of these leaves
// /media/movies alone.
var filmAudits = map[string][]string{
	"audit_missing_files":       {"Alien³ (1992)"},
	"audit_unmonitored":         {"Alien Resurrection (1997)"},
	"audit_cutoff_unmet":        {"Blade Runner 2049 (2017)", "Heat (1995)"},
	"audit_profile_mismatch":    {"Blade Runner 2049 (2017)", "Contact (1997)", "Heat (1995)"},
	"audit_runtime":             {"Interstellar (2014)"},
	"audit_resolution_mismatch": {"Blade Runner 2049 (2017)"},
	"audit_quality":             {"Spirited Away (2001)"},
	"audit_size":                nil, // nothing has a minimum until TestAuditSize gives one
	"audit_language":            {"Akira (1988)"},
	"audit_dynamic_range":       {"The Matrix (1999)"},
	"audit_subtitles":           nil, // every film is in English, or Japanese with English subtitles
	"audit_year_mismatch":       {"Dune (1984)"},
	"audit_missing_metadata":    nil,
	"audit_removed":             nil,
}

func TestAuditsFindWhatTheFixturesCarry(t *testing.T) {
	for audit, want := range filmAudits {
		t.Run(audit, func(t *testing.T) {
			out := suite.Call(t, audit, nil)
			if got := findings(t, out); !slices.Equal(got, want) {
				t.Errorf("%s = %v, want %v", audit, got, want)
			}
			if acctest.Num(t, out["total_findings"], "total_findings") != len(want) || acctest.Num(t, out["scanned"], "scanned") == 0 {
				t.Errorf("%s counts = %v scanned, %v found", audit, out["scanned"], out["total_findings"])
			}
			// every finding names its film and, when there is one, its file
			for _, f := range acctest.Rows(t, out["findings"], "findings") {
				if acctest.Num(t, f["id"], "id") == 0 || acctest.Str(f["path"]) == "" || acctest.Str(f["detail"]) == "" {
					t.Errorf("%s finding = %v", audit, f)
				}
			}

			// the clean root folder is clean
			if got := findings(t, suite.Call(t, audit, map[string]any{"root_folder": moviesRoot})); len(got) != 0 {
				t.Errorf("%s found %v among the clean films", audit, got)
			}
		})
	}
}

// Each finding's detail says what is wrong in a way a person can act on:
// the numbers, the names, and what Radarr made of it.
func TestAuditDetails(t *testing.T) {
	for _, tc := range []struct {
		audit, film string
		want        []string
	}{
		{"audit_missing_files", "Alien³ (1992)", []string{"monitored, no file, and wanted since its release on disc or online", "never searched"}},
		{"audit_unmonitored", "Alien Resurrection (1997)", []string{"Radarr will never download it"}},
		{"audit_cutoff_unmet", "Heat (1995)", []string{"HDTV-720p is below HD-1080p's cutoff of Bluray-1080p"}},
		{"audit_profile_mismatch", "Contact (1997)", []string{"Bluray-2160p is not a quality HD-1080p allows", "Bluray-1080p"}},
		{"audit_runtime", "Interstellar (2014)", []string{"the file runs 40 minutes, the film 169", "shorter"}},
		{"audit_resolution_mismatch", "Blade Runner 2049 (2017)", []string{"named 2160p", "the video is 1280x720 (720p)", "Radarr graded it Bluray-720p"}},
		{"audit_quality", "Spirited Away (2001)", []string{"480 lines (720x480), below 720", "a legacy codec (XviD)"}},
		{"audit_language", "Akira (1988)", []string{"audio is eng, none in Japanese (the film's original language)"}},
		{"audit_dynamic_range", "The Matrix (1999)", []string{"named HDR, but the video is SDR"}},
		{"audit_year_mismatch", "Dune (1984)", []string{"the folder says 2021, the film is 1984"}},
	} {
		f := finding(t, suite.Call(t, tc.audit, nil), tc.film)
		for _, w := range tc.want {
			if !strings.Contains(acctest.Str(f["detail"]), w) {
				t.Errorf("%s %s = %q, want it to say %q", tc.audit, tc.film, f["detail"], w)
			}
		}
	}
}

// A limit caps the worklist, never the count; scoping to a root folder or a
// tag narrows what is scanned.
func TestAuditLimitsAndScopes(t *testing.T) {
	out := suite.Call(t, "audit_profile_mismatch", map[string]any{"limit": 1})
	if n := len(acctest.Rows(t, out["findings"], "findings")); n != 1 || acctest.Num(t, out["total_findings"], "total_findings") != 3 {
		t.Errorf("limit 1 = %d findings of %v", n, out["total_findings"])
	}

	all := suite.Call(t, "audit_missing_metadata", nil)
	messyOnly := suite.Call(t, "audit_missing_metadata", map[string]any{"root_folder": messyRoot})
	if acctest.Num(t, all["scanned"], "scanned") != len(fixtures()) || acctest.Num(t, messyOnly["scanned"], "scanned") != len(messy) {
		t.Errorf("scanned %v in all, %v in %s; want %d and %d", all["scanned"], messyOnly["scanned"], messyRoot, len(fixtures()), len(messy))
	}

	// a tag scopes to the films carrying it: give two films one, then take it off
	ids := []any{titleYear(messyHeat, 1995), titleYear(messyAkira, 1988)}
	suite.Call(t, "movie_batch_edit", map[string]any{"movies": ids, "add_tags": []any{"audit-scope"}})
	t.Cleanup(func() {
		_, _ = suite.Invoke("movie_batch_edit", map[string]any{"movies": ids, "remove_tags": []any{"audit-scope"}})
		_, _ = suite.Invoke("tag_delete", map[string]any{"tag": "audit-scope"})
	})
	tagged := suite.Call(t, "audit_cutoff_unmet", map[string]any{"tag": "audit-scope"})
	if got := findings(t, tagged); !slices.Equal(got, []string{"Heat (1995)"}) || acctest.Num(t, tagged["scanned"], "scanned") != 2 {
		t.Errorf("tagged cutoff unmet = %v (scanned %v)", got, tagged["scanned"])
	}

	for _, args := range []map[string]any{{"root_folder": "/nowhere"}, {"tag": "no-such-tag"}} {
		if msg := suite.CallErr(t, "audit_runtime", args); !strings.Contains(msg, "no root folder") && !strings.Contains(msg, "no tag") {
			t.Errorf("audit_runtime %v = %q", args, msg)
		}
	}
}

// The runtime audit's tolerance is a percentage of the film's runtime.
func TestAuditRuntimeTolerance(t *testing.T) {
	if got := findings(t, suite.Call(t, "audit_runtime", map[string]any{"tolerance_percent": 80})); len(got) != 0 {
		t.Errorf("a 76%% shortfall flagged at an 80%% tolerance: %v", got)
	}
	if got := findings(t, suite.Call(t, "audit_runtime", map[string]any{"tolerance_percent": 70})); !slices.Equal(got, []string{"Interstellar (2014)"}) {
		t.Errorf("a 76%% shortfall at a 70%% tolerance = %v", got)
	}
}

// The quality audit's floor and bitrate: at 480 lines the DVD rip is flagged
// for its codec alone, and a bitrate floor catches every one of these still
// frames.
func TestAuditQualityThresholds(t *testing.T) {
	out := suite.Call(t, "audit_quality", map[string]any{"min_resolution": 480})
	if d := details(t, out); len(d) != 1 || d[0] != "a legacy codec (XviD)" {
		t.Errorf("at 480 lines = %v", d)
	}
	out = suite.Call(t, "audit_quality", map[string]any{"min_bitrate_kbps": 1000})
	if n := acctest.Num(t, out["total_findings"], "total_findings"); n != 17 {
		t.Errorf("a 1000 kbps floor found %d of the 17 files, want all", n)
	}
	// fewest lines first
	if first := acctest.Rows(t, out["findings"], "findings")[0]; acctest.Str(first["title"]) != messySpirited {
		t.Errorf("the worst file is not first: %v", first)
	}
}

// The subtitles audit takes the languages a viewer follows: in French, nothing in the fixtures can be followed, Princess Mononoke for its
// Japanese audio and English subtitles, Akira for its English audio and no subtitles at all.
func TestAuditSubtitleChoice(t *testing.T) {
	for _, args := range []map[string]any{{"languages": []any{"French"}}, {"languages": []any{"fre"}, "files": true}} {
		out := suite.Call(t, "audit_subtitles", args)
		for film, want := range map[string]string{
			"Princess Mononoke (1997)": "audio is jpn, subtitles eng, none in",
			"Akira (1988)":             "audio is eng, no subtitles in",
		} {
			if detail := acctest.Str(finding(t, out, film)["detail"]); !strings.Contains(detail, want) {
				t.Errorf("audit_subtitles %v: %s = %q, want it to say %q", args, film, detail, want)
			}
		}
		// the XviD rip's audio carries no language, so it could be anything
		if slices.Contains(findings(t, out), "Spirited Away (2001)") {
			t.Errorf("audit_subtitles %v flagged audio with no language tag", args)
		}
	}

	// in Japanese, only all finds the films with no Japanese subtitles: Princess Mononoke is in Japanese already
	if got := findings(t, suite.Call(t, "audit_subtitles", map[string]any{"languages": []any{"Japanese"}})); slices.Contains(got, "Princess Mononoke (1997)") || !slices.Contains(got, "Akira (1988)") {
		t.Errorf("audit_subtitles [Japanese] = %v", got)
	}
	if got := findings(t, suite.Call(t, "audit_subtitles", map[string]any{"languages": []any{"English"}, "all": true})); slices.Contains(got, "Princess Mononoke (1997)") || !slices.Contains(got, "Alien (1979)") {
		t.Errorf("audit_subtitles [English] all = %v", got)
	}
}

// The disk space audit checks every root folder, and with a floor no disk meets, flags each of them saying how much is free.
func TestAuditDiskSpace(t *testing.T) {
	roots := acctest.Rows(t, suite.Call(t, "rootfolder_list", nil)["root_folders"], "root_folders")
	out := suite.Call(t, "audit_disk_space", map[string]any{"min_free_percent": 101, "min_free_gb": 1 << 30})
	if acctest.Num(t, out["scanned"], "scanned") != len(roots) || acctest.Num(t, out["total_findings"], "total_findings") != len(roots) {
		t.Fatalf("audit_disk_space with an unmeetable floor = %v of %d root folders", out, len(roots))
	}
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if acctest.Str(f["path"]) == "" || !strings.Contains(acctest.Str(f["detail"]), "free") {
			t.Errorf("audit_disk_space finding = %v", f)
		}
	}

	if one := suite.Call(t, "audit_disk_space", map[string]any{"root_folder": moviesRoot, "min_free_percent": 101}); acctest.Num(t, one["scanned"], "scanned") != 1 {
		t.Errorf("audit_disk_space in %s scanned %v", moviesRoot, one["scanned"])
	}
}

// The root folder list names the folders no film is in when asked, and only counts them otherwise.
func TestRootFolderListNamesUnmappedFolders(t *testing.T) {
	named := map[string][]string{}
	for _, r := range acctest.Rows(t, suite.Call(t, "rootfolder_list", map[string]any{"unmapped": true})["root_folders"], "root_folders") {
		named[acctest.Str(r["path"])] = acctest.Strs(t, acctest.OrEmptyList(r["unmapped"]), "unmapped")
	}
	if !slices.Contains(named[moviesRoot], "Ronin (1998)") || !slices.Contains(named[messyRoot], "Alien (1979) Directors Cut") {
		t.Errorf("rootfolder_list unmapped = %v", named)
	}
	for _, r := range acctest.Rows(t, suite.Call(t, "rootfolder_list", nil)["root_folders"], "root_folders") {
		if r["unmapped"] != nil {
			t.Errorf("rootfolder_list without unmapped = %v", r)
		}
	}
}

// The language audit takes the languages a film should have when given
// them, rather than its original language.
func TestAuditLanguageChoice(t *testing.T) {
	out := suite.Call(t, "audit_language", map[string]any{"languages": []any{"Japanese"}})
	got := findings(t, out)
	// every tagged file is English but Princess Mononoke's; the XviD rip
	// carries no tag and is never said to lack one
	if slices.Contains(got, "Princess Mononoke (1997)") || slices.Contains(got, "Spirited Away (2001)") || !slices.Contains(got, "Alien (1979)") {
		t.Errorf("audit_language [Japanese] = %v", got)
	}
	if got := findings(t, suite.Call(t, "audit_language", map[string]any{"languages": []any{"eng", "Japanese"}})); len(got) != 0 {
		t.Errorf("with English or Japanese allowed = %v", got)
	}
}

// Nothing has a minimum size until one is set: then the thumbnail-sized
// WEBDL-1080p file is the one outside it.
func TestAuditSize(t *testing.T) {
	if got := findings(t, suite.Call(t, "audit_size", nil)); len(got) != 0 {
		t.Fatalf("with Radarr's default sizes = %v", got)
	}
	suite.Call(t, "qualitydefinition_edit", map[string]any{"quality": "WEBDL-1080p", "min_size": 1})
	t.Cleanup(func() {
		_, _ = suite.Invoke("qualitydefinition_edit", map[string]any{"quality": "WEBDL-1080p", "min_size": 0})
	})

	out := suite.Call(t, "audit_size", nil)
	if got := findings(t, out); !slices.Equal(got, []string{"Gattaca (1997)"}) {
		t.Fatalf("with a WEBDL-1080p minimum = %v", got)
	}
	if d := acctest.Str(finding(t, out, "Gattaca (1997)")["detail"]); !strings.Contains(d, "below WEBDL-1080p's minimum of 1") {
		t.Errorf("detail = %q", d)
	}

	// the fix, when the limit is what is wrong rather than the file: a
	// limit the file falls inside clears it
	suite.Call(t, "qualitydefinition_edit", map[string]any{"quality": "WEBDL-1080p", "min_size": 0})
	if got := findings(t, suite.Call(t, "audit_size", nil)); len(got) != 0 {
		t.Errorf("after the minimum was lowered = %v", got)
	}
}

// Naming: with renaming off Radarr gives no file names, and the audit says
// so while still checking the folders; switched on, it finds the files not
// named by the scheme.
func TestAuditNaming(t *testing.T) {
	off := suite.Call(t, "audit_naming", nil)
	if got := details(t, off); !slices.Equal(got, []string{`folder "Dune (2021)" would be named "Dune (1984)"`}) || !strings.Contains(acctest.Str(off["note"]), "renaming is switched off") {
		t.Errorf("renaming off = %v (note %q)", got, off["note"])
	}

	suite.Call(t, "naming_edit", map[string]any{"rename_movies": true})
	t.Cleanup(func() { _, _ = suite.Invoke("naming_edit", map[string]any{"rename_movies": false}) })

	on := suite.Call(t, "audit_naming", nil)
	want := []string{
		`file "Blade Runner 2049 (2017) Bluray-2160p.mkv" would be named "Blade Runner 2049 (2017) Bluray-720p.mkv"`,
		`file "Dune (2021) Bluray-1080p.mkv" would be named "Dune (1984) Bluray-1080p.mkv"`,
		`file "Spirited Away (2001) DVDRip XviD.avi" would be named "Spirited Away (2001) DVD.avi"`,
		`file "the.matrix.1999.1080p.bluray.hdr.x264-GRP.mkv" would be named "The Matrix (1999) Bluray-1080p.mkv"`,
		`folder "Dune (2021)" would be named "Dune (1984)"`,
	}
	if got := details(t, on); !slices.Equal(got, want) || on["note"] != nil {
		t.Errorf("renaming on = %v\nwant %v", got, want)
	}
	// folders false skips the one-request-a-film half
	if got := details(t, suite.Call(t, "audit_naming", map[string]any{"folders": false})); len(got) != 4 {
		t.Errorf("folders false = %v", got)
	}
}

// The unmapped folders: a film on disk the library has never heard of, and a
// second copy of one it keeps elsewhere, which says which.
func TestAuditUnmappedFolders(t *testing.T) {
	out := suite.Call(t, "audit_unmapped_folders", nil)
	if got := findings(t, out); !slices.Equal(got, []string{"Alien (1979)", "Ronin (1998)"}) {
		t.Fatalf("unmapped = %v", got)
	}
	ronin := finding(t, out, "Ronin (1998)")
	if acctest.Str(ronin["path"]) != unmappedRonin || ronin["duplicate_of"] != nil || !strings.Contains(acctest.Str(ronin["detail"]), "not in the library") {
		t.Errorf("Ronin = %v", ronin)
	}
	cut := finding(t, out, "Alien (1979)")
	if acctest.Str(cut["path"]) != unmappedAlienCut || acctest.Num(t, cut["duplicate_of"], "duplicate_of") != movieID(t, "Alien", 1979) ||
		!strings.Contains(acctest.Str(cut["detail"]), "a second copy of Alien (1979), which the library keeps at /media/movies/Alien (1979) (this one says Directors Cut)") {
		t.Errorf("the director's cut = %v", cut)
	}
	if got := findings(t, suite.Call(t, "audit_unmapped_folders", map[string]any{"root_folder": moviesRoot})); !slices.Equal(got, []string{"Ronin (1998)"}) {
		t.Errorf("in %s = %v", moviesRoot, got)
	}
}

// The untracked files: the 1080p copy of Contact beside the 2160p one Radarr
// took, with Radarr's reason for not taking it - and none of the files the
// library does track, even ones whose names Radarr cannot parse as their
// film (Blade Runner 2049 reads as a film of 2049).
// A folder renamed behind Radarr's back: the film's folder is gone, the
// audit names the folder that reads as the film, and movie_edit points the
// film at it, with its file back.
func TestAuditMissingFolders(t *testing.T) {
	addScratch(t)
	// nothing is missing to start with
	if got := findings(t, suite.Call(t, "audit_missing_folders", nil)); len(got) != 0 {
		t.Fatalf("audit_missing_folders = %v, want nothing", got)
	}
	renamed := moviesRoot + "/Moon (2009) [remux]"
	if err := os.Rename(testenv.HostPath(scratchFolder), testenv.HostPath(renamed)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(testenv.HostPath(renamed)) })

	f := finding(t, suite.Call(t, "audit_missing_folders", nil), "Moon (2009)")
	if acctest.Str(f["path"]) != scratchFolder || acctest.Str(f["folder"]) != renamed || !strings.Contains(acctest.Str(f["detail"]), "reads as this film") {
		t.Fatalf("the renamed film = %v", f)
	}

	row := acctest.Rows(t, suite.Call(t, "movie_edit", map[string]any{"movie": "Moon", "folder": "Moon (2009) [remux]"})["movies"], "movies")
	if len(row) != 1 || acctest.Str(row[0]["path"]) != renamed || !acctest.BoolOf(row[0]["has_file"]) {
		t.Fatalf("after pointing the film at the folder = %v", row)
	}
	if got := findings(t, suite.Call(t, "audit_missing_folders", nil)); len(got) != 0 {
		t.Errorf("still missing after the fix: %v", got)
	}
	file := acctest.Object(t, suite.Call(t, "movie_get", map[string]any{"movie": "Moon"})["file"], "file")
	if !strings.HasPrefix(acctest.Str(file["path"]), renamed+"/") {
		t.Errorf("the film's file is %v, want it in the renamed folder", file["path"])
	}
	// and the folder is no longer one no film is in
	for _, u := range acctest.Rows(t, suite.Call(t, "audit_unmapped_folders", nil)["findings"], "findings") {
		if acctest.Str(u["path"]) == renamed {
			t.Errorf("the folder is still unmapped: %v", u)
		}
	}
}

func TestAuditUntrackedFiles(t *testing.T) {
	out := suite.Call(t, "audit_untracked_files", nil)
	if got := findings(t, out); !slices.Equal(got, []string{"Contact (1997)"}) {
		t.Fatalf("untracked = %v", got)
	}
	f := finding(t, out, "Contact (1997)")
	if acctest.Str(f["file"]) != "Contact (1997) Bluray-1080p.mkv" || !strings.Contains(acctest.Str(f["detail"]), "Not an upgrade for existing movie file") {
		t.Errorf("Contact = %v", f)
	}
	if acctest.Num(t, out["scanned"], "scanned") != 17 {
		t.Errorf("scanned %v films with files, want 17", out["scanned"])
	}
}

// The collection gaps: the library holds one of The Matrix Collection's four films and two of Dune's three, Dune: Part Three having opened in
// December 2026, and every film of the other collections it touches (Heat 2, only announced, is not a gap until it is released).
func TestAuditCollectionGaps(t *testing.T) {
	out := suite.Call(t, "audit_collection_gaps", nil)
	if got := findings(t, out); !slices.Equal(got, []string{"Dune Collection", "The Matrix Collection"}) {
		t.Fatalf("gaps = %v", out["findings"])
	}
	if dune := finding(t, out, "Dune Collection"); acctest.Str(dune["detail"]) != "holds 2 of 3: missing Dune: Part Three (2026)" {
		t.Errorf("Dune = %v", dune)
	}

	matrix := finding(t, out, "The Matrix Collection")
	if acctest.Str(matrix["detail"]) != "holds 1 of 4: missing The Matrix Reloaded (2003), The Matrix Revolutions (2003), The Matrix Resurrections (2021)" {
		t.Errorf("The Matrix = %v", matrix)
	}
	if missing := acctest.Rows(t, matrix["missing"], "missing"); len(missing) != 3 || acctest.Num(t, missing[0]["tmdb_id"], "tmdb_id") != 604 {
		t.Errorf("missing = %v", missing)
	}
	with := suite.Call(t, "audit_collection_gaps", map[string]any{"include_unreleased": true})
	var heat bool
	for _, f := range acctest.Rows(t, with["findings"], "findings") {
		if acctest.Str(f["title"]) == "Heat Collection" && strings.Contains(acctest.Str(f["detail"]), "Heat 2") {
			heat = true
		}
	}
	if !heat {
		t.Errorf("with the unreleased counted, Heat 2 is not a gap: %v", with["findings"])
	}
}

// audit_all reports each audit's count, and leaves the two slow ones to deep.
func TestAuditAll(t *testing.T) {
	shallow := suite.Call(t, "audit_all", nil)
	if got := acctest.Strs(t, acctest.OrEmptyList(shallow["skipped"]), "skipped"); !slices.Equal(got, []string{"audit_naming", "audit_untracked_files"}) {
		t.Errorf("skipped = %v", got)
	}
	deep := suite.Call(t, "audit_all", map[string]any{"deep": true})
	if deep["skipped"] != nil {
		t.Errorf("deep skipped %v", deep["skipped"])
	}
	total := 0
	for _, row := range acctest.Rows(t, deep["audits"], "audits") {
		name := acctest.Str(row["audit"])
		alone := suite.Call(t, name, nil)
		if row["total_findings"] != alone["total_findings"] || row["scanned"] != alone["scanned"] {
			t.Errorf("audit_all says %s found %v of %v, the audit %v of %v", name, row["total_findings"], row["scanned"], alone["total_findings"], alone["scanned"])
		}
		total += acctest.Num(t, row["total_findings"], "total_findings")
	}
	if acctest.Num(t, deep["total_findings"], "total_findings") != total {
		t.Errorf("total %v, the audits sum to %d", deep["total_findings"], total)
	}
	scoped := suite.Call(t, "audit_all", map[string]any{"root_folder": moviesRoot})
	for _, row := range acctest.Rows(t, scoped["audits"], "audits") {
		// the disk space audit is about the disk the root folder is on, which is the test machine's
		if name := acctest.Str(row["audit"]); name != "audit_unmapped_folders" && name != "audit_collection_gaps" && name != "audit_queue" && name != "audit_disk_space" && acctest.Num(t, row["total_findings"], "total_findings") != 0 {
			t.Errorf("audit_all in %s: %s found %v", moviesRoot, name, row["total_findings"])
		}
	}
}

package nativeui

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The notes are written once, for the web UI; this window ships a copy.
func TestWhatsNewMatchesTheWebUI(t *testing.T) {
	src, err := os.ReadFile("../../web/src/components/whats-new/releaseNotes.ts")
	if err != nil {
		t.Fatal(err)
	}
	ts := strings.ReplaceAll(string(src), "\r\n", "\n")
	_, ts, _ = strings.Cut(ts, "export const RELEASE_NOTES: ReleaseNotes[] = ")
	ts, _, _ = strings.Cut(ts, "\n]\n")
	quoted := `('(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*")`
	var want []string
	for _, m := range regexp.MustCompile(`(?m)^\s*(?:(?:version|title|description|leadDescription|path|cta): )?`+quoted+`,$`).FindAllStringSubmatch(ts, -1) {
		s := m[1]
		if s[0] == '\'' {
			s = `"` + strings.ReplaceAll(strings.ReplaceAll(s[1:len(s)-1], `\'`, `'`), `"`, `\"`) + `"`
		}
		v, err := strconv.Unquote(s)
		if err != nil {
			t.Fatalf("%s: %v", m[1], err)
		}
		want = append(want, v)
	}
	var got []string
	for _, n := range releaseCatalog {
		got = append(got, n.Version)
		for _, h := range n.Highlights {
			for _, s := range []string{h.Title, h.Description, h.LeadDescription, h.Path, h.CTA} {
				if s != "" {
					got = append(got, s)
				}
			}
		}
		got = append(got, n.Improvements...)
	}
	if len(want) < 100 || !slices.Equal(got, want) {
		t.Errorf("whatsnew.json (%d texts) differs from releaseNotes.ts (%d): run node scripts/gen-native-whats-new.mjs", len(got), len(want))
	}
}

func TestEveryNoteHasAnIconAndAKnownPage(t *testing.T) {
	h := newHarness(t)
	// Pages of the web UI this window does not have.
	missing := []string{"", "/gitops", "/checks/vulnerabilities"}
	for _, n := range releaseCatalog {
		for _, hl := range n.Highlights {
			if noteIcons[hl.Icon] == nil {
				t.Errorf("%s has no icon %q", hl.ID, hl.Icon)
			}
			if (h.app.notesLink(hl.Path) == nil) != slices.Contains(missing, hl.Path) {
				t.Errorf("%s: path %q", hl.ID, hl.Path)
			}
		}
	}
}

func TestUnreadReleases(t *testing.T) {
	catalog := []releaseNotes{{Version: "v1.15.0"}, {Version: "v1.17.0"}, {Version: "v1.16.0"}, {Version: "v1.18.0"}}
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		name, current string
		seen          *string
		prior         bool
		want          string
	}{
		{"a fresh install", "1.17.2", nil, false, ""},
		{"an install older than the record", "1.17.2", nil, true, "v1.17.0 v1.16.0 v1.15.0"},
		{"an upgrade over a release", "v1.17.0", str("v1.15.3"), true, "v1.17.0 v1.16.0"},
		{"a patch", "v1.17.1", str("v1.17.0"), true, ""},
		{"a record that is no version", "v1.16.0", str("dev"), true, "v1.16.0 v1.15.0"},
		{"a development build", "dev", nil, true, ""},
	} {
		var got []string
		for _, n := range unreadReleases(c.current, c.seen, c.prior, catalog) {
			got = append(got, n.Version)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %v, want %s", c.name, got, c.want)
		}
	}
	if _, ok := nextSeenVersion("1.16.0", str("v1.17.0")); ok {
		t.Error("a downgrade moved the record back")
	}
	if v, ok := nextSeenVersion("1.18.0", str("v1.17.0")); !ok || v != "v1.18.0" {
		t.Errorf("next %q", v)
	}
}

func TestComposedNotesWeighNewerReleases(t *testing.T) {
	hl := func(id string, n float64) releaseHighlight {
		return releaseHighlight{ID: id, Title: id, Importance: n}
	}
	got := composeReleases([]releaseNotes{
		{Version: "v4", Highlights: []releaseHighlight{hl("a", 6), hl("b", 8)}, Improvements: []string{"i4"}},
		{Version: "v3", Highlights: []releaseHighlight{hl("c", 10), hl("d", 8), hl("e", 4)}},
		{Version: "v2", Highlights: []releaseHighlight{hl("f", 10), hl("g", 8), hl("h", 2)}},
		{Version: "v1", Highlights: []releaseHighlight{hl("z", 10)}},
	})
	var ids []string
	for _, h := range got.highlights {
		ids = append(ids, h.ID)
	}
	if s := strings.Join(ids, " "); s != "b c a d f g e" {
		t.Errorf("cards %s", s)
	}
	if got.score != 8+7.5+6+6+5 || got.complete || len(got.versions) != 3 {
		t.Errorf("score %v, complete %v, versions %v", got.score, got.complete, got.versions)
	}
	if len(got.lines) != 2 || got.lines[0] != (noteLine{"v2", "h"}) || got.lines[1] != (noteLine{"v4", "i4"}) {
		t.Errorf("lines %+v", got.lines)
	}
}

// notesHarness is a window just started after an upgrade.
func notesHarness(t *testing.T, page string, state, usage map[string]any) *harness {
	h := newHarness(t)
	h.tt.SetSize(1400, 1100)
	h.app.OpenURL = func(string) error { return nil }
	h.route("/api/whats-new", state)
	h.route("/api/usage-data", usage)
	h.api.answers = map[string]func(string) (int, any){
		"POST /api/whats-new/seen":          func(string) (int, any) { return 204, nil },
		"POST /api/usage-data/prompt-shown": func(string) (int, any) { return 204, nil },
		"PUT /api/usage-data": func(string) (int, any) {
			return 200, map[string]any{"state": "on", "canChange": true}
		},
	}
	h.app.setKind(page)
	h.settle()
	h.app.loadWhatsNew()
	h.settle()
	return h
}

func TestWhatsNewOpensOnHomeAfterAnUpgrade(t *testing.T) {
	h := notesHarness(t, pageHome, map[string]any{"currentVersion": "1.18.0", "storage": "server", "seenVersion": "v1.17.0", "priorInstall": true},
		map[string]any{"state": "undecided", "canChange": true, "ask": true})
	if !h.app.whatsNew.open {
		t.Fatal("not opened")
	}
	h.wantTexts("the notes", "What's new in Radar v1.18", "v1.17.0", "Help improve Radar", "Got it", "Full changelog", "ALSO IN THIS RELEASE")
	if len(h.postsOf("/api/usage-data/prompt-shown")) != 1 {
		t.Error("the question was not recorded as shown")
	}
	h.click("Send usage stats")
	h.settle()
	h.wantTexts("the answer", "Thanks. Change this any time in Settings > Privacy.")
	h.click("Got it")
	h.settle()
	w := h.postsOf("/api/whats-new/seen")
	if h.app.whatsNew.open || len(w) != 1 || !strings.Contains(string(w[0].body), `"v1.18.0"`) {
		t.Fatalf("open %v, recorded %+v", h.app.whatsNew.open, w)
	}
	if len(h.app.unreadNotes()) != 0 {
		t.Error("the dot stayed")
	}
	h.click("What's new")
	h.tt.Frame()
	h.wantTexts("the notes again", "What's new in Radar v1.18")
}

func TestWhatsNewWaitsOffHome(t *testing.T) {
	h := notesHarness(t, pageTopology, map[string]any{"currentVersion": "1.18.0", "storage": "server", "seenVersion": "v1.16.0", "priorInstall": true},
		map[string]any{"state": "off", "canChange": true})
	if h.app.whatsNew.open {
		t.Fatal("opened over another page")
	}
	if len(h.app.unreadNotes()) == 0 {
		t.Fatal("nothing unread")
	}
	h.click("What's new")
	h.tt.Frame()
	h.wantTexts("the notes", "What's new since Radar v1.16", "v1.16.0", "v1.18.0")
	h.wantNoTexts("a decided user", "Help improve Radar")
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if len(h.postsOf("/api/whats-new/seen")) != 1 {
		t.Error("closing did not record the notes")
	}
}

func TestFreshInstallStartsTheRecordSilently(t *testing.T) {
	h := notesHarness(t, pageHome, map[string]any{"currentVersion": "1.18.0", "storage": "server"}, map[string]any{"state": "undecided"})
	if h.app.whatsNew.open || len(h.postsOf("/api/whats-new/seen")) != 1 {
		t.Fatalf("open %v, posts %v", h.app.whatsNew.open, h.postsOf("/api/whats-new/seen"))
	}
}

func TestDevelopmentBuildHasNoNotes(t *testing.T) {
	h := notesHarness(t, pageHome, map[string]any{"currentVersion": "dev", "storage": "server", "priorInstall": true}, map[string]any{"state": "undecided"})
	h.wantNoTexts("a development build", "What's new")
	if len(h.postsOf("/api/whats-new/seen")) != 0 {
		t.Error("recorded a build that is no version")
	}
}

func TestNoteOpensItsPage(t *testing.T) {
	h := notesHarness(t, pageHome, map[string]any{"currentVersion": "1.18.0", "storage": "server", "seenVersion": "v1.17.0", "priorInstall": true}, map[string]any{"state": "off"})
	for _, n := range h.app.whatsNew.notes.highlights {
		if n.Path == "/issues" {
			h.click(n.CTA + ": " + n.Title)
			h.settle()
			if h.app.whatsNew.open || h.app.page != pageIssues {
				t.Fatalf("open %v, page %s", h.app.whatsNew.open, h.app.page)
			}
			return
		}
	}
	t.Fatal("no note about Issues")
}

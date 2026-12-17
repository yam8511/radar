package nativeui

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/skyhook-io/radar/internal/usagedata"
)

// The What's New dialog, the web UI's WhatsNew. Its notes are a copy of
// web/src/components/whats-new/releaseNotes.ts, written by
// scripts/gen-native-whats-new.mjs, and its rules are that file's.

const (
	changelogURL  = "https://radarhq.io/changelog"
	maxNoteCards  = 7
	maxNoteLines  = 8
	scoredCards   = 5
	autoOpenScore = 25
)

// releaseWeights is how much a highlight counts by how far back its release is.
var releaseWeights = []float64{1, 0.75, 0.5}

type releaseHighlight struct {
	ID              string  `json:"id"`
	Icon            string  `json:"icon"`
	Title           string  `json:"title"`
	Description     string  `json:"description"`
	LeadDescription string  `json:"leadDescription"`
	Importance      float64 `json:"importance"`
	Path            string  `json:"path"`
	CTA             string  `json:"cta"`

	version string
	score   float64
}

type releaseNotes struct {
	Version      string             `json:"version"`
	Highlights   []releaseHighlight `json:"highlights"`
	Improvements []string           `json:"improvements"`
}

//go:embed whatsnew.json
var whatsNewJSON []byte

var releaseCatalog = func() []releaseNotes {
	var out []releaseNotes
	if err := json.Unmarshal(whatsNewJSON, &out); err != nil {
		panic("nativeui: whatsnew.json: " + err.Error())
	}
	return out
}()

type noteLine struct{ version, text string }

// composedNotes is one dialog made of several releases.
type composedNotes struct {
	versions   []string // newest first
	highlights []releaseHighlight
	lines      []noteLine
	score      float64
	complete   bool // false when older unseen releases were left out
}

var versionPattern = regexp.MustCompile(`^v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// releaseVersion is nil for a build that is no release, as a development one.
func releaseVersion(s string) *semver.Version {
	if !versionPattern.MatchString(strings.TrimSpace(s)) {
		return nil
	}
	v, err := semver.NewVersion(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	return v
}

// releasesUpTo are the notes at or below a version, newest first.
func releasesUpTo(version string, catalog []releaseNotes) []releaseNotes {
	cur := releaseVersion(version)
	if cur == nil {
		return nil
	}
	var out []releaseNotes
	for _, n := range catalog {
		if v := releaseVersion(n.Version); v != nil && !v.GreaterThan(cur) {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, func(x, y releaseNotes) int {
		return releaseVersion(y.Version).Compare(releaseVersion(x.Version))
	})
	return out
}

// unreadReleases are the notes after the last seen version. A fresh install
// has nothing to compare with and gets none; one that predates the record, or
// whose record is no version, gets them all.
func unreadReleases(current string, seen *string, priorInstall bool, catalog []releaseNotes) []releaseNotes {
	available := releasesUpTo(current, catalog)
	if seen == nil {
		return cond(priorInstall, available, nil)
	}
	last := releaseVersion(*seen)
	if last == nil {
		return available
	}
	return slices.DeleteFunc(available, func(n releaseNotes) bool { return !releaseVersion(n.Version).GreaterThan(last) })
}

// composeReleases makes one dialog of releases ordered newest first.
func composeReleases(releases []releaseNotes) composedNotes {
	shown := releases[:min(len(releases), len(releaseWeights))]
	out := composedNotes{complete: len(shown) == len(releases)}
	var ranked []releaseHighlight
	for i, n := range shown {
		out.versions = append(out.versions, n.Version)
		for _, h := range n.Highlights {
			h.version, h.score = n.Version, h.Importance*releaseWeights[i]
			ranked = append(ranked, h)
		}
	}
	slices.SortStableFunc(ranked, func(x, y releaseHighlight) int { return cmp.Compare(y.score, x.score) })
	cards := min(len(ranked), maxNoteCards)
	out.highlights = ranked[:cards]
	for _, h := range ranked[cards:] {
		out.lines = append(out.lines, noteLine{h.version, h.Title})
	}
	for _, n := range shown {
		for _, text := range n.Improvements {
			out.lines = append(out.lines, noteLine{n.Version, text})
		}
	}
	out.lines = out.lines[:min(len(out.lines), maxNoteLines)]
	for _, h := range out.highlights[:min(cards, scoredCards)] {
		out.score += h.score
	}
	return out
}

// nextSeenVersion is what to record once the notes of version were shown. It
// only moves forward, so a downgrade does not replay notes on the way back up.
func nextSeenVersion(version string, seen *string) (string, bool) {
	v := releaseVersion(version)
	if v == nil {
		return "", false
	}
	if seen != nil {
		if last := releaseVersion(*seen); last != nil && !v.GreaterThan(last) {
			return "", false
		}
	}
	return vPrefixed(version), true
}

func vPrefixed(version string) string { return "v" + trimV(version) }

var releaseLinePattern = regexp.MustCompile(`^(v\d+\.\d+)\.\d+$`)

// releaseLine is v1.15 for v1.15.0: its patches show the same notes.
func releaseLine(version string) string { return releaseLinePattern.ReplaceAllString(version, "$1") }

// WhatsNewState is which notes this install has shown.
type WhatsNewState struct {
	CurrentVersion string  `json:"currentVersion"`
	Storage        string  `json:"storage"`
	SeenVersion    *string `json:"seenVersion"`
	PriorInstall   bool    `json:"priorInstall"`
}

func (c *Client) WhatsNew(ctx context.Context) (WhatsNewState, error) {
	var out WhatsNewState
	err := c.do(ctx, http.MethodGet, "/whats-new", nil, &out)
	return out, err
}

func (c *Client) MarkWhatsNewSeen(ctx context.Context, version string) error {
	return c.send(ctx, http.MethodPost, "/whats-new/seen", nil, map[string]string{"version": version}, nil)
}

func (c *Client) MarkUsagePromptShown(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/usage-data/prompt-shown", nil, nil)
}

type whatsNewDialog struct {
	open  bool
	state *WhatsNewState
	notes composedNotes
	since *string // the last version seen, when the notes cover what came after
	to    string

	usage usageAsk
}

// usageAsk is the usage-stats question under the notes, asked when the
// server says to.
type usageAsk struct {
	offered, recorded bool
	status            usagedata.Status
	busy              bool
	answer            *bool
	err               string
}

// loadWhatsNew reads what was shown before and, on Home, opens the notes when
// what the user missed is worth an interruption. Elsewhere, and for less, the
// rail's dot carries them.
func (a *App) loadWhatsNew() {
	go func() {
		st, err := a.client.WhatsNew(context.Background())
		if err != nil {
			log.Printf("[nativeui] Failed to read the What's New state: %v", err)
			return
		}
		usage, err := a.client.UsageData(context.Background())
		if err != nil {
			log.Printf("[nativeui] Failed to read the usage stats setting: %v", err)
		}
		a.post(func() {
			w := &a.whatsNew
			w.state = &st
			w.usage.offered = usage.Ask
			a.setUsageStatus(usage)
			if st.Storage != "server" {
				return
			}
			unread := a.unreadNotes()
			if len(unread) == 0 {
				if st.SeenVersion == nil {
					a.recordNotesSeen(st.CurrentVersion)
				}
				return
			}
			if notes := composeReleases(unread); notes.score >= autoOpenScore && a.page == pageHome {
				w.show(notes, st.SeenVersion)
			}
		})
	}()
}

func (w *whatsNewDialog) show(notes composedNotes, since *string) {
	w.notes, w.since, w.to = notes, since, w.state.CurrentVersion
	w.open = true
}

// notesAvailable is whether there are notes for this version at all.
func (a *App) notesAvailable() bool {
	return a.whatsNew.state != nil && len(releasesUpTo(a.whatsNew.state.CurrentVersion, releaseCatalog)) > 0
}

func (a *App) unreadNotes() []releaseNotes {
	s := a.whatsNew.state
	if s == nil || s.Storage != "server" {
		return nil
	}
	return unreadReleases(s.CurrentVersion, s.SeenVersion, s.PriorInstall, releaseCatalog)
}

// openWhatsNew shows the unseen notes, or the newest once all were seen.
func (a *App) openWhatsNew() {
	w := &a.whatsNew
	if !a.notesAvailable() {
		return
	}
	if unread := a.unreadNotes(); len(unread) > 0 {
		w.show(composeReleases(unread), w.state.SeenVersion)
		return
	}
	w.show(composeReleases(releasesUpTo(w.state.CurrentVersion, releaseCatalog)[:1]), nil)
}

func (a *App) closeWhatsNew() {
	a.whatsNew.open = false
	a.recordNotesSeen(a.whatsNew.to)
}

func (a *App) recordNotesSeen(version string) {
	s := a.whatsNew.state
	if s.Storage != "server" {
		return
	}
	next, ok := nextSeenVersion(version, s.SeenVersion)
	if !ok {
		return
	}
	go func() {
		// Only a saved record clears the dot; the next close tries again.
		if err := a.client.MarkWhatsNewSeen(context.Background(), next); err != nil {
			log.Printf("[nativeui] Failed to record that the notes of %s were shown: %v", next, err)
			return
		}
		a.post(func() { s.SeenVersion = &next })
	}()
}

// usageAskShown records that the question was on screen: the server asks
// again only months later.
func (a *App) usageAskShown(u *usageAsk) {
	if u.recorded {
		return
	}
	u.recorded = true
	go func() {
		if err := a.client.MarkUsagePromptShown(context.Background()); err != nil {
			log.Printf("[nativeui] Failed to record the usage stats question as shown: %v", err)
		}
	}()
}

func (a *App) answerUsageAsk(u *usageAsk, on bool) {
	u.busy, u.err = true, ""
	go func() {
		st, err := a.client.SetUsageData(context.Background(), on)
		a.post(func() {
			u.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to change usage stats: %v", err)
				u.err = "Could not save your answer: " + err.Error()
				return
			}
			u.answer = &on
			a.setUsageStatus(st)
		})
	}()
}

// notesLink opens the page a note's button names. The web UI's pages this
// window does not have get no button.
func (a *App) notesLink(path string) func() {
	if path == "/resources/customresourcedefinitions?apiGroup=apiextensions.k8s.io" {
		return func() { a.openKindNamed("CustomResourceDefinition", "apiextensions.k8s.io") }
	}
	if path == "/cost/rightsizing" {
		return func() {
			a.costTab = 1
			a.setKind(pageCost)
			a.loadPage()
		}
	}
	page, ok := map[string]string{
		"/applications":           pageApplications,
		"/checks":                 pageAudit,
		"/checks/vulnerabilities": pageVulns,
		"/cnpg":                   pageCNPG,
		"/issues":                 pageIssues,
		"/topology":               pageTopology,
		"/traffic":                pageTraffic,
		"/velero":                 pageVelero,
	}[path]
	if !ok {
		return nil
	}
	return func() { a.setKind(page) }
}

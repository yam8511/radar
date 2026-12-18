package nativeui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/capacityapi"
)

// Activity (web/src/components/capacity/CapacityActivity.tsx): episodes
// Radar built from Karpenter's retained events, one cursor page at a time.

const capActivityLimit = 50

// capActivityTypeOrder is the order of the type pills.
var capActivityTypeOrder = []capacityapi.ActivityType{
	capacityapi.ActivityProvision, capacityapi.ActivityLaunchFailure, capacityapi.ActivityRegistrationFailure,
	capacityapi.ActivityInitializationFailure, capacityapi.ActivityDisruption, capacityapi.ActivityInterruption,
	capacityapi.ActivityTermination, capacityapi.ActivityConfigChange,
}

// capActivityWindows are the window pills, in hours (0: what Radar retains).
var capActivityWindows = []struct {
	hours int
	label string
}{{0, "Retained"}, {1, "Last hour"}, {6, "Last 6 hours"}, {24, "Last 24 hours"}}

// capActivityFilters are what the web UI keeps in the URL; the search is not
// among them, since it only narrows the page already loaded.
type capActivityFilters struct {
	pool, claim, node, typ, since string
}

type capActivityQuery struct {
	limit                                 int
	cursor, since, pool, claim, node, typ string
}

type capActivity struct {
	f      capActivityFilters
	search string
	page   loaded[capacityapi.ActivityResponse]
	due    time.Time
	// The cursor held, the ones before it, the page shown while a cursor the
	// server forgot is recovered, and whether that happened.
	cursor    string
	history   []string
	retained  *capacityapi.ActivityResponse
	recovered bool
	// open holds the episodes the user opened or closed; the rest follow the
	// web UI's default: the first one open unless a search is typed.
	open       map[string]bool
	provenance map[string]bool
	pools      capPoolSelector
}

func newCapActivity() capActivity {
	return capActivity{open: map[string]bool{}, provenance: map[string]bool{}}
}

// reset applies new filters and starts again from the newest page.
func (s *capActivity) reset(f capActivityFilters) {
	s.f = f
	s.toNewest()
}

// toNewest drops the held cursor: the web UI's pagination.reset.
func (s *capActivity) toNewest() {
	s.cursor, s.history, s.retained, s.recovered = "", nil, nil, false
	s.refresh()
}

// refresh reads again now; a read in flight for what was asked before is
// dropped when it answers.
func (s *capActivity) refresh() {
	s.page.gen++
	s.page.loading = false
	s.due = time.Time{}
}

func (s *capActivity) goNext(next string) {
	if s.page.ok {
		d := s.page.data
		s.retained = &d
	}
	s.history = append(s.history, s.cursor)
	s.cursor, s.recovered = next, false
	s.refresh()
}

func (s *capActivity) goBack() {
	if len(s.history) == 0 {
		return
	}
	if s.page.ok {
		d := s.page.data
		s.retained = &d
	}
	s.cursor = s.history[len(s.history)-1]
	s.history = s.history[:len(s.history)-1]
	s.recovered = false
	s.refresh()
}

// validSince is the since filter the server is sent: an unreadable one is
// dropped, and the page says so.
func (f capActivityFilters) validSince() (string, bool) {
	if f.since == "" {
		return "", true
	}
	if _, err := time.Parse(time.RFC3339, f.since); err != nil {
		return "", false
	}
	return f.since, true
}

func (f capActivityFilters) any(search string) bool {
	return f.pool != "" || f.claim != "" || f.node != "" || strings.TrimSpace(search) != "" || f.since != "" || f.typ != ""
}

// capWindowPreset is the web UI's activityWindowPreset: which pill a since
// time stands for, within ten minutes; -1 for a custom time, 0 for none.
func capWindowPreset(since string, now time.Time) int {
	if since == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return -1
	}
	age := now.Sub(t)
	for _, h := range []int{1, 6, 24} {
		d := age - time.Duration(h)*time.Hour
		if d < 0 {
			d = -d
		}
		if d <= 10*time.Minute {
			return h
		}
	}
	return -1
}

// capActivityPoll reads the page while it is drawn: every 30 seconds on the
// newest page, once for a held cursor (polling there would race membership
// changes and move the user's page under them).
func (a *App) capActivityPoll() {
	if a.switching() {
		return
	}
	s := &a.capacity.act
	now := time.Now()
	if s.page.loading || now.Before(s.due) {
		return
	}
	every := capRefresh
	if s.page.ok && s.page.data.State == capacityapi.IntegrationSyncing {
		every = capSyncRefresh
	}
	if s.cursor != "" {
		every = 100 * 365 * 24 * time.Hour
	}
	s.due = now.Add(every)
	since, _ := s.f.validSince()
	q := capActivityQuery{limit: capActivityLimit, cursor: s.cursor, since: since, pool: s.f.pool, claim: s.f.claim, node: s.f.node, typ: s.f.typ}
	s.page.gen++
	gen := s.page.gen
	s.page.loading = true
	go func() {
		d, err := a.client.CapacityActivity(context.Background(), q)
		a.post(func() {
			if gen != s.page.gen {
				return
			}
			s.page.loading, s.page.err = false, err
			if err == nil {
				s.page.data, s.page.ok = d, true
				return
			}
			if q.cursor != "" && capCursorInvalid(err) {
				// The web UI's useCapacityCursorRecovery: back to the newest
				// page, keeping the last one on screen meanwhile.
				if s.page.ok {
					d := s.page.data
					s.retained = &d
				}
				s.cursor, s.history, s.recovered = "", nil, true
				s.page.err = nil
				s.page.gen++
				s.due = time.Time{}
			}
		})
	}()
}

// capEpisodeMatches is the web UI's episodeMatchesSearch; term is lower case.
func capEpisodeMatches(e capacityapi.ActivityEpisode, term string) bool {
	hay := []string{e.Summary, activityTypeLabel(e.Type), string(e.State), e.PrimaryReasonCode}
	for _, id := range []*capacityapi.ResourceIdentity{e.Pool, e.Claim, e.Node} {
		if id != nil {
			hay = append(hay, id.Ref.Kind, id.Ref.Name)
		}
	}
	for _, ev := range e.Evidence {
		hay = append(hay, ev.ReasonCode, ev.RawReason, ev.RawMessage)
	}
	for _, h := range hay {
		if h != "" && strings.Contains(strings.ToLower(h), term) {
			return true
		}
	}
	return false
}

// capEpisodeDuration is the duration badge: shown only when both ends were
// observed.
func capEpisodeDuration(e capacityapi.ActivityEpisode) string {
	switch {
	case e.DurationSeconds != nil:
		return capFormatDuration(time.Duration(*e.DurationSeconds*float64(time.Second)), true)
	case e.State == capacityapi.ActivityOpen:
		return "in progress"
	case e.State == capacityapi.ActivityObserved:
		return "point observation"
	}
	return "—"
}

// capActivityStateTone is the web UI's ACTIVITY_STATE_SEVERITY. "ended" is
// toneless on purpose: the episode ended with no evidence either way.
func capActivityStateSeverity(s capacityapi.ActivityState) string {
	switch s {
	case capacityapi.ActivityFailed:
		return "error"
	case capacityapi.ActivityBlocked:
		return "warning"
	case capacityapi.ActivityOpen:
		return "info"
	case capacityapi.ActivityCompleted:
		return "success"
	}
	return "neutral"
}

func capActivityStateTip(s capacityapi.ActivityState) string {
	if s == capacityapi.ActivityEnded {
		return "Ended without a recorded cause — the subject went away before reaching its goal. Radar does not claim this failed or succeeded."
	}
	return ""
}

// capRetentionLabel is the web UI's retentionLabel.
func capRetentionLabel(r capacityapi.Retention) string {
	parts := []string{strings.ReplaceAll(r.Mode, "_", " ")}
	if r.MaxAgeSeconds != nil {
		parts = append(parts, "up to "+capFormatDuration(time.Duration(*r.MaxAgeSeconds)*time.Second, false))
	}
	if r.MaxEvents != nil {
		parts = append(parts, strconv.Itoa(*r.MaxEvents)+" events max")
	}
	return strings.Join(parts, " · ")
}

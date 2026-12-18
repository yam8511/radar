package nativeui

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/skyhook-io/radar/internal/usagedata"
	"github.com/skyhook-io/radar/internal/version"
)

// Nudges are what Radar asks or announces unasked: the star callout, the
// update notice, the usage-stats card, What's New and the poll. They share
// the window's corner and, as in the web UI, the poll waits for all others.

const (
	githubRepoURL = "https://github.com/skyhook-io/radar"
	githubAPIURL  = "https://api.github.com/repos/skyhook-io/radar"

	firstRunDelay = 15 * time.Second
	thanksFor     = 4 * time.Second
	updateEvery   = time.Hour

	starWidth = 1100 // the window's width from which the star button shows
)

// starCalloutDelay leaves time for a prompt on the command line, after which
// the server no longer asks for one here.
var starCalloutDelay = 3 * time.Second

// NudgeState is what the web UI keeps in the browser about them.
type NudgeState struct {
	// DismissedUpdate is the release whose notice was closed.
	DismissedUpdate string `json:"dismissedUpdate,omitempty"`
	CloudSeen       bool   `json:"cloudSeen,omitempty"`
	// CloudHintsHidden are the Radar Cloud hints closed for good, by entry.
	CloudHintsHidden map[string]bool `json:"cloudHintsHidden,omitempty"`
	// CloudShareShown is how many copies of a link offered Radar Cloud.
	CloudShareShown int       `json:"cloudShareShown,omitempty"`
	Poll            PollState `json:"poll"`
}

// SetNudgeState restores what an earlier run kept.
func (a *App) SetNudgeState(s NudgeState) { a.nudge.saved = s }

type nudges struct {
	saved    NudgeState
	seen     map[string]bool // shown since the app started
	star     starState
	update   loaded[version.UpdateInfo]
	updateAt time.Time
	firstRun firstRunCard
	poll     pollState
	// settingsUpdate is the update panel opened from the Settings header.
	settingsUpdate bool
}

type firstRunCard struct {
	readyAt    time.Time
	shown      bool
	closed     bool
	answeredAt time.Time
	ask        usageAsk
}

func (a *App) saveNudges() {
	if a.SaveNudgeState == nil {
		return
	}
	if err := a.SaveNudgeState(a.nudge.saved); err != nil {
		log.Printf("[nativeui] Failed to keep the state of the notices: %v", err)
	}
}

func (a *App) loadNudges() {
	a.loadStar()
	a.checkUpdate()
	a.loadPoll()
}

// checkUpdate asks what the latest release is, at most once an hour.
func (a *App) checkUpdate() {
	n := &a.nudge
	if n.update.loading || time.Since(n.updateAt) < updateEvery {
		return
	}
	n.updateAt = time.Now()
	load(a, &n.update, a.client.VersionCheck)
}

func (a *App) updateAvailable() bool {
	u := a.nudge.update
	return u.ok && u.data.UpdateAvail && u.data.LatestVersion != ""
}

// updateAnnounced is whether the notice has something left to say.
func (a *App) updateAnnounced() bool {
	return a.updateAvailable() && a.nudge.saved.DismissedUpdate != a.nudge.update.data.LatestVersion
}

func (a *App) updateShowing() bool { return a.updateAnnounced() && !a.firstRunShowing() }

func (a *App) dismissUpdate() {
	a.nudge.saved.DismissedUpdate = a.nudge.update.data.LatestVersion
	a.saveNudges()
}

// setUsageStatus gives every place that asks the same answer.
func (a *App) setUsageStatus(st usagedata.Status) {
	a.whatsNew.usage.status = st
	a.nudge.firstRun.ask.status = st
}

// firstRunShowing is whether the card is up: once shown it stays until it is
// answered or closed, unless the choice was made elsewhere meanwhile.
func (a *App) firstRunShowing() bool {
	f := &a.nudge.firstRun
	return f.shown && !f.closed && (f.ask.answer != nil || f.ask.status.State == usagedata.StateUndecided && f.ask.status.CanChange)
}

// advanceFirstRun shows the card once a new user has had time to look at the
// cluster, and takes it away a moment after the answer. It returns how long
// until it has something to do again, 0 for nothing to wait for.
func (a *App) advanceFirstRun(now time.Time) time.Duration {
	f := &a.nudge.firstRun
	if f.ask.answer != nil && !f.closed {
		if f.answeredAt.IsZero() {
			f.answeredAt = now
		}
		left := thanksFor - now.Sub(f.answeredAt)
		f.closed = left <= 0
		return max(left, 0)
	}
	if f.shown || !f.ask.status.FirstRunPrompt {
		return 0
	}
	if f.readyAt.IsZero() {
		f.readyAt = now.Add(firstRunDelay)
	}
	if left := f.readyAt.Sub(now); left > 0 {
		return left
	}
	if !a.updateAnnounced() {
		f.shown = true
		a.usageAskShown(&f.ask)
	}
	return 0
}

// nudgeShowing is whether any of them but self is on screen.
func (a *App) nudgeShowing(self string) bool {
	for id, on := range a.nudgesShown() {
		if on && id != self {
			return true
		}
	}
	return false
}

func (a *App) nudgesShown() map[string]bool {
	return map[string]bool{
		nudgeStar:     a.nudge.star.callout && a.nudge.star.visible,
		nudgeUpdate:   a.updateShowing(),
		nudgeFirstRun: a.firstRunShowing(),
		nudgeWhatsNew: a.whatsNew.open,
		nudgePoll:     a.nudge.poll.phase == pollCard || a.nudge.poll.phase == pollDialog,
	}
}

const (
	nudgeStar     = "github-star"
	nudgeUpdate   = "update-notice"
	nudgeFirstRun = "usage-prompt"
	nudgeWhatsNew = "whats-new"
	nudgePoll     = "oss-poll"
)

func (a *App) nudgeSeen(self string) bool {
	for id := range a.nudge.seen {
		if id != self {
			return true
		}
	}
	return false
}

func (a *App) recordNudges() {
	for id, on := range a.nudgesShown() {
		if !on || a.nudge.seen[id] {
			continue
		}
		if a.nudge.seen == nil {
			a.nudge.seen = map[string]bool{}
		}
		a.nudge.seen[id] = true
	}
}

// The GitHub star button.

type starState struct {
	count   int
	counted bool
	starred bool
	gh      bool // the gh command can star for the user
	callout bool
	visible bool // the window is wide enough for the button
	busy    bool
}

type starStatus struct {
	Starred      bool `json:"starred"`
	GhAvailable  bool `json:"ghAvailable"`
	ShouldPrompt bool `json:"shouldPrompt"`
}

func (c *Client) StarStatus(ctx context.Context) (starStatus, error) {
	var out starStatus
	err := c.do(ctx, http.MethodGet, "/github/starred", nil, &out)
	return out, err
}

func (c *Client) Star(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/github/star", nil, nil)
}

func (c *Client) DismissStar(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/github/dismiss", nil, nil)
}

func (a *App) loadStar() {
	s := &a.nudge.star
	if a.FetchURL != nil {
		go func() {
			var repo struct {
				Stars *int `json:"stargazers_count"`
			}
			data, err := a.FetchURL(context.Background(), githubAPIURL)
			if err == nil {
				err = json.Unmarshal(data, &repo)
			}
			if err != nil {
				log.Printf("[nativeui] Failed to read the star count: %v", err)
			}
			if err != nil || repo.Stars == nil {
				return
			}
			a.post(func() { s.count, s.counted = *repo.Stars, true })
		}()
	}
	go func() {
		st, err := a.client.StarStatus(context.Background())
		if err != nil {
			log.Printf("[nativeui] Failed to read whether Radar is starred: %v", err)
			return
		}
		a.post(func() { s.starred, s.gh = st.Starred, st.GhAvailable })
		if !st.ShouldPrompt || st.Starred {
			return
		}
		time.Sleep(starCalloutDelay)
		st, err = a.client.StarStatus(context.Background())
		if err != nil {
			log.Printf("[nativeui] Failed to read whether to ask for a star: %v", err)
			return
		}
		if st.ShouldPrompt && !st.Starred {
			a.post(func() { s.callout = !s.starred })
		}
	}()
}

// star stars the repository with gh, or opens it for the user to do so.
func (a *App) star() {
	s := &a.nudge.star
	switch {
	case s.starred:
		a.openLink(githubRepoURL)
	case !s.gh:
		a.dismissStar()
		a.openLink(githubRepoURL)
	case !s.busy:
		s.busy = true
		go func() {
			err := a.client.Star(context.Background())
			a.post(func() {
				s.busy = false
				if err != nil {
					log.Printf("[nativeui] Failed to star Radar: %v", err)
					a.openLink(githubRepoURL)
					return
				}
				s.starred, s.callout = true, false
				if s.counted {
					s.count++
				}
			})
		}()
	}
}

// dismissStar takes the callout away; the server asks again much later.
func (a *App) dismissStar() {
	a.nudge.star.callout = false
	go func() {
		if err := a.client.DismissStar(context.Background()); err != nil {
			log.Printf("[nativeui] Failed to record the star prompt as dismissed: %v", err)
		}
	}()
}

// withQuery adds params to a link, keeping those it has.
func withQuery(link string, params url.Values) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme == "" {
		return link
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	return u.String()
}

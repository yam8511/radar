package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

var (
	pgActivityHours  = []int{6, 24, 168}
	pgActivityLabels = []string{"6 h", "24 h", "7 d"}
)

type cnpgActivityState struct {
	span     int // of pgActivityHours
	spanSet  bool
	interval pgInterval
	shown    string // the range the lines below are of
	read     loaded[pgActivity]
	tv       *timelineView
}

type pgActivity struct {
	Events           []TimelineEvent `json:"events"`
	AttributionSince *time.Time      `json:"attributionSince"`
	Truncated        bool            `json:"truncated"`
}

func (c *Client) CNPGClusterActivity(ctx context.Context, namespace, name string, since, until time.Time) (pgActivity, error) {
	q := url.Values{"since": {since.UTC().Format(time.RFC3339)}, "limit": {"500"}}
	if !until.IsZero() {
		q.Set("until", until.UTC().Format(time.RFC3339))
	}
	var out pgActivity
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/activity", q, &out)
	return out, err
}

// openCNPGActivity opens the Activity tab on a time range.
func (a *App) openCNPGActivity(d *detailState, since, until time.Time) {
	d.pg().activity.interval = pgInterval{since, until}
	a.setTab(tabPGActivity)
}

func (a *App) cnpgActivityTab(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	st := &o.activity
	if !st.spanSet {
		st.span, st.spanSet = 1, true
	}
	key := fmt.Sprint("last/", pgActivityHours[st.span])
	if st.interval.set() {
		key = fmt.Sprint(st.interval.since.Unix(), "/", st.interval.until.Unix())
	}
	if key != st.shown {
		st.shown, st.tv = key, nil
		st.read = loaded[pgActivity]{gen: st.read.gen + 1}
		delete(o.due, "activity")
	}
	pollRead(a, o.due, "activity", &st.read, 30*time.Second, func(ctx context.Context) (pgActivity, error) {
		if st := st.interval; st.set() {
			return a.client.CNPGClusterActivity(ctx, d.namespace, d.name, st.since, st.until)
		}
		return a.client.CNPGClusterActivity(ctx, d.namespace, d.name, time.Now().Add(-time.Duration(pgActivityHours[st.span])*time.Hour), time.Time{})
	}, func() {
		if !st.read.ok || st.read.err != nil {
			return
		}
		if st.tv == nil {
			st.tv = newTimelineView()
			st.tv.scope = &timelineScope{object: true, key: d.key(), name: d.name}
			st.tv.grouping, st.tv.detailH = groupByOwner, 220
		}
		st.tv.loaded = true
		st.tv.merge(st.read.data.Events)
		st.tv.rev++
		st.tv.fitAll()
	})

	if st.tv != nil && st.tv.selected != "" && c.Shortcut(0, ui.KeyEscape) {
		st.tv.closeEvent()
	}
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c.Key("head")).Shrink(0).Padding(16, 16, 8, 16).Gap(10).MinWidth(0).Children(func() {
			if st.interval.set() {
				a.pgIntervalBanner(c.Key("interval"), p, st.interval, "Selected on a History chart: events and changes inside this interval only.", func() { st.interval = pgInterval{} })
			} else {
				ui.Row(c.Key("range")).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
					a.segments(c, pgActivityLabels, nil, &st.span)
					setHint(c, p, "Kubernetes events and changes for the Cluster, its instances, Backups, Poolers and declarations.")
				})
			}
			since := "Radar has not recorded any Backup, Pooler or declaration events linked to this cluster yet, so deleted child objects may be missing."
			if at := st.read.data.AttributionSince; at != nil {
				since = "The earliest recorded event linking a Backup, Pooler or declaration to this cluster is " + Age(*at, time.Now()) + " old. Deleted child objects from before Radar recorded that link are not shown."
			}
			setHint(c.Key("attribution"), p, since+" Events for kinds you cannot list are omitted.")
			if st.read.ok {
				pgConfStale(c.Key("stale"), p, st.read.err)
			}
			if st.read.data.Truncated {
				pgConfNotice(c.Key("truncated"), p, func() { setSmall(c, p, "Showing the most recent events only; narrow the range to see all of them.") })
			}
			if !st.read.ok && st.read.err != nil {
				pgConfNotice(c.Key("failed"), p, func() { setSmall(c, p, "Activity could not be loaded: "+st.read.err.Error()) })
			}
		})
		switch {
		case !st.read.ok && st.read.err != nil:
		case !st.read.ok || st.tv == nil:
			pgConfLoading(c.Key("loading"), p, "Loading activity…")
		case len(st.tv.ring) == 0:
			a.centeredNote(c.Key("none"), p, lucide.Activity(), "No activity in this range", "")
		default:
			a.timelineList(c.Key("list"), st.tv, p)
			a.timelineDetail(c.Key("detail"), st.tv, p)
		}
	})
}

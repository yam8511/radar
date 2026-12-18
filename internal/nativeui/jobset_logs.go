package nativeui

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// jobSetSnapshot is GET /jobsets/{ns}/{name}/logs: one snapshot across the
// Pods of a JobSet's current member Jobs.
type jobSetSnapshot struct {
	UID  string `json:"uid"`
	Logs []struct {
		logEntry
		SourceLabel string `json:"sourceLabel"`
	} `json:"logs"`
	Notice       string `json:"notice"`
	CapturedAt   string `json:"capturedAt"`
	EmptyMessage string `json:"emptyMessage"`
}

func (c *Client) JobSetLogs(ctx context.Context, namespace, name string, q url.Values) (jobSetSnapshot, error) {
	var out jobSetSnapshot
	err := c.do(ctx, http.MethodGet, "/jobsets/"+url.PathEscape(namespace)+"/"+url.PathEscape(name)+"/logs", q, &out)
	return out, err
}

const (
	jobSetScopeRole = "role"
	jobSetScopeAll  = "all"
)

var jobSetScopes = []field.SelectOption{
	{Value: "", Label: "Selected Job"},
	{Value: jobSetScopeRole, Label: "Role"},
	{Value: jobSetScopeAll, Label: "All current members"},
}

const jobSetSnapshotBounds = "Snapshot · Refresh for new logs · up to 40 container sources, 1,000 lines and 64 KiB per source · retained Pods only"

// jobSetRoles are the replicated Jobs a JobSet declares, and the chosen one
// even when it no longer declares it.
func jobSetRoles(obj map[string]any, chosen string) []string {
	var out []string
	for _, r := range list(obj, "spec", "replicatedJobs") {
		if n := str(r, "name"); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if chosen != "" && !slices.Contains(out, chosen) {
		out = append(out, chosen)
	}
	return out
}

// jobSetRole is the role a role-scoped snapshot reads.
func (v *batchView) jobSetRole(obj map[string]any) string {
	if v.logRole != "" {
		return v.logRole
	}
	if roles := jobSetRoles(obj, ""); len(roles) > 0 {
		return roles[0]
	}
	return ""
}

func (v *batchView) aggregate() bool { return v.members() && v.logScope != "" }

// jobSetScopeBar is the web UI's "Log scope" row above a JobSet's logs.
func (a *App) jobSetScopeBar(c *ui.Context, p *palette, d *detailState, v *batchView) {
	roles := jobSetRoles(d.read.Resource, v.logRole)
	ui.Row(c.Key("log-scope")).Shrink(0).Padding(8, 16, 4, 16).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		small(c, "Log scope", p.Text2)
		opts := slices.Clone(jobSetScopes)
		if len(roles) == 0 {
			opts = slices.DeleteFunc(opts, func(o field.SelectOption) bool { return o.Value == jobSetScopeRole })
		}
		scope := v.logScope
		ui.Box(c.Key("scope")).Width(190).Children(func() {
			if field.Select(c, &scope, field.SelectProps{Options: opts, Size: theme.Small}).Label("Log scope").Changed() && scope != v.logScope {
				if scope == jobSetScopeRole {
					v.logRole = v.jobSetRole(d.read.Resource)
				}
				v.logScope = scope
			}
		})
		if v.logScope == jobSetScopeRole {
			var ropts []field.SelectOption
			for _, r := range roles {
				ropts = append(ropts, field.SelectOption{Value: r, Label: r})
			}
			role := v.jobSetRole(d.read.Resource)
			ui.Box(c.Key("role")).Width(160).Children(func() {
				if field.Select(c, &role, field.SelectProps{Options: ropts, Size: theme.Small}).Label("Log role").Changed() {
					v.logRole = role
				}
			})
		}
		if v.aggregate() {
			ui.Text(c, jobSetSnapshotBounds).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0).Shrink(1)
		}
	})
}

// jobSetLogs is the snapshot the chosen scope reads, read again when the
// scope, the role or the JobSet itself changes.
func (a *App) jobSetLogs(d *detailState, v *batchView) *logView {
	role := cond(v.logScope == jobSetScopeRole, v.jobSetRole(d.read.Resource), "")
	key := str(d.read.Resource, "metadata", "uid") + "/" + v.logScope + "/" + role
	if v.aggFor == key && v.agg != nil {
		return v.agg
	}
	if v.agg != nil {
		v.agg.close()
	}
	lv := newLogView("JobSet", d.namespace, d.name)
	lv.follow = false
	lv.refresh = func() { a.readJobSetLogs(lv, role) }
	v.agg, v.aggFor = lv, key
	a.startLogs(lv)
	return lv
}

// dropAggregate ends a snapshot no longer shown.
func (v *batchView) dropAggregate() {
	if v.agg != nil {
		v.agg.close()
	}
	v.agg, v.aggFor = nil, ""
}

func (a *App) readJobSetLogs(lv *logView, role string) {
	lv.gen++
	gen := lv.gen
	lv.entries, lv.notice, lv.err, lv.ended, lv.snapshot = nil, "", nil, "", ""
	lv.code.Buffer.Set("")
	lv.streaming = true
	q := url.Values{"tailLines": {"500"}}
	if role != "" {
		q.Set("role", role)
	}
	ctx, cancel := context.WithCancel(context.Background())
	lv.cancel = cancel
	go func() {
		snap, err := a.client.JobSetLogs(ctx, lv.namespace, lv.name, q)
		a.post(func() {
			if lv.closed || lv.gen != gen {
				return
			}
			lv.streaming, lv.cancel = false, nil
			if err != nil {
				if ctx.Err() == nil {
					lv.err = err
				}
				return
			}
			lv.entries = make([]logEntry, 0, len(snap.Logs))
			for _, l := range snap.Logs {
				e := l.logEntry
				if l.SourceLabel != "" {
					e.Pod, e.Container = l.SourceLabel, ""
				}
				lv.entries = append(lv.entries, e)
			}
			if over := len(lv.entries) - maxLogLines; over > 0 {
				lv.entries = lv.entries[over:]
			}
			lv.code.Buffer.Set(renderLogs(lv.entries, lv.timestamps, true))
			if lv.query != "" {
				lv.code.Find(lv.query)
			}
			lv.notice = snap.Notice
			lv.ended = firstNonEmpty(snap.EmptyMessage, "No logs available")
			lv.snapshot = "Snapshot"
			if t, err := time.Parse(time.RFC3339, snap.CapturedAt); err == nil {
				lv.snapshot = "Snapshot " + t.Local().Format("3:04:05 PM")
			}
		})
	}()
}

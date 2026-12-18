package nativeui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The Jobs of a JobSet side by side, and the Logs tab of a kind whose logs
// are those of its runs.

func usageText(u *memberUsage, cpu bool) string {
	if u == nil {
		return "—"
	}
	have, asked, format := u.Memory, u.MemoryRequest, bytesOf
	if cpu {
		have, asked, format = u.CPU, u.CPURequest, coresOf
	}
	if have == nil {
		return "—"
	}
	return format(float64(*have)) + "\n" + cond(asked > 0, format(float64(asked))+" requested", "No request reported")
}

func coverageText(u *memberUsage) string {
	if u == nil {
		return "Unavailable"
	}
	out := "No running Pods"
	if u.RunningPods > 0 {
		out = fmt.Sprintf("%d/%d running Pods reporting", u.ReportingPods, u.RunningPods)
	}
	if u.StalePods > 0 {
		out += fmt.Sprintf(" · %d stale", u.StalePods)
	}
	for _, k := range slices.Sorted(maps.Keys(u.ExtendedRequests)) {
		out += "\n" + k + ": " + u.ExtendedRequests[k] + " requested · usage not collected"
	}
	return out
}

func memberRole(r *batchRun) string {
	if r.JobSet == nil {
		return ""
	}
	return r.JobSet.ReplicatedJob
}

func (a *App) memberTable(c *ui.Context, p *palette, d *detailState, v *batchView, now time.Time) {
	runs, data := slices.Clone(v.runs.data.Runs), v.runs.data
	slices.SortStableFunc(runs, func(x, y batchRun) int { return cmp.Compare(memberRole(&x), memberRole(&y)) })
	count := "Loading Jobs…"
	if v.runs.ok {
		count = plural(data.Total, "Job", "Jobs")
		if len(runs) != data.Total {
			match := len(runs)
			if data.FilteredTotal != nil {
				match = *data.FilteredTotal
			}
			count = fmt.Sprintf("%d shown · %d matching · %d retained", len(runs), match, data.Total)
		}
	}
	iconPanel(c, p, nil, "Member Jobs", count, func() {
		setHint(c, p, "Controller-owned Jobs currently in Kubernetes")
		a.memberFilters(c.Key("filters"), p, d, v, runs)
		if u := &v.usage; u.ok && u.data.UID == str(d.read.Resource, "metadata", "uid") {
			t := &u.data.Total
			ui.Row(c.Key("total")).Gap(24).Wrap().Children(func() {
				for _, x := range [][2]string{{"Whole JobSet", "Current resource usage"}, {"CPU", usageText(t, true)}, {"Memory", usageText(t, false)}, {"Coverage", coverageText(t)}} {
					ui.Column(c.Key(x[0])).Gap(2).Children(func() {
						factLabel(c, p, x[0])
						setSmall(c, p, x[1])
					})
				}
			})
			if u.data.Unavailable != "" {
				setHint(c, p, u.data.Unavailable)
			}
		} else if u.err != nil {
			setHint(c, p, u.err.Error())
		} else {
			setHint(c, p, "Loading resource usage…")
		}
		switch {
		case v.runs.err != nil && !v.runs.ok:
			batchNote(c, p, "Member Jobs unavailable", v.runs.err.Error())
		case v.runs.ok && len(runs) == 0 && data.Total > 0:
			batchNote(c, p, "No Jobs match these filters", "Change the role, state, or name filter.")
		case v.runs.ok && len(runs) == 0:
			batchNote(c, p, "No child Jobs currently retained", "Jobs may not exist yet, may be managed externally, or may already have been cleaned up.")
		case len(runs) > 0:
			a.memberRows(c.Key("rows"), p, d, v, runs, now)
		}
		setHint(c, p, "Usage and requests cover reporting running Pods only; missing and stale samples are excluded. Whole-JobSet totals include members outside these filters."+
			cond(data.Truncated, " Only the first 200 matching Jobs are shown. Refine the search to find another member.", ""))
	})
}

func (a *App) memberFilters(c *ui.Context, p *palette, d *detailState, v *batchView, runs []batchRun) {
	roles := []field.SelectOption{{Value: "", Label: "All roles"}}
	add := func(name string) {
		if name != "" && !slices.ContainsFunc(roles, func(o field.SelectOption) bool { return o.Value == name }) {
			roles = append(roles, field.SelectOption{Value: name, Label: name})
		}
	}
	for _, x := range list(d.read.Resource, "spec", "replicatedJobs") {
		add(str(x, "name"))
	}
	for i := range runs {
		add(memberRole(&runs[i]))
	}
	add(v.role)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Box(c.Key("role")).Width(160).Children(func() {
			if field.Select(c, &v.role, field.SelectProps{Options: roles, Size: theme.Small}).Label("Filter member role").Changed() {
				a.loadBatch(d)
			}
		})
		a.segmented(c.Key("state"), []string{"All", "Active", "Failed"}, &v.filter, func(i int) {
			v.filter = i
			a.loadBatch(d)
		})
		ui.Box(c.Key("search")).Grow(1).Basis(0).MinWidth(180).Children(func() {
			if field.Input(c, &v.search, field.InputProps{Placeholder: "Search all member Jobs", Size: theme.Small}).Label("Search all member Jobs").FillWidth().Changed() {
				a.searchMembers(d, v)
			}
		})
		if v.role != "" || v.filter != 0 || v.search != "" {
			if inlineLink(c.Key("clear"), p, "Clear filters") {
				v.role, v.filter, v.search = "", 0, ""
				a.loadBatch(d)
			}
		}
	})
}

func (a *App) memberRows(c *ui.Context, p *palette, d *detailState, v *batchView, runs []batchRun, now time.Time) {
	grow := []float32{2, 4, 2, 2, 2, 2, 3}
	line := func(cells []string, r *batchRun) {
		for i, x := range cells {
			ui.Column(c.Key(i)).Grow(grow[i]).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
				switch {
				case r == nil:
					small(c, x, p.Text3)
				case i == 1:
					ui.Text(c, x).FontSize(12).FontWeight(500).TextColor(p.AccentText).SingleLine().TruncateMiddle().Tooltip(x)
				case i == 2:
					webBadge(c, x, batchTone(r.Phase))
				default:
					// Selectable text would keep the click from its row.
					ui.Text(c, x).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
				}
			})
		}
	}
	ui.Column(c).Radius(6).Border(1, p.Border).MaxHeight(288).MinWidth(0).Children(func() {
		ui.Row(c).Padding(8, 12).Gap(12).Shrink(0).Background(p.Elevated).Children(func() {
			line([]string{"Role", "Job", "State", "Duration", "CPU usage", "Memory usage", "Metric coverage"}, nil)
		})
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			for i := range runs {
				r := &runs[i]
				role, usage := "Not reported", (*memberUsage)(nil)
				if name := memberRole(r); name != "" {
					role = name + cond(r.JobSet.JobIndex != "", " #"+r.JobSet.JobIndex, "")
				}
				if v.usage.ok {
					usage = v.usage.data.Members[r.Name]
				}
				b := ui.ButtonBase(c.Key(runKey(r))).Label("Job "+r.Name).Row().Padding(8, 12).Gap(12).Justify(ui.Start).AlignItems(ui.Start).Cursor(ui.CursorPointer)
				if runKey(r) == v.selected {
					b.Background(p.Selection)
				} else if b.Hovered() {
					b.Background(p.Hover)
				}
				b.Children(func() {
					line([]string{role, r.Name, runPhaseText(r, false), cmp.Or(runDuration(r, now), "—"), usageText(usage, true), usageText(usage, false), coverageText(usage)}, r)
				})
				if b.Clicked() {
					a.selectRun(d, runKey(r))
				}
			}
		})
	})
}

func (a *App) runLogsTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	p := a.pal()
	v := d.batch
	if v == nil || !v.runs.ok {
		if v != nil && v.runs.err != nil {
			a.centeredNote(c, p, lucide.Terminal(), "Could not read the runs", v.runs.err.Error())
			return
		}
		ui.Column(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		return
	}
	if v.members() {
		a.jobSetScopeBar(c, p, d, v)
	}
	if v.aggregate() {
		// The chosen Job's stream gives way to the snapshot, as the web UI
		// unmounts it.
		if v.logs != nil {
			v.logs.close()
			v.logs, v.logsFor = nil, ""
		}
		a.logsTab(c, tk, a.jobSetLogs(d, v))
		return
	}
	v.dropAggregate()
	runs := v.runs.data.Runs
	lv := a.runLogs(d)
	if len(runs) == 0 && lv == nil {
		ui.Column(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Terminal(), Title: cond(v.members(), "No child Jobs found", "No retained runs found")})
		})
		return
	}
	ui.Row(c.Key("run-pick")).Shrink(0).Padding(8, 16, 4, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		small(c, cond(v.members(), "Job", "Run"), p.Text2)
		var opts []field.SelectOption
		all := runs
		if s := v.runs.data.Selected; s != nil && !slices.ContainsFunc(runs, func(r batchRun) bool { return runKey(&r) == runKey(s) }) {
			all = append(slices.Clone(runs), *s)
		}
		for i := range all {
			opts = append(opts, field.SelectOption{Value: runKey(&all[i]), Label: runOption(&all[i], d.item.Kind)})
		}
		chosen := v.selected
		ui.Box(c).Grow(1).Basis(0).MinWidth(0).MaxWidth(560).Children(func() {
			if field.Select(c, &chosen, field.SelectProps{Options: opts, Size: theme.Small}).Label("Run").Changed() && chosen != v.selected {
				a.selectRun(d, chosen)
			}
		})
		if r := v.current(); r != nil {
			webBadge(c, runPhaseText(r, false), batchTone(r.Phase))
			if t, err := time.Parse(time.RFC3339, runBegan(r)); err == nil {
				small(c, t.Local().Format("Jan 2, 3:04:05 PM"), p.Text3)
			}
		}
		if v.members() && v.runs.data.Truncated {
			small(c, fmt.Sprintf("Showing %d of %d Jobs", len(runs), v.runs.data.Total), p.Text3)
		}
	})
	if lv == nil {
		ui.Column(c).Padding(16).Children(func() {
			setHint(c, p, "Selected Job is currently unavailable. It may have been removed or be waiting for recreation. Your selection is preserved if it reappears; choose another shown Job to switch.")
		})
		return
	}
	a.logsTab(c, tk, lv)
}

func runOption(r *batchRun, parent string) string {
	name := r.Name
	if parent == "ClusterWorkflowTemplate" {
		name = r.Namespace + "/" + name
	}
	bits := []string{name, runPhaseText(r, false)}
	if role := memberRole(r); parent == "JobSet" && role != "" {
		bits = append(bits, role+cond(r.JobSet.JobIndex != "", " #"+r.JobSet.JobIndex, ""))
	}
	if r.Progress != "" {
		bits = append(bits, r.Progress)
	} else if r.Desired > 0 {
		bits = append(bits, fmt.Sprintf("%d/%d", r.Succeeded, r.Desired))
	}
	if r.PodTotal > 0 {
		bits = append(bits, fmt.Sprintf("%d/%d completed Pods", r.PodSucceeded, r.PodTotal))
	}
	return strings.Join(bits, " · ")
}

package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// appCachedEvents are the app's runtime events, worked out again only when
// the events or the topology behind them change.
func (a *App) appCachedEvents(r *appRow) []*TimelineEvent {
	v := a.apps
	if v.eventsFor != r.Key {
		v.appEvs = a.appEvents(r)
		v.eventsFor = r.Key
	}
	return v.appEvs
}

var appCategoryLabels = map[string]string{"all": "All", "deployment": "Deployments", "change": "Changes", "problem": "Problems"}

// appHistoryDateLabel is applicationHistoryDateLabel.
func appHistoryDateLabel(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	day := func(x time.Time) string { return x.Format("2006-01-02") }
	switch {
	case day(t) == day(now):
		return "Today"
	case day(t) == day(now.AddDate(0, 0, -1)):
		return "Yesterday"
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2, 2006")
}

// appHistoryStatusColor is historyStatusTone.
func appHistoryStatusColor(p *palette, status string) ui.Color {
	s := strings.ToLower(status)
	switch {
	case strings.Contains(s, "fail") || strings.Contains(s, "error"):
		return p.Error
	case strings.Contains(s, "running") || strings.Contains(s, "pending") || strings.Contains(s, "progress"):
		return p.Warning
	case strings.Contains(s, "succeed") || strings.Contains(s, "deployed") || strings.Contains(s, "ready"):
		return p.Success
	}
	return p.Text3
}

// appHistoryView is ApplicationHistoryView, the Timeline tab.
func (a *App) appHistoryView(c *ui.Context, p *palette, r *appRow) {
	v := a.apps
	h := a.appReadableHistory(r)
	sourceLoading := v.historyFor != r.Key && v.historyErr == nil
	sourceErr := v.historyErr != nil
	runtimeLoading := !v.eventsLoaded
	runtimeErr := v.eventsErr != nil
	var events []*TimelineEvent
	if v.eventsLoaded {
		events = a.appCachedEvents(r)
	}
	items := appHistoryItems(h, events)
	var cats []string
	for _, it := range items {
		if !slices.Contains(cats, it.category) {
			cats = append(cats, it.category)
		}
	}
	if v.histCat != "all" && !slices.Contains(cats, v.histCat) {
		v.histCat = "all"
	}
	var shown []appHistoryItem
	for _, it := range items {
		if v.histCat == "all" || it.category == v.histCat {
			shown = append(shown, it)
		}
	}
	loading := sourceLoading || runtimeLoading
	empty := !loading && !sourceErr && !runtimeErr && len(items) == 0
	hasRuntime := slices.ContainsFunc(items, func(x appHistoryItem) bool { return x.category != "deployment" })
	ui.Column(c).Radius(8).Clip().Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Row(c).Padding(12, 16).Gap(12).Wrap().AlignItems(ui.Start).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.Clock3()).FontSize(16).TextColor(p.Text2)
					ui.Text(c, "Application timeline").FontSize(14).FontWeight(600).TextColor(p.Text)
					if loading && len(items) > 0 {
						ui.Icon(c, lucide.RefreshCw()).FontSize(14).TextColor(p.Text3).Tooltip("Refreshing history")
					}
				})
				ui.Text(c, "Deployments, configuration changes, and problems attributed to this application.").FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
			})
			b := ui.ButtonBase(c.Key("open-full")).Label("Open full Timeline").Row().Gap(6).Padding(6, 8).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			b.Children(func() {
				t := ui.Text(c, "Open full Timeline").FontSize(12).FontWeight(500).TextColor(p.AccentText)
				if b.Hovered() {
					t.Underline()
				}
				ui.Icon(c, lucide.ExternalLink()).FontSize(14).TextColor(p.AccentText)
			})
			if b.Clicked() {
				a.openAppOnTimeline(r)
			}
		})
		if len(cats) > 1 {
			ui.Row(c).Padding(8, 16).Gap(4).Wrap().BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				for _, cat := range []string{"all", "deployment", "change", "problem"} {
					if cat != "all" && !slices.Contains(cats, cat) {
						continue
					}
					on := v.histCat == cat
					cb := ui.ButtonBase(c.Key("cat-"+cat)).Label(appCategoryLabels[cat]).Padding(4, 10).Radius(6).Cursor(ui.CursorPointer).AccessSelected(on)
					switch {
					case on:
						cb.Background(p.Accent.Alpha(0.12))
					case cb.Hovered():
						cb.Background(p.Hover)
					}
					cb.Children(func() {
						ui.Text(c, appCategoryLabels[cat]).FontSize(12).FontWeight(500).TextColor(cond(on, p.AccentText, p.Text2))
					})
					if cb.Clicked() {
						v.histCat = cat
					}
				}
			})
		}
		if sourceErr || runtimeErr || (h != nil && len(h.PartialSources) > 0) {
			ui.Column(c).Padding(8, 16).Gap(2).Background(p.Raised).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				line := func(s string) { ui.Text(c, s).FontSize(12).TextColor(p.Warning).Wrap().MinWidth(0) }
				if sourceErr {
					line("Deployment-source history could not be loaded.")
				}
				if runtimeErr {
					s := cond(hasRuntime, "Application changes could not be refreshed. Previously loaded changes may be stale.", "Application changes could not be loaded.")
					if !hasRuntime && slices.ContainsFunc(items, func(x appHistoryItem) bool { return x.category == "deployment" }) {
						s += " Deployment-source history is still shown."
					}
					line(s)
				}
				if h != nil {
					for _, m := range h.PartialSources {
						line(m)
					}
				}
			})
		}
		if loading && len(items) == 0 {
			ui.Row(c).Padding(32, 16).Gap(8).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{}, nil)
				ui.Text(c, "Loading application timeline...").FontSize(14).TextColor(p.Text3)
			})
		}
		now := time.Now()
		label := ""
		for i, it := range shown {
			if l := appHistoryDateLabel(it.at, now); l != label {
				label = l
				ui.Text(c.Key("date-"+l), strings.ToUpper(l)).FontSize(10).FontWeight(600).LetterSpacing(0.4).TextColor(p.Text3).
					Padding(8, 16).Background(p.Base).BorderWidth(cond[float32](i > 0, 1, 0), 0, 1, 0).BorderColor(p.Border)
			} else {
				ui.Box(c.Key(fmt.Sprint("sep", i))).Height(1).Background(p.Border)
			}
			ui.Box(c.Key(it.id)).Children(func() { a.appHistoryLine(c, p, r, it) })
		}
		if empty {
			ui.Column(c).Padding(32, 16).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "No application activity in this range.").FontSize(14).FontWeight(500).TextColor(p.Text)
				ui.Text(c, "Overview still shows the current application state.").FontSize(12).TextColor(p.Text3)
			})
		}
		ui.Column(c).Padding(8, 16).Gap(4).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, "Changes and problems reflect events retained by this Radar instance. Deployment-source history may cover a different period.").
				FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
			if v.eventsTrunc {
				ui.Text(c, "Event history may be incomplete: the event store's ring is full, so the oldest activity is not loaded.").
					FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
			}
		})
	})
}

// appHistoryLine is ApplicationHistoryLine.
func (a *App) appHistoryLine(c *ui.Context, p *palette, r *appRow, it appHistoryItem) {
	if it.delivery != nil && it.source != nil {
		a.appDeliveryRecord(c, p, *it.delivery, it.source, "")
		return
	}
	var workload *appWorkload
	if res := it.resource; res != nil {
		var cands []appWorkload
		for _, w := range r.Workloads {
			if strings.EqualFold(w.Kind, res.Kind) && w.Namespace == res.Namespace && w.Name == res.Name {
				cands = append(cands, w)
			}
		}
		if res.Group != "" {
			g := appCanonicalGroup(res.Kind, res.Group)
			for i := range cands {
				if appCanonicalGroup(cands[i].Kind, cands[i].Group) == g {
					workload = &cands[i]
					break
				}
			}
		} else if len(cands) == 1 {
			workload = &cands[0]
		}
	}
	icon := lucide.Activity()
	switch {
	case it.category == "deployment":
		icon = lucide.GitCommitHorizontal()
	case it.category == "problem":
		icon = lucide.TriangleAlert()
	case it.resource != nil:
		icon = kindIcon(it.resource.Kind, it.resource.Group)
	}
	var action func()
	actionLabel := ""
	switch {
	case it.source != nil:
		actionLabel, action = "View "+sourceObjectLabel(it.source), func() { a.appOpenSource(it.source) }
	case workload != nil:
		w := *workload
		actionLabel, action = "Open workload", func() { a.openAppWorkload(w) }
	case it.resource != nil:
		res := *it.resource
		actionLabel, action = "Open resource", func() { a.openRef(res.Kind, res.Group, res.Namespace, res.Name) }
	}
	revisionInTitle := it.revision != "" && strings.HasPrefix(strings.ToLower(it.title), "helm revision ") && strings.HasSuffix(it.title, it.revision)
	ui.Row(c).Padding(12, 16).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Size(32, 32).Radius(6).Center().Shrink(0).Border(1, p.Border).Background(p.Raised).Children(func() {
			ui.Icon(c, icon).FontSize(16).TextColor(cond(it.category == "problem", p.Warning, p.Text2))
		})
		ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, it.title).FontSize(14).FontWeight(500).TextColor(p.Text).Wrap().MinWidth(0)
				if it.status != "" {
					appChip(c, p, it.status, appHistoryStatusColor(p, it.status))
				}
				if it.count > 1 {
					appChip(c, p, fmt.Sprintf("%dx", it.count), p.Text3)
				}
			})
			if it.revision != "" && !revisionInTitle {
				ui.Text(c, it.revision).Font(fontMono).FontSize(14).TextColor(p.Text2).SingleLine().Tooltip(it.revision)
			}
			for i, ch := range it.code {
				ui.Row(c.Key(fmt.Sprint("code", i))).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
					if len(it.code) > 1 {
						ui.Text(c, ch.container).Font(fontMono).FontSize(12).TextColor(p.Text3)
					}
					appCodeChangeBadge(c, p, ch)
					if ch.to.repository != "" {
						ui.Text(c, appRepoName(ch.to.repository)).FontSize(12).TextColor(p.Text3)
					}
					if ch.approximate {
						ui.Text(c, "time approximate").FontSize(12).TextColor(p.Text3).Tooltip("Rebuilt from ReplicaSet history: the change happened at this time or later.")
					}
				})
			}
			if it.detail != "" {
				ui.Text(c, it.detail).FontSize(14).TextColor(p.Text3).Wrap().MinWidth(0).MaxLines(2)
			}
			if res := it.resource; res != nil {
				text := appKindLabel(res.Kind) + " · " + res.Namespace + "/" + res.Name
				if action == nil {
					ui.Text(c, text).FontSize(12).TextColor(p.Text3).SingleLine()
				} else {
					b := ui.ButtonBase(c.Key("res")).Label(text).AlignSelf(ui.Start).MinWidth(0).Cursor(ui.CursorPointer).Tooltip(actionLabel)
					b.Children(func() {
						t := ui.Text(c, text).FontSize(12).TextColor(p.AccentText).SingleLine()
						if b.Hovered() {
							t.Underline()
						}
					})
					if b.Clicked() {
						action()
					}
				}
			}
		})
		ui.Column(c).Gap(4).AlignItems(ui.End).Shrink(0).Children(func() {
			approx := slices.ContainsFunc(it.code, func(x appCodeChange) bool { return x.approximate })
			ui.Text(c, cond(approx, "after ", "")+it.at.Local().Format("15:04")).FontSize(12).TextColor(p.Text3)
			if it.initiatedBy != "" {
				ui.Text(c, it.initiatedBy).FontSize(12).TextColor(p.Text3).SingleLine().MaxWidth(160)
			}
			if action != nil && it.source != nil {
				b := ui.ButtonBase(c.Key("src")).Label(actionLabel).Cursor(ui.CursorPointer)
				b.Children(func() { ui.Text(c, actionLabel).FontSize(12).FontWeight(500).TextColor(p.AccentText) })
				if b.Clicked() {
					action()
				}
			}
		})
	})
}

// appRepoName is formatRepoDisplayName: owner/repo without host and suffix.
func appRepoName(repo string) string {
	s := strings.TrimSuffix(strings.TrimSuffix(repo, "/"), ".git")
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.Index(s, "@"); i >= 0 && !strings.Contains(s[:i], "/") {
		s = s[i+1:]
	}
	s = strings.Replace(s, ":", "/", 1)
	if parts := strings.Split(s, "/"); len(parts) > 2 {
		return strings.Join(parts[len(parts)-2:], "/")
	}
	return s
}

// appCodeChangeBadge is CodeChangeBadge: the old code struck through, then
// the new code.
func appCodeChangeBadge(c *ui.Context, p *palette, ch appCodeChange) {
	toText, toVerified, toTip := appCodeSideText(ch.to)
	ui.Row(c).Gap(6).Padding(1, 6).Radius(6).AlignItems(ui.Center).Border(1, p.Border).Background(p.Surface).MinWidth(0).
		Tooltip(appCodeChangeSpoken(ch)).Children(func() {
		ui.Icon(c, cond(ch.rolledBack, lucide.Undo2(), lucide.GitCommitHorizontal())).FontSize(12).TextColor(p.Text3)
		if len(ch.from) > 0 {
			fromText, _, _ := appCodeSideText(ch.from[0])
			disambiguate := fromText == toText
			if d := appShortDigest(ch.from[0]); disambiguate && d != "" && !strings.Contains(fromText, d) {
				fromText += " · " + d
			}
			ui.Text(c, fromText).Font(fontMono).FontSize(12).TextColor(p.Text3).Strikethrough().SingleLine()
			if more := max(0, len(ch.from)-1) + ch.omitted; more > 0 {
				ui.Text(c, fmt.Sprintf("+%d", more)).Font(fontMono).FontSize(12).TextColor(p.Text3)
			}
			ui.Icon(c, lucide.ArrowRight()).FontSize(12).TextColor(p.Text3)
			if d := appShortDigest(ch.to); disambiguate && d != "" && !strings.Contains(toText, d) {
				toText += " · " + d
			}
		} else if !ch.rolledBack {
			ui.Text(c, "started").FontSize(12).TextColor(p.Text3)
		}
		el := ui.Text(c, toText).Font(fontMono).FontSize(12).TextColor(cond(toVerified, p.Text, p.Text2)).SingleLine()
		if toVerified {
			el.FontWeight(600)
		}
		if toTip != "" {
			el.Tooltip(toTip)
		}
	})
}

// appDeliveryRecord is DeliveryRecord: one delivery, opened for its details.
// Git details belong to GitOps sources and are not shown here.
func (a *App) appDeliveryRecord(c *ui.Context, p *palette, rec appHistoryAnchor, src *appSourceRef, key string) {
	v := a.apps
	id := key
	if id == "" {
		id = rec.Type + "\x00" + rec.Title + "\x00" + rec.Timestamp + "\x00" + rec.Revision
	}
	open := v.deployOpen[id]
	revisionInTitle := rec.Type == "helm" && rec.Title == "Helm revision "+rec.Revision
	ui.Column(c).Children(func() {
		head := ui.ButtonBase(c.Key("head")).Label(rec.Title).Row().GapX(12).GapY(4).Wrap().Padding(12, 16).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		if head.Hovered() {
			head.Background(p.Hover)
		}
		head.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(14).TextColor(p.Text3)
			ui.Text(c, rec.Title).FontSize(14).FontWeight(500).TextColor(p.Text)
			if !revisionInTitle && rec.Revision != "" {
				ui.Text(c, rec.Revision).Font(fontMono).FontSize(12).TextColor(p.Text2).SingleLine().MinWidth(0).Shrink(1).Tooltip(rec.Revision)
			}
			if rec.Status != "" {
				appChip(c, p, rec.Status, appHistoryStatusColor(p, rec.Status))
			}
			ui.Box(c).Grow(1)
			if t := appParseTime(rec.Timestamp); !t.IsZero() {
				ui.Text(c, t.Local().Format("2006-01-02 15:04:05")).FontSize(12).TextColor(p.Text3)
			}
		})
		if head.Clicked() {
			v.deployOpen[id] = !open
		}
		if !open {
			return
		}
		ui.Column(c.Key("body")).Gap(8).Padding(12, 20).Background(p.Raised).Children(func() {
			line := func(s string, mono bool) {
				el := ui.Text(c, s).FontSize(cond[float32](mono, 12, 14)).TextColor(p.Text2).Wrap().MinWidth(0)
				if mono {
					el.Font(fontMono)
				}
			}
			if rec.Revision != "" {
				line("Revision "+rec.Revision, true)
			}
			if rec.Source != "" {
				line(rec.Source, false)
			}
			if rec.Message != "" {
				line(rec.Message, false)
			}
			if rec.InitiatedBy != "" {
				line(cond(rec.InitiatedBy == "automated", "Automatic sync", "Initiated by "+rec.InitiatedBy), false)
			}
			a.appSourceLink(c.Key("open"), p, src)
		})
	})
}

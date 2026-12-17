package nativeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) detailPane(c *ui.Context, tk *theme.Tokens) {
	d := a.detail
	ui.Column(c).Fill().Background(tk.BgContainer).Children(func() {
		a.detailHeader(c, tk, d)
		if a.detail != d || d.full {
			return // closed from the header
		}

		a.dockActions(c, d)
		tabs := tabsFor(d.item)
		items := make([]nav.TabItem, len(tabs))
		sel := 0
		for i, t := range tabs {
			items[i] = a.tabItem(d, t)
			if len(tabs) > 6 {
				items[i].Icon = nil // so many tabs still fit the pane
			}
			if t == d.tab {
				sel = i
			}
		}
		before := sel
		ui.ScrollHorizontal(c.Key("detail-tabs-scroll")).Shrink(0).PaddingX(16).PaddingTop(8).Children(func() {
			nav.Tabs(c.Key("detail-tabs"), &sel, nav.TabsProps{Items: items, Variant: nav.TabsSquare, Size: theme.Small}, nil)
		})
		if sel != before {
			a.setTab(tabs[sel])
		}

		switch {
		case d.err != nil:
			ui.Box(c).Padding(16).Children(func() {
				feedback.Alert(c, "Could not read this resource", feedback.AlertProps{Type: feedback.Error, Description: d.err.Error(), Selectable: true})
			})
			return
		case !d.loaded:
			ui.Column(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
			return
		}

		if d.tab == tabOverview {
			a.overviewTab(c, tk, d)
			return
		}
		a.sharedTab(c, tk, d)
	})
}

// sharedTab is a tab that the drawer and the full page draw alike.
func (a *App) sharedTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	switch d.tab {
	case tabRelated:
		a.relatedTab(c, tk, d)
	case tabEvents:
		a.eventsTab(c, tk, d)
	case tabLogs:
		if d.logs != nil {
			d.logs.setPod(d.read.Resource)
			a.logsTab(c, tk, d.logs)
		}
	case tabPorts:
		a.portsTab(c, tk, d)
	case tabAccess:
		a.accessTab(c, tk, d)
	default:
		a.yamlTab(c, tk, d)
	}
}

func (a *App) tabItem(d *detailState, t string) nav.TabItem {
	switch t {
	case tabOverview:
		return nav.TabItem{Label: "Overview", Icon: lucide.FileText()}
	case tabRelated:
		return nav.TabItem{Label: countLabel("Related", d.loaded, refCount(d.related)), Icon: lucide.Waypoints()}
	case tabEvents:
		return nav.TabItem{Label: countLabel("Events", d.eventsLoaded, len(d.events)), Icon: lucide.Activity()}
	case tabLogs:
		return nav.TabItem{Label: "Logs", Icon: lucide.ScrollText()}
	case tabPorts:
		return nav.TabItem{Label: "Ports", Icon: lucide.Cable()}
	case tabAccess:
		return nav.TabItem{Label: "Access", Icon: lucide.KeyRound()}
	}
	return nav.TabItem{Label: "YAML", Icon: lucide.Copy()}
}

func countLabel(label string, known bool, n int) string {
	if !known || n == 0 {
		return label
	}
	return fmt.Sprintf("%s %d", label, n)
}

func refCount(groups []RefGroup) int {
	n := 0
	for _, g := range groups {
		n += len(g.Refs)
	}
	return n
}

func (a *App) detailHeader(c *ui.Context, tk *theme.Tokens, d *detailState) {
	ui.Row(c).Shrink(0).Padding(12, 12, 8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, d.name).Bold().FontSize(tk.FontSizeLG).SingleLine().TruncateMiddle()
			sub := d.item.Kind
			if d.namespace != "" {
				sub += " · " + d.namespace
			}
			ui.Text(c, sub).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		})
		if d.loaded && d.err == nil {
			status, tone := statusOf(d.read.Resource, d.item.Kind)
			statusTag(c, status, tone)
		}
		if d.loaded && d.err == nil {
			a.compareLauncher(c, d)
		}
		a.investigateButton(c, d)
		a.actionsMenu(c, d)
		action.CopyButton(c, d.name, action.CopyButtonProps{})
		a.shareLink(c, d)
		if action.ActionIcon(c.Key("open-full"), lucide.Maximize2(), action.ActionIconProps{Title: "Open full view"}).Clicked() {
			a.setFull(true)
			return
		}
		if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Title: "Close"}).Clicked() {
			a.closeDetail()
		}
	})
}

func (a *App) overviewTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	sections := Overview(d.read.Resource, d.item.Kind, time.Now())
	ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(12, 16, 24, 16).Gap(20).Children(func() {
			a.objectFactsStart(c, tk, d)
			a.secretSection(c, d)
			a.veleroDetailSection(c, tk, d)
			a.cnpgDetailSection(c, tk, d)
			for i, s := range sections {
				if i == 1 && hasMetrics(d.item.Kind) {
					a.metricsSection(c, tk, d)
				}
				if i == 1 {
					a.sourceSection(c, tk, d)
					a.vulnDetailSection(c, d)
				}
				a.overviewSection(c.Key(i), tk, s)
			}
			a.objectFactsEnd(c, d)
		})
	})
}

func (a *App) overviewSection(c *ui.Context, tk *theme.Tokens, s Section) {
	if len(s.Fields) == 0 && len(s.Tags) == 0 && (s.Grid == nil || len(s.Grid.Rows) == 0) {
		return
	}
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, s.Title).Bold().TextColor(tk.TextSecondary).FontSize(tk.FontSizeSM)
		for _, f := range s.Fields {
			ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, f.Label).Width(140).Shrink(0).TextColor(tk.TextSecondary)
				if f.Tone != ToneNeutral {
					statusTag(c, f.Value, f.Tone)
				} else {
					ui.Text(c, f.Value).Selectable().Grow(1).MinWidth(0)
				}
			})
		}
		if len(s.Tags) > 0 {
			ui.Row(c).Wrap().Gap(6).Children(func() {
				for _, t := range s.Tags {
					display.Tag(c, t, display.TagProps{Size: theme.Small})
				}
			})
		}
		if s.Grid != nil && len(s.Grid.Rows) > 0 {
			miniGrid(c, tk, s.Grid)
		}
	})
}

// miniGrid lays out a few rows in columns. It is not a Table: sections are
// short, and they scroll with the rest of the overview.
func miniGrid(c *ui.Context, tk *theme.Tokens, g *Grid) {
	ui.Column(c).Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).ClipX().Children(func() {
		ui.Row(c).Padding(6, 10).Gap(12).Background(tk.FillTertiary).Children(func() {
			for _, col := range g.Columns {
				ui.Text(c, col).FontSize(tk.FontSizeSM).Bold().Grow(1).Basis(0).MinWidth(0).SingleLine()
			}
		})
		for i, row := range g.Rows {
			ui.Row(c.Key(i)).Padding(6, 10).Gap(12).AlignItems(ui.Start).BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
				for j, cell := range row {
					ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
						if g.Tones != nil && j == g.ToneCol && i < len(g.Tones) && g.Tones[i] != ToneNeutral {
							statusTag(c, cell, g.Tones[i])
						} else {
							ui.Text(c, cell).Selectable().FontSize(tk.FontSizeSM)
						}
					})
				}
			})
		}
	})
}

func (a *App) relatedTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	if len(d.related) == 0 {
		ui.Column(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Waypoints(), Title: "No related resources",
				Description: "Radar found nothing this object owns, uses or is used by."})
		})
		return
	}
	ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(12, 16, 24, 16).Gap(16).Children(func() {
			for gi, g := range d.related {
				ui.Column(c.Key(gi)).Gap(4).Children(func() {
					ui.Text(c, fmt.Sprintf("%s (%d)", g.Title, len(g.Refs))).Bold().FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
					for ri, r := range g.Refs {
						a.refRow(c.Key(ri), tk, r)
					}
				})
			}
		})
	})
}

func (a *App) refRow(c *ui.Context, tk *theme.Tokens, r Ref) {
	label := r.Name
	if r.Namespace != "" {
		label = r.Namespace + "/" + r.Name
	}
	known := r.State == ""
	row := ui.ButtonBase(c).Label(r.Kind+" "+label).Row().Gap(8).AlignItems(ui.Center).
		Padding(6, 8).Radius(tk.BorderRadius).Disabled(!known)
	if known {
		row.Cursor(ui.CursorPointer)
		if row.Hovered() {
			row.Background(tk.FillTertiary)
		}
	}
	row.Children(func() {
		display.Tag(c, r.Kind, display.TagProps{Size: theme.Small, Color: display.TagColor("blue")})
		ui.Text(c, label).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
		if !known {
			ui.Text(c, "no access").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary).
				Tooltip("Radar knows only this object's name: you may not read it")
		}
	})
	if known && row.Clicked() {
		a.followRef(r)
	}
}

func (a *App) eventsTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	switch {
	case d.eventsErr != nil:
		ui.Box(c).Padding(16).Children(func() {
			feedback.Alert(c, "Could not read events", feedback.AlertProps{Type: feedback.Error, Description: d.eventsErr.Error(), Selectable: true})
		})
		return
	case !d.eventsLoaded:
		ui.Column(c).Grow(1).Center().Children(func() { feedback.Spin(c, feedback.SpinProps{}, nil) })
		return
	case len(d.events) == 0:
		ui.Column(c).Grow(1).Center().Children(func() {
			display.Empty(c, display.EmptyProps{Icon: lucide.Activity(), Title: "No events",
				Description: "Kubernetes keeps events for about an hour."})
		})
		return
	}
	now := time.Now()
	ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(8, 16, 24, 16).Gap(2).Children(func() {
			for i, e := range d.events {
				ui.Column(c.Key(i)).Padding(8, 0).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						tone := ToneNeutral
						if e.Type == "Warning" {
							tone = ToneDegraded
						}
						statusTag(c, e.Type, tone)
						ui.Text(c, e.Reason).Bold()
						if e.Count > 1 {
							ui.Text(c, fmt.Sprintf("×%d", e.Count)).TextColor(tk.TextSecondary)
						}
						ui.Box(c).Grow(1)
						if !e.Last.IsZero() {
							ui.Text(c, Age(e.Last, now)+" ago").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
						}
					})
					ui.Text(c, e.Message).Selectable().TextColor(tk.TextSecondary)
				})
			}
		})
	})
}

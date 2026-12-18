package nativeui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// pickAll is the heading's checkbox: all the rows in view, or none.
func (a *App) pickAll(c *ui.Context, rows []Row) {
	l := &a.lst
	n := 0
	for _, r := range rows {
		if l.picked[r.UID] {
			n++
		}
	}
	on := n > 0 && n == len(rows)
	was := on
	choice.Checkbox(c.Key("pick-all"), &on, "", choice.CheckboxProps{Indeterminate: n > 0 && n < len(rows)}).Label("Select all")
	if on != was {
		for _, r := range rows {
			l.pick(r.UID, on)
		}
	}
}

func (a *App) bulkBar(c *ui.Context, p *palette, item KindItem) {
	ui.Row(c.Key("bulk-bar")).Shrink(0).Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.Elevated).
		BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Text(c, fmt.Sprintf("%d selected", len(a.lst.picked))).FontSize(13).FontWeight(500).TextColor(p.Text)
		ui.Box(c).Width(4)
		if bulkOffers(item, bulkRestart) && a.settingsButton(c.Key("restart"), "Restart", setBrand, false) {
			a.startBulk(bulkRestart)
		}
		if bulkOffers(item, bulkScale) && a.settingsButton(c.Key("scale"), "Scale", setSecondary, false) {
			a.startBulk(bulkScale)
		}
		if bulkOffers(item, bulkDelete) && a.settingsButton(c.Key("delete"), "Delete", setDanger, false) {
			a.startBulk(bulkDelete)
		}
		if quietButton(c.Key("clear"), "Clear selection", 12, p.Text2, p.Text) {
			a.lst.picked = nil
		}
	})
}

func (b *bulkAction) texts() (title, effect, confirm string) {
	n := len(b.targets)
	kinds := cond(n == 1, b.item.Kind, b.item.Plural())
	run := len(b.running())
	if run == 0 {
		run = n
	}
	work := plural(run, "workload", "workloads")
	switch b.verb {
	case bulkRestart:
		return fmt.Sprintf("Restart %d %s?", n, kinds), "Triggers a rolling restart for " + plural(run, "selected workload", "selected workloads") + ".", "Restart " + work
	case bulkScale:
		to := strings.TrimSpace(b.replicasText)
		return fmt.Sprintf("Scale %d %s?", n, kinds), fmt.Sprintf("Sets %s to %s.", work, cond(to == "1", "1 replica", to+" replicas")), "Scale to " + to
	}
	things := plural(run, "resource", "resources")
	return fmt.Sprintf("Delete %d %s?", n, kinds), "You are about to delete " + things + ". This action cannot be undone.", cond(b.force, "Force delete ", "Delete ") + things
}

func (a *App) bulkDialog(c *ui.Context) {
	b := a.bulk
	if b == nil {
		return
	}
	p := a.pal()
	if wait := b.settleAt.Sub(c.Now()); wait > 0 {
		c.After(wait)
	} else {
		a.previewBulk(b)
	}
	title, effect, confirm := b.texts()
	open := overlayDialog(c.Key("bulk-dialog"), p, title, 560, func(_ ui.Element, close func()) {
		ui.Row(c).Padding(14, 20).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(p.Text).Grow(1)
			if dialogClose(c) && !b.busy {
				close()
			}
		})
		ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(16, 20).Gap(12).Children(func() {
				ui.Text(c, effect).FontSize(13).TextColor(p.Text2).Wrap()
				if b.verb == bulkScale {
					a.bulkReplicas(c, p, b)
				}
				a.bulkTargets(c, p, b)
				for i, w := range b.warnings() {
					ui.Box(c.Key(fmt.Sprintf("warn-%d", i))).Children(func() { feedback.Alert(c, w, feedback.AlertProps{Type: feedback.Warning}) })
				}
				if n, ok := b.replicas(); b.verb == bulkScale && ok && n == 0 {
					feedback.Alert(c.Key("zero"), "Scaling to 0 stops every Pod", feedback.AlertProps{Type: feedback.Warning})
				}
				if b.verb == bulkDelete {
					var facts []*crossDeleteFact
					for _, t := range b.targets {
						facts = append(facts, t.crossplane)
					}
					crossDeleteView(c, p, facts, len(b.targets), b.force)
					choice.Checkbox(c.Key("force"), &b.force, "Force delete (strips finalizers and bypasses grace period)", choice.CheckboxProps{})
				}
				if b.title != "" {
					feedback.Alert(c.Key("failed"), b.title, feedback.AlertProps{Type: feedback.Error, Description: b.note, Selectable: true})
				}
			})
		})
		ui.Row(c).Padding(12, 20).Gap(8).AlignItems(ui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			switch {
			case b.busy:
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			case b.previewing:
				small(c, "Preparing previews…", p.Text3)
			}
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), cond(b.title != "", "Close", "Cancel"), setSecondary, b.busy) {
				close()
			}
			n, _ := b.replicas()
			danger := b.verb == bulkDelete || (b.verb == bulkScale && n == 0)
			if a.settingsButton(c.Key("confirm"), confirm, cond(danger, setDanger, setBrand), !b.ready()) {
				a.runBulk(b)
			}
		})
	})
	if !open && !b.busy && a.bulk == b {
		a.bulk = nil
	}
}

func (a *App) bulkReplicas(c *ui.Context, p *palette, b *bulkAction) {
	was := b.replicasText
	ui.Row(c).Gap(10).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		n, ok := b.replicas()
		step := func(icon *ui.SVG, label string, to int64) {
			if a.iconButton(c.Key(label), icon, label, p.Text2) && ok && !b.busy && to >= 0 && to <= maxReplicas {
				b.replicasText = strconv.FormatInt(to, 10)
			}
		}
		step(lucide.Minus(), "Decrease replicas", n-1)
		ui.Box(c.Key("n")).Width(96).Children(func() { field.Input(c, &b.replicasText, field.InputProps{Invalid: !ok}).Label("Replicas") })
		step(lucide.Plus(), "Increase replicas", n+1)
	})
	if b.replicasText != was {
		b.settleAt = c.Now().Add(replicasSettle)
	}
	text := "Current replicas vary across the selected workloads."
	if b.current >= 0 {
		text = "Current: " + plural(int(b.current), "replica", "replicas")
	}
	if _, ok := b.replicas(); !ok {
		text = fmt.Sprintf("Enter a replica count from 0 to %d.", maxReplicas)
	}
	small(c, text, p.Text3).TextAlign(ui.Center)
}

// warnings are the previews' warnings, each with the object it is about.
func (b *bulkAction) warnings() []string {
	var out []string
	for _, t := range b.targets {
		if t.preview == nil {
			continue
		}
		for _, w := range t.preview.Warnings {
			out = append(out, cond(len(b.targets) > 1, t.label()+": ", "")+w.Message)
		}
	}
	return out
}

func (a *App) bulkTargets(c *ui.Context, p *palette, b *bulkAction) {
	ui.Column(c).Padding(10).Gap(6).Radius(8).Border(1, p.Border).Background(p.Well).Children(func() {
		ui.Text(c, fmt.Sprintf("Selected targets (%d)", len(b.targets))).FontSize(12).FontWeight(500).TextColor(p.Text2)
		ui.Scroll(c).MaxHeight(200).Children(func() {
			ui.Column(c).Gap(4).Children(func() {
				for i, t := range b.targets {
					ui.Column(c.Key(i)).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							mono(c, t.label(), p.Text).Grow(1).MinWidth(0)
							switch {
							case t.done:
								small(c, "Done", p.Success)
							case t.unsure:
								small(c, "Unknown", p.Warning)
							case t.err != nil:
								small(c, "Failed", p.Error)
							case t.preview != nil:
								mono(c, previewLine(t.preview.Summary, t), p.Text2)
							case b.previewing:
								small(c, "Previewing…", p.Text3)
							}
						})
						if t.err != nil {
							ui.Text(c, t.err.Error()).FontSize(12).TextColor(p.Error).Wrap().Selectable()
						}
					})
				}
			})
		})
	})
}

// previewLine is the first field a preview changes, or its summary.
func previewLine(summary string, t *bulkTarget) string {
	for _, ch := range t.preview.Changes {
		if len(ch.Deltas) > 0 {
			return deltaValue(ch.Deltas[0].Before) + " → " + deltaValue(ch.Deltas[0].After)
		}
	}
	return summary
}

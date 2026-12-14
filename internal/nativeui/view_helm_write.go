package nativeui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// diffView shows a unified diff with added, removed and hunk lines tinted.
func diffView(c *ui.Context, tk *theme.Tokens, key any, d *diffText, same string) {
	if d == nil {
		return
	}
	if d.empty {
		ui.Text(c, same).TextColor(tk.TextSecondary)
		return
	}
	bg := d.st.LineBackgrounds[:0]
	for i := 0; i < len(d.kinds); {
		k, j := d.kinds[i], i
		for j+1 < len(d.kinds) && d.kinds[j+1] == k {
			j++
		}
		switch k {
		case '+':
			bg = append(bg, editor.LineBackground{First: i, Last: j, Color: tk.Success.Alpha(0.14)})
		case '-':
			bg = append(bg, editor.LineBackground{First: i, Last: j, Color: tk.Error.Alpha(0.14)})
		case '@':
			bg = append(bg, editor.LineBackground{First: i, Last: j, Color: tk.Info.Alpha(0.10)})
		}
		i = j + 1
	}
	d.st.LineBackgrounds = bg
	editor.View(c.Key(key), d.st).Grow(1).Basis(0).MinHeight(0).FillWidth()
}

// helmReviewBody is the rendered change and the button that applies it.
func (a *App) helmReviewBody(c *ui.Context, tk *theme.Tokens, r *helmRelease, rv *helmReview, back func()) {
	title, what, confirm := "Review the new values", "Helm renders the release with these values from the chart it stored, as a new revision.", "Apply values"
	if rv.upgrade {
		title = fmt.Sprintf("Review the upgrade to %s", rv.version)
		what = fmt.Sprintf("Helm renders chart version %s with these values as a new revision.", rv.version)
		confirm = "Upgrade to " + rv.version
	}
	ui.Text(c, title).Bold().FontSize(tk.FontSizeLG)
	ui.Text(c, what+" Below is the rendered manifest against what is deployed now.").TextColor(tk.TextSecondary)
	if rv.upgrade {
		ui.Text(c, "A preview does not check hooks, data or fields Kubernetes will not change in place, and Helm does not upgrade CRDs from a chart's crds/ directory.").
			FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		diffView(c, tk, "review-diff", rv.diff, "The rendered manifest does not change. Helm still records a new revision.")
	})
	if rv.err != nil {
		feedback.Alert(c, "Nothing was applied", feedback.AlertProps{Type: feedback.Error, Description: rv.err.Error(), Selectable: true})
	}
	ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
		if rv.busy {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			ui.Text(c, "Waiting for Helm…").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		}
		if action.Button(c.Key("back"), "Back", action.ButtonProps{}).Disabled(rv.busy).Clicked() {
			back()
		}
		if action.Button(c.Key("apply"), confirm, action.ButtonProps{Variant: action.Primary}).Disabled(rv.busy).Clicked() {
			a.applyReview(r, rv)
		}
	})
}

// helmValuesTab is the Values tab: the release's values, or the editor
// while they are being changed.
func (a *App) helmValuesTab(c *ui.Context, tk *theme.Tokens, r *helmRelease, canWrite bool) {
	if ed := r.edit; ed != nil {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Editing the values you supplied. The chart's defaults apply to everything you leave out.").
				TextColor(tk.TextSecondary).Grow(1).MinWidth(0)
			if ed.busy {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
			if action.Button(c.Key("cancel-edit"), "Cancel", action.ButtonProps{Size: theme.Small}).Disabled(ed.review != nil && ed.review.busy).Clicked() {
				r.edit = nil
			}
			if action.Button(c.Key("review-edit"), "Review changes", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).
				Disabled(ed.busy || ed.code == nil).Clicked() {
				a.previewValuesEdit(r)
			}
		})
		if ed.err != nil {
			feedback.Alert(c, "Could not render the new values", feedback.AlertProps{Type: feedback.Error, Description: ed.err.Error(), Selectable: true})
		}
		if ed.code != nil {
			editor.View(c.Key("helm-values-edit"), ed.code).Grow(1).Basis(0).MinHeight(0).FillWidth()
		}
		if rv := ed.review; rv != nil {
			ui.Modal(c.Key("values-review"), &rv.open, func() {
				ui.Column(c).Width(880).Height(600).Gap(12).Children(func() {
					a.helmReviewBody(c, tk, r, rv, func() { rv.open = false })
				})
			})
			if !rv.open && !rv.busy && ed.review == rv {
				ed.review = nil
			}
		}
		return
	}
	if r.valErr != nil {
		feedback.Alert(c, "Could not read the values", feedback.AlertProps{Type: feedback.Error, Description: r.valErr.Error()})
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		all := r.valAll
		if choice.Checkbox(c.Key("helm-all-values"), &all, "Include the chart's defaults", choice.CheckboxProps{}); all != r.valAll {
			r.valAll, r.valDone = all, false
		}
		ui.Box(c).Grow(1)
		if canWrite && action.Button(c.Key("edit-values"), "Edit values", action.ButtonProps{Size: theme.Small}).Clicked() {
			a.startValuesEdit(r)
		}
	})
	if r.values != nil {
		if r.values.Buffer.Len() == 0 && r.valDone && r.valErr == nil {
			ui.Text(c, "No values were supplied: the release uses the chart's defaults.").TextColor(tk.TextSecondary)
		}
		editor.View(c.Key("helm-values"), r.values).Grow(1).Basis(0).MinHeight(0).FillWidth()
	}
}

func (a *App) helmUpgradeDialog(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	u := r.upgrade
	if u == nil {
		return
	}
	ui.Modal(c.Key("helm-upgrade"), &u.open, func() {
		if rv := u.review; rv != nil {
			ui.Column(c).Width(880).Height(600).Gap(12).Children(func() {
				a.helmReviewBody(c, tk, r, rv, func() { u.review = nil })
			})
			return
		}
		w := float32(520)
		if u.editValues {
			w = 760
		}
		ui.Column(c).Width(w).Gap(14).Children(func() {
			ui.Text(c, "Upgrade "+r.row.Name).Bold().FontSize(tk.FontSizeLG)
			if u.loading {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					ui.Text(c, "Looking up the chart's source…").TextColor(tk.TextSecondary)
				})
				return
			}
			if why := u.blocked(); why != "" {
				feedback.Alert(c, "Radar will not upgrade this release from here", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined,
					Description: why, Selectable: true})
				recordable := u.source != nil && !u.source.SourceChangeRequired && len(u.source.Candidates) > 0
				if recordable {
					a.helmSourcePicker(c, tk, r, u)
				} else {
					what := "Choosing a chart source"
					if u.source != nil && len(u.source.Candidates) == 0 && !u.source.SourceChangeRequired {
						what = "No configured source publishes this chart version. Adding a repository or OCI source, and choosing one"
					}
					if u.sourceErr != nil {
						feedback.Alert(c, "Could not read the chart's source", feedback.AlertProps{Type: feedback.Error, Description: u.sourceErr.Error(), Selectable: true})
					}
					ui.Text(c, what+" with a preview, is done in Radar's web UI: Helm, this release, Choose chart source.").
						FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				}
				ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
					if u.recording {
						feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					}
					if action.Button(c.Key("close"), "Close", action.ButtonProps{}).Clicked() {
						u.open = false
					}
					if recordable && action.Button(c.Key("record"), "Record this source", action.ButtonProps{Variant: action.Primary}).
						Disabled(u.recording).Clicked() {
						a.recordSource(r)
					}
				})
				return
			}
			ui.Grid(c).ColumnTracks(ui.Fixed(120), ui.Fr(1)).Gap(8).Children(func() {
				ui.Text(c, "Installed").TextColor(tk.TextSecondary)
				ui.Text(c, orDefault(u.info.CurrentVersion, "unknown"))
				ui.Text(c, "From").TextColor(tk.TextSecondary)
				ui.Text(c, orDefault(u.info.ChartRef, u.info.RepositoryName)).Selectable()
			})
			opts := make([]field.SelectOption, 0, len(u.versions))
			for _, v := range u.versions {
				label := v
				switch v {
				case u.info.CurrentVersion:
					label += " (installed)"
				case u.info.LatestVersion:
					label += " (latest)"
				}
				opts = append(opts, field.SelectOption{Value: v, Label: label})
			}
			ui.Box(c.Key("version")).Width(260).Children(func() {
				field.Select(c, &u.version, field.SelectProps{Options: opts, Placeholder: "Chart version", Disabled: u.busy})
			})
			if downgrade(u.versions, u.info.CurrentVersion, u.version) {
				ui.Text(c, "This is older than the installed version.").FontSize(tk.FontSizeSM).TextColor(tk.Warning)
			}
			edit := u.editValues
			if choice.Checkbox(c.Key("edit-values"), &edit, "Edit the values for this upgrade", choice.CheckboxProps{}); edit != u.editValues {
				a.setUpgradeEditValues(r, edit)
			}
			if !u.editValues {
				ui.Text(c, "The values the release has now are kept.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			} else if u.code != nil {
				ui.Box(c.Key("values")).Height(280).Children(func() {
					editor.View(c.Key("upgrade-values"), u.code).Fill()
				})
			}
			if u.err != nil {
				feedback.Alert(c, "Could not render the upgrade", feedback.AlertProps{Type: feedback.Error, Description: u.err.Error(), Selectable: true})
			}
			ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if u.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if action.Button(c.Key("cancel"), "Cancel", action.ButtonProps{}).Clicked() {
					u.open = false
				}
				ready := u.version != "" && u.version != u.info.CurrentVersion && (!u.editValues || u.code != nil)
				if u.editValues && u.version == u.info.CurrentVersion {
					ready = u.code != nil
				}
				if action.Button(c.Key("preview"), "Review changes", action.ButtonProps{Variant: action.Primary}).
					Disabled(u.busy || !ready).Clicked() {
					a.previewUpgrade(r)
				}
			})
		})
	})
	if !u.open && !u.busy && (u.review == nil || !u.review.busy) && r.upgrade == u {
		r.upgrade = nil
	}
}

// downgrade reports whether to comes after current in versions, which are
// newest first.
func downgrade(versions []string, current, to string) bool {
	ci, ti := slices.Index(versions, current), slices.Index(versions, to)
	return ci >= 0 && ti > ci
}

func (a *App) helmUninstallDialog(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	un := r.uninstall
	if un == nil {
		return
	}
	ui.Modal(c.Key("helm-uninstall"), &un.open, func() {
		ui.Column(c).Width(480).Gap(14).Children(func() {
			ui.Text(c, fmt.Sprintf("Uninstall %s?", r.row.Name)).Bold().FontSize(tk.FontSizeLG)
			ui.Text(c, "Helm deletes the objects this release created, runs its uninstall hooks and removes its history. Objects the chart marks to keep stay. This cannot be undone.").
				TextColor(tk.TextSecondary)
			ui.Text(c, "Type the release name to confirm").FontSize(tk.FontSizeSM)
			field.Input(c.Key("typed"), &un.typed, field.InputProps{Placeholder: r.row.Name}).Label("Release name")
			if un.err != nil {
				feedback.Alert(c, "The release was not uninstalled", feedback.AlertProps{Type: feedback.Error, Description: un.err.Error(), Selectable: true})
			}
			ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if un.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if action.Button(c.Key("cancel"), "Cancel", action.ButtonProps{}).Clicked() && !un.busy {
					un.open = false
				}
				if action.Button(c.Key("confirm"), "Uninstall", action.ButtonProps{Variant: action.Primary}).
					Disabled(un.busy || un.typed != r.row.Name).Clicked() {
					a.runUninstall(r)
				}
			})
		})
	})
	if !un.open && !un.busy && r.uninstall == un {
		r.uninstall = nil
	}
}

func (a *App) helmCompareView(c *ui.Context, tk *theme.Tokens, r *helmRelease) {
	cs := r.compare
	revs := make([]field.SelectOption, 0, len(r.data.History))
	for i := len(r.data.History) - 1; i >= 0; i-- {
		h := r.data.History[i]
		revs = append(revs, field.SelectOption{Value: strconv.Itoa(h.Revision), Label: fmt.Sprintf("#%d · %s", h.Revision, h.Chart)})
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
		if action.Button(c.Key("cmp-back"), "← History", action.ButtonProps{Size: theme.Small}).Clicked() {
			r.compare = nil
		}
		pick := func(key string, rev int) int {
			v := strconv.Itoa(rev)
			ui.Box(c.Key(key)).Width(220).Children(func() {
				field.Select(c, &v, field.SelectProps{Options: revs, Size: theme.Small})
			})
			n, _ := strconv.Atoi(v)
			return n
		}
		from := pick("from", cs.from)
		ui.Text(c, "→").TextColor(tk.TextSecondary)
		to := pick("to", cs.to)
		if (from != cs.from || to != cs.to) && from != to {
			cs.from, cs.to = from, to
			a.loadCompare(r)
		}
		if cs.loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		}
	})
	if r.compare == nil {
		return
	}
	view := cs.view
	action.Segmented(c.Key("cmp-view"), &view, []string{"Manifest", "Values", "Resources"}, action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start)
	cs.view = view
	if cs.err != nil {
		feedback.Alert(c, "Could not compare the revisions", feedback.AlertProps{Type: feedback.Error, Description: cs.err.Error(), Selectable: true})
		return
	}
	switch cs.view {
	case compareManifest:
		diffView(c, tk, "cmp-manifest", cs.manifest, "The rendered manifests are the same.")
	case compareValues:
		all := cs.all
		if choice.Checkbox(c.Key("cmp-all"), &all, "Include the chart's defaults", choice.CheckboxProps{}); all != cs.all {
			cs.all = all
			a.loadCompare(r)
		}
		diffView(c, tk, "cmp-values", cs.values, "The values are the same.")
	case compareResources:
		if cs.res != nil {
			helmResourceDiffView(c, tk, cs.res)
		}
	}
}

func helmResourceDiffView(c *ui.Context, tk *theme.Tokens, d *HelmResourceDiff) {
	ui.Scroll(c.Key("cmp-res")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).Children(func() {
			if d.ParseErrorCount > 0 {
				feedback.Alert(c, plural(d.ParseErrorCount, "rendered document could not be read", "rendered documents could not be read")+", so this list may be short. The manifest diff is exact.",
					feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
			}
			if len(d.Added) > 0 && len(d.Removed) > 0 && len(d.Modified) == 0 && len(d.Unchanged) == 0 {
				feedback.Alert(c, "No object is in both revisions, as after a chart rename. Read the manifest diff to pair them.",
					feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
			}
			section := func(title string, color ui.Color, refs []HelmResourceRef, notes []string) {
				if len(refs) == 0 {
					return
				}
				card(c, tk, fmt.Sprintf("%s (%d)", title, len(refs)), func() {
					ui.Column(c).Gap(6).Children(func() {
						for i, x := range refs {
							ui.Row(c.Key(i)).Gap(10).AlignItems(ui.Center).Children(func() {
								ui.Text(c, x.Kind).Width(180).SingleLine().TextColor(color)
								ui.Text(c, refLabel("", x.Namespace, x.Name)).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
								if notes != nil && notes[i] != "" {
									ui.Text(c, notes[i]).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).SingleLine()
								}
							})
						}
					})
				})
			}
			section("Added", tk.Success, d.Added, nil)
			section("Removed", tk.Error, d.Removed, nil)
			mod := make([]HelmResourceRef, len(d.Modified))
			notes := make([]string, len(d.Modified))
			for i, m := range d.Modified {
				mod[i] = m.HelmResourceRef
				notes[i] = m.Summary
				if notes[i] == "" && m.FieldCount > 0 {
					notes[i] = plural(m.FieldCount, "field", "fields")
				}
			}
			section("Changed", tk.Warning, mod, notes)
			if len(d.Unchanged) > 0 {
				ui.Text(c, plural(len(d.Unchanged), "object is", "objects are")+" the same in both.").TextColor(tk.TextSecondary)
			}
			if len(d.Added)+len(d.Removed)+len(d.Modified) == 0 {
				ui.Text(c, "No rendered object was added, removed or changed.").TextColor(tk.TextSecondary)
			}
		})
	})
}

// helmSourcePicker offers the configured sources that publish the release's
// exact chart version, to record one as where it came from.
func (a *App) helmSourcePicker(c *ui.Context, tk *theme.Tokens, r *helmRelease, u *helmUpgrade) {
	chart := strings.TrimSpace(r.row.Chart + " " + r.row.ChartVersion)
	ui.Text(c, "Configured sources that publish "+chart+":").FontSize(tk.FontSizeSM)
	opts := make([]field.SelectOption, len(u.source.Candidates))
	for i, s := range u.source.Candidates {
		label := s.Reference
		if s.URL != "" && s.URL != s.Reference {
			label += " · " + s.URL
		}
		opts[i] = field.SelectOption{Value: strconv.Itoa(i), Label: label}
	}
	field.Select(c, &u.pick, field.SelectProps{Options: opts, Disabled: u.recording})
	ui.Text(c, "Recording one first checks its package against the chart Helm stored. The same chart can be published in more than one place, so a match does not prove where the release was installed from.").
		FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	if u.recordErr != nil {
		feedback.Alert(c, "The source was not recorded", feedback.AlertProps{Type: feedback.Error, Description: u.recordErr.Error(), Selectable: true})
	}
}

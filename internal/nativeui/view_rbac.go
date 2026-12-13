package nativeui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) accessTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	v := d.access
	ui.Scroll(c.Key("access-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(16).Gap(12).Children(func() {
			switch {
			case v == nil || !v.loaded:
				feedback.Spin(c, feedback.SpinProps{}, nil)
				return
			case v.err != nil:
				title := "Could not read who has access"
				if errorStatus(v.err) == 403 {
					title = "You cannot list RoleBindings and ClusterRoleBindings, so Radar does not show a partial answer"
				}
				feedback.Alert(c, title, feedback.AlertProps{Type: feedback.Error, Description: v.err.Error(), Selectable: true})
				return
			}
			switch {
			case v.subject != nil:
				a.subjectAccess(c, tk, d, v)
			case v.role != nil:
				a.roleUsage(c, tk, v.role)
			case v.namespace != nil:
				a.namespaceAccess(c, tk, v.namespace)
			}
		})
	})
}

func (a *App) subjectAccess(c *ui.Context, tk *theme.Tokens, d *detailState, v *accessView) {
	s := v.subject
	if v.account != "" {
		b := ui.ButtonBase(c.Key("account")).Label("ServiceAccount " + v.account).Row().Gap(6).AlignItems(ui.Center).AlignSelf(ui.Start)
		b.Children(func() {
			ui.Text(c, "Runs as").TextColor(tk.TextSecondary)
			ui.Text(c, "ServiceAccount "+d.namespace+"/"+v.account).TextColor(tk.Primary)
		})
		if b.Clicked() {
			a.openRef("ServiceAccount", "", d.namespace, v.account)
		}
	}
	for _, r := range blastRadius(*s) {
		feedback.Alert(c, "High-risk access: "+r.Reason, feedback.AlertProps{Type: feedback.Error,
			Description: "Through " + r.Binding.Binding.Kind + " " + strings.TrimPrefix(r.Binding.Binding.Namespace+"/", "/") + r.Binding.Binding.Name +
				". Anyone who takes over a Pod running as this account gets it too."})
	}
	if s.Truncated {
		feedback.Alert(c, "Too many rules to list them all", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined,
			Description: "The summary of what it can do is cut short; the bindings below are complete."})
	}
	if len(s.Direct) == 0 && len(s.InheritedFromGroups) == 0 {
		display.Empty(c, display.EmptyProps{Icon: lucide.KeyRound(), Title: "No bindings",
			Description: "No RoleBinding or ClusterRoleBinding names this account, so it can do only what every authenticated account can."})
	}
	if len(s.Direct) > 0 {
		card(c, tk, "Bound directly", func() {
			for i, b := range s.Direct {
				a.bindingRules(c.Key(i), tk, b)
			}
		})
	}
	for _, g := range s.InheritedFromGroups {
		card(c, tk, "Through the group "+g.GroupName, func() {
			for i, b := range g.Bindings {
				a.bindingRules(c.Key(fmt.Sprint(g.GroupName, "#", i)), tk, b)
			}
		})
	}
	if len(s.Flat) > 0 {
		card(c, tk, "What it can do", func() {
			rules := slices.Clone(s.Flat)
			slices.SortStableFunc(rules, func(x, y PolicyRule) int { return ruleRisk(y) - ruleRisk(x) })
			for _, r := range rules {
				ui.Text(c, ruleText(r)).Font("monospace").FontSize(tk.FontSizeSM).Selectable()
			}
		})
	}
	if d.item.Kind == "ServiceAccount" && len(s.UsedByPods) > 0 {
		card(c, tk, plural(len(s.UsedByPods), "Pod runs", "Pods run")+" as this account", func() {
			for i, p := range s.UsedByPods {
				label := refLabel("Pod", p.Namespace, p.Name)
				if ui.ButtonBase(c.Key(fmt.Sprint("pod", "#", i))).Label(label).Row().AlignSelf(ui.Start).Children(func() {
					ui.Text(c, p.Namespace+"/"+p.Name).TextColor(tk.Primary)
				}).Clicked() {
					a.openRef("Pod", "", p.Namespace, p.Name)
				}
			}
		})
	}
}

// ruleRisk orders rules so the broadest show first, as the web UI does.
func ruleRisk(r PolicyRule) int {
	score := 0
	for _, s := range [][]string{r.Verbs, r.Resources, r.APIGroups} {
		if slices.Contains(s, "*") {
			score += 100
		}
	}
	for _, v := range r.Verbs {
		switch {
		case slices.Contains(escalationVerbs, v):
			score += 80
		case v == "delete" || v == "deletecollection":
			score += 40
		case v == "create" || v == "update" || v == "patch":
			score += 20
		case v == "get" || v == "list" || v == "watch":
			score += 5
		default:
			score += 10
		}
	}
	if slices.Contains(r.Verbs, "create") && slices.Contains(r.Resources, "pods") {
		score += 50
	}
	return score
}

// bindingRules is one binding: what it binds, where it applies, and the
// rules its role grants.
func (a *App) bindingRules(c *ui.Context, tk *theme.Tokens, b BindingRules) {
	ui.Column(c).Gap(4).Padding(10).Radius(tk.BorderRadius).Background(tk.FillQuaternary).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			a.refLink(c.Key("binding"), tk, b.Binding.Kind, b.Binding.Namespace, b.Binding.Name)
			ui.Box(c).Grow(1)
			where := "cluster-wide"
			if b.ScopeNamespace != "" {
				where = "in " + b.ScopeNamespace
			}
			display.Tag(c, where, display.TagProps{Size: theme.Small})
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, "grants").TextColor(tk.TextTertiary)
			a.refLink(c.Key("role"), tk, b.Role.Kind, b.Role.Namespace, b.Role.Name)
		})
		if len(b.Rules) == 0 {
			ui.Text(c, "Its rules are not readable to you.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
		for _, r := range b.Rules {
			ui.Text(c, ruleText(r)).Font("monospace").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
		}
	})
}

// refLink names an RBAC object and opens it.
func (a *App) refLink(c *ui.Context, tk *theme.Tokens, kind, ns, name string) {
	label := kind + " " + strings.TrimPrefix(ns+"/", "/") + name
	if ui.ButtonBase(c).Label(label).Row().MinWidth(0).AlignSelf(ui.Start).Children(func() {
		ui.Text(c, label).TextColor(tk.Primary).SingleLine().TruncateMiddle()
	}).Clicked() {
		a.openRef(kind, rbacGroup, ns, name)
	}
}

func (a *App) roleUsage(c *ui.Context, tk *theme.Tokens, r *RoleUsage) {
	if len(r.Bindings) == 0 {
		display.Empty(c, display.EmptyProps{Icon: lucide.KeyRound(), Title: "Not bound",
			Description: "No binding uses this role, so it grants nothing to anyone."})
		return
	}
	card(c, tk, plural(len(r.Bindings), "binding uses", "bindings use")+" this role", func() {
		for i, b := range r.Bindings {
			a.bindingSubjects(c.Key(i), tk, b)
		}
	})
}

func (a *App) bindingSubjects(c *ui.Context, tk *theme.Tokens, b BindingWithSubjects) {
	ui.Column(c).Gap(4).Padding(10).Radius(tk.BorderRadius).Background(tk.FillQuaternary).Children(func() {
		a.refLink(c.Key("binding"), tk, b.Binding.Kind, b.Binding.Namespace, b.Binding.Name)
		ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, "grants").TextColor(tk.TextTertiary)
			a.refLink(c.Key("role"), tk, b.Binding.RoleRef.Kind, b.Binding.RoleRef.Namespace, b.Binding.RoleRef.Name)
			ui.Text(c, "to").TextColor(tk.TextTertiary)
		})
		if len(b.Subjects) == 0 {
			ui.Text(c, "Names no subjects.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
		for i, s := range b.Subjects {
			label := s.Kind + " " + strings.TrimPrefix(s.Namespace+"/", "/") + s.Name
			if s.Kind != "ServiceAccount" {
				ui.Text(c.Key(fmt.Sprint("s", "#", i)), label).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				continue
			}
			if ui.ButtonBase(c.Key(fmt.Sprint("s", "#", i))).Label(label).Row().AlignSelf(ui.Start).Children(func() {
				ui.Text(c, label).FontSize(tk.FontSizeSM).TextColor(tk.Primary)
			}).Clicked() {
				a.openRef("ServiceAccount", "", s.Namespace, s.Name)
			}
		}
	})
}

func (a *App) namespaceAccess(c *ui.Context, tk *theme.Tokens, n *NamespaceAccess) {
	ui.Text(c, fmt.Sprintf("%s in this namespace.", plural(n.ServiceAccountCount, "ServiceAccount", "ServiceAccounts"))).TextColor(tk.TextSecondary)
	if len(n.RoleBindings) == 0 && len(n.ClusterRoleBindingsWithLocalSubject) == 0 {
		display.Empty(c, display.EmptyProps{Icon: lucide.KeyRound(), Title: "No bindings here"})
		return
	}
	if len(n.RoleBindings) > 0 {
		card(c, tk, "RoleBindings", func() {
			for i, b := range n.RoleBindings {
				a.bindingSubjects(c.Key(fmt.Sprint("rb", "#", i)), tk, b)
			}
		})
	}
	if len(n.ClusterRoleBindingsWithLocalSubject) > 0 {
		card(c, tk, "ClusterRoleBindings naming accounts here", func() {
			ui.Text(c, "These grant their role across the whole cluster, not only here.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			for i, b := range n.ClusterRoleBindingsWithLocalSubject {
				a.bindingSubjects(c.Key(fmt.Sprint("crb", "#", i)), tk, b)
			}
		})
	}
}

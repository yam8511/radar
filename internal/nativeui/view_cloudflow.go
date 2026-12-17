package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// cloudFlowView is one card for the state the server's flow is in.
func (a *App) cloudFlowView(c *ui.Context, p *palette) {
	d := &a.cloud
	st := d.status
	if d.blocked != nil {
		a.cloudBlockedView(c.Key("blocked"), p, d.blocked)
		return
	}
	if d.preparing && !st.live() {
		st = cloudStatus{State: "preparing", PrepareStep: d.seenStep}
	}
	switch st.State {
	case "preparing":
		a.cloudPreparingView(c.Key("preparing"), p, firstNonEmpty(st.PrepareStep, d.seenStep))
	case "ready":
		if st.Plan != nil {
			a.cloudPlanView(c.Key("plan"), p, st)
		}
	case "starting", "awaiting_approval":
		a.cloudApprovalView(c.Key("approval"), p, st)
	case "provisioning", "waiting_tunnel":
		a.cloudProgressView(c.Key("progress"), p, st)
	case "connected":
		if st.Connected != nil {
			a.cloudConnectedView(c.Key("connected"), p, st)
		}
	case "failed":
		if st.Failure != nil {
			a.cloudFailedView(c.Key("failed"), p, st)
		}
	}
}

func cloudTitle(c *ui.Context, p *palette, s string) {
	ui.Text(c, s).FontSize(15).FontWeight(600).TextColor(p.Text).Wrap().PaddingBottom(12)
}

func cloudSmall(c *ui.Context, p *palette, s string) ui.Element {
	return ui.Text(c, s).FontSize(11).LineHeight(1.5).TextColor(p.Text3).Wrap()
}

type stepState int

const (
	stepTodo stepState = iota
	stepActive
	stepDone
)

func (a *App) cloudSteps(c *ui.Context, p *palette, steps []string, state func(i int) stepState) {
	ui.Column(c).Gap(10).Children(func() {
		for i, s := range steps {
			at := state(i)
			ui.Row(c.Key(i)).Gap(10).AlignItems(ui.Center).Children(func() {
				switch at {
				case stepDone:
					ui.Icon(c, lucide.Check()).FontSize(16).TextColor(a.emerald())
				case stepActive:
					cloudBusy(c)
				default:
					ui.Box(c).Size(16, 16).Center().Children(func() { ui.Box(c).Size(6, 6).Radius(3).Background(p.Border) })
				}
				ui.Text(c, s).FontSize(12.5).TextColor(cond(at == stepTodo, p.Text3, p.Text2)).Wrap().Shrink(1).MinWidth(0)
			})
		}
	})
}

func progressTo(current int) func(int) stepState {
	return func(i int) stepState {
		switch {
		case i < current:
			return stepDone
		case i == current:
			return stepActive
		}
		return stepTodo
	}
}

func (a *App) cloudPreparingView(c *ui.Context, p *palette, step string) {
	name := "this cluster"
	if a.context != "" {
		name = parseContextName(a.context).cluster
	}
	cloudTitle(c, p, "Checking "+name)
	current := 0
	switch step {
	case "prepare":
		current = 1
	case "preflight":
		current = 2
	}
	a.cloudSteps(c.Key("steps"), p, []string{"Looking for an existing Radar install", "Preparing the Radar Helm chart", "Checking your permissions with a dry run"}, progressTo(current))
	cloudSmall(c, p, "Nothing is installed in this step. You’ll see the plan before anything changes.").PaddingTop(16)
}

func (a *App) cloudPlanView(c *ui.Context, p *palette, st cloudStatus) {
	d := &a.cloud
	plan := st.Plan
	if d.plan.flowID != st.FlowID {
		d.plan = cloudPlanForm{flowID: st.FlowID, name: plan.DefaultClusterName}
	}
	f := &d.plan
	adopt := plan.Mode == "adopt"
	cloudTitle(c, p, cond(adopt, "Adopt and connect this cluster", "Connect this cluster"))
	cloudBox(c.Key("facts"), p).Gap(6).Children(func() {
		row := func(label, value string, mono bool) {
			ui.Row(c.Key(label)).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Text(c, label).FontSize(12).TextColor(p.Text3).Width(130).Shrink(0)
				v := ui.Text(c, value).FontSize(12).TextColor(p.Text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
				if mono {
					v.Font(fontMono).FontSize(11.5)
				}
			})
		}
		row("Kubernetes context", plan.ContextName, true)
		row("Target", "namespace "+plan.Namespace+" · release "+plan.Release, true)
		if adopt {
			row("Action", "Atomically upgrade and connect the existing Helm release", false)
			row("Chart", plan.CurrentChartVersion+" → "+plan.TargetChartVersion, true)
			row("If anything fails", fmt.Sprintf("Helm rolls back to the pre-adoption release (revision %d)", plan.CurrentRevision), false)
		} else {
			row("Action", "Install a new connected Radar release", false)
			row("Chart", plan.TargetChartVersion+" (Radar "+plan.TargetAppVersion+")", true)
		}
		if plan.CurrentImageTag != "" {
			row("Note", fmt.Sprintf("Pinned image.tag %q will be cleared so the chart's stable Radar runs", plan.CurrentImageTag), false)
		}
		if plan.PreservedImageRepository != "" {
			row("Image repository", plan.PreservedImageRepository+" (preserved)", true)
		}
		if plan.RetainedPodExec {
			row("Radar's own exec", "rbac.podExec: true is kept. Once connected, shells run as each signed-in person, so set rbac.podExec=false to drop the chart's exec rule for Radar", false)
		}
	})
	if n := len(plan.Advisories); n > 0 {
		ui.Column(c.Key("notes")).PaddingTop(10).Gap(6).Children(func() {
			cloudFold(c, p, "fold", plural(n, "preflight note", "preflight notes"), &f.notesOpen, func() {
				for i, note := range plan.Advisories {
					cloudSmall(c.Key(i), p, note).PaddingLeft(20).Selectable()
				}
			})
		})
	}
	ui.Column(c.Key("name")).PaddingTop(14).Gap(4).Children(func() {
		ui.Text(c, "Cluster name in Radar").FontSize(11.5).FontWeight(500).TextColor(p.Text2)
		field.Input(c.Key("in"), &f.name, field.InputProps{}).Label("Cluster name in Radar").MaxLength(80)
	})
	consent := func(key string, v *bool, text string) {
		ui.Row(c.Key(key)).PaddingTop(12).Gap(8).AlignItems(ui.Start).Children(func() {
			choice.Checkbox(c.Key("box"), v, "", choice.CheckboxProps{}).Label(text)
			t := ui.Text(c.Key("text"), text).FontSize(11.5).LineHeight(1.45).TextColor(p.Text2).Wrap().Grow(1).Basis(0).MinWidth(0).Cursor(ui.CursorPointer)
			if t.Clicked() {
				*v = !*v
			}
		})
	}
	if plan.SharedListener {
		consent("share", &f.share, "This Radar answers beyond localhost, so anyone who can open this page could connect this cluster to their own Radar organization. Continue anyway.")
	}
	if plan.Uncertainty != "" {
		consent("uncertain", &f.uncertain, plan.Uncertainty+" Continue with this target anyway.")
	}
	if adopt {
		consent("adopt", &f.adopt, "Upgrade and connect the existing Radar installation. Sign-in and final approval happen in the browser before anything changes.")
	}
	ready := !d.busy && (!adopt || f.adopt) && (plan.Uncertainty == "" || f.uncertain) && (!plan.SharedListener || f.share)
	ui.Row(c.Key("buttons")).PaddingTop(16).Gap(12).AlignItems(ui.Center).Children(func() {
		if cloudCTA(c.Key("go"), cond(d.starting, "Starting…", "Continue in browser"), nil, !ready) {
			a.startCloud()
		}
		// Not while the start is on its way: its answer would bring the flow back.
		if !d.busy && quietButton(c.Key("cancel"), "Cancel", 12.5, p.Text3, p.Text) {
			a.endCloud("cancel", true)
		}
	})
	cloudSmall(c, p, "Nothing is installed yet. You'll approve this cluster in the browser, creating your account and organization first if you don't have one. "+
		cond(adopt, "Then your existing Radar is upgraded and connected.", "Then Radar is installed in your cluster.")).PaddingTop(10)
}

func cloudBox(c *ui.Context, p *palette) ui.Element {
	return ui.Column(c).Padding(14).Radius(8).Background(p.Surface).Border(1, p.Border)
}

func (a *App) cloudCancel(c *ui.Context, p *palette) {
	b := ui.ButtonBase(c.Key("cancel")).Label("Cancel connection").Row().Gap(4).MarginTop(16).AlignItems(ui.Center).AlignSelf(ui.Start).Disabled(a.cloud.busy).Cursor(ui.CursorPointer)
	fg := cond(b.Hovered(), p.Text, p.Text3)
	b.Children(func() {
		ui.Icon(c, lucide.X()).FontSize(14).TextColor(fg)
		ui.Text(c, "Cancel connection").FontSize(12).TextColor(fg)
	})
	if b.Clicked() {
		a.endCloud("cancel", false)
	}
}

func (a *App) cloudApprovalView(c *ui.Context, p *palette, st cloudStatus) {
	ui.Row(c).Gap(10).PaddingBottom(12).AlignItems(ui.Center).Children(func() {
		cloudBusy(c)
		ui.Text(c, cond(st.State == "starting", "Opening the approval page…", "Waiting for browser approval")).FontSize(15).FontWeight(600).TextColor(p.Text)
	})
	ui.RichText(c, ui.Span{Text: "Approve connecting "}, ui.Span{Text: st.ClusterName, Weight: 600, Color: p.Text},
		ui.Span{Text: " in the browser tab. Sign-in and org setup happen there too, and this screen advances automatically."}).FontSize(12.5).LineHeight(1.6).TextColor(p.Text2).Wrap()
	if st.ConnectURL != "" {
		link := a.cloud.tag(st.ConnectURL)
		ui.Row(c.Key("link")).MarginTop(14).Padding(10, 12).Gap(8).AlignItems(ui.Center).Radius(8).Background(p.Surface).Border(1, p.Border).Children(func() {
			ui.Text(c, link).Font(fontMono).FontSize(11).TextColor(p.Text3).SingleLine().Grow(1).Basis(0).MinWidth(0)
			if a.cloudLink(c.Key("again"), "Open again") {
				a.openLink(link)
			}
		})
	}
	a.cloudCancel(c, p)
}

func (a *App) cloudLink(c *ui.Context, label string) bool {
	b := ui.ButtonBase(c).Label(label).Row().Gap(4).AlignItems(ui.Center).AlignSelf(ui.Start).Shrink(0).Cursor(ui.CursorPointer)
	b.Children(func() {
		t := ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(a.emerald())
		if b.Hovered() {
			t.Underline()
		}
		ui.Icon(c, lucide.ExternalLink()).FontSize(12).TextColor(a.emerald())
	})
	return b.Clicked()
}

func (a *App) cloudProgressView(c *ui.Context, p *palette, st cloudStatus) {
	provisioning := st.State == "provisioning"
	ns := "radar"
	if st.Plan != nil {
		ns = st.Plan.Namespace
	}
	cloudTitle(c, p, "Connecting "+st.ClusterName)
	a.cloudSteps(c.Key("steps"), p, []string{"Approved in browser", "Installing Radar (namespace " + ns + ")", "Waiting for Radar to connect to Cloud"}, progressTo(cond(provisioning, 1, 2)))
	if provisioning {
		cloudSmall(c, p, "Installing. This step completes atomically and can’t be canceled midway.").PaddingTop(16)
		return
	}
	a.cloudCancel(c, p)
}

func (a *App) cloudConnectedView(c *ui.Context, p *palette, st cloudStatus) {
	d := &a.cloud
	ui.Row(c).Gap(10).PaddingBottom(12).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(28, 28).Radius(14).Center().Shrink(0).Background(emerald500.Alpha(0.2)).Children(func() { ui.Icon(c, lucide.Check()).FontSize(16).TextColor(a.emerald()) })
		ui.Text(c, st.ClusterName+" is connected to Radar Cloud").FontSize(15).FontWeight(600).TextColor(p.Text).Wrap().Shrink(1).MinWidth(0)
	})
	ui.Text(c, "Radar is live in the cluster and connected to Radar Cloud. The Radar you're running keeps working, and the cluster is now also reachable for your team at one URL.").
		FontSize(12.5).LineHeight(1.6).TextColor(p.Text2).Wrap()
	ui.Row(c.Key("buttons")).PaddingY(16).Gap(12).AlignItems(ui.Center).Children(func() {
		if cloudCTA(c.Key("open"), "Open in Radar Cloud", lucide.ArrowUpRight(), false) {
			a.openLink(d.tag(st.Connected.ClusterURL))
		}
		if quietButton(c.Key("done"), "Done", 12.5, p.Text3, p.Text) {
			a.endCloud("dismiss", true)
		}
	})
	ui.RichText(c, ui.Span{Text: "Watch the rollout locally: "}, ui.Span{Text: st.Connected.TrackCommand, Font: fontMono, Size: 10.5, Color: p.Text2}).FontSize(11).TextColor(p.Text3).Wrap().Selectable()
	if g := st.Connected.Rollback; g != nil {
		ui.Column(c.Key("rollback")).PaddingTop(12).Gap(8).Children(func() {
			cloudFold(c, p, "fold", "How to undo this later", &d.rollbackOpen, func() { a.cloudGuidanceView(c.Key("guidance"), p, g, false) })
		})
	}
}

func (a *App) cloudGuidanceView(c *ui.Context, p *palette, g *cloudGuidance, summary bool) {
	cloudBox(c, p).Gap(8).Children(func() {
		if summary && g.Summary != "" {
			ui.Text(c, g.Summary).FontSize(11.5).FontWeight(600).TextColor(p.Text).Wrap().Selectable()
		}
		for i, l := range g.Lines {
			ui.Text(c.Key(i), l).FontSize(11.5).LineHeight(1.5).TextColor(p.Text2).Wrap().Selectable()
		}
		if len(g.Inspect) > 0 {
			cmds := strings.Join(g.Inspect, "\n")
			ui.Row(c.Key("inspect")).Padding(8).Gap(8).Radius(6).AlignItems(ui.Start).Background(p.Elevated).Children(func() {
				ui.Text(c, cmds).Font(fontMono).FontSize(10.5).TextColor(p.Text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
				setCopy(c.Key("copy"), cmds, "Copy commands")
			})
		}
		if g.ClusterURL != "" && a.cloudLink(c.Key("open"), "Open in Radar Cloud") {
			a.openLink(g.ClusterURL)
		}
	})
}

func (a *App) cloudFailedView(c *ui.Context, p *palette, st cloudStatus) {
	fail := st.Failure
	ui.Row(c).Gap(10).PaddingBottom(12).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, lucide.TriangleAlert()).FontSize(16).TextColor(p.Warning).Shrink(0).MarginTop(2)
		ui.Text(c, fail.Message).FontSize(14).FontWeight(600).TextColor(p.Text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
	})
	if fail.Guidance != nil {
		a.cloudGuidanceView(c.Key("guidance"), p, fail.Guidance, fail.Guidance.Summary != fail.Message)
	}
	ui.Row(c.Key("buttons")).PaddingTop(16).Gap(16).AlignItems(ui.Center).Children(func() {
		if a.settingsButton(c.Key("dismiss"), cond(fail.RetrySafe, "Start over", "Close"), setSecondary, a.cloud.busy) {
			a.endCloud("dismiss", true)
		}
		if fail.needsAdmin() {
			// The flow keeps the cluster it started on across a context switch.
			name := a.context
			if st.Plan != nil {
				name = st.Plan.ContextName
			}
			a.copyForAdmin(c.Key("note"), p, cloudFailureNote(fail, name))
		}
	})
}

// copyForAdmin hands the composed note to whoever can act, and shows what
// will be copied under the pointer.
func (a *App) copyForAdmin(c *ui.Context, p *palette, note string) {
	d := &a.cloud
	left := 1500*time.Millisecond - c.Now().Sub(d.copiedAt)
	icon, label := lucide.Copy(), "Copy for a cluster admin"
	if left > 0 {
		c.After(left)
		icon, label = lucide.Check(), "Copied"
	}
	b := ui.ButtonBase(c.Key("copy")).Label(label).Row().Gap(6).AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer)
	fg := cond(b.Hovered(), p.Text, p.Text2)
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(cond(left > 0, a.emerald(), fg))
		ui.Text(c, label).FontSize(12.5).TextColor(fg)
	})
	ui.TooltipBase(c, b, func(tip ui.Element) {
		tip.Column().Gap(6).Width(516).Margin(8).Padding(16).Radius(12).Background(p.Elevated).Border(1, p.Border).Shadow(0, 10, 30, 0, ui.RGBA(0, 0, 0, 0.3)).Children(func() {
			ui.Text(c, "WHAT GETS COPIED").FontSize(10.5).FontWeight(600).LetterSpacing(0.3).TextColor(p.Text3)
			ui.Text(c, note).Font(fontMono).FontSize(11).LineHeight(1.5).TextColor(p.Text).Wrap()
		})
	})
	if b.Clicked() {
		c.WriteClipboard(note)
		d.copiedAt = c.Now()
	}
}

func (a *App) cloudBlockedView(c *ui.Context, p *palette, b *cloudBlocked) {
	d := &a.cloud
	exit := cloudExitFor(d.appURL(), "driver-blocked-card-browser-link", d.outcome(), a.context)
	exit.href = d.tag(exit.href)
	says := blockedCopyFor(p, b, exit)
	cloudBox(c.Key("card"), p).Row().Gap(10).AlignItems(ui.Start).Children(func() {
		icon, color := lucide.TriangleAlert(), p.Warning
		switch b.Reason {
		case "gitops":
			icon, color = lucide.GitBranch(), a.emerald()
		case "preflight":
			icon = lucide.ShieldAlert()
		}
		ui.Icon(c, icon).FontSize(16).TextColor(color).Shrink(0).MarginTop(2)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(12).Children(func() {
			ui.Text(c, says.title).FontSize(13).FontWeight(600).TextColor(p.Text).Wrap()
			section := func(label string, spans []ui.Span, more func()) {
				ui.Column(c.Key(label)).Gap(2).Children(func() {
					ui.Text(c, strings.ToUpper(label)).FontSize(10.5).FontWeight(600).LetterSpacing(0.3).TextColor(p.Text3)
					ui.RichText(c, spans...).FontSize(12).LineHeight(1.6).TextColor(p.Text2).Wrap().Selectable()
					if more != nil {
						more()
					}
				})
			}
			section("What Radar tried", says.tried, nil)
			section("Why it stopped", says.why, func() {
				for i, line := range b.Blocking {
					ui.Row(c.Key(i)).Gap(6).PaddingTop(4).AlignItems(ui.Start).Children(func() {
						ui.Box(c).Size(4, 4).Radius(2).Background(p.Warning).Shrink(0).MarginTop(6)
						shown := trimRefusal(line)
						t := ui.Text(c, shown).FontSize(11.5).LineHeight(1.5).TextColor(p.Text3).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
						// The whole chain, unless only its period was added.
						if shown != strings.TrimSuffix(strings.TrimSpace(line), ".")+"." {
							t.Tooltip(line)
						}
					})
				}
			})
			section("What to do", says.next, nil)
		})
	})
	ui.Row(c.Key("buttons")).PaddingTop(16).Gap(16).AlignItems(ui.Center).Children(func() {
		if cloudCTA(c.Key("exit"), exit.label, nil, false) {
			a.openLink(exit.href)
		}
		a.copyForAdmin(c.Key("note"), p, cloudAdminNote(b, exit, a.context))
		ui.Box(c).Grow(1)
		if quietButton(c.Key("back"), "Back", 12.5, p.Text3, p.Text) {
			d.leaveFlow(d.outcome())
		}
	})
}

type blockedCopy struct {
	title            string
	tried, why, next []ui.Span
}

// blockedCopyFor stands in for the plan the person never saw: what Radar did,
// told by the stage it reached rather than by what it had planned, then why it
// stopped, then the way on.
func blockedCopyFor(p *palette, b *cloudBlocked, exit cloudExit) blockedCopy {
	say := func(s string) []ui.Span { return []ui.Span{{Text: s}} }
	a := b.Attempted
	var tried []ui.Span
	switch {
	case a == nil:
		tried = say("Radar was looking for an existing Radar install in this cluster, as your kubeconfig identity. Nothing was changed.")
	default:
		around := func(before, after string) []ui.Span {
			return []ui.Span{{Text: before + "release "}, p.code(a.Release), {Text: " in namespace "}, p.code(a.Namespace), {Text: after}}
		}
		operation := cond(a.Mode == "adopt", "a Helm upgrade of your existing", "a fresh Helm install of")
		switch {
		case a.Mode == "gitops":
			tried = around("Radar found ", " and traced how it is managed before planning anything. Nothing was changed.")
		case a.Stage == "inspect" && a.Mode == "adopt":
			tried = around("Radar found ", " and was reading its Helm state, as your kubeconfig identity, before planning anything. Nothing was changed.")
		case a.Stage == "inspect":
			tried = []ui.Span{{Text: "Radar found no Radar running anywhere in this cluster and was checking Helm’s release records in namespace "}, p.code(a.Namespace),
				{Text: ", as your kubeconfig identity, before planning anything. Nothing was changed."}}
		case a.Stage == "prepare":
			tried = around("Radar planned "+operation+" ", " with the Cloud connection enabled and was preparing the chart, as your kubeconfig identity. Nothing was changed.")
		default:
			tried = around("Radar prepared "+operation+" ", " with the Cloud connection enabled, and dry-ran it against the cluster as your kubeconfig identity. Nothing was changed.")
		}
	}

	generic := say("Have an admin with cluster access resolve the issue above, then connect — or recover — this cluster from Radar Cloud.")
	switch b.Reason {
	case "gitops":
		next := generic
		if exit.install {
			next = say("Have an admin with repo access get the values patch from Radar Cloud: it confirms the cluster name, then shows the patch for your controller and the one command that creates the token Secret.")
		}
		return blockedCopy{"This install is managed by GitOps", tried, say(b.Message), next}
	case "unsupported":
		return blockedCopy{"Radar can’t connect this cluster from here", tried, say(b.Message), generic}
	}

	const shows = "get the install command from Radar Cloud: it confirms the cluster name, then shows the Helm, Argo CD or Flux instructions to review before running."
	var next []ui.Span
	switch {
	case exit.install && a != nil && a.ReleaseUnread:
		next = say("An admin with cluster access should confirm nothing is installed — Radar couldn’t read Helm’s release records — then " + shows)
	case exit.install:
		next = say("Have an admin with cluster access " + shows)
	case a != nil && a.PartialScan:
		next = []ui.Span{{Text: "Have an admin with cluster access connect it from Radar Cloud. Radar could only check namespace "}, p.code(a.Namespace),
			{Text: " for an existing install, so they should check the rest of the cluster first."}}
	default:
		next = say("Have an admin with cluster access connect it from Radar Cloud. Radar couldn’t tell whether it is already installed here, so they should check first.")
	}
	switch b.Cause {
	case "permissions":
		return blockedCopy{"Your Kubernetes identity can’t do this install", tried, say("Your credentials lack permissions this needs (below). Anyone with them can complete this exact install."), next}
	case "verification":
		return blockedCopy{"This version of Radar can’t install this chart version from here", tried, say("The chart renders something this Radar build can’t check before applying, so it won’t install it unseen. A limitation of this Radar, not of your cluster or your access."), next}
	}
	if exit.install {
		next = say("Once the refusals above are resolved, have an admin with cluster access " + shows)
	}
	return blockedCopy{"The cluster blocked part of this install", tried, say("The cluster refused: something already there conflicts with the install, or a policy rejects it. More permission wouldn’t change that."), next}
}

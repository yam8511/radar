package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// A recorded change of a container's running code, as the web Timeline shows
// it in a card and in the diff (DiffViewer's RunningCodeRow).

type timelineCodeChange struct {
	appCodeChange
	// reconstructed is a change rebuilt from the workload's ReplicaSets after
	// Radar restarted, not seen live.
	reconstructed bool
	setBy         string // the client that set the image, "" when not recorded
}

// codeSetterClient is codeSetter's client name for a field manager.
func codeSetterClient(manager string) string {
	m := strings.ToLower(manager)
	switch {
	case manager == "":
		return ""
	case strings.HasPrefix(m, "argocd"):
		return "Argo CD"
	case m == "kustomize-controller" || m == "helm-controller":
		return "Flux"
	case m == "helm":
		return "helm"
	case m == "radar" || m == "kubectl-radar":
		return "Radar"
	case strings.HasPrefix(m, "kubectl"):
		return "kubectl"
	}
	return manager
}

// parseRunningCodeField is parseRunningCodeField: a running.<container> field,
// whatever row records it.
func parseRunningCodeField(path string, oldValue, newValue any) (timelineCodeChange, bool) {
	if !strings.HasPrefix(path, "running.") {
		return timelineCodeChange{}, false
	}
	to := appCodeSides(newValue)
	if len(to) == 0 {
		return timelineCodeChange{}, false
	}
	ch := timelineCodeChange{
		appCodeChange: appCodeChange{
			container:   strings.TrimPrefix(path, "running."),
			to:          appToSide(to[0]),
			omitted:     max(0, appInt(to[0], "omittedOld")),
			rolledBack:  appStr(to[0], "transition") == "rolled_back",
			approximate: to[0]["approximateTime"] == true,
		},
		reconstructed: to[0]["reconstructed"] == true,
		setBy:         codeSetterClient(appStr(appSub(to[0], "setBy"), "manager")),
	}
	for _, s := range appCodeSides(oldValue) {
		ch.from = append(ch.from, appToSide(s))
		ch.omitted = max(ch.omitted, appInt(s, "omittedOld"))
	}
	return ch, true
}

// timelineCodeChanges is codeChangesOfEvent, with what the Timeline adds.
func timelineCodeChanges(e *TimelineEvent) []timelineCodeChange {
	if e.Reason != appRunningCodeChanged || e.Diff == nil {
		return nil
	}
	var out []timelineCodeChange
	for _, f := range e.Diff.Fields {
		if ch, ok := parseRunningCodeField(f.Path, f.OldValue, f.NewValue); ok {
			out = append(out, ch)
		}
	}
	return out
}

// codeSideUnknownText is why a side names no verified commit, "" when it does.
func codeSideUnknownText(s appCodeSide) string {
	switch {
	case s.revision != "":
		return ""
	case s.unknown != "" && s.unknown != "no_source_metadata":
		return appUnknownReasonLabel(s.unknown)
	case s.unverified != "":
		return appUnknownReasonLabel(s.suspect)
	}
	return appUnknownReasonLabel(firstNonEmpty(s.unknown, "no_commit_recorded"))
}

func approximateTimeMarker(c *ui.Context, p *palette) {
	ui.Text(c, "time approximate").FontSize(12).TextColor(p.Text3).Tooltip("Rebuilt from ReplicaSet history: the change happened at this time or later.")
}

// runningCodeChips is RunningCodeChips: a card's collapsed summary.
func runningCodeChips(c *ui.Context, p *palette, changes []timelineCodeChange) {
	for i, ch := range changes {
		ui.Row(c.Key(fmt.Sprint("code", i))).Gap(6).AlignItems(ui.Center).Wrap().MinWidth(0).Children(func() {
			if len(changes) > 1 {
				ui.Text(c, ch.container).Font(fontMono).FontSize(12).TextColor(p.Text3)
			}
			appCodeChangeBadge(c, p, ch.appCodeChange)
			if ch.to.repository != "" {
				ui.Text(c, appRepoName(ch.to.repository)).FontSize(12).TextColor(p.Text3)
			}
			if ch.reconstructed {
				listBadge(c, p, "From ReplicaSet history")
			}
			if ch.setBy != "" {
				ui.Text(c, "image set by "+ch.setBy).FontSize(12).TextColor(p.Text3)
			}
			if ch.approximate {
				approximateTimeMarker(c, p)
			}
		})
	}
}

// runningCodeRow is RunningCodeRow: the change in the diff, with why each side
// names no verified commit.
func runningCodeRow(c *ui.Context, p *palette, ch timelineCodeChange) {
	type reason struct{ which, text string }
	var reasons []reason
	several := len(ch.from) > 1
	for _, s := range ch.from {
		which := "Old image"
		if several {
			text, _, _ := appCodeSideText(s)
			which = "Old image " + text
		}
		if r := codeSideUnknownText(s); several || r != "" {
			reasons = append(reasons, reason{which, r})
		}
	}
	if r := codeSideUnknownText(ch.to); r != "" {
		reasons = append(reasons, reason{"New image", r})
	}
	if ch.omitted > 0 {
		reasons = append(reasons, reason{fmt.Sprintf("%d more old %s", ch.omitted, cond(ch.omitted == 1, "image", "images")), ""})
	}
	ui.Column(c).Padding(6, 12).Gap(3).Radius(4).Border(1, p.Border).Background(p.Surface.Alpha(0.5)).Children(func() {
		ui.RichText(c, ui.Span{Text: "Running code · "}, ui.Span{Text: ch.container, Font: fontMono}).FontSize(12).TextColor(p.Text3).Wrap()
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().MinWidth(0).Children(func() {
			appCodeChangeBadge(c, p, ch.appCodeChange)
			if ch.to.repository != "" {
				ui.Text(c, appRepoName(ch.to.repository)).FontSize(12).TextColor(p.Text3)
			}
			if ch.setBy != "" {
				ui.Text(c, "image set by "+ch.setBy).FontSize(12).TextColor(p.Text3)
			}
			if ch.reconstructed {
				ui.Text(c, "from ReplicaSet history").FontSize(12).TextColor(p.Text3)
			}
			if ch.approximate {
				approximateTimeMarker(c, p)
			}
		})
		for i, r := range reasons {
			ui.Text(c.Key(i), cond(r.text != "", r.which+": "+r.text, r.which)).FontSize(12).TextColor(p.Text3).Wrap()
		}
	})
}

package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/internal/images"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
	"github.com/skyhook-io/radar/pkg/resourceid"
)

const (
	java4AdvisoryURL = "https://github.com/advisories/GHSA-6g7j-4xh3-xq2q"
	java4RegistryURL = "https://github.com/skyhook-io/radar/blob/main/docs/authentication.md#java4shell-registry-access"
)

var java4Reasons = map[string]string{
	"image_identity_unknown": "Running image digest unavailable", "version_unknown": "Unrecognized Java version",
	"platform_unknown": "Image platform unknown", "auth_required": "Registry authentication required",
	"credential_check_timeout": "Registry credential check timed out", "not_found": "Image missing or private",
	"blocked": "Registry address blocked", "rate_limited": "Registry rate limit", "error": "Registry read failed",
	"not_checked": "Scan limit reached", "docker_hub_limit": "Radar's Docker Hub lookup cap reached",
	"java_home_declared": "Image sets JAVA_HOME. Java version unknown", "no_java_declaration": "Image declares no Java version",
}

func java4Reason(r string) string { return firstNonEmpty(java4Reasons[r], r) }

func containers(n int) string { return plural(n, "container", "containers") }

// java4Panel is the web UI's Java4Shell check
// (web/src/components/audit/Java4ShellPanel.tsx).
func (a *App) java4Panel(c *ui.Context, p *palette) {
	v := a.vulns
	scope := a.java4Scope()
	run := v.java.running
	here := run != nil && run.scope == scope
	r := v.java.results[scope]
	has := r != nil && r.report != nil
	nss := a.selectedNamespaces()
	where := firstNonEmpty(strings.Join(nss, ", "), "All namespaces")
	if len(nss) > 3 {
		where = fmt.Sprintf("%d selected namespaces", len(nss))
	}
	ui.Column(c.Key("java4shell")).Gap(12).Padding(16).Radius(12).Background(p.Surface).Border(1, p.Border).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Gap(4).Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Text(c, "Java4Shell").FontSize(14).FontWeight(600).TextColor(p.Text)
				ui.Text(c, "Check running container images for affected Java version declarations. Radar reads registry metadata with the credentials available to this check.").
					FontSize(12).TextColor(p.Text2).Wrap()
				ui.Text(c, "Check scope · "+where).FontSize(12).TextColor(p.Text2).Wrap()
				ui.Row(c).Gap(16).Wrap().Children(func() {
					a.settingsURL(c, "advisory", java4ShellCVE+" advisory", java4AdvisoryURL)
					if v.data != nil && setLink(c, p, "trivy", "Find in Trivy reports", false) {
						a.setVulns(func(v *vulnView) {
							v.by, v.filter, v.kevRefused = vulnerabilities.ViewCVE, vulnFilter{text: java4ShellCVE}, false
						})
					}
				})
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if has && a.SaveText != nil && a.settingsButton(c.Key("json"), "Download JSON", setSecondary, false) {
					a.downloadJava4Shell(r)
				}
				if run != nil && a.settingsButton(c.Key("cancel"), cond(here, "Cancel check", "Cancel check in another scope"), setSecondary, false) {
					run.cancel()
				}
				label := "Check for Java4Shell"
				switch {
				case here:
					label = "Checking workloads…"
				case run != nil:
					label = "Checking another scope…"
				case has:
					label = "Run check again"
				}
				if a.settingsButton(c.Key("run"), label, setBrand, run != nil || a.conn.State != "connected") {
					a.runJava4Shell()
				}
			})
		})
		if here {
			text := "Reading running Pods and image metadata."
			if run.total > 0 {
				text = fmt.Sprintf("Checking image groups · %d of %d processed", run.done, run.total)
			}
			small(c.Key("progress-text"), text, p.Text2)
			if run.total > 0 {
				ui.Progress(c.Key("progress"), float64(run.done)/float64(run.total)).TextColor(p.Accent).Label("Java4Shell scan progress")
			}
		}
		if r == nil {
			return
		}
		previous := cond(has, " Showing the previous result.", "")
		if r.canceled && !here {
			setSmall(c.Key("canceled"), p, "Check canceled."+previous)
		}
		if r.err != nil && !here {
			setWarn(c.Key("failed"), p, r.err.Error()+previous)
		}
		if has {
			a.java4Results(c.Key("results"), p, r, here)
		}
	})
}

// java4Summary is the result in one sentence.
func java4Summary(r *images.Java4ShellReport) string {
	undeclared, unassessed := r.Unassessed["no_java_declaration"], 0
	for _, n := range r.Unassessed {
		unassessed += n
	}
	outside := r.Containers - r.Matches - unassessed
	switch {
	case r.Matches > 0:
		return fmt.Sprintf("%d of %d assessed containers with an affected Java declaration", r.Matches, r.Matches+outside)
	case r.Containers == 0:
		return "Radar found no running containers in the scope it read"
	case undeclared == r.Containers:
		return "None of the running images declared a Java version"
	case unassessed == r.Containers:
		return "Radar could not assess the Java version of any running container"
	}
	return "No affected declarations among " + plural(outside, "assessed container", "assessed containers")
}

// java4Gaps are the lines under "Could not check", each with what to do next.
func java4Gaps(r *images.Java4ShellReport) []string {
	var out []string
	hosts := func(list []string) string {
		if len(list) == 0 {
			return ""
		}
		return " · " + strings.Join(list[:min(3, len(list))], ", ") + cond(len(list) > 3, " and others", "")
	}
	known := []struct {
		reason string
		text   func(n int) string
	}{
		{"auth_required", func(n int) string {
			return "Registry authentication required for " + containers(n) + hosts(r.AuthRequiredRegistries) + ". The node pulled the image, but Radar needs its own access to read the image metadata."
		}},
		{"not_checked", func(n int) string {
			return java4Reasons["not_checked"] + " for " + containers(n) + ". Select fewer namespaces or verify Java directly in the skipped containers."
		}},
		{"docker_hub_limit", func(n int) string {
			return java4Reasons["docker_hub_limit"] + " for " + containers(n) + ". Retry to reuse cached public image metadata. If the cap persists, narrow the scope or verify Java in the skipped containers."
		}},
		{"rate_limited", func(n int) string {
			return "Registry throttling affected " + containers(n) + hosts(r.RateLimitedRegistries) + ". Radar pauses calls to throttled registries for five minutes. Retry after the pause and when the registry quota allows requests again."
		}},
		{"java_home_declared", func(n int) string {
			return "Images for " + containers(n) + " set JAVA_HOME. Verify the installed Java version."
		}},
	}
	handled := map[string]bool{"no_java_declaration": true}
	for _, k := range known {
		handled[k.reason] = true
		if n := r.Unassessed[k.reason]; n > 0 {
			out = append(out, k.text(n))
		}
	}
	for _, reason := range slices.Sorted(maps.Keys(r.Unassessed)) {
		if n := r.Unassessed[reason]; n > 0 && !handled[reason] {
			out = append(out, java4Reason(reason)+" · "+containers(n)+cond(reason == "credential_check_timeout", ". Retry with a smaller scope.", ""))
		}
	}
	return out
}

// java4Placement is what the nodes say about how exposed the match is.
func java4Placement(f images.Java4ShellFinding) (urgent string, rest []string) {
	pods := func(n int) string { return plural(n, "Pod", "Pods") }
	if f.VBMIPods > 0 {
		urgent = "Prioritize patching · " + pods(f.VBMIPods) + " on nodes reporting AVX-512 VBMI"
	}
	if f.UnknownCPUPods > 0 {
		rest = append(rest, "CPU capability unknown for "+pods(f.UnknownCPUPods))
	}
	inferred := 0
	for _, t := range slices.Sorted(maps.Keys(f.NoVBMIByInstanceType)) {
		n := f.NoVBMIByInstanceType[t]
		inferred += n
		rest = append(rest, pods(n)+" on "+t+" · VBMI absent (inferred from instance type)")
	}
	if n := f.Pods - f.VBMIPods - f.UnknownCPUPods - inferred; n > 0 {
		rest = append(rest, pods(n)+" on non-x86 nodes at check time")
	}
	if n := f.MitigationDeclaredPods; n > 0 {
		rest = append(rest, "Mitigation flag declared in "+plural(n, "Pod spec", "Pod specs"))
	}
	return urgent, rest
}

func (a *App) java4Results(c *ui.Context, p *palette, res *java4Result, again bool) {
	r := res.report
	undeclared, unassessed := r.Unassessed["no_java_declaration"], 0
	for _, n := range r.Unassessed {
		unassessed += n
	}
	gaps := unassessed - undeclared
	outside := r.Containers - r.Matches - unassessed
	scope := "all namespaces"
	if r.Coverage.Read != nil && r.Coverage.Read.Namespaces != nil {
		ns := r.Coverage.Read.Namespaces
		scope = plural(ns.Count, "namespace", "namespaces")
		if n := len(ns.Names); n > 0 && n <= 3 {
			scope = strings.Join(ns.Names, ", ")
		}
	}
	ui.Column(c).Gap(8).PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, java4Summary(r)).FontSize(12).FontWeight(500).TextColor(p.Text).Wrap().Grow(1).Basis(0).MinWidth(0)
			small(c, cond(again, "Previous result ", "Checked ")+ago(res.at)+" · "+scope, p.Text3).Shrink(0)
		})
		if note := firstNonEmpty(coverageNotice(r.Coverage, "Pods"), coverageNarrowed(r.Coverage)); note != "" {
			setWarn(c.Key("coverage"), p, note)
		}
		if r.Containers > 0 {
			line := plural(r.Containers, "running container", "running containers")
			if r.Matches > 0 && outside > 0 {
				line += fmt.Sprintf(" · %d with versions outside affected ranges", outside)
			}
			if gaps > 0 {
				line += fmt.Sprintf(" · %d with assessment gaps", gaps)
			}
			if undeclared > 0 {
				line += fmt.Sprintf(" · %d with no Java version declared", undeclared)
			}
			setSmall(c.Key("line"), p, line)
		}
		if len(r.Findings) > 0 {
			a.java4Findings(c.Key("findings"), p, r.Findings)
		}
		if r.FindingGroups > len(r.Findings) {
			setSmall(c.Key("groups"), p, fmt.Sprintf("Showing %d of %d matching groups. Narrow the namespace scope to see more.", len(r.Findings), r.FindingGroups))
		}
		if len(r.Findings) > 0 {
			setSmall(c.Key("confirm"), p, "Confirm the installed Java version and the fix from its vendor.")
		}
		for _, major := range slices.Sorted(maps.Keys(r.UnaffectedByMajor)) {
			setSmall(c.Key(fmt.Sprint("major", major)), p, fmt.Sprintf("Declared Java %d outside affected versions · %s", major, containers(r.UnaffectedByMajor[major])))
		}
		if undeclared > 0 {
			setSmall(c.Key("undeclared"), p, "For images with no Java version in their metadata, verify the installed version in workloads that use Java.")
		}
		if gaps > 0 {
			ui.Column(c.Key("gaps")).Gap(8).PaddingTop(8).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
				small(c, "Could not check · next steps", p.Text).FontWeight(500)
				for i, g := range java4Gaps(r) {
					setSmall(c.Key(i), p, g)
				}
				if r.Unassessed["auth_required"] > 0 {
					a.settingsURL(c, "registry", "Set up registry access for Radar", java4RegistryURL)
				}
			})
		}
		if r.UnassessedGroups > 0 {
			a.java4Skipped(c.Key("skipped"), p, r)
		}
		if r.Containers > 0 {
			setHint(c.Key("note"), p, "Workload rows show affected declarations and unassessed containers.")
		}
	})
}

// java4Table is a small table whose first column is a workload.
func java4Table(c *ui.Context, p *palette, cols []vulnCol, width, height float32, rows func()) {
	wideTable(c, p, width, func() {
		ui.Row(c).Shrink(0).Padding(8, 12).Background(p.Elevated).Children(func() {
			vulnCells(c, cols, ui.Center, mapCols(cols, func(k vulnCol) { small(c, k.label, p.Text2).FontWeight(500) })...)
		})
		ui.Scroll(c.Key("rows")).MaxHeight(height).Children(func() { ui.Column(c).Children(rows) })
	})
}

func java4Row(c *ui.Context, p *palette, cols []vulnCol, cells ...func()) {
	ui.Row(c).Padding(8, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() { vulnCells(c, cols, ui.Start, cells...) })
}

func (a *App) java4Workload(c *ui.Context, p *palette, w resourceid.Ref) {
	if setLink(c, p, "open", w.Name, false) {
		a.openRef(w.Kind, w.Group, w.Namespace, w.Name)
	}
	small(c, w.Kind+" · "+w.Namespace, p.Text3)
}

func (a *App) java4Findings(c *ui.Context, p *palette, list []images.Java4ShellFinding) {
	// A workload's rows stand together, named once, in the order found.
	var order []resourceid.Ref
	groups := map[resourceid.Ref][]images.Java4ShellFinding{}
	for _, f := range list {
		if groups[f.Workload] == nil {
			order = append(order, f.Workload)
		}
		groups[f.Workload] = append(groups[f.Workload], f)
	}
	cols := []vulnCol{{label: "Workload", fr: 1}, {label: "Container", fr: 1}, {label: "Declared Java", fr: 1}, {label: "Node evidence at check time", fr: 1.6}}
	java4Table(c, p, cols, 640, 384, func() {
		row := 0
		for _, w := range order {
			for i, f := range groups[w] {
				java4Row(c.Key(row), p, cols, func() {
					if i == 0 {
						a.java4Workload(c, p, w)
					}
				}, func() {
					small(c, f.Container, p.Text)
					imageText(c, f.Image, f.Digest, 12, p.Text3)
					small(c, plural(f.Pods, "Pod", "Pods"), p.Text3)
				}, func() {
					mono(c, f.Version, p.Text)
					small(c, cond(f.FixedIn != "", "Advisory fix "+f.FixedIn, "Check the vendor for an upgrade"), p.Text2)
				}, func() {
					urgent, rest := java4Placement(f)
					if urgent != "" {
						ui.Text(c, urgent).FontSize(12).FontWeight(500).TextColor(p.Warning).Wrap()
					}
					for _, s := range rest {
						ui.Text(c, s).FontSize(12).TextColor(p.Text2).Wrap()
					}
				})
				row++
			}
		}
	})
}

func (a *App) java4Skipped(c *ui.Context, p *palette, r *images.Java4ShellReport) {
	j := &a.vulns.java
	var gaps []images.Java4ShellUnassessed
	for _, u := range r.UnassessedRows {
		if u.Reason != "no_java_declaration" {
			gaps = append(gaps, u)
		}
	}
	canFilter := len(gaps) > 0 && len(gaps) < len(r.UnassessedRows)
	rows := r.UnassessedRows
	if canFilter && !j.all {
		rows = gaps
	}
	ui.Column(c).Gap(6).Children(func() {
		label := cond(len(gaps) > 0, "Show skipped images", "Show images with no Java version declared")
		ui.Row(c).Children(func() {
			b := ui.ButtonBase(c.Key("toggle")).Label(label).Row().Gap(6).PaddingY(4).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Icon(c, cond(j.open, lucide.ChevronDown, lucide.ChevronRight)()).FontSize(14).TextColor(p.AccentText)
				small(c, label, p.AccentText).FontWeight(500)
			})
			if b.Clicked() {
				j.open = !j.open
			}
		})
		if !j.open {
			return
		}
		if canFilter {
			choice.Checkbox(c.Key("all"), &j.all, "Include images with no Java version declaration", choice.CheckboxProps{})
		}
		cols := []vulnCol{{label: "Workload", fr: 1}, {label: "Container", fr: 1.2}, {label: "Reason", fr: 1.2}, {label: "Pods", fixed: 48, right: true}}
		java4Table(c.Key("table"), p, cols, 512, 256, func() {
			for i, u := range rows {
				java4Row(c.Key(i), p, cols, func() { a.java4Workload(c, p, u.Workload) }, func() {
					small(c, u.Container, p.Text)
					imageText(c, u.Image, "", 12, p.Text3)
					if d := strings.TrimPrefix(u.Digest, "sha256:"); d != "" {
						mono(c, d[:min(12, len(d))], p.Text3).Tooltip(u.Digest)
					}
				}, func() { ui.Text(c, java4Reason(u.Reason)).FontSize(12).TextColor(p.Text2).Wrap() },
					func() { mono(c, fmt.Sprint(u.Pods), p.Text2) })
			}
		})
		if len(rows) == len(r.UnassessedRows) && r.UnassessedGroups > len(rows) {
			setSmall(c.Key("more"), p, fmt.Sprintf("Showing %d of %d groups. Narrow the scope to see more.", len(rows), r.UnassessedGroups))
		}
	})
}

// --- What an answer covers, in words
// (packages/k8s-ui/src/utils/resource-coverage.ts) ---

// coverageGapPhrases say why the rest of the scope was not read, most
// actionable first. named is the phrase where the namespaces can be listed.
var coverageGapPhrases = []struct {
	code    readreason.Code
	general func(where string) string
	named   func(scope string) string
}{
	{readreason.KindSyncPending, func(w string) string { return "some " + w + " are still loading" }, func(s string) string { return s + " are still loading" }},
	{readreason.UserPermissionCheckFailed, func(w string) string { return "access to some " + w + " could not be verified" }, func(s string) string { return "access to " + s + " could not be verified" }},
	{readreason.UserForbidden, func(w string) string { return "your permissions exclude some " + w }, func(s string) string { return "your permissions exclude " + s }},
	{readreason.UserNoNamespaceAccess, func(string) string { return "you have no access to namespaces on this cluster" }, nil},
	{readreason.UserNamespaceNotVisible, func(w string) string { return "some " + w + " aren't visible to you" }, nil},
	{readreason.OutsideNamespacePin, func(string) string { return "Radar is pinned to another namespace" }, nil},
	{readreason.RadarCredentialsRejected, func(w string) string { return "Kubernetes rejected Radar's credentials for some " + w }, func(s string) string { return "Kubernetes rejected Radar's credentials for " + s }},
	{readreason.RadarForbidden, func(w string) string { return "Radar's collector could not read some " + w }, func(s string) string { return "Radar's collector could not read " + s }},
	{readreason.KindSyncTimedOut, func(w string) string { return "some " + w + " haven't finished loading" }, func(s string) string { return s + " haven't finished loading" }},
	{readreason.RadarNamespaceNotCollected, func(w string) string { return "Radar doesn't collect this kind in some " + w }, func(s string) string { return "Radar doesn't collect " + s }},
	{readreason.RadarKindNotCollected, func(string) string { return "Radar doesn't collect this kind on this cluster" }, nil},
}

func namespacePreview(ns *resourceapi.NameSet) string {
	if len(ns.Names) == 0 {
		return ""
	}
	shown := min(3, len(ns.Names))
	s := strings.Join(ns.Names[:shown], ", ")
	if more := ns.Count - shown; more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// coverageNotice says what a partial answer left out, "" for a whole one.
func coverageNotice(cov resourceapi.Coverage, kind string) string {
	if cov.Status != resourceapi.CoveragePartial {
		return ""
	}
	if cov.Read == nil || cov.Read.Namespaces == nil {
		return "Partial results. Radar could not read the whole requested scope."
	}
	read := firstNonEmpty(namespacePreview(cov.Read.Namespaces), plural(cov.Read.Namespaces.Count, "namespace", "namespaces"))
	where := cond(cov.Scope.Type == resourceapi.ScopeNamespaces && len(cov.NarrowedBy) == 0, "requested namespaces", "namespaces")
	gap := "other " + where + " were not read"
	for _, ph := range coverageGapPhrases {
		var names []string
		found, listed := false, true
		for _, g := range cov.Gaps {
			if g.Code != ph.code {
				continue
			}
			found = true
			if ns := g.Namespaces; ns == nil || ns.Extent != "" || len(ns.Names) != ns.Count {
				listed = false
			} else {
				names = append(names, ns.Names...)
			}
		}
		if !found {
			continue
		}
		gap = ph.general(where)
		names = uniqueStrings(names)
		if listed && len(names) > 0 && len(names) <= 3 {
			all := strings.Join(names, ", ")
			if ph.code == readreason.UserNamespaceNotVisible {
				gap = all + cond(len(names) == 1, " isn't", " aren't") + " visible to you"
			} else if ph.named != nil {
				gap = ph.named(kind + " in " + all)
			}
		}
		break
	}
	return "Partial results. Radar read " + read + "; " + gap + "."
}

// coverageNarrowed is the note on a complete answer whose scope Radar's own
// collection narrowed. The other narrowings show in the namespace picker.
func coverageNarrowed(cov resourceapi.Coverage) string {
	if cov.Status != resourceapi.CoverageComplete || !slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByNamespaceCollection) {
		return ""
	}
	ns := cov.Scope.Namespaces
	if ns == nil {
		return "Radar collects this kind only in some namespaces."
	}
	where := plural(ns.Count, "namespace", "namespaces")
	if slices.Contains(cov.NarrowedBy, resourceapi.NarrowedByUserAccess) {
		where = fmt.Sprintf("%d of your namespaces", ns.Count)
	}
	preview := namespacePreview(ns)
	return "Radar collects this kind only in " + where + cond(preview != "", ": "+preview, "") + "."
}

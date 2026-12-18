package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The full page of one object, as the web UI's "Open full view" shows it
// (packages/k8s-ui/src/components/workload/WorkloadView.tsx).

func (a *App) objectPage(c *ui.Context, tk *theme.Tokens) {
	d := a.detail
	p := a.pal()
	ui.Column(c.Key("object:" + d.key())).Fill().Background(p.Base).Children(func() {
		a.pollCNPGObject(c, d)
		a.pollVeleroObject(c, d)
		a.pollSandboxObject(c, d)
		a.pollSubstrateObject(c, d)
		a.pollKagentObject(c, d)
		if isCNPGCluster(d.item) && d.cnpg != nil {
			ui.Column(c.Key("cnpg-top")).Shrink(0).PaddingX(16).Children(func() {
				a.cnpgOperatorBanner(c, p, &d.cnpg.cnpgSource, []string{d.namespace})
			})
		}
		a.objectHeader(c, p, d)
		if a.detail != d || !d.full {
			return
		}
		a.cnpgActionStrip(c, p, d)
		a.veleroActionStrip(c, p, d)
		a.dockActions(c, d)
		a.objectTabStrip(c, p, d)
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
		ui.Column(c.Key("tab:" + d.tab)).Grow(1).Basis(0).MinHeight(0).Children(func() { a.objectTab(c, tk, p, d) })
	})
}

func (a *App) objectTab(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	if a.cnpgTab(c, p, d) || a.veleroTabBody(c, p, d) {
		return
	}
	switch d.tab {
	case tabOverview:
		if summaryKind(d.item) {
			a.workloadSummary(c, tk, p, d)
			return
		}
		if runsKind(d.item) {
			a.batchPage(c, tk, p, d)
			return
		}
		if isCNPG(d.item) {
			a.cnpgObjectOverview(c, tk, p, d)
			return
		}
		if isVeleroDetail(d.item) {
			a.veleroObjectOverview(c, tk, p, d)
			return
		}
		if isSandboxObject(d.item) {
			a.sandboxObjectOverview(c, tk, p, d)
			return
		}
		if isSubPool(d.item) {
			a.subPoolOverview(c, tk, p, d)
			return
		}
		if isKagentObject(d.item) {
			a.kaObjOverview(c, tk, p, d)
			return
		}
		a.overviewTab(c, tk, d)
	case tabAppDeploys:
		a.appDeploysTab(c, p, d)
	case tabPoolWorkers:
		a.subPoolWorkersTab(c, p, d)
	case tabCRDSchema:
		a.crdSchemaTab(c, p, d)
	case tabKagentSessions:
		a.kaObjSessionsTab(c, p, d)
	case tabKagentRevisions:
		a.kaObjRevisionsTab(c, p, d)
	case tabSpec:
		a.specTab(c, tk, d)
	case tabConfig:
		a.configTab(c, tk, p, d)
	case tabTopology:
		a.objectTopology(c, p, d)
	case tabHistory:
		a.objectTimeline(c, p, d)
	case tabMetrics:
		a.metricsTab(c, tk, p, d)
	case tabReach:
		a.reachTab(c, p, d)
	case tabCost:
		a.objectCostTab(c, tk, p, d)
	default:
		a.sharedTab(c, tk, d)
	}
}

func (a *App) objectHeader(c *ui.Context, p *palette, d *detailState) {
	ui.Row(c.Key("object-header")).Shrink(0).Padding(12, 16, 10, 16).Gap(12).AlignItems(ui.Center).Background(p.Surface).Children(func() {
		back := "Back to the list"
		if n := len(a.trail); n > 0 {
			back = "Back to " + a.trail[n-1].item.Kind + " " + a.trail[n-1].name
		} else if a.page != "" {
			back = "Back"
		}
		if a.iconButton(c.Key("back"), lucide.ArrowLeft(), back, p.Text2) {
			a.objectBack()
			return
		}
		if isCNPG(d.item) {
			a.cnpgCrumb(c, p, d)
		}
		if isSandboxObject(d.item) {
			a.sandboxCrumb(c, p, d)
		}
		if isSubPool(d.item) {
			a.subPoolCrumb(c, p)
		}
		if isKagentObject(d.item) {
			a.kaObjCrumb(c, p, d)
		}
		if !isVeleroDetail(d.item) && !cnpgNamesake(d.item) && !isSubPool(d.item) && !isKagentObject(d.item) {
			kindBadge(c, d.item.Kind)
		}
		ui.Column(c).Gap(1).Grow(1).Basis(0).MinWidth(0).Children(func() {
			if a.veleroTitle(c, p, d) {
				return
			}
			ui.Text(c, d.name).FontSize(17).FontWeight(600).TextColor(p.Text).SingleLine().TruncateMiddle().Selectable()
			if d.namespace != "" {
				ui.Row(c).Gap(6).Children(func() {
					ui.Text(c, d.namespace).FontSize(12).TextColor(p.Text3).SingleLine()
					a.cnpgOutsideFilter(c, p, d)
				})
			}
		})
		if d.loaded && d.err == nil {
			if isCNPGCluster(d.item) {
				a.cnpgHeaderFacts(c, p, d)
			} else if !isVeleroDetail(d.item) {
				a.statusBadge(c, d)
			}
			shutdownBadge(c, d.read.Resource)
			a.compareLauncher(c, d)
		}
		a.investigateButton(c, d)
		a.actionsMenu(c, d)
		action.CopyButton(c, d.name, action.CopyButtonProps{})
		a.shareLink(c, d)
		if a.iconButton(c.Key("collapse"), lucide.Minimize2(), "Collapse to drawer", p.Text2) {
			a.setFull(false)
			return
		}
		if a.iconButton(c.Key("close"), lucide.X(), "Close", p.Text2) {
			a.closeDetail()
		}
	})
}

func (a *App) objectTabStrip(c *ui.Context, p *palette, d *detailState) {
	ids := a.objectTabs(d)
	tabs := make([]webTab, len(ids))
	sel := max(0, slices.Index(ids, d.tab))
	for i, id := range ids {
		tabs[i] = webTab{label: a.objectTabLabel(d, id), mark: cond(isVeleroDetail(d.item), a.veleroTabMark(d, id), a.cnpgTabMark(d, id))}
	}
	strip := func() {
		if a.webTabs(c, tabs, &sel) {
			a.setTab(ids[sel])
		}
	}
	if a.veleroTabActions(c, p, d, strip) {
		return
	}
	ui.ScrollHorizontal(c.Key("object-tabs")).Shrink(0).Background(p.Surface).PaddingX(12).Children(strip)
}

func (a *App) objectTabLabel(d *detailState, id string) string {
	if l, ok := cnpgTabLabels[id]; ok && isCNPGCluster(d.item) {
		return l
	}
	if l, ok := veleroTabLabels[id]; ok {
		return l
	}
	switch id {
	case tabOverview:
		return "Overview"
	case tabSpec:
		return "Spec & status"
	case tabConfig:
		return "Config"
	case tabTopology:
		return "Topology"
	case tabHistory:
		if d.history != nil && d.history.loaded {
			return countLabel("Timeline", true, len(d.history.tv.ring))
		}
		return "Timeline"
	case tabAppDeploys:
		return "Deploys"
	case tabPoolWorkers:
		return "Workers"
	case tabCRDSchema:
		return "Schema"
	case tabKagentSessions:
		return "Sessions"
	case tabKagentRevisions:
		return "Revisions"
	case tabLogs:
		return "Logs"
	case tabMetrics:
		return "Metrics"
	case tabReach:
		return "Reachability"
	case tabCost:
		return "Cost"
	case tabPorts:
		return "Ports"
	case tabAccess:
		return "Access"
	}
	return "YAML"
}

// objectTopology is the graph of what the object belongs to and leads to.
func (a *App) objectTopology(c *ui.Context, p *palette, d *detailState) {
	tv := d.graph
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		switch {
		case tv == nil || !tv.loaded:
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				feedback.Spin(c, feedback.SpinProps{}, nil)
				ui.Text(c, "Loading topology…").FontSize(14).TextColor(p.Text3)
			})
			return
		case tv.err != nil && len(tv.data.Nodes) == 0:
			a.centeredNote(c, p, lucide.CircleAlert(), "Could not read the topology", tv.err.Error())
			return
		case len(tv.data.Nodes) == 0:
			a.centeredNote(c, p, lucide.Waypoints(), "No topology", "Radar's graph has nothing that this object belongs to or leads to.")
			return
		}
		a.topoCanvas(c, tv, p)
		if len(tv.data.Warnings) > 0 {
			ui.Column(c.Key("banners")).Absolute().Left(0).Right(0).Top(12).AlignItems(ui.Center).Children(func() {
				a.topoWarnings(c, tv, p, tv.data.Warnings)
			})
		}
		ui.Column(c.Key("controls")).Absolute().Left(16).Bottom(16).Radius(6).Clip().Background(p.Surface).Border(1, p.Border).Children(func() {
			for _, b := range []struct {
				label string
				icon  *ui.SVG
				act   func()
			}{
				{"Zoom in", lucide.Plus(), func() { tv.cam = tv.cam.zoomAt(1.2, tv.paneW/2, tv.paneH/2) }},
				{"Zoom out", lucide.Minus(), func() { tv.cam = tv.cam.zoomAt(1/1.2, tv.paneW/2, tv.paneH/2) }},
				{"Fit view", lucide.Maximize(), func() { tv.fit = true }},
			} {
				if a.iconButton(c.Key(b.label), b.icon, b.label, p.Text2) {
					b.act()
				}
			}
		})
		a.topoPromoteDialog(c, tv, p)
	})
}

func (a *App) centeredNote(c *ui.Context, p *palette, icon *ui.SVG, title, text string) {
	ui.Column(c).Grow(1).Center().Gap(6).Padding(24).Children(func() {
		ui.Icon(c, icon).FontSize(32).TextColor(p.Text3)
		ui.Text(c, title).FontSize(16).FontWeight(500).TextColor(p.Text)
		ui.Text(c, text).FontSize(13).TextColor(p.Text2).Wrap().TextAlign(ui.Center).MaxWidth(560).Selectable()
	})
}

// objectTimeline is what happened to the object: the lanes over the list.
func (a *App) objectTimeline(c *ui.Context, p *palette, d *detailState) {
	h := d.history
	if h == nil || !h.loaded {
		if h != nil && h.err != nil {
			a.centeredNote(c, p, lucide.CircleAlert(), "Could not read the history", h.err.Error())
			return
		}
		ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
			feedback.Spin(c, feedback.SpinProps{}, nil)
			ui.Text(c, "Loading timeline...").FontSize(14).TextColor(p.Text3)
		})
		return
	}
	tv := h.tv
	tv.deriveRows()
	if tv.selected != "" && c.Shortcut(0, ui.KeyEscape) {
		tv.closeEvent()
	}
	notes := historyNotes(h.page)
	boundary, why := "", ""
	if h.before == 0 {
		boundary, why = historyBoundary(h.page, c.Now())
	}
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Row(c.Key("scope")).Shrink(0).Padding(8, 16).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			scope := "Changes to this " + d.item.Kind + "."
			if podWorkloads[d.item.Kind] || d.item.Kind == "CronJob" {
				scope = "This " + d.item.Kind + ", its recorded children and attached resources."
			}
			ui.Text(c, scope).FontSize(12).TextColor(p.Text3).Grow(1).MinWidth(0)
			a.appTimelineDeploysLink(c, p, d)
			if h.before > 0 {
				ui.Text(c, "Older history exists.").FontSize(12).TextColor(p.Text3)
				if a.settingsButton(c.Key("older"), cond(h.paging, "Loading…", "Load older"), setSecondary, h.paging) {
					a.loadHistory(true)
				}
			}
		})
		if h.err != nil {
			timelineNote(c.Key("stale"), p, "The last read of this history failed: "+h.err.Error(), nil)
		}
		for i, n := range notes {
			timelineNote(c.Key(fmt.Sprint("note", i)), p, n, nil)
		}
		if boundary != "" {
			ui.Text(c, boundary).FontSize(12).TextColor(p.Text3).Padding(6, 16).Tooltip(why).Shrink(0)
		}
		if len(tv.ring) == 0 {
			a.centeredNote(c, p, lucide.ChartGantt(), "No recorded activity", "Changes to this object appear here as Radar records them.")
			return
		}
		ui.Column(c.Key("lanes")).Grow(2).Basis(0).MinHeight(0).Children(func() { a.timelineLanes(c, tv, p) })
		ui.Column(c.Key("list")).Grow(3).Basis(0).MinHeight(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() { a.timelineList(c, tv, p) })
		a.timelineDetail(c.Key("detail"), tv, p)
	})
}

// objectScroll is the body of a tab made of cards.
func (a *App) objectScroll(c *ui.Context, body func()) {
	ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(16).Gap(16).Children(body)
	})
}

// specTab is what the drawer shows of a workload whose page opens on a
// summary instead.
func (a *App) specTab(c *ui.Context, tk *theme.Tokens, d *detailState) {
	if isVeleroDetail(d.item) {
		a.veleroSpecTab(c, d)
		return
	}
	if isSandboxObject(d.item) {
		a.sandboxSpecTab(c, d)
		return
	}
	if isSubPool(d.item) {
		a.subPoolSpecTab(c, a.pal(), d)
		return
	}
	if isKagentObject(d.item) {
		a.kaObjSpecTab(c, a.pal(), d)
		return
	}
	a.objectScroll(c, func() {
		a.rolloutBar(c, d)
		for i, s := range sectionsFor(d.item, d.read.Resource, time.Now()) {
			a.overviewSection(c.Key(i), d, s)
		}
		if v, _ := viewOf(d.item, d.read.Resource); v.live != nil {
			v.live(a, c.Key("live"), a.pal(), d)
		}
		a.vulnDetailSection(c, d)
	})
}

// configTab is how a Pod's containers are set up.
func (a *App) configTab(c *ui.Context, tk *theme.Tokens, p *palette, d *detailState) {
	obj := d.read.Resource
	a.objectScroll(c, func() {
		for _, field := range []string{"initContainers", "containers", "ephemeralContainers"} {
			for _, ct := range list(obj, "spec", field) {
				title := str(ct, "name")
				switch field {
				case "initContainers":
					title += cond(str(ct, "restartPolicy") == "Always", " · sidecar", " · init")
				case "ephemeralContainers":
					title += " · ephemeral"
				}
				appPanel(c.Key(field+"/"+str(ct, "name")), p, title, func() {
					for i, s := range containerSections(ct) {
						a.overviewSection(c.Key(i), d, s)
					}
					a.imageFSLink(c, p, obj, ct)
				})
			}
		}
		for i, s := range podConfigSections(obj) {
			appPanel(c.Key("pod"+fmt.Sprint(i)), p, "", func() { a.overviewSection(c, d, s) })
		}
	})
}

// containerSections read one container's spec.
func containerSections(ct map[string]any) []Section {
	words := func(path ...string) string {
		l, _ := stringList(dig(ct, path...))
		return strings.Join(l, " ")
	}
	facts := Section{Title: "Container", Fields: nonEmpty(
		Field{Label: "Image", Value: str(ct, "image")},
		Field{Label: "Pull policy", Value: str(ct, "imagePullPolicy")},
		Field{Label: "Command", Value: words("command")},
		Field{Label: "Args", Value: words("args")},
		Field{Label: "Working dir", Value: str(ct, "workingDir")},
	)}
	for _, pr := range []struct{ label, key string }{{"Liveness", "livenessProbe"}, {"Readiness", "readinessProbe"}, {"Startup", "startupProbe"}} {
		if m, ok := ct[pr.key].(map[string]any); ok {
			facts.Fields = append(facts.Fields, Field{Label: pr.label + " probe", Value: probeText(m)})
		}
	}
	out := []Section{facts}
	res := &Grid{Columns: []string{"Resource", "Request", "Limit"}}
	var names []string
	for _, side := range []string{"requests", "limits"} {
		for k := range strMap(ct, "resources", side) {
			if !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
	}
	slices.Sort(names)
	for _, n := range names {
		res.Rows = append(res.Rows, []string{n, cmp.Or(strMap(ct, "resources", "requests")[n], "—"), cmp.Or(strMap(ct, "resources", "limits")[n], "—")})
	}
	out = append(out, Section{Title: "Resources", Grid: res})
	ports := &Grid{Columns: []string{"Port", "Name", "Protocol"}}
	for _, x := range list(ct, "ports") {
		ports.Rows = append(ports.Rows, []string{val(x, "containerPort"), cmp.Or(str(x, "name"), "—"), cmp.Or(str(x, "protocol"), "TCP")})
	}
	out = append(out, Section{Title: "Ports", Grid: ports})
	env := &Grid{Columns: []string{"Variable", "Value"}}
	for _, x := range list(ct, "env") {
		if x["valueFrom"] == nil && str(x, "value") != "" {
			copyCell(env, len(env.Rows), 1)
		}
		env.Rows = append(env.Rows, []string{str(x, "name"), configEnvValue(x)})
	}
	for _, x := range list(ct, "envFrom") {
		for _, k := range []struct{ key, kind string }{{"configMapRef", "ConfigMap"}, {"secretRef", "Secret"}} {
			if n := str(x, k.key, "name"); n != "" {
				env.Rows = append(env.Rows, []string{str(x, "prefix") + "*", "every key of " + k.kind + " " + n})
			}
		}
	}
	out = append(out, Section{Title: "Environment", Grid: env})
	mounts := &Grid{Columns: []string{"Mount path", "Volume", "Access"}}
	for _, x := range list(ct, "volumeMounts") {
		vol := str(x, "name")
		if sub := str(x, "subPath"); sub != "" {
			vol += " / " + sub
		}
		ro, _ := x["readOnly"].(bool)
		mounts.Rows = append(mounts.Rows, []string{str(x, "mountPath"), vol, cond(ro, "read-only", "read-write")})
	}
	return append(out, Section{Title: "Volume mounts", Grid: mounts}, Section{Title: "Security context", Fields: flatFields(ct["securityContext"])})
}

// configEnvValue is where a variable comes from. A value is shown as written, and
// what a Secret holds is never read here.
func configEnvValue(x map[string]any) string {
	from := func(path ...string) string { return str(x, append([]string{"valueFrom"}, path...)...) }
	switch {
	case from("secretKeyRef", "name") != "":
		return "Secret " + from("secretKeyRef", "name") + " · " + from("secretKeyRef", "key")
	case from("configMapKeyRef", "name") != "":
		return "ConfigMap " + from("configMapKeyRef", "name") + " · " + from("configMapKeyRef", "key")
	case from("fieldRef", "fieldPath") != "":
		return "field " + from("fieldRef", "fieldPath")
	case from("resourceFieldRef", "resource") != "":
		return "resource " + from("resourceFieldRef", "resource")
	}
	return str(x, "value")
}

func probeText(m map[string]any) string {
	what := "gRPC :" + val(m, "grpc", "port")
	switch {
	case m["httpGet"] != nil:
		what = strings.ToLower(cmp.Or(str(m, "httpGet", "scheme"), "HTTP")) + "-get :" + val(m, "httpGet", "port") + str(m, "httpGet", "path")
	case m["tcpSocket"] != nil:
		what = "tcp-socket :" + val(m, "tcpSocket", "port")
	case m["exec"] != nil:
		l, _ := stringList(dig(m, "exec", "command"))
		what = "exec " + strings.Join(l, " ")
	}
	for _, t := range []struct{ key, word, def string }{{"initialDelaySeconds", "delay", "0"}, {"timeoutSeconds", "timeout", "1"}, {"periodSeconds", "every", "10"}} {
		what += " · " + t.word + " " + cmp.Or(val(m, t.key), t.def) + "s"
	}
	return what + " · " + cmp.Or(val(m, "failureThreshold"), "3") + " failures"
}

// flatFields lists the leaves of a small object by their dotted path.
func flatFields(v any) []Field {
	var out []Field
	var walk func(path string, v any)
	walk = func(path string, v any) {
		m, ok := v.(map[string]any)
		if !ok {
			if l, ok := stringList(v); ok {
				v = strings.Join(l, ", ")
			}
			out = append(out, Field{Label: path, Value: diffValue(v)})
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			walk(strings.TrimPrefix(path+"."+k, "."), m[k])
		}
	}
	if m, ok := v.(map[string]any); ok && len(m) > 0 {
		walk("", m)
	}
	return out
}

func podConfigSections(obj map[string]any) []Section {
	vols := &Grid{Columns: []string{"Volume", "Type", "Source"}}
	for _, v := range list(obj, "spec", "volumes") {
		for k, src := range v {
			if k == "name" {
				continue
			}
			m, _ := src.(map[string]any)
			name := cmp.Or(str(m, "name"), str(m, "secretName"), str(m, "claimName"), str(m, "path"), str(m, "driver"), str(m, "medium"), "—")
			vols.Rows = append(vols.Rows, []string{str(v, "name"), k, name})
		}
	}
	sched := Section{Title: "Scheduling", Fields: nonEmpty(
		Field{Label: "Node", Value: str(obj, "spec", "nodeName")},
		Field{Label: "Priority class", Value: str(obj, "spec", "priorityClassName")},
		Field{Label: "Runtime class", Value: str(obj, "spec", "runtimeClassName")},
		Field{Label: "Scheduler", Value: str(obj, "spec", "schedulerName")},
		Field{Label: "Node selector", Value: strings.Join(pairs(strMap(obj, "spec", "nodeSelector")), ", ")},
	)}
	tol := &Grid{Columns: []string{"Toleration", "Value", "Effect", "For"}}
	for _, t := range list(obj, "spec", "tolerations") {
		secs := val(t, "tolerationSeconds")
		tol.Rows = append(tol.Rows, []string{cmp.Or(str(t, "key"), "any") + " " + cmp.Or(str(t, "operator"), "Equal"), cmp.Or(str(t, "value"), "—"), cmp.Or(str(t, "effect"), "any"), cond(secs == "", "always", secs+"s")})
	}
	sched.Grid = tol
	sec := Section{Title: "Identity and security", Fields: append(nonEmpty(
		Field{Label: "Service account", Value: cmp.Or(str(obj, "spec", "serviceAccountName"), "default")},
		Field{Label: "Restart policy", Value: str(obj, "spec", "restartPolicy")},
		Field{Label: "DNS policy", Value: str(obj, "spec", "dnsPolicy")},
		Field{Label: "Host network", Value: cond(dig(obj, "spec", "hostNetwork") == true, "yes", "")},
	), flatFields(dig(obj, "spec", "securityContext"))...)}
	return []Section{{Title: "Volumes", Grid: vols}, sched, sec}
}

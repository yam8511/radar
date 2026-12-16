package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/traffic"
)

// leaveTrafficFlows closes the records' tab once another page shows: they are
// of what the Traffic page selected.
func (a *App) leaveTrafficFlows() {
	if a.page == pageTraffic || a.traffic == nil {
		return
	}
	a.traffic.flowsShown = false
	if t := a.dock.flows(); t != nil {
		a.closeDockTab(t.id)
	}
}

type flowColumn struct {
	id, label string
	width     float32 // 0 takes a share of the rest
	share     float32
	end, sort bool
}

func flowColumns(l7 bool) []flowColumn {
	cols := []flowColumn{
		{id: "time", label: "Time", width: 96, sort: true},
		{id: "source", label: "Source", share: 1, sort: true},
		{id: "destination", label: "Destination", share: 1, sort: true},
		{id: "request", label: "Request", share: 2},
	}
	// Only HTTP and DNS have these; without any, every cell would be a dash.
	if l7 {
		cols = append(cols, flowColumn{id: "status", label: "Status", width: 70, end: true, sort: true},
			flowColumn{id: "latency", label: "Latency", width: 80, end: true, sort: true})
	}
	return append(cols, flowColumn{id: "verdict", label: "Verdict", width: 88, end: true})
}

func (a *App) flowCell(c *ui.Context, col flowColumn, body func()) {
	cell := ui.Row(c.Key(col.id)).Gap(6).AlignItems(ui.Center).MinWidth(0)
	if col.width > 0 {
		cell.Width(col.width).Shrink(0)
	} else {
		cell.Grow(col.share).Basis(0)
	}
	if col.end {
		cell.Justify(ui.End)
	}
	cell.Children(body)
}

// trafficFlowTab is the web UI's TrafficFlowList, in the dock.
func (a *App) trafficFlowTab(c *ui.Context) {
	v := a.traffic
	p := a.pal()
	flows := v.listedFlows()
	if v.loading && !v.loaded {
		ui.Row(c).Fill().Center().Gap(8).Children(func() {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			ui.Text(c, "Loading flows for the selection…").FontSize(14).TextColor(p.Text3)
		})
		return
	}
	l7 := slices.ContainsFunc(flows, func(f traffic.Flow) bool { return f.L7Protocol != "" })
	cols := flowColumns(l7)
	v.sortFlows(flows)
	ui.Column(c).Fill().Children(func() {
		if v.selected != "" {
			ui.Row(c.Key("selection")).Shrink(0).Padding(4, 12).Gap(6).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Text(c, "Selected: "+v.selected).FontSize(11).TextColor(p.AccentText).SingleLine()
				if a.dockButton(c.Key("clear"), lucide.X(), "Clear selection", 12) {
					v.selected = ""
				}
			})
		}
		ui.Row(c.Key("heads")).Shrink(0).Gap(12).Padding(5, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			for _, col := range cols {
				a.flowCell(c, col, func() { a.flowHead(c, p, col) })
			}
		})
		if len(flows) == 0 {
			text := "No flow records for this selection"
			if strings.TrimSpace(v.flowQuery) != "" {
				text = "No flows match the search"
			}
			ui.Row(c).Grow(1).Center().Gap(8).Children(func() {
				ui.Icon(c, lucide.List()).FontSize(16).TextColor(p.Text3)
				ui.Text(c, text).FontSize(14).TextColor(p.Text3)
			})
		} else {
			v.list.KeepOffset = true
			ui.List(c.Key("flows"), &v.list, len(flows), func(i int) { a.flowRow(c, p, cols, flows[i]) }).
				Grow(1).Basis(0).MinHeight(0).Label("Traffic flows")
		}
		ui.Row(c.Key("count")).Shrink(0).Padding(6, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			text := plural(len(flows), "flow", "flows")
			if strings.TrimSpace(v.flowQuery) != "" {
				text += fmt.Sprintf(" (filtered from %d)", len(v.data.Flows))
			}
			ui.Text(c, text).FontSize(10).TextColor(p.Text3)
		})
	})
}

func (a *App) flowHead(c *ui.Context, p *palette, col flowColumn) {
	v := a.traffic
	label := func(fg ui.Color) {
		ui.Text(c, strings.ToUpper(col.label)).FontSize(10).FontWeight(500).LetterSpacing(0.5).TextColor(fg).SingleLine()
	}
	if !col.sort {
		label(p.Text3)
		return
	}
	b := ui.ButtonBase(c).Label("Sort by " + strings.ToLower(col.label)).Row().Gap(2).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	fg := cond(b.Hovered(), p.Text, p.Text3)
	b.Children(func() {
		label(fg)
		if v.sortBy == col.id {
			ui.Icon(c, cond(v.sortDesc, lucide.ChevronDown(), lucide.ChevronUp())).FontSize(12).TextColor(fg)
		}
	})
	if b.Clicked() {
		if v.sortBy == col.id {
			v.sortDesc = !v.sortDesc
		} else {
			v.sortBy, v.sortDesc = col.id, col.id == "time"
		}
	}
}

func (v *trafficView) sortFlows(flows []traffic.Flow) {
	slices.SortStableFunc(flows, func(a, b traffic.Flow) int {
		n := 0
		switch v.sortBy {
		case "source":
			n = cmp.Compare(v.flowName(a.Source), v.flowName(b.Source))
		case "destination":
			n = cmp.Compare(v.flowName(a.Destination), v.flowName(b.Destination))
		case "status":
			n = cmp.Compare(a.HTTPStatus, b.HTTPStatus)
		case "latency":
			n = cmp.Compare(a.LatencyNs, b.LatencyNs)
		default:
			n = a.LastSeen.Compare(b.LastSeen)
		}
		if v.sortDesc {
			return -n
		}
		return n
	})
}

func (v *trafficView) flowName(e traffic.Endpoint) string {
	return flowEndpointName(e, v.groupByWorkload)
}

func flowID(f traffic.Flow) string {
	return fmt.Sprint(f.LastSeen.UnixNano(), f.Source.Name, f.Source.IP, f.Destination.Name, f.Destination.IP, f.Port, f.L7Type, f.HTTPMethod, f.HTTPPath, f.DNSQuery, f.Verdict)
}

var dnsCodes = map[uint32]string{0: "NOERROR", 1: "FORMERR", 2: "SERVFAIL", 3: "NXDOMAIN", 5: "REFUSED"}

func (a *App) flowRow(c *ui.Context, p *palette, cols []flowColumn, f traffic.Flow) {
	v := a.traffic
	id := flowID(f)
	open := v.openFlow == id
	src, dst := v.flowName(f.Source), v.flowName(f.Destination)
	small := func(text string, fg ui.Color) ui.Element {
		return ui.Text(c, text).FontSize(12).TextColor(fg).SingleLine()
	}
	ui.Column(c).FillWidth().Children(func() {
		b := ui.ButtonBase(c.Key("row")).Label("Flow from "+src+" to "+dst).Row().Gap(12).Padding(6, 12).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5)).Cursor(ui.CursorPointer).Expanded(open)
		switch {
		case b.Hovered():
			b.Background(p.Hover)
		case open:
			b.Background(p.Elevated)
		case f.Verdict == "dropped" || f.HTTPStatus >= 500:
			b.Background(p.Error.Alpha(0.05))
		}
		b.Children(func() {
			for _, col := range cols {
				a.flowCell(c, col, func() {
					switch col.id {
					case "time":
						small(f.LastSeen.Local().Format("15:04:05"), p.Text3)
					case "source":
						small(src, p.Text).Tooltip(qualified(f.Source.Namespace, src))
					case "destination":
						if f.DirectionUnknown {
							small(dst, p.Text).Tooltip("Direction unknown: this source could not determine which end opened the conversation")
							small("(direction unknown)", p.Text3)
						} else {
							small(dst, p.Text).Tooltip(qualified(f.Destination.Namespace, dst))
						}
					case "request":
						a.flowRequestCell(c, p, f)
					case "status":
						switch {
						case f.L7Protocol == "HTTP" && f.HTTPStatus > 0:
							tone := p.Text2
							switch f.HTTPStatus / 100 {
							case 5:
								tone = p.Error
							case 4:
								tone = p.Warning
							case 2:
								tone = p.Success
							}
							small(fmt.Sprint(f.HTTPStatus), tone).FontWeight(500)
						case f.L7Protocol == "DNS":
							small(orDefault(dnsCodes[f.DNSRCode], fmt.Sprint(f.DNSRCode)), p.Text3)
						default:
							small("—", p.Text3)
						}
					case "latency":
						small(flowLatency(f), p.Text2)
					case "verdict":
						tone, known := map[string]Tone{"forwarded": ToneHealthy, "dropped": ToneUnhealthy, "error": ToneDegraded}[f.Verdict]
						if known {
							webBadge(c, titleCase(f.Verdict), tone)
						} else {
							small(orDefault(f.Verdict, "—"), p.Text3)
						}
					}
				})
			}
		})
		if b.Clicked() {
			v.openFlow = cond(open, "", id)
		}
		if open {
			a.flowDetails(c, p, id, f)
		}
	})
}

func qualified(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "/" + name
}

func flowLatency(f traffic.Flow) string {
	if f.LatencyNs == 0 {
		return "—"
	}
	return formatLatency(float64(f.LatencyNs) / 1e6)
}

func flowPort(f traffic.Flow) string {
	switch {
	case f.PortSource == traffic.PortSourceServiceMultiple:
		return "multiple (from Service)"
	case f.Port <= 0:
		return ""
	case f.PortSource == traffic.PortSourceService:
		return fmt.Sprintf("%d (from Service)", f.Port)
	}
	return fmt.Sprint(f.Port)
}

func (a *App) flowRequestCell(c *ui.Context, p *palette, f traffic.Flow) {
	tag := func(text string, fg ui.Color) {
		ui.Text(c, text).FontSize(10).FontWeight(500).TextColor(fg).Padding(1, 6).Radius(4).Background(fg.Alpha(0.12)).SingleLine().Shrink(0)
	}
	rest := func(text string) {
		ui.Text(c, text).FontSize(12).TextColor(p.Text2).SingleLine().Tooltip(text)
	}
	switch f.L7Protocol {
	case "HTTP":
		tag(f.HTTPMethod, p.Info)
		rest(f.HTTPPath)
		if f.L7Type == "REQUEST" {
			ui.Text(c, "no response").FontSize(10).TextColor(p.Warning).SingleLine().Shrink(0)
		}
	case "DNS":
		tag("DNS", p.Text2)
		rest(f.DNSQuery)
	default:
		text := strings.ToUpper(f.Protocol)
		if port := flowPort(f); port != "" {
			text += ":" + port
		}
		ui.Text(c, text).FontSize(12).TextColor(p.Text3).SingleLine()
	}
}

func (a *App) flowDetails(c *ui.Context, p *palette, id string, f traffic.Flow) {
	type fact struct{ label, value, note string }
	end := func(label string, e traffic.Endpoint, service string) fact {
		name, note := flowEndpoint(e)
		if note != "" {
			note = "(" + note + ")"
		}
		if service != "" {
			note = strings.TrimSpace(note + " via " + service)
		}
		return fact{label, name, note}
	}
	protocol := orDefault(f.L7Protocol, f.Protocol)
	if f.L7Protocol != "" && !strings.EqualFold(f.L7Protocol, f.Protocol) {
		protocol = f.L7Protocol + " / " + f.Protocol
	}
	facts := []fact{end("Source", f.Source, f.SourceService), end("Destination", f.Destination, f.DestService),
		{"Protocol", protocol, cond(f.HTTPProtocol != "", "("+f.HTTPProtocol+")", "")}}
	add := func(label, value string) {
		if value != "" {
			facts = append(facts, fact{label, value, ""})
		}
	}
	add("Port", flowPort(f))
	add("Direction", titleCase(f.TrafficDirection))
	add("L7 Type", f.L7Type)
	add("Data", formatBytes(float64(f.BytesSent))+" sent, "+formatBytes(float64(f.BytesRecv))+" recv")
	if f.LatencyNs > 0 {
		add("Latency", flowLatency(f))
	}
	if f.L7Protocol == "DNS" {
		add("Resolved IPs", strings.Join(f.DNSIPs, ", "))
		add("Query Type", strings.Join(f.DNSQTypes, ", "))
		if f.DNSTTL > 0 {
			add("TTL", fmt.Sprintf("%ds", f.DNSTTL))
		}
	}
	ui.Column(c.Key("details")).Padding(8, 12).Gap(6).Background(p.Elevated).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		for i := 0; i < len(facts); i += 2 {
			ui.Row(c.Key(i)).Gap(24).Children(func() {
				for j := i; j < i+2; j++ {
					ui.Row(c.Key(j)).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
						if j >= len(facts) {
							return
						}
						ui.Text(c, facts[j].label+":").FontSize(12).TextColor(p.Text3).Shrink(0)
						ui.Text(c, facts[j].value).FontSize(12).TextColor(p.Text).SingleLine().Selectable()
						if facts[j].note != "" {
							ui.Text(c, facts[j].note).FontSize(12).TextColor(p.Text3).SingleLine()
						}
					})
				}
			})
		}
		if len(f.HTTPHeaders) > 0 {
			ui.Text(c, "Headers:").FontSize(12).TextColor(p.Text3)
			for i, hd := range f.HTTPHeaders {
				ui.Text(c.Key(hd+fmt.Sprint(i)), hd).Font(fontMono).FontSize(10).TextColor(p.Text2).Selectable()
			}
		}
		if f.DropReasonDesc != "" {
			ui.Row(c.Key("drop")).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Dropped: "+dropReason(f.DropReasonDesc)).FontSize(12).TextColor(p.Error)
				ui.Text(c, "· "+f.DropReasonDesc).Font(fontMono).FontSize(10).TextColor(p.Text3)
			})
		}
		if f.Verdict == "dropped" {
			a.flowPolicies(c, p, id, f)
		}
	})
}

// flowPolicies sets what the plugin recorded at the drop, the ground truth,
// above what the policies say now.
func (a *App) flowPolicies(c *ui.Context, p *palette, id string, f traffic.Flow) {
	small := func(text string, fg ui.Color) ui.Element {
		return ui.Text(c, text).FontSize(11).TextColor(fg).Wrap().MinWidth(0)
	}
	line := func(key string, tone Tone, text, rest string) {
		dot := map[Tone]ui.Color{ToneHealthy: p.Success, ToneUnhealthy: p.Error}[tone]
		if dot == (ui.Color{}) {
			dot = p.Text3
		}
		ui.Row(c.Key(key)).Gap(6).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).MarginTop(5).Shrink(0).Background(dot)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				small(text, p.Text).FontWeight(500)
				if rest != "" {
					small(rest, p.Text3)
				}
			})
		})
	}
	if !policyDrop(f) {
		if f.DropReasonDesc != "" {
			small("Radar checks NetworkPolicies only for drops the plugin reports as policy drops; this one was reported as "+f.DropReasonDesc, p.Text3)
		} else {
			small("The plugin did not report why this flow was dropped, so Radar can't tell whether a policy was involved", p.Text3)
		}
		return
	}
	attributed := false
	if pv := f.PolicyVerdict; pv != nil {
		const reported = "Reported by the network plugin when the packet was dropped"
		switch {
		case len(pv.DeniedBy) > 0:
			attributed = true
			line("by", ToneUnhealthy, "Blocked by "+policyRefLabels(pv.DeniedBy), reported)
		case pv.Withheld > 0:
			attributed = true
			line("by", ToneUnhealthy, "Blocked by "+cond(pv.Withheld == 1, "a policy", fmt.Sprintf("%d policies", pv.Withheld))+" you don't have permission to read", reported)
		}
		if len(pv.AllowedBy) > 0 {
			small("The plugin also recorded "+policyRefLabels(pv.AllowedBy)+" allowing this flow at another layer or at the other end. That is not the reason for the drop.", p.Text3)
		}
	}
	dir := policyDirection(f)
	end := cond(dir == "egress", f.Source, f.Destination)
	if dir != "" && (end.Kind != "Pod" || end.Namespace == "" || end.Name == "") {
		if !attributed {
			_, note := flowEndpoint(end)
			if end.Kind != "Pod" && end.Kind != "" {
				small("NetworkPolicies apply to pods, and the "+cond(dir == "egress", "source", "destination")+" here is "+orDefault(note, "not a pod"), p.Text3)
			} else {
				small("Not enough is known about this flow to check policies", p.Text3)
			}
		}
		return
	}
	q := a.checkFlowPolicy(id, f)
	switch {
	case q.err != nil:
		small("Couldn't check current NetworkPolicies: "+q.err.Error(), p.Text3)
		return
	case q.data == nil:
		small("Checking current NetworkPolicies…", p.Text3)
		return
	}
	text, tone, note := currentPolicy(*q.data, f)
	rest := []string{"Against policies as they are now, checked " + q.at.Format("15:04:05") + ", flow seen " + f.LastSeen.Local().Format("15:04:05") + "."}
	for _, s := range []string{note, q.data.Reason} {
		if s != "" {
			rest = append(rest, s)
		}
	}
	if strings.Contains(q.data.Evaluated.Peer, "(") {
		rest = append(rest, "Peer: "+q.data.Evaluated.Peer+".")
	}
	line("now", tone, text, strings.Join(rest, " "))
	rows := q.data.Selecting
	if len(rows) == 0 {
		return
	}
	ui.Column(c.Key("policies")).PaddingLeft(12).Gap(4).Children(func() {
		small(fmt.Sprintf("%d %s to %s/%s", len(rows), cond(len(rows) == 1, "policy applies", "policies apply"), end.Namespace, end.Name), p.Text2).FontWeight(500)
		if len(rows) > 1 && slices.ContainsFunc(rows, func(r struct{ Name, Kind, Effect, Reason string }) bool { return r.Effect == "does_not_admit" }) {
			small("NetworkPolicies combine their allow rules: a policy with no matching rule doesn't override another policy's allow.", p.Text3)
		}
		for i, r := range rows {
			tone, effect := ToneNeutral, r.Effect
			switch r.Effect {
			case "admits":
				tone, effect = ToneHealthy, "allows this traffic"
			case "does_not_admit":
				effect = "no matching allow rule"
			case "undecidable":
				effect = "can't evaluate"
			}
			line(fmt.Sprint(i), tone, r.Name+" ("+r.Kind+") — "+effect, r.Reason)
		}
	})
}

func flowEndpointName(e traffic.Endpoint, byWorkload bool) string {
	if byWorkload && e.Workload != "" {
		return e.Workload
	}
	return e.Name
}

// listedFlows is the sample of records, through the sidebar's filters, the
// selection and the search box.
func (v *trafficView) listedFlows() []traffic.Flow {
	q := strings.ToLower(strings.TrimSpace(v.flowQuery))
	var out []traffic.Flow
	for _, f := range v.data.Flows {
		src := traffic.Endpoint{Name: v.flowName(f.Source), Namespace: f.Source.Namespace}
		dst := traffic.Endpoint{Name: v.flowName(f.Destination), Namespace: f.Destination.Namespace}
		switch {
		case v.hideSystem && (isSystemEndpoint(f.Source) || isSystemEndpoint(f.Destination)):
			continue
		case alwaysFiltered(f.Source.Name) || alwaysFiltered(f.Destination.Name):
			continue
		case v.hideExternal && (isExternalKind(f.Source.Kind) || isExternalKind(f.Destination.Kind)):
			continue
		case v.focus == "" && (f.Source.Namespace != "" && v.hiddenNS[f.Source.Namespace] || f.Destination.Namespace != "" && v.hiddenNS[f.Destination.Namespace]):
			continue
		case len(v.verdicts) > 0 && !v.verdicts[f.Verdict]:
			continue
		}
		if v.selected != "" {
			s, d := endpointID(src), endpointID(dst)
			if v.selected != s && v.selected != d && v.selected != s+"->"+d {
				continue
			}
		} else if v.focus != "" && endpointID(src) != v.focus && endpointID(dst) != v.focus {
			continue
		}
		hay := strings.Join([]string{src.Name, dst.Name, f.DestService, f.HTTPMethod, f.HTTPPath, f.DNSQuery, f.L7Protocol, f.Protocol, flowPort(f), f.Verdict}, " ")
		if q != "" && !strings.Contains(strings.ToLower(hay), q) {
			continue
		}
		out = append(out, f)
	}
	return answeredOnce(out)
}

package nativeui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/skyhook-io/radar/pkg/issuesapi"
	"github.com/skyhook-io/radar/pkg/k8score"
)

type barScheme int

const (
	barUsage barScheme = iota // green, then yellow, then red
	barCount                  // blue, yellow when nearly full
	barQuiet                  // measured against a request, which usage may pass
)

// usageBar is usage against what it may reach, as the CPU and Memory columns
// draw it.
type usageBar struct {
	used, total string
	pct         float64
	marker      float64 // the request, as a share of the total; 0 for none
	scheme      barScheme
}

func milliText(nano int64) string { return fmt.Sprintf("%dm", int64(math.Round(float64(nano)/1e6))) }

func memText(b int64) string {
	if gib := float64(b) / (1 << 30); gib >= 1 {
		return fmt.Sprintf("%.1fGi", gib)
	}
	return fmt.Sprintf("%dMi", int64(math.Round(float64(b)/(1<<20))))
}

// amounts are one container's, or a whole pod's, figures for one resource.
type amounts struct {
	name                  string
	usage, request, limit int64
}

func (a amounts) share() float64 {
	switch {
	case a.limit > 0:
		return float64(a.usage) / float64(a.limit) * 100
	case a.request > 0:
		return float64(a.usage) / float64(a.request) * 100
	}
	return -1
}

func podAmounts(m k8score.TopPodMetrics, first string, memory bool) []amounts {
	if len(m.Containers) == 0 {
		if memory {
			return []amounts{{first, m.Memory, m.MemoryRequest, m.MemoryLimit}}
		}
		return []amounts{{first, m.CPU, m.CPURequest, m.CPULimit}}
	}
	var out []amounts
	for _, c := range m.Containers {
		if memory {
			out = append(out, amounts{c.Name, c.Memory, c.MemoryRequest, c.MemoryLimit})
		} else {
			out = append(out, amounts{c.Name, c.CPU, c.CPURequest, c.CPULimit})
		}
	}
	return out
}

// podUsageCell shows a pod's usage against the limit of the whole pod when it
// has one, else against what it requests. With a container that has no limit
// the pod has none, and the cell says so.
func podUsageCell(list []amounts, budget amounts, word string, node string, nodeUsed, nodeTotal int64, format func(int64) string) listCell {
	var used, limits, requests int64
	limited := 0
	for _, c := range list {
		used += c.usage
		requests += c.request
		if c.limit > 0 {
			limited++
			limits += c.limit
		}
	}
	if budget.request > 0 {
		requests = budget.request
	}
	all := limited == len(list) && len(list) > 0
	ceiling := budget.limit
	if all && (ceiling == 0 || limits < ceiling) {
		ceiling = limits
	}
	cell := listCell{text: "-", ink: inkDim, num: float64(used), byNum: true}
	if used == 0 {
		return cell
	}
	cell.ink = inkPlain
	switch {
	case ceiling > 0:
		cell.bar = &usageBar{used: format(used), total: format(ceiling), pct: float64(used) / float64(ceiling) * 100,
			marker: float64(requests) / float64(ceiling) * 100}
	case limited > 0:
		cell.text, cell.sub, cell.mono = format(used), fmt.Sprintf("%d unbounded", len(list)-limited), true
	case requests > 0:
		cell.bar = &usageBar{used: format(used), total: format(requests), pct: float64(used) / float64(requests) * 100, scheme: barQuiet}
	default:
		cell.text, cell.sub, cell.mono = format(used), "no limit", true
	}
	cell.tip = usageTip(list, budget, used, word, node, nodeUsed, nodeTotal, format)
	return cell
}

const usageTipContainers = 3

func sharePct(p float64) string {
	if p > 0 && p < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", p)
}

func usageTip(list []amounts, budget amounts, used int64, word, node string, nodeUsed, nodeTotal int64, format func(int64) string) string {
	rows := slices.Clone(list)
	slices.SortStableFunc(rows, func(a, b amounts) int {
		return cmp.Or(cmp.Compare(b.share(), a.share()), strings.Compare(a.name, b.name))
	})
	line := func(a amounts) string {
		switch {
		case a.limit > 0:
			s := fmt.Sprintf("%s · %.0f%% · %s limit", format(a.usage), a.share(), format(a.limit))
			if a.request > 0 {
				s += " · req " + format(a.request)
			}
			return s
		case a.request > 0:
			return fmt.Sprintf("%s · %.0f%% · %s request", format(a.usage), a.share(), format(a.request))
		case budget.limit > 0:
			return format(a.usage) + " · pod limit"
		}
		return format(a.usage) + " · no limit"
	}
	out := []string{word + " by container"}
	for _, a := range rows[:min(len(rows), usageTipContainers)] {
		out = append(out, a.name+": "+line(a))
	}
	if n := len(rows) - usageTipContainers; n > 0 {
		out = append(out, fmt.Sprintf("+%d more → open pod", n))
	}
	if budget.limit > 0 {
		budget.usage = used
		out = append(out, "Pod (shared): "+line(budget))
	}
	if node != "" && nodeTotal > 0 {
		out = append(out, fmt.Sprintf("Node %s: %s used · this pod %s", node,
			sharePct(float64(nodeUsed)/float64(nodeTotal)*100), sharePct(float64(used)/float64(nodeTotal)*100)))
	}
	return strings.Join(out, "\n")
}

func nodeUsageCell(used, total int64, format func(int64) string) listCell {
	cell := listCell{text: "-", ink: inkDim, num: float64(used), byNum: true}
	if used == 0 {
		return cell
	}
	pct := 0.0
	if total > 0 {
		pct = float64(used) / float64(total) * 100
	}
	cell.bar = &usageBar{used: format(used), total: format(total), pct: pct}
	return cell
}

// listExtras is what the list joins to its objects from other reads. Each is
// nil until it arrived.
type listExtras struct {
	pods         map[string]k8score.TopPodMetrics // namespace/name
	nodes        map[string]k8score.TopNodeMetrics
	certs        map[string]certExpiry // namespace/name
	certsFailed  bool
	cronIssues   map[string]issuesapi.Issue // namespace/name
	cronUnproven bool                       // issues could not be read in full
}

type certExpiry struct {
	DaysLeft int  `json:"daysLeft"`
	Expired  bool `json:"expired"`
}

func certCell(e certExpiry) listCell {
	text := fmt.Sprintf("%dd", e.DaysLeft)
	if e.Expired {
		text = "Expired"
		if e.DaysLeft < 0 {
			text = fmt.Sprintf("Expired %dd ago", -e.DaysLeft)
		}
	}
	ink := inkGood
	switch {
	case e.Expired || e.DaysLeft < 7:
		ink = inkBad
	case e.DaysLeft < 30:
		ink = inkWarn
	}
	return inked(text, ink).sortNum(float64(e.DaysLeft))
}

// join writes into the rows what the other reads say about them.
func (x *listExtras) join(item KindItem, rows []Row) {
	dash := listCell{text: "-", ink: inkDim, byNum: true}
	switch listKey(item) {
	case "/pods":
		for _, r := range rows {
			m, ok := x.pods[r.Namespace+"/"+r.Name]
			if !ok {
				r.cells["cpu"], r.cells["memory"] = dash, dash
				continue
			}
			nd := x.nodes[r.cells["node"].filter]
			cpu, mem := amounts{}, amounts{}
			if r.podBudget[0] {
				cpu.request = m.CPURequest
			}
			if r.podBudget[1] {
				cpu.limit = m.CPULimit
			}
			if r.podBudget[2] {
				mem.request = m.MemoryRequest
			}
			if r.podBudget[3] {
				mem.limit = m.MemoryLimit
			}
			first := r.Name
			for _, s := range r.squares {
				if !s.init {
					first = s.name
					break
				}
			}
			r.cells["cpu"] = podUsageCell(podAmounts(m, first, false), cpu, "CPU", nd.Name, nd.CPU, nd.CPUAllocatable, milliText)
			r.cells["memory"] = podUsageCell(podAmounts(m, first, true), mem, "Memory", nd.Name, nd.Memory, nd.MemoryAllocatable, memText)
		}
	case "/nodes":
		for _, r := range rows {
			m, ok := x.nodes[r.Name]
			if !ok {
				r.cells["cpu"], r.cells["memory"], r.cells["pods"] = dash, dash, dash
				continue
			}
			r.cells["cpu"] = nodeUsageCell(m.CPU, m.CPUAllocatable, milliText)
			r.cells["memory"] = nodeUsageCell(m.Memory, m.MemoryAllocatable, memText)
			n := numCell(int64(m.PodCount))
			if r.podCapacity > 0 {
				n.bar = &usageBar{used: n.text, total: fmt.Sprint(r.podCapacity), pct: float64(m.PodCount) / float64(r.podCapacity) * 100, scheme: barCount}
			}
			r.cells["pods"] = n
		}
	case "/secrets":
		for _, r := range rows {
			l := plainCell("")
			if e, ok := x.certs[r.Namespace+"/"+r.Name]; ok {
				l = certCell(e)
			} else if x.certsFailed && r.cells["type"].text == "TLS" {
				l = inked("!", inkWarn).tipped("Failed to load certificate expiry")
			}
			r.cells["expires"] = l
		}
	case "batch/cronjobs":
		for _, r := range rows {
			if is, ok := x.cronIssues[r.Namespace+"/"+r.Name]; ok {
				r.cells[colStatus] = badgeCell(issueTitle(is), cond(is.Severity == issuesapi.SeverityCritical, ToneUnhealthy, ToneDegraded)).tipped(firstNonEmpty(is.Message, is.Cause))
			} else if x.cronUnproven {
				r.cells[colStatus] = badgeCell("Unknown", ToneNeutral).tipped("Radar could not read every issue, so it can't tell whether this CronJob has one.")
			}
		}
	}
}

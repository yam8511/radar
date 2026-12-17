package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

// What a Pooler's Deployment and its PgBouncers say
// (packages/k8s-ui/src/components/cnpg/pooler.ts).

// pgScreenPoolerReadiness reads a Pooler's readiness off its Deployment: the
// Pooler's status only counts scheduled Pods. A nil fact was not read.
func pgScreenPoolerReadiness(d *cnpgsvc.CNPGPoolerDeploymentFact) fact {
	if d == nil {
		return fact{Text: "Unknown", Unknown: true, Detail: "Readiness is on the Pooler’s Deployment, which was not read"}
	}
	switch d.State {
	case "missing":
		return fact{Text: "No Deployment", Tone: ToneUnhealthy, Detail: "Deployment " + d.Name + " does not exist"}
	case "unreadable":
		return fact{Text: "Unknown", Unknown: true, Detail: "No access to Deployment " + d.Name}
	case "foreign":
		return fact{Text: "Unknown", Unknown: true, Detail: "Deployment " + d.Name + " is not controlled by this Pooler"}
	}
	var want, ready int32
	if d.Replicas != nil {
		want = *d.Replicas
	}
	if d.ReadyReplicas != nil {
		ready = *d.ReadyReplicas
	}
	f := fact{Text: fmt.Sprintf("%d/%d ready", ready, want), Detail: "from Deployment " + d.Name, Tone: ToneHealthy}
	switch {
	case want == 0:
		f.Text, f.Tone = "Scaled to zero", ToneNeutral
	case ready == 0:
		f.Tone = ToneUnhealthy
	case ready < want:
		f.Tone = ToneDegraded
	}
	return f
}

type pgScreenPoolerCover struct {
	reporting  []cnpgsvc.CNPGPoolerPodRuntime
	complete   bool
	limitation string
	empty      string
}

func pgScreenPoolerCoverage(pods []cnpgsvc.CNPGPoolerPodRuntime) pgScreenPoolerCover {
	out := pgScreenPoolerCover{complete: len(pods) > 0}
	var gaps []string
	for _, p := range pods {
		if p.State == "ok" || p.State == "partial" {
			out.reporting = append(out.reporting, p)
		}
		if p.State == "ok" {
			continue
		}
		out.complete = false
		partial := p.State == "partial"
		gap := p.Pod + ": " + cond(partial, "partial", "not read")
		reason := strings.Join(slices.DeleteFunc([]string{p.Reason, p.Error}, func(s string) bool { return s == "" }), " · ")
		switch {
		case reason != "":
			gap += " (" + reason + ")"
		case !partial:
			gap += " (" + p.State + ")"
		}
		gaps = append(gaps, gap)
	}
	out.limitation = strings.Join(gaps, "; ")
	if len(pods) == 0 {
		out.limitation = "No PgBouncer Pods answered"
	}
	out.empty = cond(out.complete, "Idle: no client pools open", "No pools seen in what was read")
	return out
}

func (k pgScreenPoolerCover) pools() []cnpgsvc.CNPGPoolerPool {
	var out []cnpgsvc.CNPGPoolerPool
	for _, p := range k.reporting {
		if p.CNPGPoolerPodFacts != nil {
			out = append(out, p.Pools...)
		}
	}
	return out
}

type pgScreenPoolerMetric struct {
	label   string
	max     bool
	waiting bool
	of      func(cnpgsvc.CNPGPoolerPool) *float64
}

var (
	pgScreenPoolerWaiting = pgScreenPoolerMetric{label: "Waiting clients", waiting: true, of: func(p cnpgsvc.CNPGPoolerPool) *float64 { return p.ClWaiting }}
	pgScreenPoolerBusy    = pgScreenPoolerMetric{label: "Active servers", of: func(p cnpgsvc.CNPGPoolerPool) *float64 { return p.SvActive }}
	pgScreenPoolerMaxWait = pgScreenPoolerMetric{label: "Max wait", max: true, of: func(p cnpgsvc.CNPGPoolerPool) *float64 { return p.MaxwaitSeconds }}
)

// pgScreenPoolerPressure is one number over every pool read: a floor where a Pod or
// a pool did not report it, and unknown rather than a floor of zero.
func pgScreenPoolerPressure(k pgScreenPoolerCover, m pgScreenPoolerMetric) fact {
	pools := k.pools()
	value, n := 0.0, 0
	for _, p := range pools {
		v := m.of(p)
		if v == nil {
			continue
		}
		n++
		if m.max {
			value = max(value, *v)
		} else {
			value += *v
		}
	}
	complete := k.complete && n == len(pools)
	source := orDefault(k.limitation, m.label+" not reported for every pool")
	if !complete && value == 0 || len(pools) > 0 && n == 0 {
		return fact{Text: "Unknown", Unknown: true, Source: source}
	}
	text := fmt.Sprintf("%g", value)
	if m.max {
		text = fmt.Sprintf("%.1f s", value)
	}
	f := fact{Text: text}
	if !complete {
		f.Text, f.Source, f.Unknown = "≥"+text, source, true
	}
	if m.waiting && value > 0 {
		f.Tone, f.Unknown = ToneDegraded, false
	}
	return f
}

var (
	pgScreenSchedulerPrefix  = regexp.MustCompile(`(?i)^(?:Pod cannot be scheduled:\s*)?(?:Unschedulable:\s*)?(?:0/\d+ nodes are available:\s*)?`)
	pgScreenSchedulerClaims  = regexp.MustCompile(`(?i)no new claims to deallocate,?`)
	pgScreenSchedulerTotal   = regexp.MustCompile(`0/(\d+) nodes (?:are )?available`)
	pgScreenSchedulerUnbound = regexp.MustCompile(`(?i)^(?:pod has )?unbound (?:immediate )?PersistentVolumeClaims?(?:\s*\(0/\d+ nodes available\))?$`)
	pgScreenSchedulerCauses  = []struct {
		re        *regexp.Regexp
		many, one string
	}{
		{pgScreenSchedulerClause(`(?:Too many pods|(?:node\(s\) )?insufficient pods)`), "have reached their Pod limit", "has reached their Pod limit"},
		{pgScreenSchedulerClause(`(?:node\(s\) )?Insufficient cpu`), "do not have enough CPU", "does not have enough CPU"},
		{pgScreenSchedulerClause(`(?:node\(s\) )?Insufficient memory`), "do not have enough memory", "does not have enough memory"},
		{pgScreenSchedulerClause(`node\(s\) (?:didn.t match Pod.s node affinity/selector|node affinity/selector mismatch)`),
			"do not match the Pod’s node affinity or selector", "does not match the Pod’s node affinity or selector"},
		{pgScreenSchedulerClause(`node\(s\) (?:had )?untolerated taint(?:\(s\))?(?: \{[^}]*\}| [^\s]+)?`),
			"have taints the Pod does not tolerate", "has taints the Pod does not tolerate"},
		{pgScreenSchedulerClause(`node\(s\) (?:(?:had )?volume node[- ]affinity conflict|didn.t match PersistentVolume.s node affinity)`),
			"do not match the volume’s node affinity", "does not match the volume’s node affinity"},
	}
)

func pgScreenSchedulerClause(what string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^(\d+) ` + what + `(?: \(0/\d+ nodes available\))?$`)
}

// pgScreenSchedulerCause says in plain words why the scheduler placed a Pod nowhere.
func pgScreenSchedulerCause(message string) string {
	m, _, _ := strings.Cut(message, ". preemption:")
	m, _, _ = strings.Cut(m, " preemption:")
	m = pgScreenSchedulerPrefix.ReplaceAllString(strings.TrimSpace(m), "")
	m = strings.TrimSpace(pgScreenSchedulerClaims.ReplaceAllString(m, ""))
	m = strings.TrimSpace(strings.TrimSuffix(m, "."))
	total := ""
	if t := pgScreenSchedulerTotal.FindStringSubmatch(message); t != nil {
		total = t[1]
	}
	var out []string
	for _, clause := range pgScreenSchedulerClauses(m) {
		if clause = strings.TrimSpace(clause); clause == "" {
			continue
		}
		if pgScreenSchedulerUnbound.MatchString(clause) {
			clause = "a required volume claim is not bound"
		}
		for _, k := range pgScreenSchedulerCauses {
			t := k.re.FindStringSubmatch(clause)
			if t == nil {
				continue
			}
			switch n := t[1]; {
			case n == "1":
				clause = "1 node " + k.one
			case n == total && n == "2":
				clause = "both nodes " + k.many
			case n == total:
				clause = "all nodes " + k.many
			default:
				clause = n + " nodes " + k.many
			}
			break
		}
		out = append(out, clause)
	}
	return strings.Join(out, "; ")
}

// pgScreenSchedulerClauses splits on commas and semicolons, except where the next
// bracket ahead closes: taints and node labels hold commas of their own.
func pgScreenSchedulerClauses(m string) []string {
	var parts []string
	end, inside := len(m), false
	for i := len(m) - 1; i >= 0; i-- {
		switch m[i] {
		case ']', '}':
			inside = true
		case '[', '{':
			inside = false
		case ',', ';':
			if !inside {
				parts = append(parts, m[i+1:end])
				end = i
			}
		}
	}
	parts = append(parts, m[:end])
	slices.Reverse(parts)
	return parts
}

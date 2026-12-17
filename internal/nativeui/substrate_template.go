package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// Agent Substrate's templates: the list and one template's page
// (web/src/components/substrate/SubstrateTemplates.tsx).

type subTplCoverage struct {
	Templates *substrateapi.Coverage    `json:"templates"`
	Actors    *substrateapi.Coverage    `json:"actors"`
	Workers   *substrateapi.Coverage    `json:"workers"`
	Pools     *integration.KindCoverage `json:"pools"`
}

type subTplList struct {
	APITier   substrateapi.APITier    `json:"apiTier"`
	Coverage  subTplCoverage          `json:"coverage"`
	Templates []substrate.TemplateRow `json:"templates"`
}

type subTplDetail struct {
	APITier         substrateapi.APITier       `json:"apiTier"`
	Coverage        subTplCoverage             `json:"coverage"`
	Template        substrate.TemplateRow      `json:"template"`
	Spec            *substrateapi.TemplateSpec `json:"spec"`
	SpecUnavailable string                     `json:"specUnavailable"`
}

// actorsPartial is whether the rows' actor counts are lower bounds.
func (c subTplCoverage) actorsPartial() bool {
	return subCoverageInPart(c.Actors) || subCoverageInPart(c.Workers)
}

func subTplRef(t substrate.TemplateRow) substrate.Ref {
	return substrate.Ref{Atespace: t.Atespace, Name: t.Name}
}

// subTplNoPool is whether every pool was read and none fits the template.
func subTplNoPool(t substrate.TemplateRow) bool {
	return t.MatchingPoolsComplete && t.MatchingPools != nil && len(t.MatchingPools) == 0
}

func subTplRank(t substrate.TemplateRow) int {
	switch {
	case subTplNoPool(t):
		return 0
	case t.Golden.State == substrate.GoldenFailed:
		return 1
	case t.AttentionCount != nil && *t.AttentionCount > 0:
		return 2
	}
	return 3
}

func subTplNeeds(t substrate.TemplateRow) bool { return subTplRank(t) < 3 }

func subTplReady(t substrate.TemplateRow) bool {
	return t.Golden.State == substrate.GoldenReady && !subTplNeeds(t)
}

type subTplShown struct {
	rows []substrate.TemplateRow
	// counts are the segments' figures: All, Needs attention, Ready.
	counts []string
}

// subTplShow is the list under its filters, worst first.
func subTplShow(l *subTplList, atespace, query, segment string) subTplShown {
	query = strings.ToLower(strings.TrimSpace(query))
	var scoped []substrate.TemplateRow
	needs, ready := 0, 0
	poolsPartial := l.Coverage.Pools != nil && coverageIncomplete(l.Coverage.Pools.State)
	for _, t := range l.Templates {
		poolsPartial = poolsPartial || !t.MatchingPoolsComplete
		if atespace != "" && t.Atespace != atespace || !strings.Contains(strings.ToLower(subTemplateFilter(subTplRef(t))), query) {
			continue
		}
		scoped = append(scoped, t)
		needs += cond(subTplNeeds(t), 1, 0)
		ready += cond(subTplReady(t), 1, 0)
	}
	partial := subCoverageInPart(l.Coverage.Templates)
	// What was not read could move a template from Ready to Needs attention.
	verdictsPartial := l.Coverage.actorsPartial() || poolsPartial
	out := subTplShown{counts: []string{subWorkerCount(len(scoped), partial), subWorkerCount(needs, partial || verdictsPartial), ""}}
	if !verdictsPartial {
		out.counts[2] = subWorkerCount(ready, partial)
	}
	for _, t := range scoped {
		if segment == "" || segment == "attention" && subTplNeeds(t) || segment == "ready" && subTplReady(t) {
			out.rows = append(out.rows, t)
		}
	}
	count := func(t substrate.TemplateRow) int {
		if t.AttentionCount == nil {
			return 0
		}
		return *t.AttentionCount
	}
	slices.SortStableFunc(out.rows, func(a, b substrate.TemplateRow) int {
		return cmp.Or(subTplRank(a)-subTplRank(b), count(b)-count(a), strings.Compare(subTemplateFilter(subTplRef(a)), subTemplateFilter(subTplRef(b))))
	})
	return out
}

func subTplEmpty(l *subTplList) string {
	switch {
	case len(l.Templates) > 0:
		return "No templates match these filters."
	case subCoverageInPart(l.Coverage.Templates):
		return "No templates: " + subCoverageReason(l.Coverage.Templates, "templates") + "."
	}
	return "No templates."
}

// subTplAttention is how many of its actors need attention, and how exact that
// is: 0 over a partial read proves nothing.
func subTplAttention(t substrate.TemplateRow, partial bool) (n int, known bool) {
	if t.AttentionCount == nil || partial && *t.AttentionCount == 0 {
		return 0, false
	}
	return *t.AttentionCount, true
}

func subTplPools(t substrate.TemplateRow) (text, tip string, known bool) {
	if t.MatchingPools == nil {
		return "Unknown", "Radar could not read enough of the pools to determine matches.", false
	}
	names := make([]string, len(t.MatchingPools))
	for i, p := range t.MatchingPools {
		names[i] = p.Key()
	}
	return cond(t.MatchingPoolsComplete, "", "≥") + plural(len(names), "pool", "pools"), orDefault(strings.Join(names, ", "), "No pool labels match"), true
}

func subTplResources(t substrate.TemplateRow) string {
	cpu, mem := "CPU unreported", "memory unreported"
	if t.CPUMillicores != 0 {
		cpu = subCPU(t.CPUMillicores) + " CPU"
	}
	if t.MemoryBytes != 0 {
		mem = subBytes(t.MemoryBytes)
	}
	return cpu + " · " + mem
}

func subTplAgentText(k *substrate.KagentAttribution) string {
	if k == nil {
		return ""
	}
	if k.Kind == substrate.KagentAgentSession && k.Agent != nil {
		return "kagent Agent " + k.Agent.Key()
	}
	return cond(subKagentTemplate(k) != "", "kagent sandbox", "")
}

func subTplAgent(t substrate.TemplateRow) *substrate.AgentRef {
	if t.Kagent != nil && t.Kagent.Kind == substrate.KagentAgentSession {
		return t.Kagent.Agent
	}
	return nil
}

// subTplGolden is the golden snapshot's badge. named says what it is about, for
// a header where it stands alone and first names the term.
func subTplGolden(t substrate.TemplateRow, named bool) subReading {
	r := subGoldenReading(t.Golden, t.Kagent)
	if subTplNoPool(t) {
		r.Level = sandboxAlert
	}
	if named {
		if !strings.HasPrefix(r.Label, "Can’t") {
			r.Label = "Golden snapshot " + strings.ToLower(r.Label)
		}
		term := subTerms["golden"]
		r.Meaning = "Golden snapshot: " + strings.ToLower(term[:1]) + term[1:] + " " + r.Meaning
	}
	return r
}

// ---- The page's problem

type subTplProblem struct {
	id, title, detail, next string
	level                   health.Level
	// more is the rest of the reading, folded away.
	more    string
	command string
	others  []substrate.Attention
}

// subTplCrashes is the crashed actors' group of this template, nil when none
// crashed.
func subTplCrashes(rows []substrate.Attention, ref substrate.Ref) *substrate.Tally {
	for i, r := range rows {
		if r.Rule != substrate.RuleCrashedActors {
			continue
		}
		for j, g := range r.Groups {
			if g.Subject != nil && g.Subject.Kind == substrate.SubjectActorTemplate && g.Subject.Atespace == ref.Atespace && g.Subject.Name == ref.Name {
				return &rows[i].Groups[j]
			}
		}
	}
	return nil
}

// subTplCrashStep is what to do about the crashed actors. rebuild is whether
// that is also what rebuilds the failed snapshot.
func subTplCrashStep(t substrate.TemplateRow, crashes *substrate.Tally) (step string, rebuild bool) {
	if crashes == nil {
		return "", false
	}
	if t.Golden.State == substrate.GoldenFailed && t.Golden.Cause == substrate.CauseMemoryLimit && crashes.Cause == substrate.CauseMemoryLimit && !crashes.Kagent {
		return subMemoryRebuildStep(crashes.Count), true
	}
	return crashes.NextStep, false
}

// subTplProblemOf is what the page leads with: the template's own finding, or
// what its row alone shows while the workspace was not read.
func subTplProblemOf(t substrate.TemplateRow, rows []substrate.Attention) *subTplProblem {
	var own []substrate.Attention
	for _, r := range rows {
		if r.Subject.Kind == substrate.SubjectActorTemplate && r.Subject.Atespace == t.Atespace && r.Subject.Name == t.Name {
			own = append(own, r)
		}
	}
	noPool, failed := subTplNoPool(t), t.Golden.State == substrate.GoldenFailed
	goldenStep := ""
	if agent := subTplAgent(t); agent != nil {
		goldenStep = subKagentGoldenStep(*agent, t.Golden.Cause == substrate.CauseMemoryLimit)
	}
	evidence := ""
	if t.Golden.Error != "" {
		evidence = subWithoutCode(t.Golden.Error)
	}
	if len(own) > 0 {
		f := own[0]
		lead, rest := subSplitReading(f.Reading)
		x := &subTplProblem{id: f.ID, title: "No worker pool matches", detail: lead, next: f.NextStep, level: subSeverityLevel(f.Severity),
			more: orDefault(rest, evidence), command: f.Command, others: own[1:]}
		if f.Rule == substrate.RuleGoldenFailed {
			x.title = "Startup snapshot failed"
			step, rebuild := subTplCrashStep(t, subTplCrashes(rows, subTplRef(t)))
			x.next = orDefault(goldenStep, cond(rebuild, step, f.NextStep))
		}
		return x
	}
	switch {
	case noPool:
		return &subTplProblem{id: "template", title: "No worker pool matches", level: sandboxAlert, detail: "No pool’s labels match this template’s worker selector.", more: evidence}
	case failed:
		return &subTplProblem{id: "template", title: "Startup snapshot failed", level: health.LevelDegraded, next: goldenStep, more: evidence,
			detail: "New actors without a seed tag start from a cold boot. Substrate does not retry a failed build."}
	}
	return nil
}

// subTplCrashSummary is the closed fold of the crash recovery steps.
func subTplCrashSummary(t substrate.TemplateRow, crashes *substrate.Tally) string {
	switch {
	case crashes.Cause != substrate.CauseMemoryLimit:
		return "Review the crash causes"
	case t.MemoryBytes != 0:
		return "Killed over the " + subBytes(t.MemoryBytes) + " memory limit per actor"
	}
	return "Killed over their memory limit"
}

// subTplTier is a failed read as the connection state that caused it.
func subTplTier(err error) substrateapi.APITier {
	return substrateapi.APITier{State: "failed", Code: errorCode(err), Reason: err.Error()}
}

// subTplFailure is a template's page without a template.
func subTplFailure(ref substrate.Ref, err error) (title, detail string) {
	switch code := errorCode(err); code {
	case "notFound":
		return "Substrate has no template " + ref.Name, fmt.Sprintf("There is no template %s in atespace %s. It may have been deleted since this link was made.", ref.Name, ref.Atespace)
	case "denied":
		return "Substrate denied reading " + ref.Name, err.Error()
	case "":
		return ref.Name + " couldn’t be read", err.Error()
	default:
		t := subTierReading(subTplTier(err))
		return t.Title, strings.TrimSpace(t.Detail + " " + t.NextStep)
	}
}

func subTplVolumes(vs []substrateapi.VolumeSpec) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = v.Name + " (" + cond(v.Kind == "unknown", "unknown type", v.Kind) + cond(v.Image != "", " "+v.Image, "") + ")"
	}
	return strings.Join(parts, ", ")
}

func subTplSelector(sel map[string]string) string { return strings.Join(pairs(sel), ", ") }

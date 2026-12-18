package nativeui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/audit"
	"github.com/skyhook-io/radar/pkg/hpadiag"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// objectFacts is what Radar says about an object beyond the object itself.
type objectFacts struct {
	issues *issuesView
	audit  []audit.Finding
	// auditOpen is whether the audit findings are unfolded.
	auditOpen bool

	policy    *policyResult
	policyErr error

	pods       []podInfo
	podsErr    error
	podsLoaded bool
	allPods    bool

	serving map[string]map[string]any // the Services and routes in front of it, by refKey
	scalers map[string]*hpadiag.Diagnosis
	busy    bool
	again   bool
}

// podInfo is one Pod of a workload, as GET /workloads/…/pods names it.
type podInfo struct {
	Name                  string   `json:"name"`
	Containers            []string `json:"containers"`
	Ready                 bool     `json:"ready"`
	Phase                 string   `json:"phase"`
	HealthLevel           string   `json:"healthLevel"`
	Reason                string   `json:"reason"`
	RestartCount          int      `json:"restartCount"`
	LastTerminationReason string   `json:"lastTerminationReason"`
	CreatedAt             string   `json:"createdAt"`
	NodeName              string   `json:"nodeName"`
}

type policyResult struct {
	Evaluated        bool     `json:"evaluated"`
	Status           string   `json:"status"`
	ReasonCode       string   `json:"reasonCode"`
	DeniedGroups     []string `json:"deniedGroups"`
	LiveUpdates      bool     `json:"liveUpdates"`
	WithheldByFamily int      `json:"withheldByFamily"`
	Counts           struct {
		Pass  int `json:"pass"`
		Fail  int `json:"fail"`
		Warn  int `json:"warn"`
		Error int `json:"error"`
		Skip  int `json:"skip"`
	} `json:"counts"`
	Findings []struct {
		Policy  string `json:"policy"`
		Rule    string `json:"rule"`
		Result  string `json:"result"`
		Message string `json:"message"`
	} `json:"findings"`
}

// partial is whether findings are missing from the answer.
func (p *policyResult) partial() bool { return p.WithheldByFamily > 0 || len(p.DeniedGroups) > 0 }

func (p *policyResult) checked() int {
	return p.Counts.Pass + p.Counts.Fail + p.Counts.Warn + p.Counts.Error + p.Counts.Skip
}

var (
	podWorkloads = map[string]bool{"Deployment": true, "StatefulSet": true, "DaemonSet": true, "ReplicaSet": true, "Job": true}
	policyKinds  = map[string]bool{"Pod": true, "Deployment": true, "StatefulSet": true, "DaemonSet": true, "ReplicaSet": true, "Job": true, "CronJob": true}
)

func statusCode(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

func groupQuery(group string) url.Values {
	if group == "" {
		return nil
	}
	return url.Values{"group": {group}}
}

// loadFacts reads what Radar says about the open object. One read at a time:
// a change that comes meanwhile asks for one more.
func (a *App) loadFacts(d *detailState) {
	if d.facts == nil {
		d.facts = &objectFacts{issues: newIssuesView(), serving: map[string]map[string]any{}}
	}
	f := d.facts
	if f.busy {
		f.again = true
		return
	}
	f.busy = true
	item, ns, name := d.item, d.namespace, d.name
	workload := !item.CRD && podWorkloads[item.Kind]
	var serving []Ref
	if summaryKind(item) {
		serving = slices.Concat(d.relation("services"), d.entryPoints(), d.relation("scalers"))
	}
	go func() {
		ctx := context.Background()
		read := func(what, path string, q url.Values, out any) error {
			err := a.client.do(ctx, http.MethodGet, path, q, out)
			if err != nil && statusCode(err) != http.StatusForbidden {
				log.Printf("[nativeui] Failed to read the %s of %s %s/%s: %v", what, item.Kind, ns, name, err)
			}
			return err
		}
		var issues []issuesapi.Issue
		issuesErr := read("issues", objectPath("/issues/resource", item.Kind, ns, name), groupQuery(item.Group), &issues)
		var checks []audit.Finding
		auditErr := read("audit findings", objectPath("/audit/resource", item.Kind, ns, name), groupQuery(item.Group), &checks)
		var policy *policyResult
		var policyErr error
		if !item.CRD && policyKinds[item.Kind] {
			p := policyResult{}
			if policyErr = read("policy results", objectPath("/policy/resource", item.Kind, ns, name), nil, &p); policyErr == nil {
				policy = &p
			}
		}
		var pods struct {
			Pods []podInfo `json:"pods"`
		}
		var podsErr error
		if workload {
			podsErr = read("Pods", objectPath("/workloads", item.Resource, ns, name)+"/pods", url.Values{"limit": {"200"}}, &pods)
			slices.SortStableFunc(pods.Pods, func(a, b podInfo) int {
				return cmp.Or(b.rank()-a.rank(), b.RestartCount-a.RestartCount, strings.Compare(a.Name, b.Name))
			})
		}
		objects, scalers := map[string]map[string]any{}, map[string]*hpadiag.Diagnosis{}
		for _, r := range serving {
			if k, ok := a.catalog.ForRef(r.Kind, r.Group); ok && r.State == "" {
				if o, err := a.client.GetResource(ctx, k.Resource, k.groupParam(), r.Namespace, r.Name); err == nil {
					objects[refKey(r)], scalers[refKey(r)] = o.Resource, o.HPADiagnosis
				}
			}
		}
		a.post(func() {
			f.busy = false
			if a.detail != d {
				return
			}
			if issuesErr == nil {
				sortIssues(issues)
				f.issues.data.Issues, f.issues.loaded = issues, true
			}
			if auditErr == nil {
				f.audit = checks
			}
			f.policy, f.policyErr = policy, policyErr
			if workload {
				f.podsErr, f.podsLoaded = podsErr, true
				if podsErr == nil {
					f.pods = pods.Pods
				}
			}
			f.serving, f.scalers = objects, scalers
			if f.again {
				f.again = false
				a.loadFacts(d)
			}
		})
	}()
}

func refKey(r Ref) string { return r.Group + "/" + r.Kind + "/" + r.Namespace + "/" + r.Name }

func sortIssues(issues []issuesapi.Issue) {
	slices.SortStableFunc(issues, func(a, b issuesapi.Issue) int {
		rank := func(s issuesapi.Severity) int { return cond(s == issuesapi.SeverityCritical, 0, 1) }
		return cmp.Or(rank(a.Severity)-rank(b.Severity), b.LastSeen.Compare(a.LastSeen), strings.Compare(a.ID, b.ID))
	})
}

func (p podInfo) rank() int {
	switch p.HealthLevel {
	case "unhealthy":
		return 4
	case "degraded", "alert":
		return 3
	case "healthy", "neutral":
		return cond(p.Ready, 0, 1)
	}
	return 2
}

func (p podInfo) label() string {
	switch p.HealthLevel {
	case "unhealthy":
		return "Unhealthy"
	case "degraded", "alert":
		return "Degraded"
	case "neutral":
		return "Neutral"
	case "unknown":
		return "Unknown"
	}
	return cond(p.Ready, "Ready", "Not ready")
}

func (p podInfo) detail(now time.Time) string {
	state := p.Phase
	if p.Reason != "" {
		state = strings.TrimPrefix(state+" / "+p.Reason, " / ")
	}
	parts := []string{cmp.Or(state, "Unknown"), plural(len(p.Containers), "container", "containers")}
	if p.RestartCount > 0 {
		parts = append(parts, plural(p.RestartCount, "restart", "restarts"))
	}
	if p.LastTerminationReason != "" {
		parts = append(parts, "last "+p.LastTerminationReason)
	}
	if t, err := time.Parse(time.RFC3339, p.CreatedAt); err == nil {
		parts = append(parts, Age(t, now)+" old")
	}
	return strings.Join(parts, " · ")
}

// entryPoints are the routes that bring outside traffic to the object.
func (d *detailState) entryPoints() []Ref {
	var out []Ref
	for _, k := range []string{"ingresses", "gateways", "routes", "routedFrom"} {
		out = mergeRefs(out, d.relation(k))
	}
	return out
}

// relatedLimits say what a group of related findings could not look at.
func relatedLimits(g issuesapi.RelatedFindingsGroup) []string {
	var names []string
	for _, k := range g.Kinds.Names {
		names = append(names, k.Kind+cond(k.Group != "", " ("+k.Group+")", ""))
	}
	kinds := cmp.Or(strings.Join(names, ", "), fmt.Sprintf("%d resource kinds", g.Kinds.Count))
	var out []string
	if g.Unknown > 0 {
		out = append(out, fmt.Sprintf("%s: %d of %d checked resources could not be assessed.", kinds, g.Unknown, g.Checked))
	}
	for _, gap := range g.Gaps {
		s := fmt.Sprintf("%s: incomplete related inventory — %s.%s", kinds, cond(gap.Code == readreason.ListTooLarge, "too many resources to inspect", gapReason(gap.Code)), gapNext(gap))
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if g.Truncated {
		out = append(out, "Additional related findings were omitted.")
	}
	return out
}

func gapNext(g resourceapi.Gap) string {
	action, _ := readreason.ActionFor(g.Code)
	switch action {
	case readreason.ActionRadarConfig:
		return " Check Radar's collection settings and cluster access."
	case readreason.ActionUserAccess:
		return " Ask an administrator for read access."
	case readreason.ActionRetry, readreason.ActionWait:
		return " Retry this read."
	}
	return ""
}

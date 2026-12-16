package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/pkg/traffic"
)

// policyEvaluation is GET /api/network-policies/evaluate: what the policies as
// they are now say about a flow.
type policyEvaluation struct {
	Verdict     string `json:"verdict"` // admitted, denied, undecidable, no-policy
	Reason      string `json:"reason"`
	CoreVerdict string `json:"coreVerdict"`
	Selecting   []struct {
		Name, Kind, Effect, Reason string
	} `json:"selectingPolicies"`
	Evaluated struct {
		Peer string `json:"peer"`
	} `json:"evaluated"`
}

func (c *Client) EvaluatePolicies(ctx context.Context, f traffic.Flow) (policyEvaluation, error) {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("direction", policyDirection(f))
	set("namespace", f.Destination.Namespace)
	set("podName", f.Destination.Name)
	set("destinationKind", f.Destination.Kind)
	set("destinationIP", f.Destination.IP)
	set("sourceNamespace", f.Source.Namespace)
	set("sourcePodName", f.Source.Name)
	set("sourceKind", f.Source.Kind)
	set("sourceIP", f.Source.IP)
	if f.Port > 0 && f.PortSource == "" {
		set("port", fmt.Sprint(f.Port))
	}
	set("protocol", f.Protocol)
	var out policyEvaluation
	err := c.do(ctx, http.MethodGet, "/network-policies/evaluate", q, &out)
	return out, err
}

// flowPolicy is the check of the record shown in full.
type flowPolicy struct {
	flow    string
	data    *policyEvaluation
	err     error
	loading bool
	at      time.Time
}

// policyCheckEvery keeps "as they are now" true while a record stays open.
const policyCheckEvery = 30 * time.Second

func (a *App) checkFlowPolicy(id string, f traffic.Flow) *flowPolicy {
	v := a.traffic
	if v.policy == nil || v.policy.flow != id {
		v.policy = &flowPolicy{flow: id}
	}
	q := v.policy
	if q.loading || !q.at.IsZero() && time.Since(q.at) < policyCheckEvery {
		return q
	}
	q.loading = true
	go func() {
		data, err := a.client.EvaluatePolicies(context.Background(), f)
		a.post(func() {
			q.loading, q.at, q.err = false, time.Now(), err
			if err == nil {
				q.data = &data
			}
		})
	}()
	return q
}

func policyDirection(f traffic.Flow) string {
	if f.TrafficDirection == "ingress" || f.TrafficDirection == "egress" {
		return f.TrafficDirection
	}
	return ""
}

// policyDrop is whether the plugin says a policy dropped the flow. Other drops
// are no question for NetworkPolicies.
func policyDrop(f traffic.Flow) bool {
	if v := f.PolicyVerdict; v != nil && len(v.DeniedBy)+v.Withheld > 0 {
		return true
	}
	code := strings.ToUpper(f.DropReasonDesc)
	return code == "POLICY_DENIED" || code == "POLICY_DENY"
}

var dropReasonText = map[string]string{
	"POLICY_DENIED": "blocked by network policy — no rule allowed it",
	"POLICY_DENY":   "blocked by an explicit deny rule",
	"AUTH_REQUIRED": "mutual authentication required and not established",
	"NO_CONFIGURATION_AVAILABLE_TO_PERFORM_POLICY_DECISION": "policy not yet loaded for this endpoint",
	"STALE_OR_UNROUTABLE_IP":                                "no route to the destination address",
	"UNSUPPORTED_L3_PROTOCOL":                               "unsupported network protocol",
	"INVALID_SOURCE_IP":                                     "the source address is not valid here",
	"NO_TUNNEL_OR_ENCAPSULATION_ENDPOINT":                   "no tunnel endpoint for the destination node",
}

func dropReason(code string) string {
	return orDefault(dropReasonText[code], strings.ToLower(strings.ReplaceAll(code, "_", " ")))
}

// flowEndpoint names a pod, and anything else by the address one can act on.
func flowEndpoint(e traffic.Endpoint) (label, note string) {
	if e.Kind == "Pod" || e.Kind == "Service" {
		return e.Name, e.Namespace
	}
	switch {
	case e.Kind == "External":
		note = "outside the cluster"
	case e.Kind == "Host" && e.Name == "kube-apiserver":
		note = "the API server"
	case e.Kind == "Host":
		note = "a node or the host network"
	case e.IP != "":
		note = "not identified"
	}
	return orDefault(e.IP, e.Name), note
}

func policyRefLabel(r traffic.PolicyRef) string {
	kind, name := r.Kind, r.Name
	if r.Group == "projectcalico.org" && kind == "NetworkPolicy" {
		kind = "Calico NetworkPolicy"
	}
	if r.Namespace != "" {
		name = r.Namespace + "/" + name
	}
	if r.TierDefault {
		name += " (no rule matched; its tier's default deny)"
	}
	return kind + " " + name
}

func policyRefLabels(refs []traffic.PolicyRef) string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = policyRefLabel(r)
	}
	return strings.Join(out, ", ")
}

// currentPolicy puts the check into words: which policies allow this traffic
// now, never that a new connection works.
func currentPolicy(e policyEvaluation, f traffic.Flow) (text string, tone Tone, note string) {
	end, way, kind := f.Destination, "into", "incoming"
	if policyDirection(f) == "egress" {
		end, way, kind = f.Source, "out of", "outgoing"
	}
	ref := end.Namespace + "/" + end.Name
	switch e.Verdict {
	case "admitted":
		return "A current NetworkPolicy allows this traffic " + way + " " + ref, ToneHealthy,
			"Policies may have changed since the drop; this doesn't confirm a new connection will succeed."
	case "denied":
		return "No current NetworkPolicy allows this traffic " + way + " " + ref, ToneUnhealthy, ""
	case "no-policy":
		return "No NetworkPolicy selects " + ref + " for " + kind + " traffic", ToneNeutral, ""
	}
	switch e.CoreVerdict {
	case "admitted":
		return "Kubernetes NetworkPolicies alone would allow this traffic " + way + " " + ref + " — but another policy kind also applies and was not evaluated", ToneNeutral, ""
	case "denied":
		return "No Kubernetes NetworkPolicy allows this traffic " + way + " " + ref + " — but another policy kind also applies and could", ToneNeutral, ""
	case "no-policy":
		return "No Kubernetes NetworkPolicy selects " + ref + " — but another policy kind applies and was not evaluated", ToneNeutral, ""
	}
	return "Radar can't complete the current NetworkPolicy check", ToneNeutral, ""
}

// answeredOnce drops each HTTP request whose response is there too: the
// response carries the status and latency, so it stands for the call.
func answeredOnce(flows []traffic.Flow) []traffic.Flow {
	call := func(f traffic.Flow) string {
		return strings.Join([]string{f.Source.Name, f.Destination.Name, f.HTTPMethod, f.HTTPPath, fmt.Sprint(f.Port)}, "|")
	}
	answered := map[string]bool{}
	for _, f := range flows {
		if f.L7Protocol == "HTTP" && f.L7Type == "RESPONSE" {
			answered[call(f)] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(flows), func(f traffic.Flow) bool {
		return f.L7Protocol == "HTTP" && f.L7Type == "REQUEST" && answered[call(f)]
	})
}

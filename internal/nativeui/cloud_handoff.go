package nativeui

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// The links from the Radar Cloud dialog into the Hub, and the notes a person
// who cannot finish hands to a cluster admin: the web UI's
// cloudConnectHandoff.ts. utm_content names the link that was clicked, and
// after an attempt that did not connect radar_outcome says what happened. The
// user sees both in the address bar, so each is plain words about the flow,
// never an error message or a cluster's name.

const (
	cloudSignupQuery = "?utm_source=radar-oss&utm_medium=app&utm_campaign=cloud-modal"
	selfHostedDocs   = "https://radarhq.io/docs/cloud/self-hosted/"
)

// cloudHandoff is what an attempt that ended without connecting leaves.
type cloudHandoff struct {
	outcome   string
	retryable bool
	target    *cloudAttempted
	// detail is why Radar could not inspect the cluster.
	detail string
}

var outcomeShape = regexp.MustCompile(`^[a-z][a-z_]{0,39}$`)

func handoffForPrepareError(err error) *cloudHandoff {
	outcome := "cluster_inspect_request_error"
	var ae *APIError
	if errors.As(err, &ae) {
		outcome = cond(ae.Status == http.StatusServiceUnavailable, "radar_not_connected_to_cluster", "cluster_inspect_failed")
	}
	return &cloudHandoff{outcome: outcome, retryable: true, detail: err.Error()}
}

const blockedUnsupported = "blocked_unsupported_install"

// handoffForBlocked: trying a refused plan again reproduces it, so the next
// step is Radar Cloud.
func handoffForBlocked(b *cloudBlocked) *cloudHandoff {
	outcome := blockedUnsupported
	switch b.Reason {
	case "gitops":
		outcome = "blocked_gitops_managed_install"
	case "preflight":
		outcome = "blocked_preflight_checks_failed"
	}
	return &cloudHandoff{outcome: outcome, target: b.Attempted}
}

func withOutcome(link string, h *cloudHandoff) string {
	if h == nil || !outcomeShape.MatchString(h.outcome) {
		return link
	}
	return link + "&radar_outcome=" + h.outcome
}

func cloudSignupURL(app, content string, h *cloudHandoff) string {
	return withOutcome(app+"/signup"+cloudSignupQuery+"&utm_content="+content, h)
}

// cloudExit is the way on from a blocked plan.
type cloudExit struct {
	href, label string
	install     bool // the install page for an established target
}

// cloudExitFor links the install page only where Radar established both the
// target and the operation: the Hub's fresh command would reset the values of
// a release that exists. Everywhere else the exit is Radar Cloud itself.
func cloudExitFor(app, content string, h *cloudHandoff, cluster string) cloudExit {
	generic := cloudExit{href: cloudSignupURL(app, content, h), label: "Open Radar Cloud"}
	if h == nil || h.target == nil || h.outcome == blockedUnsupported {
		return generic
	}
	t := h.target
	var params []string
	add := func(k, v string) { params = append(params, k+"="+url.QueryEscape(v)) }
	if cluster != "" {
		add("name", cluster)
	}
	label, method := "Get the install command", "helm"
	switch t.Mode {
	case "adopt":
	case "gitops":
		switch t.Method {
		case "argocd":
			label = "Get the Argo CD values patch"
		case "flux":
			label = "Get the Flux values patch"
		default:
			return generic
		}
		method = t.Method
	default:
		if t.PartialScan {
			return generic
		}
	}
	if t.Mode == "adopt" || t.Mode == "gitops" {
		add("existing", "1")
		add("ns", t.Namespace)
		add("release", t.Release)
	}
	add("method", method)
	href := app + "/install?" + strings.Join(params, "&") + "&" + cloudSignupQuery[1:] + "&utm_content=" + content
	return cloudExit{href: withOutcome(href, h), label: label, install: true}
}

// cloudWhatItIs tells a reader who never heard of Radar what is being asked.
const cloudWhatItIs = "What it is: Radar, the open-source Kubernetes tool, installed in the cluster as a Helm chart. It opens an outbound connection to a hosted control plane (nothing listens inbound); Radar Cloud users reach this Radar only through that connection, with the permissions of the ServiceAccount it runs as. " +
	"If a hosted service is not an option, the same control plane can run in-house as Radar Cloud Self-Managed: " + selfHostedDocs

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cloudAdminNote asks whoever administers the cluster to connect it: the
// request first, the link second, the evidence last.
func cloudAdminNote(b *cloudBlocked, exit cloudExit, cluster string) string {
	a := b.Attempted
	tool := "a GitOps controller"
	if a != nil {
		switch a.Method {
		case "argocd":
			tool = "Argo CD"
		case "flux":
			tool = "Flux"
		}
	}
	var because string
	switch {
	case b.Reason == "gitops":
		because = "the install is managed by " + tool + ", so connecting it is a values change in the repository — Radar Cloud generates the patch"
	case b.Reason == "unsupported":
		because = "Radar reported: " + strings.TrimSuffix(oneLine(b.Message), ".")
	case b.Cause == "permissions":
		because = "the identity in use" + cond(b.Identity != "", " ("+b.Identity+")", "") + " doesn't have the permissions to install it"
	case b.Cause == "verification":
		because = "the Radar version in use can't install this chart version from there"
	default:
		because = "the cluster refused part of the install — a policy, or something already there (details below)"
	}
	ask, link := "Could someone with cluster access connect it from Radar Cloud?", "Open Radar Cloud:"
	if exit.install {
		ask = "Could someone with cluster access connect it?"
		link = "Open Radar Cloud to get the install command (sign in, confirm the cluster name, pick Helm / Argo CD / Flux):"
		if b.Reason == "gitops" {
			link = "Open Radar Cloud to get the values patch for " + tool + " (sign in, confirm the cluster name; it also shows the one command that creates the token Secret):"
		}
	}

	var details []string
	if a != nil {
		target := "release " + a.Release + " in namespace " + a.Namespace
		stage := "the dry run of the install stopped"
		switch a.Stage {
		case "inspect":
			stage = "the check stopped while reading Helm's release records"
		case "prepare":
			stage = "the check stopped while preparing the chart"
		}
		switch {
		case a.Mode == "gitops":
			details = append(details, "The "+target+" is managed by "+tool+".")
		case a.Mode == "adopt":
			details = append(details, "An existing "+target+" was found; "+stage+".")
		case a.PartialScan:
			details = append(details, "Only namespace "+a.Namespace+" could be checked for an existing install; "+stage+".")
		default:
			details = append(details, "No Radar install was found in the cluster; "+stage+".")
		}
	} else if b.Reason == "preflight" {
		details = append(details, "The check for an existing Radar install did not complete.")
	}
	for _, l := range b.Blocking {
		details = append(details, trimRefusal(l))
	}
	if a != nil && a.ReleaseUnread {
		details = append(details, "Please confirm nothing is already installed before a fresh install.")
	}
	if a != nil && a.PartialScan {
		details = append(details, "Please check the rest of the cluster for an existing install first.")
	}
	lines := []string{
		"Request to connect cluster " + firstNonEmpty(cluster, "this cluster") + " to Radar Cloud", "",
		"Connecting it from Radar was blocked: " + because + ". Nothing in the cluster was changed. " + ask, "",
		link, plainCloudLink(exit.href), "", cloudWhatItIs,
	}
	if len(details) > 0 {
		lines = append(lines, "", "Details: "+strings.Join(details, " "))
	}
	return strings.Join(lines, "\n")
}

// plainCloudLink keeps only what the page needs to open in the right place,
// for a link that a person reads and forwards.
func plainCloudLink(href string) string {
	u, err := url.Parse(href)
	if err != nil || u.Scheme == "" {
		return href
	}
	var keep []string
	for _, k := range []string{"name", "existing", "ns", "release", "method"} {
		if v := u.Query().Get(k); v != "" {
			keep = append(keep, k+"="+url.QueryEscape(v))
		}
	}
	u.RawQuery = strings.Join(append(keep, "via=admin_handoff"), "&")
	return u.String()
}

// trimRefusal keeps what was attempted and why it was refused of a chain of
// wrapped errors.
func trimRefusal(line string) string {
	var parts []string
	for _, s := range strings.Split(line, ": ") {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) > 2 {
		line = parts[0] + " — " + parts[len(parts)-1]
	}
	return strings.TrimSuffix(strings.TrimSpace(line), ".") + "."
}

// needsAdmin: after the Hub approved, what is left is written for an operator.
func (f *cloudFailure) needsAdmin() bool {
	return f.Kind == "helm_provision_failed" || f.Kind == "installed_but_tunnel_not_confirmed"
}

func cloudFailureNote(f *cloudFailure, cluster string) string {
	stage := cond(f.Kind == "installed_but_tunnel_not_confirmed",
		"Radar was installed by Helm, but its connection to Radar Cloud could not be confirmed", "the Helm install of Radar failed")
	lines := []string{
		"Request to finish connecting cluster " + firstNonEmpty(cluster, "this cluster") + " to Radar Cloud", "",
		"Connecting it from Radar got as far as the install: " + stage + ". " + oneLine(f.Message) + " Could someone with cluster access take it from here?",
	}
	g := f.Guidance
	if g == nil {
		g = &cloudGuidance{}
	}
	if g.ClusterURL != "" {
		lines = append(lines, "", "The cluster in Radar Cloud (its page shows the recovery options):", plainCloudLink(g.ClusterURL))
	}
	lines = append(lines, "", cloudWhatItIs)
	var details []string
	if g.Summary != "" && g.Summary != f.Message {
		details = append(details, g.Summary)
	}
	if details = append(details, g.Lines...); len(details) > 0 {
		lines = append(lines, "", "Details: "+strings.Join(details, " "))
	}
	if len(g.Inspect) > 0 {
		lines = append(lines, "", "To inspect:")
		for _, cmd := range g.Inspect {
			lines = append(lines, "  "+cmd)
		}
	}
	return strings.Join(lines, "\n")
}

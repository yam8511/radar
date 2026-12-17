package nativeui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// What the Operator screen leads with
// (web/src/components/cnpg/operatorStatus.ts).

// pgScreenRecentRestart: a restart that ended within this long may still be a crash
// loop.
const pgScreenRecentRestart = time.Hour

// pgScreenRestartHistory is a component's restarts in one line, and whether the last
// one is recent; empty when it never restarted.
func pgScreenRestartHistory(c *cnpgsvc.CNPGOperatorComponent, now time.Time) (text string, recent bool) {
	restarts := 0
	var last *cnpgsvc.CNPGContainerTermination
	var ended time.Time
	for _, p := range c.Pods {
		restarts += int(p.Restarts)
		if t := p.LastTermination; t != nil && t.FinishedAt != "" {
			if at := parseTime(t.FinishedAt); last == nil || at.After(ended) {
				last, ended = t, at
			}
		}
	}
	if restarts == 0 {
		return "", false
	}
	text = plural(restarts, "restart", "restarts") + " since the Pod was created"
	if last != nil && !ended.IsZero() {
		why := fmt.Sprintf("exit %d", last.ExitCode)
		if last.Reason != "" {
			why = last.Reason + ", " + why
		}
		text += " · last ended " + Age(ended, now) + " ago (" + why + ")"
		recent = now.Sub(ended) <= pgScreenRecentRestart
	}
	return text, recent
}

func pgScreenComponentName(c *cnpgsvc.CNPGOperatorComponent) string {
	if c.Role == "operator" {
		return "The operator"
	}
	return "Plugin " + orDefault(c.PluginName, c.Deployment)
}

// pgScreenOperatorState: confirmed is said only from evidence, and what is unread
// makes its absence from the concerns prove nothing.
type pgScreenOperatorState struct {
	concerns  []fact
	confirmed []string
	unread    []string
}

func pgScreenOperatorSummary(op *cnpgsvc.CNPGOperatorResponse, clusters []cnpgFleetRow, now time.Time) pgScreenOperatorState {
	s := pgScreenOperatorState{concerns: pgScreenPluginBlocked(op, clusters, now)}
	concern := func(tone Tone, text string) { s.concerns = append(s.concerns, fact{Text: text, Tone: tone}) }
	unread := func(text string) { s.unread = append(s.unread, text) }

	operators := 0
	for _, c := range op.Components {
		if c.Role == "operator" {
			operators++
		}
	}
	var gaps []string
	for _, k := range []struct{ key, label string }{{"deployments", "Deployments"}, {"services", "Services"}} {
		if cov := covOf(op.Coverage, k.key); cov == nil || cov.State != integration.KindCoverageFull {
			gaps = append(gaps, k.label+" "+coverageLabel(cov))
		}
	}
	switch {
	case len(gaps) > 0:
		lead := "Other operator or plugin components may be outside this read"
		if operators == 0 {
			lead = "Operator health cannot be assessed with your access"
		}
		unread(lead + ": " + strings.Join(gaps, "; ") + ".")
	case operators == 0:
		unread("No operator Deployment was found in the namespaces you can read.")
	}

	allReady, restarted := len(op.Components) > 0, false
	for i := range op.Components {
		c := &op.Components[i]
		name := pgScreenComponentName(c)
		if _, recent := pgScreenRestartHistory(c, now); recent {
			restarted = true
		}
		switch {
		case c.ReadyReplicas == nil || c.Replicas == nil:
			allReady = false
			unread(name + ": readiness not reported.")
		case *c.Replicas == 0:
			allReady = false
			if c.Role == "operator" {
				concern(ToneUnhealthy, name+" is scaled to 0: nothing reconciles.")
			} else {
				concern(ToneDegraded, name+" is scaled to 0.")
			}
		case *c.ReadyReplicas < *c.Replicas:
			allReady = false
			concern(cond(*c.ReadyReplicas == 0, ToneUnhealthy, ToneDegraded), fmt.Sprintf("%s has %d of %d replicas ready.", name, *c.ReadyReplicas, *c.Replicas))
		}
	}
	if allReady {
		// Ready now says little about a component that keeps restarting.
		s.confirmed = append(s.confirmed, cond(restarted, "every component reports ready right now (see the restarts above)", "every component is ready"))
	}

	if operators > 0 && len(op.Diagnosis) == 0 {
		unread("Leadership and webhooks were not read.")
	}
	leading, served := len(op.Diagnosis) > 0, len(op.Diagnosis) > 0
	for i := range op.Diagnosis {
		d := &op.Diagnosis[i]
		switch d.Leader.State {
		case "ok":
			if d.Leader.Stale {
				leading = false
				concern(ToneUnhealthy, "No operator instance is leading in "+d.Namespace+": the leader Lease was not renewed, so nothing reconciles.")
			}
		case "disabled":
		default:
			leading = false
			unread("Leadership in " + d.Namespace + " not read" + pgScreenReason(": ", d.Leader.Reason, "") + ".")
		}
		for _, svc := range d.Services {
			name := svc.Namespace + "/" + svc.Name
			switch {
			case svc.State != "ok" || svc.ReadyEndpoints == nil:
				served = false
				unread("Endpoints of the webhook Service " + name + " not read.")
			case *svc.ReadyEndpoints == 0:
				served = false
				if pgScreenFailsClosed(d, name) {
					concern(ToneUnhealthy, "The admission webhook Service "+name+" has no ready endpoint and its failure policy is Fail: every CloudNativePG write is rejected.")
				}
			}
		}
		var hooks []string
		for _, w := range d.Webhooks {
			if w.State != "ok" {
				hooks = append(hooks, w.Name)
			}
		}
		if len(hooks) > 0 {
			// Services are found through readable configurations only, so an
			// unread one may name a Service with no endpoint.
			served = false
			unread("Admission webhook configurations not read (" + strings.Join(hooks, ", ") + ").")
		}
		if len(d.Services) == 0 {
			served = false
		}
	}
	if leading {
		s.confirmed = append(s.confirmed, "the operator is leading")
	}
	if served {
		s.confirmed = append(s.confirmed, "its webhooks have ready endpoints")
	}
	for i := range op.Components {
		c := &op.Components[i]
		if h, recent := pgScreenRestartHistory(c, now); h != "" {
			concern(cond(recent, ToneDegraded, ToneNeutral), pgScreenComponentName(c)+": "+h+".")
		} else if c.Pods == nil && c.PodCoverage != nil && c.PodCoverage.State != "ok" {
			unread(pgScreenComponentName(c) + ": restart history not read" + pgScreenReason(" (", c.PodCoverage.Reason, ")") + ".")
		}
	}
	return s
}

func pgScreenReason(before, reason, after string) string {
	if reason == "" {
		return ""
	}
	return before + reason + after
}

// pgScreenFailsClosed says a webhook of the Service has failurePolicy Fail.
func pgScreenFailsClosed(d *cnpgsvc.CNPGOperatorDiagnosis, service string) bool {
	for _, cfg := range d.Webhooks {
		if cfg.State != "ok" {
			continue
		}
		for _, h := range cfg.Webhooks {
			if h.FailurePolicy == "Fail" && h.Service == service {
				return true
			}
		}
	}
	return false
}

// pgScreenPluginBlocked are the clusters whose phase says the operator is stuck on
// a plugin, beside what is known of that plugin. Which caused the other is
// not claimed.
func pgScreenPluginBlocked(op *cnpgsvc.CNPGOperatorResponse, clusters []cnpgFleetRow, now time.Time) []fact {
	var out []fact
	for _, r := range clusters {
		what := ""
		switch str(r.Cluster.Object, "status", "phase") {
		case "Cluster cannot proceed to reconciliation due to an unknown plugin being required":
			what = "requires a plugin the operator does not know"
		case "Cluster cannot proceed to reconciliation due to an error while interacting with plugins":
			what = "hit an error talking to a plugin"
		default:
			continue
		}
		var parts []string
		for _, pl := range list(r.Cluster.Object, "spec", "plugins") {
			name := str(pl, "name")
			if name == "" {
				continue
			}
			part := name + ": no Deployment serving it was found"
			for i := range op.Components {
				c := &op.Components[i]
				if c.Role != "plugin" || c.PluginName != name {
					continue
				}
				part = name + ": readiness not reported"
				if c.ReadyReplicas != nil && c.Replicas != nil {
					part = fmt.Sprintf("%s: %d/%d ready", name, *c.ReadyReplicas, *c.Replicas)
				}
				if h, _ := pgScreenRestartHistory(c, now); h != "" {
					part += ", " + h
				}
				break
			}
			parts = append(parts, part)
		}
		text := "Cluster " + r.Namespace + "/" + r.Name + " " + what
		if len(parts) > 0 {
			text += " — " + strings.Join(parts, "; ")
		}
		out = append(out, fact{Text: text + ".", Tone: ToneUnhealthy})
	}
	return out
}

// pgScreenThousands groups a count's digits.
func pgScreenThousands(n float64) string {
	s := strconv.FormatInt(int64(n+0.5), 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

type pgScreenCatalogRow struct {
	kind, namespace, name string
	images                []pgCatalogImage
	users                 []string
}

// pgScreenCatalogRows are the image catalogs with the visible clusters that name
// them, and the clusters that name an image themselves.
func pgScreenCatalogRows(w cnpgWorkspace, clusters []cnpgFleetRow) (rows []pgScreenCatalogRow, direct []string) {
	for _, k := range []struct{ key, kind string }{{"imageCatalogs", "ImageCatalog"}, {"clusterImageCatalogs", "ClusterImageCatalog"}} {
		for _, o := range w.list(k.key) {
			row := pgScreenCatalogRow{kind: k.kind, namespace: o.GetNamespace(), name: o.GetName(), images: pgCatalogImages(o.Object)}
			for _, r := range clusters {
				ref, _ := dig(r.Cluster.Object, "spec", "imageCatalogRef").(map[string]any)
				if str(ref, "name") != row.name || orDefault(str(ref, "kind"), "ImageCatalog") != k.kind || k.kind == "ImageCatalog" && r.Namespace != row.namespace {
					continue
				}
				user := r.Name
				if major := str(ref, "major"); major != "" {
					user += " (" + major + ")"
				}
				row.users = append(row.users, user)
			}
			rows = append(rows, row)
		}
	}
	for _, r := range clusters {
		if dig(r.Cluster.Object, "spec", "imageCatalogRef") == nil {
			direct = append(direct, r.Name)
		}
	}
	return rows, direct
}

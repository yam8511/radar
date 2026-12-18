package nativeui

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	bp "github.com/skyhook-io/radar/pkg/audit"
	"github.com/skyhook-io/radar/pkg/checks"
)

// The rules of the web UI's Checks queue (packages/k8s-ui/src/components/checks
// ChecksView) and its Best practices host (web/src/components/audit).

var chkSeverities = []string{"critical", "high", "medium", "low"}

var chkSeverityRank = map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}

var chkSeverityLabel = map[string]string{"critical": "Critical", "high": "High", "medium": "Medium", "low": "Low"}

var chkCategories = []string{"Security", "Reliability", "Efficiency"}

// chkNormalizeSeverity coerces a severity outside the ladder to medium once,
// so its icon and every color agree.
func chkNormalizeSeverity(s string) string {
	if _, ok := chkSeverityRank[s]; ok {
		return s
	}
	return "medium"
}

// chkResourceCap is how many affected resources show before "View all".
const chkResourceCap = 8

// chkFleetCheck is one check rolled up across the clusters it fires on. A
// single cluster has one Check per check ID.
type chkFleetCheck struct {
	checkID, title, category, severity string
	totalResources, totalFindings      int
	clusters                           []checks.Check
}

// chkFilter is the queue's facets.
type chkFilter struct {
	severity, category, framework map[string]bool
	query                         string
}

func (f chkFilter) active() bool {
	return len(f.severity) > 0 || len(f.category) > 0 || len(f.framework) > 0 || f.query != ""
}

// chkQueue filters the per-check rows and groups them by check, worst first.
func chkQueue(rows []checks.Check, catalog map[string]bp.CheckMeta, f chkFilter) []chkFleetCheck {
	q := strings.ToLower(f.query)
	var order []string
	by := map[string][]checks.Check{}
	for _, c := range rows {
		if len(f.severity) > 0 && !f.severity[string(c.EffectiveSeverity)] {
			continue
		}
		if len(f.category) > 0 && !f.category[c.Category] {
			continue
		}
		if len(f.framework) > 0 {
			meta, ok := catalog[c.CheckID]
			if !ok || !slices.ContainsFunc(meta.Frameworks, func(fw string) bool { return f.framework[fw] }) {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(c.Title + " " + c.CheckID + " " + c.Message + " " + c.Subject.Namespace + " " + c.Subject.Name)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		if _, seen := by[c.CheckID]; !seen {
			order = append(order, c.CheckID)
		}
		by[c.CheckID] = append(by[c.CheckID], c)
	}
	out := make([]chkFleetCheck, 0, len(order))
	for _, id := range order {
		group := by[id]
		severity := "low"
		fc := chkFleetCheck{checkID: id, title: group[0].Title, category: group[0].Category}
		for _, c := range group {
			if chkSeverityRank[string(c.EffectiveSeverity)] > chkSeverityRank[severity] {
				severity = string(c.EffectiveSeverity)
			}
			fc.totalResources += c.AffectedResources
			fc.totalFindings += c.AffectedFindings
		}
		fc.severity = severity
		fc.clusters = slices.Clone(group)
		slices.SortStableFunc(fc.clusters, func(a, b checks.Check) int {
			return cmp.Or(chkSeverityRank[string(b.EffectiveSeverity)]-chkSeverityRank[string(a.EffectiveSeverity)],
				b.AffectedResources-a.AffectedResources)
		})
		out = append(out, fc)
	}
	slices.SortStableFunc(out, func(a, b chkFleetCheck) int {
		return cmp.Or(chkSeverityRank[b.severity]-chkSeverityRank[a.severity],
			b.totalResources-a.totalResources, compareText(a.title, b.title))
	})
	return out
}

// compareText orders as localeCompare does for the ASCII names checks have:
// case is a tiebreak, not a block.
func compareText(a, b string) int {
	return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(b, a))
}

// chkTotals counts the shown checks per severity and their findings.
func chkTotals(q []chkFleetCheck) (map[string]int, int) {
	totals := map[string]int{}
	findings := 0
	for _, fc := range q {
		totals[fc.severity]++
		findings += fc.totalFindings
	}
	return totals, findings
}

// chkFrameworks are the frameworks the catalog names, sorted.
func chkFrameworks(catalog map[string]bp.CheckMeta) []string {
	set := map[string]bool{}
	for _, m := range catalog {
		for _, f := range m.Frameworks {
			set[f] = true
		}
	}
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	slices.Sort(out)
	return out
}

// chkAnnotationIgnored is how many findings resources or namespaces opted out
// of with the ignore annotation.
func chkAnnotationIgnored(d bp.ScanResults) int {
	n := 0
	for _, byNS := range d.AnnotationIgnoredByNamespace {
		for _, k := range byNS {
			n += k
		}
	}
	return n
}

// chkEvaluated is how many evaluations the scan made.
func chkEvaluated(d bp.ScanResults) int {
	return d.Summary.Passing + d.Summary.Warning + d.Summary.Danger
}

// chkHideCheck is the disabled checks with id added, false when it already is.
func chkHideCheck(disabled []string, id string) ([]string, bool) {
	if slices.Contains(disabled, id) {
		return nil, false
	}
	return append(slices.Clone(disabled), id), true
}

// chkHideCategory adds every check with a finding in category, in the
// catalog's key order, as the web reads the JSON object.
func chkHideCategory(d bp.ScanResults, disabled []string, category string) ([]string, bool) {
	ids := make([]string, 0, len(d.Checks))
	for id := range d.Checks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := slices.Clone(disabled)
	added := false
	for _, key := range ids {
		meta := d.Checks[key]
		if !slices.ContainsFunc(d.Findings, func(f bp.Finding) bool { return f.CheckID == meta.ID && f.Category == category }) {
			continue
		}
		if slices.Contains(out, meta.ID) {
			continue
		}
		out = append(out, meta.ID)
		added = true
	}
	return out, added
}

// chkSharedMessage is the evidence every finding of a check states, shown once.
func chkSharedMessage(findings []checks.EffectiveFinding) string {
	if len(findings) == 0 || findings[0].Message == "" {
		return ""
	}
	m := findings[0].Message
	for _, f := range findings {
		if f.Message != m {
			return ""
		}
	}
	return m
}

// chkNamespaceHint is whether the ignore annotation can go on a Namespace for
// this check: the Radar honored it there and the check has namespaced findings.
func chkNamespaceHint(fc chkFleetCheck, namespaceIgnore bool) bool {
	if !namespaceIgnore {
		return false
	}
	for _, c := range fc.clusters {
		for _, f := range c.Findings {
			if f.Resource.Namespace != "" {
				return true
			}
		}
	}
	return false
}

var chkInputLabels = func() map[string]string {
	m := map[string]string{}
	for _, kind := range []string{"Pod", "Service", "ConfigMap", "Secret", "Node", "Namespace", "ServiceAccount",
		"PersistentVolumeClaim", "PersistentVolume", "Deployment", "DaemonSet", "StatefulSet", "ReplicaSet", "Job",
		"CronJob", "Ingress", "NetworkPolicy", "EndpointSlice", "HorizontalPodAutoscaler", "PodDisruptionBudget",
		"LimitRange", "ResourceQuota", "Event", "Role", "ClusterRole", "RoleBinding", "ClusterRoleBinding",
		"IngressClass", "MutatingWebhookConfiguration", "ValidatingWebhookConfiguration", "ValidatingAdmissionPolicy",
		"ValidatingAdmissionPolicyBinding", "PriorityClass", "RuntimeClass", "Lease", "StorageClass", "VolumeAttachment"} {
		m[chkPlural(kind)] = kind
	}
	for k, v := range map[string]string{
		"replicaset-ownership": "ReplicaSet ownership", "configmap-references": "ConfigMap references",
		"secret-references": "Secret references", "pvc-consumers": "PVC consumers",
		"pv-deletion-events": "PV deletion events", "pv-release-time": "PV release time",
	} {
		m[k] = v
	}
	return m
}()

func chkPlural(kind string) string {
	l := strings.ToLower(kind)
	switch {
	case strings.HasSuffix(l, "y"):
		return l[:len(l)-1] + "ies"
	case strings.HasSuffix(l, "s"):
		return l + "es"
	}
	return l + "s"
}

// chkInputsText is the unavailable inputs, named as the web names them.
func chkInputsText(inputs []string) string {
	out := make([]string, len(inputs))
	for i, in := range inputs {
		out[i] = cmp.Or(chkInputLabels[in], in)
	}
	return strings.Join(out, ", ") + "."
}

// chkReplicaSetsMissing is whether the same-node check was partly skipped.
func chkReplicaSetsMissing(inputs []string) bool {
	return slices.Contains(inputs, "replicasets") || slices.Contains(inputs, "replicaset-ownership")
}

var rfc1123Label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// chkValidateNamespace is the web's validateRFC1123Label: "" when valid,
// otherwise what is wrong, to follow "Namespace ".
func chkValidateNamespace(s string) string {
	n := len(utf16.Encode([]rune(s)))
	switch {
	case n == 0:
		return "must not be empty"
	case n > 63:
		return fmt.Sprintf("must be at most 63 characters (got %d)", n)
	case s != strings.ToLower(s):
		return "must be lowercase (Kubernetes names are case-sensitive and only allow [a-z0-9-])"
	case !rfc1123Label.MatchString(s):
		return "must contain only lowercase letters, numbers, and hyphens, and start/end with a letter or number"
	}
	return ""
}

// chkPendingNamespace is the staged namespace input: its trimmed value, what
// is wrong with it, and whether it is already listed.
func chkPendingNamespace(input string, listed []string) (value, invalid string, duplicate bool) {
	value = strings.TrimSpace(input)
	if value == "" {
		return "", "", false
	}
	return value, chkValidateNamespace(value), slices.Contains(listed, value)
}

// chkSaveTip is why Save is off, as the web's tooltip says it.
func chkSaveTip(canEdit bool, invalid string, duplicate bool) string {
	switch {
	case !canEdit:
		return "Audit settings can only be changed by owners"
	case invalid != "":
		return "Fix or clear the pending namespace input before saving"
	case duplicate:
		return "Clear the duplicate pending input before saving"
	}
	return ""
}

// chkProse splits text at `code` runs, which show as code chips. A bare “
// stays literal.
func chkProse(text string) []chkProsePart {
	var out []chkProsePart
	for text != "" {
		i := strings.IndexByte(text, '`')
		if i < 0 {
			break
		}
		j := strings.IndexByte(text[i+1:], '`')
		if j <= 0 {
			if j < 0 {
				break
			}
			out = append(out, chkProsePart{text: text[:i+2]})
			text = text[i+2:]
			continue
		}
		if i > 0 {
			out = append(out, chkProsePart{text: text[:i]})
		}
		out = append(out, chkProsePart{text: text[i+1 : i+1+j], code: true})
		text = text[i+2+j:]
	}
	if text != "" {
		out = append(out, chkProsePart{text: text})
	}
	return out
}

type chkProsePart struct {
	text string
	code bool
}

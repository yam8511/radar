package nativeui

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/vulnerabilities"
	"github.com/skyhook-io/radar/internal/vulnintel"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// The words and rules of the web UI's vulnerability views
// (web/src/components/vulnerabilities/parts.tsx, columns.tsx, owner.tsx).

type vulnSev struct {
	key           vulnSeverity
	label, letter string
}

// vulnSeverities are the severities, worst first, as the filter lists them.
var vulnSeverities = []vulnSev{
	{vulnerabilities.SeverityCritical, "Critical", "C"},
	{vulnerabilities.SeverityHigh, "High", "H"},
	{vulnerabilities.SeverityMedium, "Medium", "M"},
	{vulnerabilities.SeverityLow, "Low", "L"},
	{vulnerabilities.SeverityUnknown, "Unrated", "?"},
}

func countOf(n vulnCounts, s vulnSeverity) int {
	switch s {
	case vulnerabilities.SeverityCritical:
		return n.Critical
	case vulnerabilities.SeverityHigh:
		return n.High
	case vulnerabilities.SeverityMedium:
		return n.Medium
	case vulnerabilities.SeverityLow:
		return n.Low
	}
	return n.Unknown
}

func totalFindings(n vulnCounts) int { return n.Critical + n.High + n.Medium + n.Low + n.Unknown }

func countsText(n vulnCounts) string {
	var parts []string
	for _, s := range vulnSeverities {
		if k := countOf(n, s.key); k > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", k, s.label))
		}
	}
	return strings.Join(parts, ", ")
}

// imageParts splits an image reference into its name with the tag, which
// tells images apart, and the registry path before it.
func imageParts(ref string) (name, path string) {
	bare, _, _ := strings.Cut(ref, "@")
	if i := strings.LastIndex(bare, "/"); i >= 0 {
		return bare[i+1:], bare[:i]
	}
	return bare, ""
}

func listWords(words []string) string {
	if len(words) <= 1 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Keys are the scanner's package types and, for reports without them, the
// ecosystem Radar reads from the package URL.
var vulnEcosystems = map[string]string{
	"deb": "OS package (deb)", "apk": "OS package (apk)", "rpm": "OS package (rpm)",
	"pypi": "Python package", "gem": "Ruby gem", "cocoapods": "CocoaPods pod", "maven": "Java library", "golang": "Go module",
	"cargo": "Rust crate", "pub": "Dart package", "hex": "Elixir package", "swift": "Swift package", "rustbinary": "Rust crate, compiled in",
	"debian": "Debian package", "ubuntu": "Ubuntu package", "alpine": "Alpine package", "wolfi": "Wolfi package", "chainguard": "Chainguard package",
	"redhat": "RPM package", "centos": "RPM package", "rocky": "RPM package", "alma": "RPM package", "amazon": "RPM package", "oracle": "RPM package",
	"fedora": "RPM package", "suse": "RPM package", "cbl-mariner": "RPM package", "azurelinux": "RPM package", "photon": "RPM package",
	"gobinary": "Go module, compiled in", "gomod": "Go module", "npm": "npm package", "node-pkg": "npm package", "yarn": "npm package", "pnpm": "npm package", "bun": "npm package",
	"python-pkg": "Python package", "pip": "Python package", "pipenv": "Python package", "poetry": "Python package", "uv": "Python package",
	"jar": "Java library", "pom": "Java library", "gradle": "Java library", "sbt": "Java library",
	"gemspec": "Ruby gem", "bundler": "Ruby gem", "rust-binary": "Rust crate, compiled in",
	"composer": "PHP package", "nuget": ".NET package", "dotnet-core": ".NET package",
}

func ecosystemLabel(kind string) string {
	return firstNonEmpty(vulnEcosystems[strings.ToLower(kind)], kind)
}

// --- Exposure ---

const (
	exposedChipTip = "Only rows affecting a workload reachable from outside the cluster: a LoadBalancer or NodePort Service, or an Ingress or Gateway API route with an address. It may be internal only; firewalls, security groups and NetworkPolicies aren't checked. Not counted yet: hostNetwork and hostPort Pods, service meshes and custom routers."
	exposureTip    = "Radar couldn't read every route kind that could reach this workload, so it may be exposed."
)

func sameWorkload(a, b vulnWorkload) bool {
	return a.Kind == b.Kind && a.Namespace == b.Namespace && a.Name == b.Name
}

// routesFor is the exposed workload w is a container of, or nil.
func routesFor(exposed []vulnerabilities.ExposedWorkload, w vulnWorkload) *vulnerabilities.ExposedWorkload {
	for i := range exposed {
		if len(exposed[i].Routes) > 0 && sameWorkload(exposed[i].WorkloadRef, w) {
			return &exposed[i]
		}
	}
	return nil
}

func routeText(r vulnerabilities.Route) string { return r.Via + " " + r.Namespace + "/" + r.Name }

func routeListText(routes []vulnerabilities.Route, total int) string {
	parts := make([]string, len(routes))
	for i, r := range routes {
		parts[i] = routeText(r)
	}
	s := strings.Join(parts, ", ")
	if more := total - len(routes); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

func routesTip(routes []vulnerabilities.Route, total int) string {
	return "Exposed via " + routeListText(routes, total)
}

func distinctWorkloads(list []vulnWorkload) []vulnWorkload {
	seen := map[vulnWorkload]bool{}
	var out []vulnWorkload
	for _, w := range list {
		w.Container = ""
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// workloadNamesTip names the workloads behind a row's count: "web, worker and
// 4 more, in 2 namespaces". total is -1 where only the list is known, and
// capped says that list is cut short. first lists those to lead with.
func workloadNamesTip(list []vulnWorkload, total int, capped bool, first ...func(vulnWorkload) bool) string {
	all := distinctWorkloads(list)
	if len(all) == 0 {
		return ""
	}
	rank := func(w vulnWorkload) int {
		for i, f := range first {
			if f(w) {
				return i
			}
		}
		return len(first)
	}
	slices.SortStableFunc(all, func(a, b vulnWorkload) int { return rank(a) - rank(b) })
	var names []string
	namespaces := map[string]bool{}
	for i, w := range all {
		namespaces[w.Namespace] = true
		if i < 6 {
			names = append(names, w.Name)
		}
	}
	count := cond(total >= 0, total, len(all))
	named := listWords(names)
	if more := count - len(names); more > 0 {
		named = fmt.Sprintf("%s and %d more", strings.Join(names, ", "), more)
	} else if capped {
		named = strings.Join(names, ", ") + " and more"
	}
	partial := capped || total > len(all)
	return named + ", in " + cond(partial, "at least ", "") + plural(len(namespaces), "namespace", "namespaces")
}

// exposedCountTip says how many workloads are exposed and names the first
// few with their routes. of is the row's workload count, or -1 when unknown.
func exposedCountTip(exposed []vulnerabilities.ExposedWorkload, total, of int) string {
	var shown []string
	for _, w := range exposed[:min(3, len(exposed))] {
		shown = append(shown, w.Name+" ("+routeListText(w.Routes, max(w.RoutesTotal, len(w.Routes)))+")")
	}
	lead := fmt.Sprintf("%d of %d %s", total, of, cond(of == 1, "workload is", "workloads are"))
	if of < 0 {
		lead = fmt.Sprintf("%d %s", total, cond(total == 1, "workload running it is", "workloads running it are"))
	}
	s := lead + " exposed: " + strings.Join(shown, ", ")
	if more := total - len(shown); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// exposureUnknownIn reports whether an exposure gap covers the namespace.
func exposureUnknownIn(gaps []resourceapi.Gap, namespace string) bool {
	return slices.ContainsFunc(gaps, func(g resourceapi.Gap) bool {
		ns := g.Namespaces
		if ns == nil || ns.Extent != "" {
			return true
		}
		// Past the name cap the set only counts: any namespace may be in it.
		return slices.Contains(ns.Names, namespace) || len(ns.Names) < ns.Count
	})
}

func kindPlural(kind string) string {
	if stem, ok := strings.CutSuffix(kind, "y"); ok && !strings.HasSuffix(stem, "a") && !strings.HasSuffix(stem, "e") {
		return stem + "ies"
	}
	for _, end := range []string{"s", "x", "ch", "sh"} {
		if strings.HasSuffix(kind, end) {
			return kind + "es"
		}
	}
	return kind + "s"
}

func exposureGapSentence(gaps []resourceapi.Gap) string {
	if len(gaps) == 0 {
		return ""
	}
	var unread, hiddenKinds []string
	hiddenNS := map[string]bool{}
	hidden := false
	for _, g := range gaps {
		var kinds []string
		if g.Kinds != nil {
			for _, k := range g.Kinds.Names {
				kinds = append(kinds, kindPlural(k.Kind))
			}
		}
		if g.Code == readreason.UserForbidden {
			hidden = true
			hiddenKinds = append(hiddenKinds, kinds...)
			if g.Namespaces != nil {
				for _, ns := range g.Namespaces.Names {
					hiddenNS[ns] = true
				}
			}
			continue
		}
		where := ""
		if ns := g.Namespaces; ns != nil && ns.Extent == resourceapi.ExtentUnknown {
			where = " in some namespaces"
		} else if ns != nil && ns.Extent == "" {
			where = " in " + plural(ns.Count, "namespace", "namespaces")
		}
		unread = append(unread, firstNonEmpty(listWords(kinds), "routes")+where)
	}
	var out []string
	if len(unread) > 0 {
		out = append(out, "Radar couldn't read "+listWords(uniqueStrings(unread))+", so some workloads may be exposed without the mark.")
	}
	if hidden {
		where := "these workloads"
		if len(hiddenNS) > 0 {
			where = "workloads in " + plural(len(hiddenNS), "namespace", "namespaces")
		}
		out = append(out, "Your access doesn't cover all "+firstNonEmpty(listWords(uniqueStrings(hiddenKinds)), "routes")+" that could reach "+where+
			", so those without a route you can see read Exposure unknown.")
	}
	return strings.Join(out, " ")
}

var uncheckedRouteNames = map[string]string{
	"networking.istio.io/VirtualService": "Istio VirtualServices", "networking.istio.io/Gateway": "Istio Gateways",
	"traefik.io/IngressRoute": "Traefik IngressRoutes", "traefik.containo.us/IngressRoute": "Traefik IngressRoutes",
	"traefik.io/IngressRouteTCP": "Traefik IngressRouteTCPs", "traefik.containo.us/IngressRouteTCP": "Traefik IngressRouteTCPs",
	"traefik.io/IngressRouteUDP": "Traefik IngressRouteUDPs", "traefik.containo.us/IngressRouteUDP": "Traefik IngressRouteUDPs",
	"projectcontour.io/HTTPProxy": "Contour HTTPProxies", "serving.knative.dev/Service": "Knative Services",
}

func uncheckedRoutesSentence(kinds []resourceapi.KindRef) string {
	if len(kinds) == 0 {
		return ""
	}
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = firstNonEmpty(uncheckedRouteNames[k.Group+"/"+k.Kind], kindPlural(k.Kind))
	}
	return "This cluster has " + listWords(uniqueStrings(names)) + ", which Radar doesn't follow yet, so workloads they route to aren't marked."
}

// --- Risky Pod settings ---

type riskFactor struct {
	key vulnRisk
	// label is the filter's name for it, short the badge popover's.
	label, short, why string
	// serious factors bring up the risk badge by themselves; the others are
	// common, and do so only while the risk filter selects them.
	serious bool
}

var vulnRisks = []riskFactor{
	{vulnerabilities.RiskPrivileged, "Privileged", "Privileged", "Full access to the node if compromised", true},
	{vulnerabilities.RiskHostAccess, "Host access", "Host access", "Shares the node's network, processes or files", true},
	{vulnerabilities.RiskRunsAsRoot, "Runs as root", "Runs as root", "Root inside the container", true},
	{vulnerabilities.RiskMayRunAsRoot, "May run as root", "May run as root", "No user set, so the image decides", false},
	{vulnerabilities.RiskDangerousCapabilities, "Dangerous capabilities", "Dangerous capabilities", "Kernel powers beyond the default set", false},
	{vulnerabilities.RiskPrivilegeEscalation, "Allows privilege escalation", "Privilege escalation", "A process can gain more privileges", false},
	{vulnerabilities.RiskHostPort, "Host port", "Host port", "Listens directly on a node port", false},
}

func seriousRisks() []vulnRisk {
	var out []vulnRisk
	for _, r := range vulnRisks {
		if r.serious {
			out = append(out, r.key)
		}
	}
	return out
}

func sameRisks(a, b []vulnRisk) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(r vulnRisk) bool { return !slices.Contains(b, r) })
}

// riskBadgeLabel is the most serious factor and a count of the rest, or ""
// where nothing calls for the badge.
func riskBadgeLabel(factors, selected []vulnRisk) string {
	n, lead := 0, ""
	for _, r := range vulnRisks {
		if !slices.Contains(factors, r.key) {
			continue
		}
		n++
		if lead == "" && (r.serious || slices.Contains(selected, r.key)) {
			lead = r.label
		}
	}
	if lead == "" || n == 1 {
		return lead
	}
	return fmt.Sprintf("%s +%d", lead, n-1)
}

var (
	hostPathAt     = regexp.MustCompile(`\s(/\S*)$`)
	capabilityName = regexp.MustCompile(`capability (\S+)$`)
	hostPortNumber = regexp.MustCompile(`host port (\d+)`)
)

// riskSettingKey is the setting one of the checks' messages names, short.
func riskSettingKey(s vulnerabilities.RiskSetting) string {
	match := func(re *regexp.Regexp) string {
		if m := re.FindStringSubmatch(s.Message); m != nil {
			return m[1]
		}
		return ""
	}
	switch s.Factor {
	case vulnerabilities.RiskHostAccess:
		if s.Check == "hostNetwork" || s.Check == "hostPID" || s.Check == "hostIPC" {
			return s.Check
		}
		if strings.Contains(s.Message, "root filesystem") {
			return "hostPath /"
		}
		if path := match(hostPathAt); path != "" {
			return "hostPath " + path
		}
	case vulnerabilities.RiskDangerousCapabilities:
		return match(capabilityName)
	case vulnerabilities.RiskHostPort:
		return match(hostPortNumber)
	}
	return ""
}

// riskEvidence is the settings behind a factor on these workloads: those the
// answer carries, or the one setting the factor's rule admits.
func riskEvidence(factor vulnRisk, workloads []vulnerabilities.RiskyWorkload) []string {
	switch factor {
	case vulnerabilities.RiskPrivileged:
		return nil
	case vulnerabilities.RiskRunsAsRoot:
		return []string{"runAsUser 0"}
	case vulnerabilities.RiskMayRunAsRoot:
		return []string{"runAsNonRoot not set"}
	case vulnerabilities.RiskPrivilegeEscalation:
		return []string{"not disabled"}
	}
	var keys []string
	for _, w := range workloads {
		for _, s := range w.Settings {
			if k := riskSettingKey(s); s.Factor == factor && k != "" {
				keys = append(keys, k)
			}
		}
	}
	keys = uniqueStrings(keys)
	if len(keys) > 3 {
		return append(keys[:3:3], fmt.Sprintf("+%d more", len(keys)-3))
	}
	return keys
}

type riskEntry struct {
	riskFactor
	evidence  []string
	workloads []vulnerabilities.RiskyWorkload
}

// riskEntries are the badge popover's lines. own says the badge is one
// workload's, which is named only where nothing else says what was found.
func riskEntries(factors []vulnRisk, workloads []vulnerabilities.RiskyWorkload, own bool) []riskEntry {
	var out []riskEntry
	for _, r := range vulnRisks {
		if !slices.Contains(factors, r.key) {
			continue
		}
		var carrying []vulnerabilities.RiskyWorkload
		for _, w := range workloads {
			if slices.Contains(w.Factors, r.key) {
				carrying = append(carrying, w)
			}
		}
		e := riskEntry{riskFactor: r, evidence: riskEvidence(r.key, carrying)}
		if len(e.evidence) == 0 || !own {
			e.workloads = carrying
		}
		out = append(out, e)
	}
	return out
}

// --- Coverage ---

type vulnCertainty int

const (
	vulnExact vulnCertainty = iota
	vulnLowerBound
	vulnUnknown
)

const vulnReportKind = "VulnerabilityReport"

func vulnGapKinds(g resourceapi.Gap) []string {
	if g.Kinds == nil || len(g.Kinds.Names) == 0 {
		return []string{vulnReportKind}
	}
	var out []string
	for _, k := range g.Kinds.Names {
		out = append(out, k.Kind)
	}
	return out
}

// vulnNotCollected is a kind Radar doesn't hold, rather than one the caller
// may not read.
func vulnNotCollected(code readreason.Code) bool {
	switch code {
	case readreason.RadarKindNotCollected, readreason.RadarNamespaceNotCollected, readreason.KindSyncPending, readreason.KindSyncTimedOut:
		return true
	}
	return false
}

// vulnNamesOnly is a gap that leaves the finding counts exact: without
// ReplicaSets a Deployment's containers are named by their ReplicaSets, but
// their findings are read.
func vulnNamesOnly(g resourceapi.Gap) bool {
	return vulnNotCollected(g.Code) && !slices.ContainsFunc(vulnGapKinds(g), func(k string) bool { return k != "ReplicaSet" })
}

func vulnReadsComplete(c vulnerabilities.Coverage) bool {
	return !c.Truncated && !slices.ContainsFunc(c.Gaps, func(g resourceapi.Gap) bool { return !vulnNamesOnly(g) })
}

// findingsCertainty is how exactly the totals are known: an unscanned image
// or an unreadable report makes them lower bounds, and with nothing scanned
// they are unknown, never zero.
func findingsCertainty(r *vulnResponse) vulnCertainty {
	partial := r.Summary.ImagesUnscanned > 0 || !vulnReadsComplete(r.Coverage)
	switch {
	case !partial:
		return vulnExact
	case r.Summary.ImagesScanned == 0:
		return vulnUnknown
	}
	return vulnLowerBound
}

func gapReason(code readreason.Code) string {
	switch code {
	case readreason.RadarForbidden, readreason.RadarCredentialsRejected:
		return "Radar may not list it"
	case readreason.KindNotWatchable:
		return "its API can't be watched"
	case readreason.KindUnknown:
		return "Radar's API discovery doesn't list its kind or version"
	case readreason.ObjectNotFound:
		return "Radar doesn't have it yet"
	case readreason.ClusterConnecting:
		return "Radar is still connecting"
	case readreason.ClusterDisconnected:
		return "Radar lost its connection"
	case readreason.ConnectionChanged:
		return "Radar's connection changed meanwhile"
	}
	return "the read failed"
}

func vulnGapWhere(g resourceapi.Gap) string {
	ns := g.Namespaces
	if ns == nil {
		return ""
	}
	if ns.Extent == resourceapi.ExtentUnknown {
		return cond(g.Code == readreason.RadarNamespaceNotCollected, " in some namespaces", "")
	}
	count := max(ns.Count, len(ns.Names))
	if count == 0 {
		return ""
	}
	s := " in " + plural(count, "namespace", "namespaces")
	if len(ns.Names) > 0 {
		s += " (" + strings.Join(ns.Names[:min(5, len(ns.Names))], ", ") + cond(count > 5, ", …", "") + ")"
	}
	return s
}

func vulnGapPart(g resourceapi.Gap) string {
	if g.Code == readreason.UserNoNamespaceAccess {
		return "You don't have access to any namespace."
	}
	kinds := vulnGapKinds(g)
	if slices.Contains(kinds, "Namespace") {
		return "Radar can't list namespaces, so it checked only those that hold reports."
	}
	named := make([]string, len(kinds))
	for i, k := range kinds {
		named[i] = cond(k == vulnReportKind, "reports", k+"s")
	}
	words, where, kind := strings.Join(named, ", "), vulnGapWhere(g), kinds[0]
	var part string
	switch g.Code {
	case readreason.UserForbidden:
		part = "Your access doesn't include " + cond(kind == vulnReportKind, "the reports", "some "+words) + where
	case readreason.UserPermissionCheckFailed:
		part = "Radar couldn't check your access to " + words + where + "; refresh to check again"
	case readreason.RadarKindNotCollected, readreason.RadarNamespaceNotCollected:
		part = "Radar doesn't collect " + words + where
	case readreason.KindSyncPending:
		part = titleCase(words) + where + " are still loading"
	case readreason.KindSyncTimedOut:
		part = titleCase(words) + where + " didn't finish loading"
	default:
		part = "Radar couldn't read " + words + where + " (" + gapReason(g.Code) + ")"
	}
	collection := vulnNotCollected(g.Code) && len(kinds) == 1
	switch {
	case kind == vulnReportKind:
		return part + "."
	case collection && kind == "Pod":
		return part + ", so what runs there is unknown and its reports aren't counted."
	case vulnNamesOnly(g):
		return part + ", so Deployments there are named and counted by their ReplicaSets."
	case collection && kind == "CronJob":
		return part + ", so CronJob scans there aren't counted."
	case collection && kind == "Job":
		return part + ", so scans of Jobs and of the CronJobs they ran there aren't counted."
	}
	return part + "; their scans aren't counted."
}

func vulnGapSentence(gaps []resourceapi.Gap) string {
	if len(gaps) == 0 {
		return ""
	}
	parts := make([]string, len(gaps))
	rest := false
	for i, g := range gaps {
		parts[i] = vulnGapPart(g)
		rest = rest || !vulnNamesOnly(g)
	}
	parts = uniqueStrings(parts)
	if rest {
		parts = append(parts, "Counts cover the rest.")
	}
	return strings.Join(parts, " ")
}

// otherBuildTip says why a build of a moved tag stays unscanned.
const otherBuildTip = "These Pods pulled the tag before it moved. Trivy scans only the build the tag points to now, so this one won't be scanned. Pin the image by digest to keep scans matched, or redeploy so the Pods pull the current build."

// --- Exploit intelligence ---

const (
	kevChipTip         = "Only CVEs in CISA's Known Exploited Vulnerabilities catalog (KEV): exploited in the wild. US federal agencies must fix these by the catalog's due date (BOD 22-01). The count comes from Trivy's findings, so it can miss some."
	kevNotApplied      = "The Known exploited filter can't be applied, so every row is listed."
	kevNoCatalog       = "This Radar has no data on known exploited CVEs."
	kevDownloadBlocked = "The Known exploited filter can't be applied, so the file would list every row. Remove the filter to download them all."
)

func feedReady(f vulnintel.FeedStatus) bool { return f.State == "ready" }

func kevReady(r *vulnResponse) bool { return r != nil && r.Intel != nil && feedReady(r.Intel.KEV) }

func dateLabel(s string) string {
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.Format("Jan 2, 2006")
	}
	return s
}

func kevTip(k *vulnintel.KEV) string {
	s := "In CISA's Known Exploited Vulnerabilities catalog. Added " + dateLabel(k.DateAdded) + ". Federal due date " + dateLabel(k.DueDate) + ". " +
		cond(k.RansomwareUse == "known", "Known to be used in ransomware campaigns.", "Ransomware use: not known.")
	if k.RequiredAction != "" {
		s += " Required action: " + k.RequiredAction
	}
	return s
}

func parenthesized(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// feedNote is what a feed that isn't ready, or is stale, means for the page.
func feedNote(name string, f vulnintel.FeedStatus) string {
	what := cond(name == "KEV", "CISA's Known Exploited Vulnerabilities catalog", "FIRST's EPSS scores")
	setting := cond(name == "KEV", "HUB_KEV_FEED", "HUB_EPSS_FEED")
	switch {
	case f.State == "ready" && f.Stale:
		return name + " data may be out of date: Radar Cloud couldn't refresh " + what + parenthesized(f.Error) + "."
	case f.State == "ready":
		return ""
	case f.State == "loading":
		return "Radar is loading " + what + " from Radar Cloud."
	case f.State == "disabled" && f.DownloadsOff:
		return "Feed downloads are turned off on this Radar Cloud, so it has no copy of " + what + ". Its administrator can set " + setting + " to a file."
	case f.State == "disabled":
		return name + " is turned off on this Radar Cloud (" + setting + ")."
	}
	return what + " isn't available from Radar Cloud right now" + parenthesized(f.Error) + ". Radar asks again within the hour."
}

// feedStatusText says which copy of the feeds Radar holds.
func feedStatusText(in *vulnerabilities.Intel) string {
	var parts []string
	if f := in.KEV; feedReady(f) {
		at := f.CheckedAt
		if at == nil {
			at = f.LoadedAt
		}
		checked := ""
		if at != nil {
			checked = ", checked " + ago(*at)
		}
		parts = append(parts, "Radar Cloud's CISA catalog "+firstNonEmpty(f.Version, "loaded")+checked+".")
		if f.Stale {
			parts = append(parts, "Out of date: Radar Cloud couldn't refresh it"+parenthesized(f.Error)+".")
		}
	}
	if feedReady(in.EPSS) && in.EPSS.Version != "" {
		parts = append(parts, "EPSS scores from "+in.EPSS.Version+".")
	}
	return strings.Join(parts, " ")
}

type intelNote struct {
	label, tip string
	warn       bool
}

// intelNotes are the feeds' lines on the coverage row: loading, and a copy
// that couldn't be refreshed.
func intelNotes(in *vulnerabilities.Intel) []intelNote {
	if in == nil {
		return nil
	}
	var out []intelNote
	if in.KEV.State == "loading" {
		out = append(out, intelNote{"Loading KEV data", feedNote("KEV", in.KEV), false})
	}
	if feedReady(in.KEV) && in.KEV.Stale {
		out = append(out, intelNote{"KEV data may be out of date", feedNote("KEV", in.KEV), true})
	}
	if feedReady(in.EPSS) && in.EPSS.Stale {
		out = append(out, intelNote{"EPSS data may be out of date", feedNote("EPSS", in.EPSS), true})
	}
	return out
}

// epssText is a CVE's chance of exploitation and where it ranks: "?" where
// the scores couldn't be loaded, "—" where FIRST has none for it.
func epssText(e *vulnintel.EPSS, feed vulnintel.FeedStatus) (value, rank, tip string) {
	if !feedReady(feed) {
		return "?", "", feedNote("EPSS", feed)
	}
	if e == nil {
		return "—", "", "FIRST scores CVE IDs only, and not this one."
	}
	pct := e.Score * 100
	switch {
	case pct >= 10:
		value = fmt.Sprintf("%.0f%%", pct)
	case pct >= 1:
		value = fmt.Sprintf("%.1f%%", pct)
	default:
		value = fmt.Sprintf("%.2f%%", pct)
	}
	at := int(math.Floor(e.Percentile * 100))
	return value, ordinal(min(99, at)) + " pct",
		fmt.Sprintf("EPSS by FIRST: a %s chance of exploitation activity in the next 30 days, scored at or above %d%% of CVEs.", value, at)
}

// --- Owners ---

type vulnOwner = vulnerabilities.WorkloadOwner

func vulnOwnerOf(r *vulnResponse, w vulnWorkload) *vulnOwner {
	for i := range r.Owners {
		if o := &r.Owners[i]; sameWorkload(o.WorkloadRef, w) && o.Group == w.Group {
			return o
		}
	}
	return nil
}

func ownerToolLabel(m *vulnerabilities.OwnerManager) string {
	switch {
	case m.Tool == "fluxcd" && m.Kind == "Kustomization":
		return "Flux Kustomization"
	case m.Tool == "fluxcd":
		return "Flux HelmRelease"
	case m.Tool == "argocd":
		return "Argo CD Application"
	}
	return "Helm release"
}

var repoScheme = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)

// shortRepo is a repository address without its scheme or .git.
func shortRepo(repo string) string {
	repo = repoScheme.ReplaceAllString(repo, "")
	if rest, ok := strings.CutPrefix(repo, "git@"); ok {
		repo = strings.Replace(rest, ":", "/", 1)
	}
	return strings.TrimSuffix(repo, ".git")
}

const ownerUncheckedLine = "Radar couldn't check what deploys it with your access"

func isNamespaceRead(r vulnerabilities.OwnerRead) bool { return r.Kind == "Namespace" && r.Group == "" }

// uncheckedReadsText says which reads the caller's access kept Radar from.
func uncheckedReadsText(reads []vulnerabilities.OwnerRead) string {
	var full, partial, missing []string
	namespaces := false
	for _, r := range reads {
		name := r.Kind + " objects"
		switch {
		case isNamespaceRead(r):
			namespaces = true
			continue
		case r.Group == "argoproj.io" && r.Kind == "Application":
			name = "Argo CD Applications"
		case strings.HasSuffix(r.Group, ".toolkit.fluxcd.io"):
			name = "Flux " + r.Kind + "s"
		}
		if r.Partial {
			partial = append(partial, name)
		} else {
			full = append(full, name)
		}
	}
	or := func(list []string) string {
		if len(list) == 1 {
			return list[0]
		}
		return strings.Join(list[:len(list)-1], ", ") + " or " + list[len(list)-1]
	}
	if len(full) > 0 {
		missing = append(missing, or(full))
	}
	if len(partial) > 0 {
		missing = append(missing, or(partial)+" outside your namespaces")
	}
	if namespaces {
		missing = append(missing, "namespaces, where a team label may be")
	}
	for i := range missing {
		missing[i] = cond(i == 0, "With your access, Radar couldn't read ", "It also couldn't read ") + missing[i] + "."
	}
	return strings.Join(missing, " ")
}

// ownerTip is the owner in one line, for a workload's tooltip.
func ownerTip(o *vulnOwner) string {
	if o == nil {
		return ""
	}
	var parts []string
	switch m := o.Manager; {
	case m != nil:
		s := "Deployed by " + ownerToolLabel(m) + " " + m.Namespace + "/" + m.Name
		if m.Chart != "" {
			s += ", chart " + m.Chart
		}
		var from []string
		for _, src := range m.Sources {
			from = append(from, shortRepo(src.Repo)+parenthesized(src.Path))
		}
		if len(from) > 0 {
			s += ", from " + strings.Join(from, ", ")
		}
		parts = append(parts, s)
		if m.Shared {
			parts = append(parts, "More than one Argo CD or Flux object manages it")
		}
	case o.ManagerUnchecked:
		parts = append(parts, ownerUncheckedLine)
	case o.ManagerUnknown:
		parts = append(parts, "Radar couldn't tell what deploys it")
	}
	if o.Team != "" {
		parts = append(parts, "Team "+o.Team)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ". ") + "."
}

// ownerDetail is the Owner column's tooltip.
func ownerDetail(o *vulnOwner, own *vulnerabilities.Ownership) string {
	var lines []string
	switch m := o.Manager; {
	case m != nil:
		lines = append(lines, ownerToolLabel(m)+" "+m.Namespace+"/"+m.Name)
		if m.Chart != "" {
			lines = append(lines, "Chart "+m.Chart)
		}
		for _, s := range m.Sources {
			lines = append(lines, s.Repo+parenthesized(s.Path)+cond(s.Chart != "", ", chart "+s.Chart, ""))
		}
		if m.Tool == "helm" {
			lines = append(lines, "Helm records no source repository.")
		}
		if m.Shared {
			lines = append(lines, "More than one Argo CD or Flux object manages it, or what runs it; this is the one Radar leads with.")
		}
	case o.ManagerUnchecked:
		lines = append(lines, strings.TrimSpace(ownerUncheckedLine+". "+uncheckedReadsText(own.Unchecked)))
	case o.ManagerUnknown:
		lines = append(lines, "Radar couldn't tell what deploys it: the evidence disagrees or couldn't all be read.")
	}
	if o.Team != "" {
		lines = append(lines, "Team "+o.Team+", from the "+cond(o.TeamFrom == "namespace", "namespace's ", "workload's ")+own.TeamLabel+" label")
	}
	if o.Manager != nil {
		lines = append(lines, "This is the app that deploys it. The image tag may be set by CI, an override or a values file.")
	}
	return strings.Join(lines, "\n")
}

const ownerLooksFor = "It looks for a Helm release, an Argo CD or Flux app, or a team label on the workload or its namespace."

// ownerColumnNote is the Owner menu item's note when no listed workload has
// an owner, and whether the column would be all blanks.
func ownerColumnNote(r *vulnResponse) (hint, tip string, blank bool) {
	own := r.Ownership
	if own == nil || own.Unavailable != "" {
		return "", "", false
	}
	unchecked, unknown := len(own.Unchecked) > 0, false
	for _, w := range r.Workloads {
		o := vulnOwnerOf(r, vulnWorkload{Kind: w.Kind, Group: w.Group, Namespace: w.Namespace, Name: w.Name})
		if o == nil {
			continue
		}
		if o.Manager != nil || o.Team != "" {
			return "", "", false
		}
		unchecked = unchecked || o.ManagerUnchecked
		unknown = unknown || o.ManagerUnknown
	}
	switch {
	case unchecked:
		reads := firstNonEmpty(uncheckedReadsText(own.Unchecked), "With your access, Radar couldn't read some of these workloads or the apps their labels name.")
		return "not checked with your access", "Radar couldn't check every place that names an owner for these workloads. " + reads + " " + ownerLooksFor, false
	case unknown:
		return "", "", false
	}
	return "none found", "Radar found no owner for these workloads. " + ownerLooksFor, true
}

// --- Versions and dates ---

// installedLabel is the installed side of an upgrade: more than two versions
// would push the one to move to out of the cell, so they collapse to a count.
func installedLabel(from []string) string {
	if len(from) > 2 {
		return fmt.Sprintf("%d versions", len(from))
	}
	return strings.Join(from, ", ")
}

func daysSince(t time.Time) int { return max(0, int(time.Since(t).Hours()/24)) }

func vulnRowNoun(v vulnBy, n int) string {
	switch v {
	case vulnerabilities.ViewFix:
		return cond(n == 1, "fix matches", "fixes match")
	case vulnerabilities.ViewImage:
		return cond(n == 1, "image matches", "images match")
	case vulnerabilities.ViewCVE:
		return cond(n == 1, "CVE matches", "CVEs match")
	}
	return cond(n == 1, "workload matches", "workloads match")
}

// vulnSortRule says how the view orders its rows.
func vulnSortRule(v vulnBy, kev bool) string {
	first := cond(kev, "rows with a known exploited CVE (CISA KEV) come first, then exposed rows, then", "exposed rows come first, then")
	return "Most severe first. Within each severity, " + first + " those whose exposure is unknown." +
		cond(v == vulnerabilities.ViewWorkload, "", " Then the most exposed workloads, then the most workloads.")
}

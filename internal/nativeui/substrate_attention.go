package nativeui

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

// What needs attention, how much was read, and how the connection to
// Substrate's API stands (the rest of readings.ts, and attention.ts).

// subSubjectAgent is a kagent Agent, the one subject pkg/substrate has no
// constant for.
const subSubjectAgent = "Agent"

func subSeverityLevel(severity string) health.Level {
	switch severity {
	case substrate.SeverityCritical:
		return health.LevelUnhealthy
	case substrate.SeverityAlert:
		return sandboxAlert
	case substrate.SeverityInfo:
		// Expected and still within its budget, such as a drain before its
		// Pod's deadline.
		return health.LevelNeutral
	}
	return health.LevelDegraded
}

var subSeverities = []string{substrate.SeverityCritical, substrate.SeverityAlert, substrate.SeverityWarning, substrate.SeverityInfo}

// subWorstLevel is the worst tone among rows; ok is false when there are none.
func subWorstLevel(rows []substrate.Attention) (level health.Level, ok bool) {
	for _, s := range subSeverities {
		if slices.ContainsFunc(rows, func(r substrate.Attention) bool { return r.Severity == s }) {
			return subSeverityLevel(s), true
		}
	}
	return "", false
}

// subWorseLevel is the worse of two tones. Unknown ranks above healthy: a
// combined reading never looks calmer than a part that could not be read.
func subWorseLevel(a, b health.Level) health.Level {
	if subLevelRank(b) > subLevelRank(a) {
		return b
	}
	return a
}

func subLevelRank(l health.Level) int {
	return slices.Index([]health.Level{health.LevelHealthy, health.LevelNeutral, health.LevelUnknown, health.LevelDegraded, sandboxAlert, health.LevelUnhealthy}, l)
}

const subNodes = "nodes"

// subAttentionArea is the screen a row belongs to, or the nodes.
func subAttentionArea(rule string) string {
	switch rule {
	case substrate.RuleGoldenFailed, substrate.RuleNoMatchingPool, substrate.RuleMissingTemplate:
		return subTemplates
	case substrate.RuleWorkerUnavailable, substrate.RuleWorkerDraining, substrate.RuleWorkerRestarting:
		return subWorkers
	case substrate.RulePoolShort, substrate.RulePoolFull, substrate.RulePoolNoRoom:
		return subPools
	case substrate.RuleNodeUploadsOverdue:
		return subNodes
	}
	return subActors
}

// subTemplateFilter is a template as the /actors query names it.
func subTemplateFilter(r substrate.Ref) string { return r.Atespace + "/" + r.Name }

func subRefText(r substrate.Ref) string { return r.Atespace + " / " + r.Name }

// subSubjectLabel is a subject's words for a link. count is how many actors an
// actor list holds, or 0 where that is not said.
func subSubjectLabel(s substrate.Subject, count int) string {
	switch s.Kind {
	case substrate.SubjectActors:
		switch count {
		case 0:
			return "Show the actors"
		case 1:
			return "Show the actor"
		}
		return fmt.Sprintf("Show the %d actors", count)
	case substrate.SubjectActor, substrate.SubjectActorTemplate:
		return s.Atespace + " / " + s.Name
	case substrate.SubjectWorkerPool, substrate.SubjectPod, substrate.SubjectWorker, subSubjectAgent:
		return s.Namespace + " / " + s.Name
	}
	return s.Name
}

func subSubjectKind(kind string) string {
	switch kind {
	case substrate.SubjectActorTemplate:
		return "Template"
	case substrate.SubjectWorkerPool:
		return "Pool"
	}
	return kind
}

// --- Coverage

// subCoverageInPart: counts over it are lower bounds, and its empty list
// proves nothing.
func subCoverageInPart(c *substrateapi.Coverage) bool {
	return c == nil || c.State != substrateapi.CoverageFull
}

func subCoverageUnread(c *substrateapi.Coverage) bool {
	return c == nil || c.State == substrateapi.CoverageDenied || c.State == substrateapi.CoverageFailed
}

// subCoverageReason is why a kind was not read in full, in a clause.
func subCoverageReason(c *substrateapi.Coverage, noun string) string {
	if c == nil {
		return noun + " were not read"
	}
	after := ""
	if c.Message != "" {
		after = ": " + c.Message
	}
	atespaces := func(list []string) string {
		return cond(len(list) == 1, "atespace ", "atespaces ") + strings.Join(list, ", ")
	}
	switch c.State {
	case substrateapi.CoverageDenied:
		return "Substrate denied permission to list " + noun + after
	case substrateapi.CoverageFailed:
		return noun + " could not be read" + after
	case substrateapi.CoveragePartial:
	default:
		return ""
	}
	switch {
	case c.Code == substrateapi.CodeIncomplete && c.Message != "",
		c.Code == substrateapi.CodeCapExceeded && c.Cap == 0 && c.Count == nil && c.Message != "":
		return c.Message
	case c.Code == substrateapi.CodeCapExceeded:
		n := "few"
		if c.Cap > 0 {
			n = strconv.Itoa(c.Cap)
		} else if c.Count != nil {
			n = strconv.Itoa(*c.Count)
		}
		return "Radar read the first " + n + " " + noun + " and stopped there"
	case c.Code == substrateapi.CodeScoped:
		return "Substrate would not list atespaces, so Radar read only " + cmp.Or(strings.Join(c.ReadAtespaces, ", "), "the atespaces set in the connection") + "; others are unknown"
	case len(c.UnreadAtespaces) > 0:
		return "Radar ran out of time before reading " + atespaces(c.UnreadAtespaces)
	case len(c.DeniedAtespaces) > 0:
		return "Substrate denied " + atespaces(c.DeniedAtespaces)
	}
	return "some " + noun + " could not be read"
}

// --- The connection

// subTier is what a state of the connection to Substrate's API means, and
// what to do about it.
type subTier struct {
	Title, Detail, NextStep string
	// Command checks or does the next step.
	Command string
	Level   health.Level
}

var subTierByCode = map[string]subTier{
	substrateapi.CodeNotConfigured: {Title: "Not connected", Level: health.LevelUnknown, NextStep: "Choose who Radar reads Substrate as, in Settings → Agent Substrate."},
	substrateapi.CodeTargetChanged: {Title: "Saved for another cluster", Level: health.LevelUnknown,
		Detail:   "The connection was saved while this context pointed at another cluster, so Radar does not use it here.",
		NextStep: "Review it in Settings → Agent Substrate."},
	substrateapi.CodeSharedRadar: {Title: "Needs sign-in", Level: health.LevelUnknown,
		Detail:   "This Radar is shared without sign-in, so it can’t tell who is asking and doesn’t read Substrate’s API.",
		NextStep: "Turn on sign-in for this Radar; then each person sees what their own Kubernetes access allows."},
	substrateapi.CodeAPIDisabled: {Title: "Turned off for this Radar", Level: health.LevelUnknown,
		Detail:   "The operator turned off reading Substrate’s API here.",
		NextStep: "Ask your operator to set substrate.api.enabled in Radar’s Helm values."},
	substrateapi.CodeMintDenied: {Title: "Couldn’t create the shared identity’s token", Level: health.LevelUnhealthy,
		Detail:   "Radar needs Kubernetes credentials that can create a token for ate-system/ate-client.",
		NextStep: "Check your Kubernetes credentials. If Kubernetes denied the token request, ask a cluster admin for create on serviceaccounts/token for ate-client in ate-system.",
		Command:  "kubectl auth can-i create serviceaccounts/ate-client --subresource=token -n ate-system"},
	substrateapi.CodeUserTokenRequired: {Title: "Sign-in token required", Level: health.LevelUnhealthy},
	substrateapi.CodeNotInstalled: {Title: "API server not found", Level: health.LevelUnknown,
		NextStep: "Check that Substrate’s API server runs as Service ate-system/api, or set its endpoint in Settings → Agent Substrate, under Advanced."},
	substrateapi.CodeTLS: {Title: "TLS check failed", Level: health.LevelUnhealthy,
		NextStep: "Check the CA file and server name in Settings → Agent Substrate, under Advanced, or that the cluster’s trust bundle for Substrate exists."},
	substrateapi.CodeUnreachable: {Title: "API server unreachable", Level: health.LevelUnhealthy,
		NextStep: "Check that the API server’s Pods are running, then retry; with a custom endpoint, check it is reachable from this machine."},
	substrateapi.CodeUnauthenticated: {Title: "Substrate rejected the identity", Level: health.LevelUnhealthy, NextStep: "Check that the token is current, or choose another identity."},
	substrateapi.CodeDenied: {Title: "Substrate denied the read", Level: health.LevelUnhealthy,
		NextStep: "Ask a Substrate owner to grant this identity the viewer role, or choose another identity."},
	substrateapi.CodeSettingsFile: {Title: "Radar couldn’t read its saved connection", Level: health.LevelUnhealthy,
		NextStep: "Check that ~/.radar/substrate.json is readable, then choose the identity again."},
	substrateapi.CodeInvalidSettings: {Title: "The connection settings are invalid", Level: health.LevelUnhealthy,
		NextStep: "Check the token file and CA file paths, then save again."},
	substrateapi.CodeContextChanged: {Title: "The connection changed during the read", Level: health.LevelUnknown, NextStep: "Retry: Radar reads again through the new connection."},
	substrateapi.CodeFailed:         {Title: "Reading Substrate failed", Level: health.LevelUnhealthy, NextStep: "Retry; if it keeps failing, read the API server’s log."},
}

// subTierAsCaller are the same codes for a signed-in person on a shared Radar,
// who has no connection to edit: the steps name what they can ask for. The
// server's reason follows the detail, where there is one to add.
var subTierAsCaller = map[string]subTier{
	substrateapi.CodeNotInstalled: {Title: "Substrate isn’t installed here", Level: health.LevelUnknown,
		Detail:   "Substrate’s shared client identity (ate-system/ate-client) doesn’t exist here.",
		NextStep: "Check that Substrate is installed in ate-system.", Command: "kubectl -n ate-system get sa ate-client"},
	substrateapi.CodeTLS: {Title: "Radar couldn’t verify Substrate’s API server", Level: health.LevelUnhealthy,
		Detail:   "Radar couldn’t verify {endpoint} from inside the cluster.",
		NextStep: "Ask your operator to check the certificate Radar trusts for it: the cluster’s trust bundle for Substrate, or the substrate.api.caConfigMap and serverName Helm values."},
	substrateapi.CodeUnreachable: {Title: "Radar couldn’t reach Substrate’s API server", Level: health.LevelUnhealthy,
		Detail:   "Radar couldn’t reach {endpoint} from inside the cluster.",
		NextStep: "Check that Substrate’s API server Pods are running.", Command: "kubectl -n ate-system get pods"},
	substrateapi.CodeUnauthenticated: {Title: "Substrate didn’t accept the shared identity’s token", Level: health.LevelUnhealthy,
		Detail:   "Substrate didn’t accept the token Radar created for ate-system/ate-client: it checks who issued a token and for which audience, before any role.",
		NextStep: "Ask a Substrate operator to check that its API server trusts this cluster’s ServiceAccount tokens for the audience api.ate-system.svc. A role grant won’t fix this."},
	substrateapi.CodeDenied: {Title: "Substrate refused the shared identity", Level: health.LevelUnhealthy,
		Detail:   "Substrate denied ate-system/ate-client the read: it isn’t granted in this install.",
		NextStep: "Ask a Substrate operator to grant it the viewer role; until then, this Radar can’t read Substrate as it stands."},
}

func subConnected(t substrateapi.APITier) bool { return t.State == "connected" }

func subTierReading(t substrateapi.APITier) subTier {
	switch t.State {
	case "connected":
		return subTier{Title: "Connected", Level: health.LevelHealthy}
	case "connecting":
		return subTier{Title: "Connecting", Detail: "The connection is saved; Radar is reading Substrate’s API for the first time.", Level: health.LevelUnknown}
	}
	if t.Identity != nil && t.Identity.Mode == "sharedAsCaller" {
		if r, ok := subTierAsCaller[t.Code]; ok {
			r.Detail = strings.ReplaceAll(r.Detail, "{endpoint}", cmp.Or(t.Endpoint, "Substrate’s API server"))
			if t.Reason != "" && t.Code != substrateapi.CodeNotInstalled {
				r.Detail += " " + t.Reason
			}
			return r
		}
	}
	code := t.Code
	if code == "" && t.State == "notConfigured" {
		code = t.State
	}
	if r, ok := subTierByCode[code]; ok {
		r.Detail = cmp.Or(t.Reason, r.Detail, "Radar has not read Substrate’s API.")
		return r
	}
	return subTier{Title: "Not read", Level: health.LevelUnknown, Detail: cmp.Or(t.Reason, "Radar has not read Substrate’s API.")}
}

// subDefinitive says a failure ends a detail read for good: the object is
// gone, access was taken away, or the connection no longer stands. A page then
// shows the failure, not the last answer it kept.
func subDefinitive(err error) bool {
	return slices.Contains([]string{substrateapi.CodeNotFound, substrateapi.CodeDenied, substrateapi.CodeMintDenied, substrateapi.CodeUserTokenRequired,
		substrateapi.CodeUnauthenticated, substrateapi.CodeNotConfigured, substrateapi.CodeSharedRadar, substrateapi.CodeAPIDisabled, substrateapi.CodeTargetChanged}, errorCode(err))
}

// --- Words and numbers

// subSplitReading is a reading's first sentence and the rest, which waits for
// Details: a row never shows a sentence cut off.
func subSplitReading(reading string) (first, rest string) {
	m := subSentenceEnd.FindStringIndex(reading)
	if m == nil {
		return reading, ""
	}
	return reading[:m[0]+1], strings.TrimSpace(reading[m[1]-1:])
}

func subSentences(text string) []string {
	var out []string
	for text = strings.TrimSpace(text); text != ""; {
		first, rest := subSplitReading(text)
		out, text = append(out, first), rest
	}
	return out
}

var (
	// A sentence ends before a capital or a digit, so "e.g. x" stays whole.
	subSentenceEnd = regexp.MustCompile(`[.!?]\s+[A-Z0-9]`)
	subWordSplit   = regexp.MustCompile(`[^a-z0-9’']+`)
	subReasonCode  = regexp.MustCompile(`^[A-Z][A-Za-z]+:\s+`)
	subStopWords   = map[string]bool{"a": true, "an": true, "the": true, "on": true, "of": true, "to": true, "it": true, "its": true, "is": true,
		"and": true, "or": true, "in": true, "for": true, "only": true, "also": true, "so": true}
)

func subWords(s string) []string {
	return slices.DeleteFunc(subWordSplit.Split(strings.ToLower(s), -1), func(w string) bool { return w == "" || subStopWords[w] })
}

// subWithoutRepeats is a reading without the sentences its next step already
// says, so a banner states each fact once. A sentence counts as said when
// nearly all of its words are in the step, however the step words it.
func subWithoutRepeats(reading, nextStep string) string {
	if reading == "" || nextStep == "" {
		return reading
	}
	step := map[string]bool{}
	for _, w := range subWords(nextStep) {
		step[w] = true
	}
	var kept []string
	for _, s := range subSentences(reading) {
		words, said := subWords(s), 0
		for _, w := range words {
			if step[w] {
				said++
			}
		}
		if len(words) < 3 || float64(said)/float64(len(words)) < 0.85 {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, " ")
}

// subWithoutCode drops the reason code a Kubernetes-style message leads with
// ("GoldenActorCrashed: …"): the words after it say the same, plainly.
func subWithoutCode(message string) string { return subReasonCode.ReplaceAllString(message, "") }

// subBytes is bytes as Kubernetes writes them: 2Gi, 512Mi.
func subBytes(n int64) string {
	v, i := float64(n), 0
	units := []string{"", "Ki", "Mi", "Gi", "Ti"}
	for v >= 1024 && i < len(units)-1 {
		v, i = v/1024, i+1
	}
	return trimFloat(v) + units[i]
}

// subCPU is millicores as Kubernetes writes them: 2, 500m.
func subCPU(milli int64) string {
	if milli%1000 == 0 {
		return strconv.FormatInt(milli/1000, 10)
	}
	return strconv.FormatInt(milli, 10) + "m"
}

func subDuration(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d >= time.Second:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return "<1s"
}

// subLocalTime is the local date and time to the second, for a tooltip beside a
// relative time.
func subLocalTime(t time.Time) string { return t.Local().Format("Jan 2, 15:04:05") }

// subRelativeTime is "12m ago", or "in 12m" for a time ahead.
func subRelativeTime(t, now time.Time) string {
	s := math.Round(t.Sub(now).Seconds())
	switch {
	case s > 60:
		return "in " + subDuration(time.Duration(s)*time.Second)
	case s > -5:
		return "just now"
	}
	return subDuration(time.Duration(-s)*time.Second) + " ago"
}

// --- The sidebar's counts

// subAreaUnread is why what an area's rules read was not read in full; empty
// when it was.
func subAreaUnread(w *substrateWorkspace, area string) string {
	connected := subConnected(w.APITier)
	cov := w.Coverage.SnapshotCoverage
	if cov == nil {
		cov = &substrateapi.SnapshotCoverage{}
	}
	noPools := coverageIncomplete(w.Coverage.Pools.State)
	const pools = "some WorkerPools could not be read"
	part := func(list ...*substrateapi.Coverage) string {
		if slices.ContainsFunc(list, subCoverageInPart) {
			return "some " + area + " could not be read"
		}
		return ""
	}
	if area == subPools || area == subNodes {
		// Pool rows join Kubernetes' WorkerPools with Substrate's workers.
		switch {
		case noPools:
			return pools
		case !connected || subCoverageInPart(&cov.Workers):
			return "Substrate’s workers were not read"
		}
		return ""
	}
	if !connected {
		return "Radar is not connected to Substrate’s API"
	}
	switch area {
	case subActors:
		return part(&cov.Actors, &cov.Workers)
	case subTemplates:
		if noPools || w.Summary.Templates == nil || w.Summary.Templates.NoMatchingPool == nil {
			return pools
		}
		return part(&cov.Templates, &cov.Actors, &cov.Workers)
	}
	return part(&cov.Workers, &cov.Actors)
}

// sbScreenSubstrateCounts are the findings across Agent Substrate, and the objects that need
// attention on each of its screens.
func sbScreenSubstrateCounts(w substrateWorkspace) (*sbScreenCount, map[string]*sbScreenCount) {
	count := func(n *int, why, one, many string) *sbScreenCount {
		switch {
		case why != "" && (n == nil || *n == 0):
			return &sbScreenCount{lower: true, title: "Unknown: " + why + ", so nothing found does not mean nothing needs attention."}
		case n == nil:
			return &sbScreenCount{lower: true, title: "The attention count was not reported."}
		case why != "":
			return &sbScreenCount{n: n, lower: true, title: "At least " + plural(*n, one, many) + ". " + sandboxCapital(why) + ", so there may be more."}
		}
		return &sbScreenCount{n: n, title: plural(*n, one, many) + "."}
	}
	findings := 0
	distinct := map[string]map[string]bool{subWorkers: {}, subPools: {}}
	for _, r := range w.NeedsAttention {
		// An info row is expected and still within its budget.
		if r.Severity == substrate.SeverityInfo {
			continue
		}
		findings++
		switch area := subAttentionArea(r.Rule); area {
		case subWorkers:
			distinct[area][r.ID] = true
		case subPools:
			distinct[area][sbScreenSubjectKey(r.Subject)] = true
		}
	}
	var actors, templates *int
	if s := w.Summary.Actors; s != nil {
		actors = &s.AttentionCount
	}
	if s := w.Summary.Templates; s != nil {
		templates = &s.AttentionCount
	}
	workers, pools := len(distinct[subWorkers]), len(distinct[subPools])
	screens := map[string]*sbScreenCount{}
	unread := ""
	for _, k := range []struct {
		area, noun string
		n          *int
	}{{subActors, "actor", actors}, {subTemplates, "template", templates}, {subWorkers, "worker", &workers}, {subPools, "pool", &pools}} {
		why := subAreaUnread(&w, k.area)
		unread = cmp.Or(unread, why)
		screens[k.area] = count(k.n, why, k.noun+" needs attention", k.noun+"s need attention")
	}
	return count(&findings, unread, "finding needs attention in Overview", "findings need attention in Overview"), screens
}

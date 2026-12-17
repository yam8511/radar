package nativeui

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/skyhook-io/radar/pkg/agentsandbox"
	"github.com/skyhook-io/radar/pkg/health"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// How Agent Sandbox objects read, shared by the lists, the Overview and the
// objects' own pages (web/src/components/agentsandbox/labels.ts).

// sandboxAlert is the web UI's orange step between degraded and unhealthy,
// which pkg/health does not have.
const sandboxAlert health.Level = "alert"

// sandboxReading is one object's state: the raw reason, which filters match,
// and how much it needs attention.
type sandboxReading struct {
	Text  string
	Level health.Level
}

// sandboxReadingOf reads a Sandbox, SandboxClaim or SandboxWarmPool. A Pod the
// scheduler can't place reads as an alert, as in the web UI.
func sandboxReadingOf(u *unstructured.Unstructured) sandboxReading {
	if u.GetKind() == "SandboxWarmPool" {
		v := agentsandbox.ReadWarmPool(u)
		return sandboxReading{v.Reason, v.Level}
	}
	v := health.AgentSandbox(u)
	r := sandboxReading{v.Reason, v.Level}
	if r.Level == health.LevelDegraded && str(conditionOf(u.Object, "Ready"), "reason") == "DependenciesNotReady" {
		if s := conditionOf(u.Object, "PodScheduled"); str(s, "status") == "False" && str(s, "reason") == r.Text {
			r.Level = sandboxAlert
		}
	}
	return r
}

// sandboxReadingMessage is the controller's message behind a reading, unless
// it is healthy.
func sandboxReadingMessage(u *unstructured.Unstructured) string {
	if u.GetKind() == "SandboxWarmPool" {
		return ""
	}
	v := health.AgentSandbox(u)
	if v.Level == health.LevelHealthy {
		return ""
	}
	if v.Message != "" {
		return strings.TrimSpace(v.Message)
	}
	return strings.TrimSpace(str(conditionOf(u.Object, "Ready"), "message"))
}

// sandboxReasonLabels mirror pkg/agentsandbox's failureTitles and claimTitles,
// so a badge and its Needs attention title agree.
var sandboxReasonLabels = map[string]string{
	"ImagePullBackOff":           "Image can’t be pulled",
	"ErrImagePull":               "Image can’t be pulled",
	"InvalidImageName":           "Image name is invalid",
	"CrashLoopBackOff":           "Container keeps crashing",
	"CreateContainerConfigError": "Container can’t be configured",
	"PodFailed":                  "Pod failed",
	"InvalidConfiguration":       "Invalid configuration",
	"MultiplePods":               "More than one Pod matches",
	"WarmPoolNotFound":           "Warm pool not found",
	"TemplateNotFound":           "Template not found",
	"InvalidMetadata":            "Invalid Pod metadata",
	"EnvVarsInjectionRejected":   "Environment variables rejected",
	"VolumeClaimTemplatesError":  "Volume claim templates rejected",
	"SandboxMissing":             "Its Sandbox is gone",
	"ReconcilerError":            "Controller can’t reconcile it",
	"Unschedulable":              "Can’t schedule",
}

// sandboxReadingLabel puts a reading in plain words, with the raw reason when
// they differ from it.
func sandboxReadingLabel(text string) (label, reason string) {
	if l, ok := sandboxReasonLabels[text]; ok {
		return l, text
	}
	return text, ""
}

// sandboxBadge is a reading as a badge.
type sandboxBadge struct {
	Label, Tip string
	Level      health.Level
}

// sandboxReadingBadge colors a reading by level, the severity of its Needs
// attention row, or by its own when there is none.
func sandboxReadingBadge(r sandboxReading, level health.Level) sandboxBadge {
	label, reason := sandboxReadingLabel(r.Text)
	b := sandboxBadge{Label: label, Level: level}
	if level == "" {
		b.Level = r.Level
	}
	if reason != "" {
		b.Tip = "Reason: " + reason
	}
	return b
}

const sandboxBelowTarget = "Reserve below target"

// sandboxWarmPoolBadge is one verdict for a warm pool, on every screen.
func sandboxWarmPoolBadge(pool *unstructured.Unstructured, s *sandboxServer) sandboxBadge {
	key := sandboxObjectKey("SandboxWarmPool", pool.GetNamespace(), pool.GetName())
	b := sandboxReadingBadge(sandboxReadingOf(pool), s.tone(key))
	row := s.row(key)
	if row == nil {
		return b
	}
	switch row.Rule {
	case agentsandbox.RuleTemplateMissing:
		b.Label, b.Tip = "Template not found", orDefault(row.Reading, "The SandboxTemplate this warm pool names does not exist")
	case agentsandbox.RuleReserveBelowTarget:
		b.Label, b.Tip = sandboxBelowTarget, orDefault(row.Reading, "Warm reserve is below target")
		if row.RawDetailSource == agentsandbox.DetailScheduler {
			b.Tip = "Warm reserve is below target because the scheduler can’t place its sandboxes"
		}
	}
	return b
}

// sandboxServer is what the server's summary says about the objects shown, by
// sandboxObjectKey. A nil one knows nothing, and the objects' own readings
// stand.
type sandboxServer struct {
	rows  map[string]*agentsandbox.Attention
	pools map[string]*agentsandbox.WarmPoolRow
	// attention holds the objects of each list's Needs attention segment, which
	// unlike rows no cap cuts short.
	attention map[string]bool
	sidebar   agentsandbox.Sidebar
}

func sandboxObjectKey(kind, namespace, name string) string {
	return kind + "/" + namespace + "/" + name
}

func sandboxServerReadings(w *sandboxWorkspace) *sandboxServer {
	if w == nil {
		return nil
	}
	s := &sandboxServer{rows: map[string]*agentsandbox.Attention{}, pools: map[string]*agentsandbox.WarmPoolRow{}, attention: map[string]bool{}, sidebar: w.Sidebar}
	for i := range w.Attention {
		a := &w.Attention[i]
		s.rows[sandboxObjectKey(a.Subject.Kind, a.Subject.Namespace, a.Subject.Name)] = a
	}
	for i := range w.WarmPools {
		p := &w.WarmPools[i]
		s.pools[sandboxObjectKey("SandboxWarmPool", p.Namespace, p.Name)] = p
	}
	for kind, keys := range map[string][]string{"Sandbox": w.AttentionObjects.Sandboxes, "SandboxClaim": w.AttentionObjects.Claims, "SandboxWarmPool": w.AttentionObjects.WarmPools} {
		for _, k := range keys {
			s.attention[kind+"/"+k] = true
		}
	}
	return s
}

// row is the Needs attention row about an object, nil when there is none.
func (s *sandboxServer) row(key string) *agentsandbox.Attention {
	if s == nil {
		return nil
	}
	return s.rows[key]
}

// tone is the severity of an object's row, empty when it has none.
func (s *sandboxServer) tone(key string) health.Level {
	if a := s.row(key); a != nil {
		return sandboxSeverityLevel(a.Severity)
	}
	return ""
}

func (s *sandboxServer) pool(key string) *agentsandbox.WarmPoolRow {
	if s == nil {
		return nil
	}
	return s.pools[key]
}

func sandboxSeverityLevel(s agentsandbox.Severity) health.Level {
	switch s {
	case agentsandbox.SeverityCritical:
		return health.LevelUnhealthy
	case agentsandbox.SeverityAlert:
		return sandboxAlert
	}
	return health.LevelDegraded
}

func sandboxCapital(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// sandboxSchedulerReason is the scheduler's verdict on a row in plain words,
// with its own message; both are empty when the scheduler isn't its source.
func sandboxSchedulerReason(a *agentsandbox.Attention) (plain, raw string) {
	if a == nil || a.RawDetailSource != agentsandbox.DetailScheduler || a.RawDetail == "" {
		return "", ""
	}
	if plain = pgScreenSchedulerCause(a.RawDetail); plain == "" {
		return "", ""
	}
	return sandboxCapital(plain), a.RawDetail
}

// sandboxNotReadyMembers are the sandboxes a warm pool's reserve row names as
// not ready.
func sandboxNotReadyMembers(a *agentsandbox.Attention) []agentsandbox.Ref {
	if a == nil || a.Rule != agentsandbox.RuleReserveBelowTarget || a.Related == nil {
		return nil
	}
	var out []agentsandbox.Ref
	for _, r := range a.Related.Refs {
		if r.Kind == "Sandbox" {
			out = append(out, r)
		}
	}
	return out
}

var (
	sandboxPendingPrefix = regexp.MustCompile(`(?i)^Pod exists with phase:\s*Pending;\s*`)
	sandboxNotLetters    = regexp.MustCompile(`[^a-z]`)
)

// sandboxStateMessage is the one readable reason under a reading in a list; a
// settled state needs none.
func sandboxStateMessage(u *unstructured.Unstructured, r sandboxReading) string {
	if r.Level == health.LevelHealthy || r.Level == health.LevelNeutral {
		return ""
	}
	if s := conditionOf(u.Object, "PodScheduled"); str(s, "status") == "False" && str(s, "reason") == r.Text {
		if plain := pgScreenSchedulerCause(str(s, "message")); plain != "" {
			return sandboxCapital(plain)
		}
	}
	switch r.Text {
	case "Suspension blocked":
		if pod := health.AgentSandboxPodName(u); pod != "" {
			return `Conflicting Pod "` + pod + `" is not owned by this Sandbox`
		}
		return "Conflicting Pod is not owned by this Sandbox"
	case "PodFailed":
		return "Pod exited with failure."
	}
	letters := func(s string) string { return sandboxNotLetters.ReplaceAllString(strings.ToLower(s), "") }
	message := sandboxReadingMessage(u)
	if message == "" || letters(message) == letters(r.Text) {
		return ""
	}
	return orDefault(sandboxCapital(sandboxPendingPrefix.ReplaceAllString(message, "")), message)
}

// sandboxRequestedMode is the operating mode asked for, only where the state
// hasn't caught up with it.
func sandboxRequestedMode(u *unstructured.Unstructured, r sandboxReading) string {
	mode := orDefault(str(u.Object, "spec", "operatingMode"), "Running")
	switch {
	case mode == "Suspended" && r.Text != "Suspended" && r.Text != "Suspending" && r.Text != "Suspension blocked":
		return "suspended"
	case mode != "Suspended" && (r.Text == "Suspended" || r.Text == "Suspending"):
		return strings.ToLower(mode)
	}
	return ""
}

// sandboxSpan is a duration in its largest whole unit, as every Agent Sandbox
// screen says one.
func sandboxSpan(d time.Duration) string { return shortSpan(d) }

// sandboxExpiryWords is "expires in 12m" or "expired 2h ago", empty when the
// object sets no expiry.
func sandboxExpiryWords(u *unstructured.Unstructured, now time.Time) (text string, at time.Time) {
	at, ok := agentsandbox.ExpiryTime(u)
	if !ok {
		return "", time.Time{}
	}
	if at.Before(now) {
		return "expired " + sandboxSpan(now.Sub(at)) + " ago", at
	}
	return "expires in " + sandboxSpan(at.Sub(now)), at
}

// sandboxTTLWords is a claim's ttlSecondsAfterFinished while it has not
// finished, so its expiry has no date yet: "1h after it finishes".
func sandboxTTLWords(u *unstructured.Unstructured) string {
	ttl, ok := num(u.Object, "spec", "lifecycle", "ttlSecondsAfterFinished")
	if !ok || str(conditionOf(u.Object, "Finished"), "status") == "True" {
		return ""
	}
	in := func(unit float64, name string) string {
		return fmt.Sprintf("%d%s after it finishes", int(math.Round(float64(ttl)/unit)), name)
	}
	switch {
	case ttl < 60:
		return in(1, "s")
	case ttl < 3600:
		return in(60, "m")
	case ttl < 86400:
		return in(3600, "h")
	}
	return in(86400, "d")
}

// sandboxAttentionDetail is a row's reading, the scheduler's verdict put
// plainly, and for a slow state that it is an advisory Radar's Issues do not
// raise yet. The caveat is not part of it.
func sandboxAttentionDetail(a agentsandbox.Attention) string {
	var parts []string
	if a.Reading != "" {
		parts = append(parts, a.Reading)
	}
	if a.RawDetailSource == agentsandbox.DetailScheduler {
		if plain := pgScreenSchedulerCause(a.RawDetail); plain != "" {
			parts = append(parts, "Scheduler: "+plain+".")
		}
	}
	if a.Rule == agentsandbox.RuleSlow {
		parts = append(parts, "Radar’s Issues raise it after 30 minutes.")
	}
	return strings.Join(parts, " ")
}

// sandboxCalloutDetail is the text of a row shown as a callout, which has no
// place of its own for the caveat.
func sandboxCalloutDetail(a agentsandbox.Attention) string {
	return strings.TrimSpace(a.Caveat + " " + sandboxAttentionDetail(a))
}

// sandboxAge is how long a row's state has lasted. Kubernetes keeps a
// condition's transition time when only its reason changes, so the state began
// no earlier than since: an upper bound, rounded up. The controller's
// Available flip is exact.
func sandboxAge(a agentsandbox.Attention, now time.Time) (text, tip string) {
	if a.Since == nil || !now.After(*a.Since) {
		return "", ""
	}
	d := now.Sub(*a.Since)
	if a.Rule == agentsandbox.RuleControllerNotRunning {
		return "for " + sandboxSpan(d), "Not running for " + sandboxSpan(d) + ", since its Available condition turned False."
	}
	up := ceilingDuration(d)
	return "up to " + up + " ago", "Began up to " + up + " ago. Radar sees when the condition last changed; Kubernetes keeps that time when only the reason changes, so this state may have begun later."
}

// ceilingDuration rounds a duration up to its unit, since it is shown as
// an upper bound: 90 minutes is "1h 30m", a day and a bit is "1d 2h".
func ceilingDuration(d time.Duration) string {
	up := func(unit time.Duration) time.Duration {
		return time.Duration(math.Ceil(float64(d)/float64(unit))) * unit
	}
	switch {
	case d < time.Minute:
		return sandboxSpan(up(time.Second))
	case d < time.Hour:
		return sandboxSpan(up(time.Minute))
	}
	r := up(time.Minute)
	if d >= 24*time.Hour {
		r = up(time.Hour)
	}
	return strings.TrimSuffix(strings.TrimSuffix(longSpan(r), " 0m"), " 0h")
}

// ---- Drawing

// sandboxInk is the color a level's text reads in.
func sandboxInk(p *palette, l health.Level) ui.Color {
	switch l {
	case health.LevelHealthy, health.LevelDegraded, health.LevelUnhealthy:
		return toneInk(p, levelTone(l))
	case sandboxAlert:
		return p.Alert
	case health.LevelNeutral:
		return p.Text2
	}
	return p.Text3
}

// sandboxDot is a level's dot, hollow for what is not known.
func sandboxDot(c *ui.Context, p *palette, l health.Level) ui.Element {
	d := cnpgDot(c, p, fact{Tone: levelTone(l), Unknown: l == health.LevelUnknown})
	if l == sandboxAlert {
		d.Background(p.Alert)
	}
	return d
}

var sandboxAlertBadge = tailwindBadge(0xffedd5, 0x9a3412, 0xfdba74, 0x431407, 0xfb923c, 0xc2410c)

func (b sandboxBadge) draw(c *ui.Context) ui.Element {
	e := webBadge(c, b.Label, levelTone(b.Level))
	if b.Level == sandboxAlert {
		k := sandboxAlertBadge[0]
		if theme.TokensOf(c).Dark {
			k = sandboxAlertBadge[1]
		}
		e.Background(k.bg).TextColor(k.fg).Border(0.5, k.border)
	}
	if b.Tip != "" {
		e.Tooltip(b.Tip)
	}
	return e
}

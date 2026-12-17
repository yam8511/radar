package nativeui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/substrate"
)

func TestSubActorReading(t *testing.T) {
	now := time.Now()
	long, short := now.Add(-substrate.StuckAfter-time.Minute), now.Add(-time.Minute)
	for _, x := range []struct {
		state  string
		impact string
		at     time.Time
		label  string
		level  health.Level
	}{
		{substrate.StateRunning, "", long, "Running", health.LevelHealthy},
		{substrate.StateRunning, substrate.ImpactUnavailable, long, "Running · worker unavailable", sandboxAlert},
		{substrate.StateRunning, substrate.ImpactRestarted, long, "Running · sandbox lost", health.LevelUnhealthy},
		{substrate.StateRunning, substrate.ImpactDraining, long, "Running · worker draining", health.LevelDegraded},
		{substrate.StateCrashed, substrate.ImpactDraining, long, "Crashed", health.LevelUnhealthy},
		{substrate.StateSuspending, "", long, "Suspending · stuck", health.LevelDegraded},
		{substrate.StateSuspending, "", short, "Suspending", health.LevelNeutral},
		{substrate.StateSuspending, "", time.Time{}, "Suspending", health.LevelNeutral},
		{substrate.StateSuspended, "", long, "Suspended", health.LevelUnknown},
		{"hibernating", "", long, "hibernating", health.LevelUnknown},
	} {
		var impact *substrate.WorkerImpact
		if x.impact != "" {
			impact = &substrate.WorkerImpact{Kind: x.impact, Reading: "why"}
		}
		if r := subActorReading(x.state, impact, x.at, now); r.Label != x.label || r.Level != x.level {
			t.Errorf("%s/%s: %+v", x.state, x.impact, r)
		}
	}
}

func TestSubStateFill(t *testing.T) {
	p := paletteFor(false)
	if subActorStateFill(p, substrate.StateSuspended) == subActorStateFill(p, substrate.StateUnknown) {
		t.Error("an actor Radar can't place is drawn as one at rest")
	}
}

func TestSubStateExtra(t *testing.T) {
	for _, x := range [][3]string{{"suspended", "Suspended for 36m", "for 36m"}, {"suspended", "Suspended", ""}, {"suspended", "Upload pending for 36m", "upload pending for 36m"},
		{"crashed", "OOM killed", "OOM killed"}, {"running", "", ""}} {
		if got := subStateExtra(x[0], x[1]); got != x[2] {
			t.Errorf("%q: %q", x[1], got)
		}
	}
}

func TestSubResume(t *testing.T) {
	r := substrate.ActorRow{ResumeGeneration: 3, NewestSnapshot: &substrate.Snapshot{Generation: 4}}
	r.Resume.With = substrate.ResumeMemory
	if got := subResumeText(&r); got != "resumes from gen 3: resumes where it left off" {
		t.Error(got)
	}
	if got := subResumeSentence(&r); !strings.HasSuffix(got, "It resumes from generation 3: the newest is not stored yet.") {
		t.Error(got)
	}
	r.Resume.Condition, r.NewestSnapshot.Generation = substrate.ConditionCompatibleRuntime, 3
	if got := subResumeText(&r); got != "resumes where it left off on a compatible runtime" {
		t.Error(got)
	}
	r.ResumeGeneration = 0
	if got := subResumeSentence(&r); got != "Boots fresh: there is no snapshot to resume from." {
		t.Error(got)
	}
}

func TestSubPoolReading(t *testing.T) {
	desired := int64(3)
	k := &substrate.Pool{Desired: &desired, Health: "healthy", HealthReason: "Progressing"}
	r := substrate.PoolRow{Capacity: substrate.CapacityShort, Kubernetes: k, Placement: &substrate.Placement{Complete: true, Workers: substrate.WorkerCounts{Active: 1}}}
	if x := subPoolReading(&r, nil); x.Label != "Short of workers · 1 of 3 active" || x.Level != health.LevelDegraded || x.Kubernetes != "Progressing" {
		t.Errorf("%+v", x)
	}
	if x := subPoolReading(&r, &substrate.Attention{Severity: substrate.SeverityCritical}); x.Level != health.LevelUnhealthy {
		t.Errorf("the finding's tone is lost: %+v", x)
	}
	k.Health, k.HealthReason, k.HealthDetail = "degraded", "SandboxConfigNotFound", "no config"
	if x := subPoolReading(&r, nil); x.Label != "Sandbox configuration missing" || !x.Controller {
		t.Errorf("%+v", x)
	}
	if x := subPoolReading(&r, &substrate.Attention{Severity: substrate.SeverityAlert}); x.Controller {
		t.Errorf("a calmer Kubernetes verdict hides an alert: %+v", x)
	}
	free := substrate.PoolRow{Capacity: substrate.CapacityFree, Placement: &substrate.Placement{}, Kubernetes: &substrate.Pool{Health: "healthy"}}
	if x := subPoolReading(&free, nil); x.Level != health.LevelUnknown {
		t.Errorf("a partial read calls the pool healthy: %+v", x)
	}
	if x := subPoolReading(&substrate.PoolRow{Capacity: substrate.CapacityNoRoom, Lacking: substrate.LackingMemory}, nil); x.Label != "No memory left for an actor" {
		t.Error(x.Label)
	}
}

func TestSubWorkerReading(t *testing.T) {
	lost := 2
	for _, x := range []struct {
		state string
		ws    *substrate.WorkerReading
		find  string
		label string
		level health.Level
	}{
		{substrate.WorkerActive, nil, "", "Active", health.LevelHealthy},
		{substrate.WorkerActive, &substrate.WorkerReading{Kind: substrate.WorkerReconciling}, "", "Active · reconciling", health.LevelDegraded},
		{substrate.WorkerActive, &substrate.WorkerReading{Kind: substrate.WorkerReconciling, Lost: &lost}, "", "Active · reconciling", health.LevelUnhealthy},
		{substrate.WorkerDraining, nil, "", "Draining", health.LevelNeutral},
		{substrate.WorkerDraining, nil, substrate.SeverityAlert, "Draining", sandboxAlert},
		{substrate.WorkerUnavailable, nil, "", "Unavailable", sandboxAlert},
		{"", nil, "", "Unknown", health.LevelUnknown},
	} {
		if r := subWorkerReading(x.state, x.ws, x.find); r.Label != x.label || r.Level != x.level {
			t.Errorf("%+v: %+v", x, r)
		}
	}
}

func TestSubCoverageReason(t *testing.T) {
	n := 12
	for want, c := range map[string]*substrateapi.Coverage{
		"actors were not read": nil,
		"":                     {State: "full"},
		"Substrate denied permission to list actors: no":                                                                 {State: "denied", Message: "no"},
		"Radar read the first 500 actors and stopped there":                                                              {State: "partial", Code: "capExceeded", Cap: 500},
		"Radar read the first 12 actors and stopped there":                                                               {State: "partial", Code: "capExceeded", Count: &n},
		"Substrate would not list atespaces, so Radar read only a, b; others are unknown":                                {State: "partial", Code: "scoped", ReadAtespaces: []string{"a", "b"}},
		"Substrate would not list atespaces, so Radar read only the atespaces set in the connection; others are unknown": {State: "partial", Code: "scoped"},
		"Radar ran out of time before reading atespace x":                                                                {State: "partial", UnreadAtespaces: []string{"x"}},
		"Substrate denied atespaces x, y":                                                                                {State: "partial", DeniedAtespaces: []string{"x", "y"}},
		"some actors could not be read":                                                                                  {State: "partial"},
	} {
		if got := subCoverageReason(c, "actors"); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestSubCoverageText(t *testing.T) {
	cov := substrateCoverage{Pools: integration.KindCoverage{State: integration.KindCoverageFull}}
	if got := subCoverageText(cov, "actors"); got != "" {
		t.Errorf("a kind not read because the connection is down is the banner's: %q", got)
	}
	cov.SnapshotCoverage = &substrateapi.SnapshotCoverage{Actors: substrateapi.Coverage{State: "partial", DeniedAtespaces: []string{"restricted"}}, Workers: substrateapi.Coverage{State: "denied"}}
	if got := subCoverageText(cov, "actors"); !strings.Contains(got, "actors: Substrate denied atespace restricted. Counts") || strings.Contains(got, "workers") {
		t.Error(got)
	}
}

func TestSubTierReading(t *testing.T) {
	caller := &substrateapi.Identity{Mode: "sharedAsCaller"}
	for _, x := range []struct {
		tier                substrateapi.APITier
		title, detail, next string
	}{
		{substrateapi.APITier{State: "connected"}, "Connected", "", ""},
		{substrateapi.APITier{State: "notConfigured"}, "Not connected", "Radar has not read Substrate’s API.", "Settings → Agent Substrate"},
		{substrateapi.APITier{State: "failed", Code: "unreachable", Reason: "refused"}, "API server unreachable", "refused", "API server’s Pods are running"},
		{substrateapi.APITier{State: "failed", Code: "unreachable", Reason: "refused", Identity: caller, Endpoint: "api:443"}, "Radar couldn’t reach Substrate’s API server", "couldn’t reach api:443 from inside the cluster. refused", "Pods are running"},
		{substrateapi.APITier{State: "failed", Code: "notInstalled", Reason: "no SA", Identity: caller}, "Substrate isn’t installed here", "(ate-system/ate-client) doesn’t exist here.", "installed in ate-system"},
		{substrateapi.APITier{State: "failed", Code: "somethingNew", Reason: "why"}, "Not read", "why", ""},
	} {
		if r := subTierReading(x.tier); r.Title != x.title || !strings.HasSuffix(r.Detail, x.detail) || !strings.Contains(r.NextStep, x.next) {
			t.Errorf("%+v: %+v", x.tier, r)
		}
	}
	if subDefinitive(&APIError{Status: 503, Message: "x", Code: "unreachable"}) || !subDefinitive(&APIError{Status: 404, Message: "x", Code: "notFound"}) || subDefinitive(errors.New("x")) {
		t.Error("which failures end a detail read")
	}
}

func TestSubWords(t *testing.T) {
	first, rest := subSplitReading("It runs v1.2, e.g. x. Then 3 more. End")
	if first != "It runs v1.2, e.g. x." || rest != "Then 3 more. End" {
		t.Errorf("%q %q", first, rest)
	}
	if got := subWithoutRepeats("The pool lacks workers. Suspend the actors before the Pod goes.", "Suspend the actors before the Pod goes away."); got != "The pool lacks workers." {
		t.Error(got)
	}
	if got := subWithoutCode("GoldenActorCrashed: it died"); got != "it died" {
		t.Error(got)
	}
	for n, want := range map[int64]string{2 << 30: "2Gi", 512 << 20: "512Mi", 1536 << 20: "1.5Gi", 12: "12"} {
		if got := subBytes(n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
	if subCPU(2000) != "2" || subCPU(500) != "500m" {
		t.Error("cpu")
	}
	now := time.Now()
	for d, want := range map[time.Duration]string{-12 * time.Minute: "12m ago", 5 * time.Minute: "in 5m", -2 * time.Second: "just now", -50 * time.Hour: "2d ago"} {
		if got := subRelativeTime(now.Add(d), now); got != want {
			t.Errorf("%v: %s", d, got)
		}
	}
}

func TestSubKagentWords(t *testing.T) {
	agent := substrate.AgentRef{Namespace: "ops", Name: "helper"}
	label, by := subCompactActor("lit-1", &substrate.KagentActor{SessionID: "0197-aaaa-bbbbccccdddd", KagentAttribution: substrate.KagentAttribution{Kind: substrate.KagentAgentSession, Agent: &agent}})
	if label != "session …ccccdddd" || by != "Agent helper" {
		t.Error(label, by)
	}
	cov := &integration.KindCoverage{State: integration.KindCoveragePartial, DeniedNamespaces: []string{"ops"}}
	if got := subKagentUnread([]string{"ops", "dev"}, cov); !strings.Contains(got, "ops (you can’t list them), dev (not read)") {
		t.Error(got)
	}
	if got := subKagentUnattributed(substrate.KagentAttribution{Reason: substrate.KagentAmbiguous, Candidates: []substrate.AgentRef{agent, {Namespace: "ops", Name: "b"}}}, "ops", nil); got != "Not tied to an Agent: ops/helper and ops/b each make a template with this name." {
		t.Error(got)
	}
	if got := subGoldenReading(substrate.Golden{State: substrate.GoldenFailed, Cause: substrate.CauseMemoryLimit}, &substrate.KagentAttribution{Kind: substrate.KagentAgentSession, Agent: &agent}); !strings.Contains(got.Meaning, "Don’t recreate this one.") {
		t.Error(got.Meaning)
	}
}

func TestSubPoolReadFailure(t *testing.T) {
	for want, err := range map[string]error{
		"There is no WorkerPool by this name": &APIError{Status: 404, Code: "notFound", Message: "x"},
		"Radar can’t tell whether this pool exists: it read too little of the WorkerPools or of Substrate’s workers (timeout).": &APIError{Status: 503, Code: "incomplete", Message: "timeout"},
		"requires get on workerpools.ate.dev in namespace ns.":                                                                  &APIError{Status: 403, Code: "denied", Message: "x"},
		"nope Ask a Substrate owner":    &APIError{Status: 502, Code: "denied", Message: "nope"},
		"from Substrate’s API: broken.": errors.New("broken."),
	} {
		if got := subPoolReadFailure(err, "ns"); !strings.Contains(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

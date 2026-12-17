package nativeui

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func pgHAJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%v in %s", err, s)
	}
	return v
}

// pgHAFacts is a healthy two-instance cluster, changed by over.
func pgHAFacts(t *testing.T, over string) *cnpgsvc.CNPGClusterHAResponse {
	t.Helper()
	ha := pgHAJSON[cnpgsvc.CNPGClusterHAResponse](t, `{"cluster":{"namespace":"db","name":"pg","uid":"u"},"sampledAt":"2026-09-30T12:00:00Z","desiredImage":"pg:17",
		"instances":[{"pod":"pg-1","role":"primary","ready":true,"node":"n1","zone":"z1","image":"pg:17","imageMatches":true},
			{"pod":"pg-2","role":"replica","ready":true,"node":"n2","zone":"z2","image":"pg:17","imageMatches":true}],
		"pods":{"state":"ok"},"nodes":{"state":"ok"},"quorum":{"enabled":false,"object":{"state":"notFound"}},
		"pdbs":{"state":"ok","enabled":true,"items":[{"name":"pg","role":"replicas","disruptionsAllowed":1,"currentHealthy":1,"expectedPods":1,"observed":true}]},
		"primaryLease":{"state":"notFound"},"operatorLease":{"state":"ok","holder":"op_1"},"jobs":{"state":"ok","items":[]},
		"rwEndpoints":{"state":"ok","service":"pg-rw","pods":["pg-1"]},"certificates":[]}`)
	if over != "" {
		ha.Instances = slices.Clone(ha.Instances)
		// Lists are replaced, not merged into the elements already there.
		var keys map[string]json.RawMessage
		if err := json.Unmarshal([]byte(over), &keys); err != nil {
			t.Fatal(err)
		}
		if _, ok := keys["instances"]; ok {
			ha.Instances = nil
		}
		if _, ok := keys["pdbs"]; ok {
			ha.PDBs = cnpgsvc.CNPGHAPDBs{}
		}
		if err := json.Unmarshal([]byte(over), &ha); err != nil {
			t.Fatal(err)
		}
	}
	return &ha
}

func pgHARow2() *cnpgFleetRow {
	yes, two := true, int64(2)
	good := fact{Text: "ok", Tone: ToneHealthy}
	return &cnpgFleetRow{Namespace: "db", Name: "pg", Ready: &two, Desired: &two, PodReady: &[2]int{2, 2},
		Cluster:  &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"currentPrimary": "pg-1"}}},
		Pods:     []cnpgInstance{{Name: "pg-1", Role: "primary", Ready: &yes}, {Name: "pg-2", Role: "replica", Ready: &yes}},
		Schedule: good, Destination: good, LastBackup: fact{Text: "1 h ago", Tone: ToneHealthy}, WAL: fact{Text: "Archiving", Tone: ToneHealthy}, Window: good, Protection: good}
}

// pgHARuntime is a primary whose pg_stat_replication holds one row per lag.
func pgHARuntime(lags ...float64) *cnpgsvc.CNPGClusterRuntimeResponse {
	reps := []cnpgsvc.CNPGReplicationStatus{}
	for i, l := range lags {
		reps = append(reps, cnpgsvc.CNPGReplicationStatus{ApplicationName: "pg-" + string(rune('2'+i)), State: "streaming", ReplayLag: &l})
	}
	inst := cnpgsvc.CNPGInstanceRuntime{Pod: "pg-1", Role: "primary"}
	inst.Status.State = "ok"
	inst.Status.CNPGInstanceStatusFacts = &cnpgsvc.CNPGInstanceStatusFacts{IsPrimary: true, RoleDetail: "primary", Replication: reps}
	return &cnpgsvc.CNPGClusterRuntimeResponse{Instances: []cnpgsvc.CNPGInstanceRuntime{inst}}
}

func pgHADims(t *testing.T, r *cnpgFleetRow, ha *cnpgsvc.CNPGClusterHAResponse, rt *cnpgsvc.CNPGClusterRuntimeResponse) map[cnpgDimensionID]cnpgDimension {
	t.Helper()
	out := map[cnpgDimensionID]cnpgDimension{}
	for _, d := range cnpgDimensions(r, ha, rt, nil) {
		out[d.ID] = d
	}
	return out
}

func (d cnpgDimension) is(text string, tone Tone, unknown bool) bool {
	return d.Text == text && d.Unknown == unknown && (unknown || d.Tone == tone)
}

func TestPGHADimensionsReadTheirOwnSource(t *testing.T) {
	d := pgHADims(t, pgHARow2(), pgHAFacts(t, ""), pgHARuntime(0))
	if x := d[cnpgServing]; !x.is("primary ready", ToneHealthy, false) {
		t.Errorf("serving %+v", x)
	}
	if x := d[cnpgReplicating]; !x.is("1 of 1 standbys streaming", ToneHealthy, false) {
		t.Errorf("replication %+v", x)
	}
	if x := d[cnpgStoring]; !x.is("Reading…", 0, true) {
		t.Errorf("storage %+v", x)
	}
	if x := d[cnpgProtecting]; x.Label != "Backups" || x.Tone != ToneHealthy || x.Unknown {
		t.Errorf("protection %+v", x)
	}
}

func TestPGHAServing(t *testing.T) {
	endpoints := func(s string) *cnpgsvc.CNPGClusterHAResponse {
		return pgHAFacts(t, `{"rwEndpoints":`+s+`}`)
	}
	none := pgHARow2()
	none.Cluster = &unstructured.Unstructured{Object: map[string]any{}}
	none.Pods = nil
	asleep := *none
	asleep.Hibernated = true
	unread := pgHARow2()
	unread.Pods = nil
	for _, tc := range []struct {
		name    string
		row     *cnpgFleetRow
		ha      *cnpgsvc.CNPGClusterHAResponse
		text    string
		tone    Tone
		unknown bool
	}{
		{"elsewhere", pgHARow2(), endpoints(`{"state":"ok","service":"pg-rw","pods":["pg-2"]}`), "read-write endpoint not on the primary", ToneUnhealthy, false},
		{"unread pods", unread, nil, "unassessed", 0, true},
		{"empty endpoints settle it without a primary", none, endpoints(`{"state":"ok","service":"pg-rw","pods":[]}`), "not serving: no ready read-write endpoint", ToneUnhealthy, false},
		{"denied endpoints do not", none, endpoints(`{"state":"denied","service":"pg-rw","pods":[]}`), "unassessed", 0, true},
		{"hibernated", &asleep, endpoints(`{"state":"ok","service":"pg-rw","pods":[]}`), "hibernated", ToneNeutral, false},
	} {
		if d := pgHADims(t, tc.row, tc.ha, nil)[cnpgServing]; !d.is(tc.text, tc.tone, tc.unknown) {
			t.Errorf("%s: %+v", tc.name, d)
		}
	}
}

func TestPGHAReplicationTone(t *testing.T) {
	with := func(desired int64, change func(*cnpgFleetRow)) *cnpgFleetRow {
		r := pgHARow2()
		r.Desired = &desired
		if change != nil {
			change(r)
		}
		return r
	}
	replica := func(r *cnpgFleetRow) { r.Replica, r.ReplicaSource = true, "origin" }
	gap := func(r *cnpgFleetRow) {
		r.Problems = []cnpgProblem{{Reason: cnpgReasonStandby, Severity: cnpgWarning, Title: "pg-2 is not receiving WAL from the primary", Subject: veleroRef{Kind: "Pod", Name: "pg-2"}}}
	}
	lagging := func(r *cnpgFleetRow) {
		r.Problems = []cnpgProblem{{Reason: cnpgReasonLag, Severity: cnpgCritical, Title: "pg-2 ≥ 24 h behind in every sample for 10 min"}}
	}
	for _, tc := range []struct {
		name    string
		row     *cnpgFleetRow
		rt      *cnpgsvc.CNPGClusterRuntimeResponse
		text    string
		tone    Tone
		unknown bool
	}{
		{"unread", pgHARow2(), nil, "unassessed", 0, true},
		{"2 s", pgHARow2(), pgHARuntime(2), "1 of 1 standbys streaming", ToneHealthy, false},
		{"8 s", pgHARow2(), pgHARuntime(8), "1 of 1 streaming · replay delay 8.0 s", ToneDegraded, false},
		{"23.6 s", pgHARow2(), pgHARuntime(23.6), "1 of 1 streaming · replay delay 23 s", ToneDegraded, false},
		{"72 s", pgHARow2(), pgHARuntime(72), "1 of 1 streaming · replay delay 72 s", ToneUnhealthy, false},
		{"counts what the spec asks for", with(3, nil), pgHARuntime(), "0 of 2 expected standbys streaming", ToneDegraded, false},
		{"a missing standby does not hide a severe lag", with(3, nil), pgHARuntime(72), "1 of 2 expected standbys streaming · replay delay 72 s", ToneUnhealthy, false},
		{"no desired count", func() *cnpgFleetRow { r := pgHARow2(); r.Desired = nil; return r }(), pgHARuntime(), "0 streaming", 0, true},
		{"single", with(1, nil), nil, "no standby", ToneNeutral, false},
		{"standby gap unread", with(2, gap), nil, "pg-2 not receiving WAL", ToneDegraded, false},
		{"standby gap beside a live read", with(2, gap), pgHARuntime(0), "1 of 1 standbys streaming · pg-2 not receiving WAL", ToneDegraded, false},
		{"replica", with(3, replica), pgHARuntime(0, 0), "2 of 2 standbys streaming · upstream feed not assessed", 0, true},
		{"single replica", with(1, replica), nil, "no standby · upstream feed not assessed", 0, true},
		{"replica short of one", with(3, replica), pgHARuntime(0), "1 of 2 expected standbys streaming · upstream feed not assessed", ToneDegraded, false},
		{"replica unread", with(2, replica), nil, "unassessed", 0, true},
		{"sustained lag", with(2, lagging), pgHARuntime(0), "1 of 1 standbys streaming · sustained lag", ToneUnhealthy, false},
		{"sustained lag unread", with(2, lagging), nil, "sustained lag", ToneUnhealthy, false},
	} {
		if d := pgHADims(t, tc.row, nil, tc.rt)[cnpgReplicating]; !d.is(tc.text, tc.tone, tc.unknown) {
			t.Errorf("%s: %+v", tc.name, d)
		}
	}
}

func TestPGHAMissingStandbys(t *testing.T) {
	lone := `{"expectedInstances":["pg-1","pg-2"],"instances":[{"pod":"pg-1","role":"primary","ready":true}]`
	denied := &cnpgsvc.CNPGClusterRuntimeResponse{}
	denied.Permission.Proxy = "denied"
	d := pgHADims(t, pgHARow2(), pgHAFacts(t, lone+`}`), denied)[cnpgReplicating]
	if !d.is("Expected standby pg-2 is not running", ToneDegraded, false) || !strings.Contains(d.Source, "streaming not measured: needs get pods/proxy") || !strings.Contains(d.Source, "No ready standby to fail over to") {
		t.Errorf("denied: %+v", d)
	}
	unread := pgHARow2()
	unread.PodReady = nil
	if d := pgHADims(t, unread, pgHAFacts(t, lone+`,"pods":{"state":"denied"}}`), denied)[cnpgReplicating]; !d.is("unassessed", 0, true) || strings.Contains(d.Source, "No ready standby") {
		t.Errorf("unread Pods: %+v", d)
	}
	if d := pgHADims(t, pgHARow2(), pgHAFacts(t, lone+`}`), pgHARuntime())[cnpgReplicating]; !d.is("0 of 1 expected standbys streaming", ToneDegraded, false) || !strings.Contains(d.Source, "No ready standby to fail over to") {
		t.Errorf("measured: %+v", d)
	}
}

func TestPGHAStorageAndBackups(t *testing.T) {
	r := pgHARow2()
	r.Disk = &fact{Text: "91% used", Tone: ToneUnhealthy, Source: "Fullest: data of pg-1"}
	if d := pgHADims(t, r, nil, nil)[cnpgStoring]; !d.is("91% used", ToneUnhealthy, false) {
		t.Errorf("measured %+v", d)
	}
	r.Disk = &fact{Text: "No access", Unknown: true, Source: "Needs list persistentvolumeclaims in namespace db"}
	if d := pgHADims(t, r, nil, nil)[cnpgStoring]; !d.Unknown || !strings.Contains(d.Text, "Needs list persistentvolumeclaims") {
		t.Errorf("denied %+v", d)
	}
	r.Problems = []cnpgProblem{{Reason: cnpgReasonSlot, Severity: cnpgWarning, Title: "Inactive slot _cnpg_pg_2 holds 4.5 GiB of WAL on pg-1 for pg-2"}}
	if d := pgHADims(t, r, nil, nil)[cnpgStoring]; !d.is("WAL held by an inactive slot", ToneDegraded, false) || !strings.Contains(d.Source, "4.5 GiB") || !strings.Contains(d.Source, "No access") {
		t.Errorf("slot, unmeasured %+v", d)
	}
	r.Disk = &fact{Text: "40% used", Tone: ToneHealthy}
	if d := pgHADims(t, r, nil, nil)[cnpgStoring]; !d.is("40% used · WAL held by an inactive slot", ToneDegraded, false) {
		t.Errorf("slot, measured %+v", d)
	}

	// Archiving alone is never a restorable cluster.
	r = pgHARow2()
	r.LastBackup = fact{Text: "No successful backup yet", Tone: ToneDegraded, Source: "none completed"}
	if d := pgHADims(t, r, nil, nil)[cnpgProtecting]; !d.is("CNPG reports archiving · no successful backup yet", ToneDegraded, false) {
		t.Errorf("archiving only %+v", d)
	}
	r.LastBackup = fact{Text: "No access to Backups", Unknown: true, Source: "Backups not read"}
	if d := pgHADims(t, r, nil, nil)[cnpgProtecting]; !d.is("unassessed", 0, true) || d.Source != "Backups not read" {
		t.Errorf("unread %+v", d)
	}
}

func TestPGHASummaryLine(t *testing.T) {
	ok := []pgHALive{{pod: "pg-1", state: "ok"}, {pod: "pg-2", state: "ok"}}
	denied := `{"state":"denied","grant":{"verb":"list","resource":"pods","namespace":"db"}}`
	for _, tc := range []struct {
		name, over string
		live       []pgHALive
		text       string
		attention  bool
	}{
		{"calm", "", ok, "2/2 observed instances ready · 2 zones · images match", false},
		{"no instances", `{"instances":[]}`, []pgHALive{}, "no instance Pods", true},
		{"image unknown", `{"instances":[{"pod":"pg-1","role":"primary","ready":true,"node":"n1","zone":"z1"}]}`, ok[:1], "1/1 observed instances ready", false},
		{"nothing read", `{"pods":` + denied + `,"nodes":` + denied + `,"pdbs":` + denied + `,"primaryLease":` + denied + `,"operatorLease":` + denied + `,"jobs":` + denied + `}`, nil,
			"Not read: Pods, zones, disruption budgets, primary lease, operator lease, Jobs, pending restarts", false},
		{"unread beside calm", `{"operatorLease":{"state":"unavailable"}}`, nil, "2/2 observed instances ready · 2 zones · images match · not read: operator lease, pending restarts", false},
		{"wrong", `{"operatorLease":{"state":"unavailable"},"instances":[{"pod":"pg-1","role":"primary","ready":true,"node":"n1","zone":"z1","image":"pg:17","imageMatches":true},
			{"pod":"pg-2","role":"replica","ready":false,"node":"n1","zone":"z1","image":"pg:16","imageMatches":false}]}`, []pgHALive{{pod: "pg-2", state: "ok", pendingRestart: true}},
			"1 of 2 instances not ready · every instance in one zone · instances share a Node · restart pending on pg-2 · an instance Pod has a different image · not read: operator lease", true},
		{"more than declared", `{"declaredInstances":1}`, ok, "2 observed instances ready; 1 instances declared", true},
	} {
		text, attention := pgHASummary(pgHAFacts(t, tc.over), tc.live, false)
		if text != tc.text || attention != tc.attention {
			t.Errorf("%s: %q %v", tc.name, text, attention)
		}
	}
}

func TestPGHABudgetsQuorumAndRestarts(t *testing.T) {
	budget := func(extra string) fact {
		return pgHAPDBFact(pgHAJSON[cnpgsvc.CNPGHAPDBs](t, `{"state":"ok","enabled":true,"items":[{"name":"pg-primary","role":"primary","expectedPods":1,"currentHealthy":1,"desiredHealthy":1,"disruptionsAllowed":0,"observed":true`+extra+`}]}`))
	}
	if f := budget(""); f.Text != "primary: 0 disruptions allowed (1/1 healthy)" || f.Tone != ToneNeutral {
		t.Errorf("plain %+v", f)
	}
	if f := budget(`,"protection":"blocking","protectionReason":"a standby shares the primary's node"`); f.Tone != ToneDegraded ||
		f.Text != "primary: 0 disruptions allowed (1/1 healthy) — not the normal idle state (a standby shares the primary's node); a drain of the primary's node may stall." {
		t.Errorf("blocking %+v", f)
	}
	for s, want := range map[string]fact{`{"state":"ok","enabled":false}`: {Tone: ToneNeutral}, `{"state":"ok","enabled":true}`: {Tone: ToneDegraded}, `{"state":"denied","enabled":true}`: {Unknown: true}} {
		if f := pgHAPDBFact(pgHAJSON[cnpgsvc.CNPGHAPDBs](t, s)); f.Unknown != want.Unknown || f.Tone != want.Tone {
			t.Errorf("%s: %+v", s, f)
		}
	}
	for s, want := range map[string]string{
		`{"enabled":true,"object":{"state":"ok"},"n":2,"w":1,"r":2,"holds":true,"status":{"standbyNames":["a","b"],"standbyNumber":1}}`: "R + W > N",
		`{"enabled":true,"object":{"state":"ok"},"n":2,"w":1,"r":1,"holds":false}`:                                                      "R + W ≤ N",
		`{"enabled":true,"object":{"state":"ok"},"status":{"standbyNames":[],"standbyNumber":0}}`:                                       "no synchronous configuration recorded",
	} {
		if f := pgHAQuorumFact(pgHAJSON[cnpgsvc.CNPGHAQuorum](t, s)); !strings.Contains(f.Text, want) {
			t.Errorf("%s: %+v", s, f)
		}
	}

	// An incomplete report never counts as "no restart pending".
	if known, _, _ := pgHAPendingRestart(nil); known {
		t.Error("known without a report")
	}
	known, pods, decrease := pgHAPendingRestart([]pgHALive{{pod: "pg-1", state: "ok", pendingRestart: true, forDecrease: true}, {pod: "pg-2", state: "partial", incomplete: true}})
	if known || !decrease || !slices.Equal(pods, []string{"pg-1"}) {
		t.Errorf("pending %v %v %v", known, pods, decrease)
	}
	live := []pgHALive{{pod: "pg-1", state: "ok"}, {pod: "pg-2", state: "unreachable", reason: "PostgreSQL is not running on this instance"}, {pod: "pg-3", state: "partial", incomplete: true, reason: "pg_rewind is running"}}
	if got := pgHALiveGap(live, ""); got != "pg-2 did not report (PostgreSQL is not running on this instance); pg-3 reported incompletely (pg_rewind is running)" {
		t.Errorf("gap %q", got)
	}
}

func TestPGHACertificates(t *testing.T) {
	now := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	certs := func(s string) []cnpgsvc.CNPGHACertificate { return pgHAJSON[[]cnpgsvc.CNPGHACertificate](t, s) }
	ca, server := `{"secret":"pg-ca","expiresAt":"2026-12-29T00:00:00Z","renewal":"operator"}`, `{"secret":"pg-server","expiresAt":"2026-10-20T00:00:00Z","renewal":"operator"}`
	for s, want := range map[string]struct {
		text      string
		attention bool
	}{
		`[` + ca + `,` + server + `]`: {"2 certificates · nearest reported expiry in 20 d (pg-server) · CloudNativePG renews them", false},
		`[` + ca + `,{"secret":"pg-server","raw":"garbage","renewal":"operator"}]`: {"2 certificates · nearest reported expiry in 90 d (pg-ca) · 1 expiry unreadable · CloudNativePG renews them", true},
		`[]`: {"No expiry reported by the operator", false},
	} {
		if text, attention := pgHACertificatesSummary(certs(s), now); text != want.text || attention != want.attention {
			t.Errorf("%q %v", text, attention)
		}
	}
	if p := pgHALeasePod("cnpg-controller-manager-5fbdd6bb78-jx82z_6ec0566c-6da6-47aa-9ab1-0e5d3b2c1f11"); p != "cnpg-controller-manager-5fbdd6bb78-jx82z" {
		t.Error(p)
	}
}

func TestPGHAStandbyRules(t *testing.T) {
	n := func(v float64) *float64 { return &v }
	const ring = -1 // unknown
	for _, tc := range []struct {
		bytes, lag *float64
		want       int
	}{{n(0), n(2), int(ToneHealthy)}, {n(0), n(8), int(ToneDegraded)}, {n(0), n(72), int(ToneUnhealthy)}, {n(2 << 30), n(0), int(ToneUnhealthy)}, {n(16 << 20), nil, int(ToneDegraded)},
		{nil, n(72), int(ToneUnhealthy)}, {nil, n(8), int(ToneDegraded)}, {nil, n(0), ring}, {nil, nil, ring}} {
		f := pgHABacklogTone(tc.bytes, tc.lag)
		got := int(f.Tone)
		if f.Unknown {
			got = ring
		}
		if got != tc.want {
			t.Errorf("backlog %v lag %v: %+v, want %d", tc.bytes, tc.lag, f, tc.want)
		}
	}

	inst := func(state, err string, paused bool) *cnpgsvc.CNPGInstanceRuntime {
		i := &cnpgsvc.CNPGInstanceRuntime{Pod: "pg-2", Role: "replica"}
		i.Status.State, i.Status.Error = state, err
		i.Status.CNPGInstanceStatusFacts = &cnpgsvc.CNPGInstanceStatusFacts{ReplayPaused: paused}
		return i
	}
	rep := &cnpgsvc.CNPGReplicationStatus{State: "streaming", SyncState: "async"}
	good, bad := fact{Tone: ToneHealthy}, fact{Tone: ToneUnhealthy}
	for _, tc := range []struct {
		name            string
		inst            *cnpgsvc.CNPGInstanceRuntime
		rep             *cnpgsvc.CNPGReplicationStatus
		backlog         fact
		fenced, read    bool
		text, secondary string
		tone            Tone
	}{
		{"streaming", inst("ok", "", false), rep, good, false, true, "streaming · async", "", ToneHealthy},
		{"paused", inst("ok", "", true), rep, good, false, true, "replay paused", "streaming · async", ToneDegraded},
		{"paused far behind", inst("ok", "", true), rep, bad, false, true, "replay paused", "streaming · async", ToneUnhealthy},
		{"paused, no row", inst("ok", "", true), nil, bad, false, true, "replay paused", "not connected to the primary", ToneUnhealthy},
		{"paused, primary unread", inst("ok", "", true), nil, fact{Unknown: true}, false, false, "replay paused", "", ToneDegraded},
		{"fenced and down", inst("unreachable", "instance is fenced: (PostgreSQL is not running on this instance)", false), nil, good, true, true, "fenced · PostgreSQL not running", "", 0},
		{"fenced, unread", inst("denied", "", false), nil, good, true, true, "fenced · shutdown unverified", "", 0},
		{"fenced, answering", inst("ok", "", false), nil, good, true, true, "fenced · PostgreSQL still answering", "", 0},
		{"no row", inst("ok", "", false), nil, good, false, true, "not connected to the primary", "", ToneDegraded},
		{"primary unread", inst("ok", "", false), nil, good, false, false, "unknown", "", 0},
	} {
		h, secondary := pgHAHeadline(tc.inst, tc.rep, tc.backlog, tc.fenced, tc.read)
		if h.Text != tc.text || secondary != tc.secondary || h.Tone != tc.tone || h.Unknown != (tc.tone == 0) {
			t.Errorf("%s: %+v, %q", tc.name, h, secondary)
		}
	}

	one, two := 1, 2
	primary, standby := &cnpgsvc.CNPGInstanceStatusFacts{CurrentLsn: "0/4000", Timeline: &two}, &cnpgsvc.CNPGInstanceStatusFacts{ReplayLsn: "0/3000", Timeline: &one}
	if b := pgHAOwnBacklog(primary, standby); b != nil {
		t.Errorf("compared positions across timelines: %v", *b)
	}
	standby.Timeline = &two
	if b := pgHAOwnBacklog(primary, standby); b == nil || *b != 0x1000 {
		t.Errorf("own backlog %v", b)
	}
	of := func(instances any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"instances": instances}}}
	}
	for want, c := range map[string]*unstructured.Unstructured{
		"Single instance: no replica to fail over to.": of(int64(1)), "No standby is running.": of(nil),
		"No standby is running: spec.instances is 2, so one standby is expected. Nothing to fail over to until one joins.": of(int64(2)),
		"No standby is running: spec.instances is 3, so 2 standbys are expected. Nothing to fail over to until one joins.": of(int64(3)),
	} {
		if got := pgHANoStandby(c); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestPGHAOtherSlots(t *testing.T) {
	primary := &cnpgsvc.CNPGInstanceRuntime{Pod: "orders-1"}
	primary.Status.CNPGInstanceStatusFacts = &cnpgsvc.CNPGInstanceStatusFacts{Slots: []cnpgsvc.CNPGSlotStatus{{Name: "_cnpg_orders_2", Type: "physical"}, {Name: "_cnpg_orders_3", Type: "physical"}, {Name: "sub", Type: "logical"}}}
	cl := &unstructured.Unstructured{Object: map[string]any{}}
	waiting, others := pgHAOtherSlots(cl, primary, []string{"orders-1", "orders-3"}, []string{"orders-1", "orders-2"})
	if len(waiting) != 1 || waiting[0].instance != "orders-2" || len(others) != 1 || others[0].slot.Name != "sub" {
		t.Errorf("waiting %+v others %+v", waiting, others)
	}
	if waiting, others := pgHAOtherSlots(cl, primary, []string{"orders-1"}, nil); len(waiting) != 0 || len(others) != 3 {
		t.Errorf("an unexplained slot was dropped: %+v %+v", waiting, others)
	}
}

// ---- Object summaries

func pgHAWorkspace(objects map[string][]map[string]any, denied ...string) *cnpgWorkspace {
	w := &cnpgWorkspace{Installed: true, Coverage: map[string]integration.KindCoverage{}, Objects: objects}
	for _, k := range cnpgWorkspaceKeys {
		w.Coverage[k] = integration.KindCoverage{State: integration.KindCoverageFull}
	}
	for _, k := range denied {
		w.Coverage[k] = integration.KindCoverage{State: integration.KindCoverageDenied}
	}
	return w
}

func pgHAObject(t *testing.T, s string) map[string]any {
	t.Helper()
	// Numbers as the API client reads them.
	u := &unstructured.Unstructured{}
	if err := u.UnmarshalJSON([]byte(strings.Replace(s, "{", `{"apiVersion":"postgresql.cnpg.io/v1",`, 1))); err != nil {
		t.Fatal(err)
	}
	return u.Object
}

func pgHAWant(t *testing.T, name string, blocks []pgHABlock, want, not []string) {
	t.Helper()
	got := pgHAText(blocks)
	for _, s := range want {
		if !strings.Contains(got, s) {
			t.Errorf("%s: no %q in\n%s", name, s, got)
		}
	}
	for _, s := range not {
		if strings.Contains(got, s) {
			t.Errorf("%s: %q in\n%s", name, s, got)
		}
	}
}

const pgHAMain = `{"kind":"Cluster","metadata":{"name":"main","namespace":"pg","uid":"new"},"spec":{"plugins":[{"name":"barman-cloud.cloudnative-pg.io","parameters":{"barmanObjectName":"store"}}],"managed":{"roles":[{"name":"reporting"}]}},
	"status":{"conditions":[{"type":"ContinuousArchiving","status":"False","message":"upload failed"}]}}`

func TestPGHABackupSummary(t *testing.T) {
	backup := func(meta, status string) map[string]any {
		return pgHAObject(t, `{"kind":"Backup","metadata":{"name":"main-1","namespace":"pg","labels":{"cnpg.io/scheduled-backup":"nightly"}`+meta+`},
			"spec":{"cluster":{"name":"main"},"method":"plugin","pluginConfiguration":{"name":"barman-cloud.cloudnative-pg.io"}},
			"status":{"phase":"failed","startedAt":"2026-09-01T00:00:00Z","stoppedAt":"2026-09-01T00:02:30Z","instanceID":{"podName":"main-2"},"error":"can not upload"`+status+`}}`)
	}
	w := pgHAWorkspace(map[string][]map[string]any{"clusters": {pgHAObject(t, pgHAMain)}})
	now := time.Now()
	pgHAWant(t, "failed", pgHABackupBlocks(backup("", ""), w, now), []string{"[Failed]", "took 2m 30s", "main-2", "can not upload", "ScheduledBackup nightly",
		"ObjectStore store · from the Cluster's current configuration", "Not set · the Cluster's backup target applies"}, []string{"On demand"})
	w.Objects["scheduledBackups"] = []map[string]any{pgHAObject(t, `{"kind":"ScheduledBackup","metadata":{"name":"nightly","namespace":"pg","uid":"new"}}`)}
	pgHAWant(t, "replaced schedule", pgHABackupBlocks(backup(`,"ownerReferences":[{"apiVersion":"postgresql.cnpg.io/v1","kind":"ScheduledBackup","name":"nightly","uid":"old"}]`, ""), w, now),
		[]string{"an earlier schedule of that name"}, nil)
	replaced := backup("", `,"pluginMetadata":{"clusterUID":"old"}`)
	pgHAWant(t, "replaced cluster", pgHABackupBlocks(replaced, w, now), []string{"main · an earlier Cluster of that name; the current one is a different object"}, []string{"not found", "ObjectStore store"})
	pgHAWant(t, "missing cluster", pgHABackupBlocks(replaced, pgHAWorkspace(nil), now), []string{"not found in this namespace"}, nil)
	pgHAWant(t, "unread cluster", pgHABackupBlocks(replaced, pgHAWorkspace(nil, "clusters"), now), []string{"Cluster: main"}, []string{"not found", "earlier Cluster"})
	pgHAWant(t, "unread workspace", pgHABackupBlocks(replaced, nil, now), []string{"Cluster: main"}, []string{"not found"})
}

func TestPGHAScheduleSummary(t *testing.T) {
	now := time.Now()
	schedule := pgHAObject(t, `{"kind":"ScheduledBackup","metadata":{"name":"nightly","namespace":"pg"},"spec":{"cluster":{"name":"main"},"schedule":"0 30 2 * * *"}}`)
	run := pgHAObject(t, `{"kind":"Backup","metadata":{"name":"run-1","namespace":"pg","labels":{"cnpg.io/scheduled-backup":"nightly"}},"status":{"phase":"completed","startedAt":"2026-09-01T00:00:00Z"}}`)
	w := pgHAWorkspace(map[string][]map[string]any{"backups": {run}})
	w.BackupsOmitted = 3
	pgHAWant(t, "runs", pgHAScheduleBlocks(schedule, w, nil, now), []string{"0 30 2 * * * · six fields, seconds first", "run-1", "[Completed]", "Backups older than 7 days are not listed."}, []string{"Reading"})
	pgHAWant(t, "denied", pgHAScheduleBlocks(schedule, pgHAWorkspace(nil, "backups"), nil, now), []string{"No access to Backups"}, []string{"No Backups from this schedule"})

	preview := &cnpgsvc.CNPGSchedulePreview{Schedule: "0 30 2 * * *", Valid: true, Description: "every day at 02:30:00 UTC", NextRuns: []string{"2026-10-01T02:30:00Z", "2026-10-02T02:30:00Z"}, Basis: "lastCheckTime"}
	pgHAWant(t, "estimate", pgHAScheduleBlocks(schedule, w, preview, now), []string{"every day at 02:30:00 UTC · UTC estimate", "Estimated upcoming times: 2026-10-01 02:30:00 UTC", "operator's last check", "assume UTC"}, []string{"Calculated"})
	stale := *preview
	stale.Schedule = "0 0 0 * * *"
	pgHAWant(t, "read for another schedule", pgHAScheduleBlocks(schedule, w, &stale, now), nil, []string{"every day at"})
	bad := cnpgsvc.CNPGSchedulePreview{Schedule: "0 30 2 * * *", Error: "boom"}
	pgHAWant(t, "invalid", pgHAScheduleBlocks(schedule, w, &bad, now), []string{"Not a schedule the operator can run: boom"}, []string{"upcoming"})
	due := *preview
	due.RunsImmediately = true
	pgHAWant(t, "due", pgHAScheduleBlocks(schedule, w, &due, now), []string{"due (2026-10-01 02:30:00 UTC)", "at most one catch-up backup"}, nil)

	bare := map[string][]map[string]any{"clusters": {pgHAObject(t, `{"kind":"Cluster","metadata":{"name":"main","namespace":"pg"},"spec":{}}`)}}
	pgHAWant(t, "no destination", pgHAScheduleBlocks(schedule, pgHAWorkspace(bare), nil, now), []string{"[No backup destination]", "The resource list status comes from the ScheduledBackup alone."}, nil)
	pgHAWant(t, "cluster unknown", pgHAScheduleBlocks(schedule, pgHAWorkspace(nil), nil, now), nil, []string{"No backup destination"})
	schedule["spec"].(map[string]any)["suspend"] = true
	pgHAWant(t, "suspended", pgHAScheduleBlocks(schedule, pgHAWorkspace(bare), nil, now), nil, []string{"No backup destination"})
}

func TestPGHAStoreSummary(t *testing.T) {
	store := func(window string) map[string]any {
		return pgHAObject(t, `{"kind":"ObjectStore","metadata":{"name":"store","namespace":"pg"},"spec":{"retentionPolicy":"30d","configuration":{"destinationPath":"s3://bucket/pg",
			"s3Credentials":{"accessKeyId":{"name":"s3-creds","key":"ACCESS_KEY_ID"},"secretAccessKey":{"name":"s3-creds","key":"SECRET"}}}},"status":{"serverRecoveryWindow":{"main":`+window+`}}}`)
	}
	w := pgHAWorkspace(map[string][]map[string]any{"clusters": {pgHAObject(t, pgHAMain)}})
	stalled := store(`{"firstRecoverabilityPoint":"2026-09-01T00:00:00Z","lastSuccessfulBackupTime":"2026-09-02T00:00:00Z","lastFailedBackupTime":"2026-09-03T00:00:00Z"}`)
	pgHAWant(t, "stalled", pgHAStoreBlocks(stalled, w), []string{"Inferred from 1 cluster's WAL archiving and backup results — ObjectStore has no health status", "Uploads failing",
		"A backup failed after the last recorded success.", "Tue, 01 Sep 2026 00:00:00 UTC", "s3-creds", "s3://bucket/pg", "WAL archiving failing · upload failed"}, []string{"restorable", "ACCESS_KEY_ID", "SECRET"})
	pgHAWant(t, "never succeeded", pgHAStoreBlocks(store(`{"lastFailedBackupTime":"2026-09-03T00:00:00Z"}`), w), []string{"No successful backup recorded.", "None recorded"}, nil)
	pgHAWant(t, "unused", pgHAStoreBlocks(stalled, pgHAWorkspace(nil)), []string{"No visible cluster uses this store"}, []string{"Inferred from"})
	pgHAWant(t, "denied", pgHAStoreBlocks(stalled, pgHAWorkspace(nil, "clusters")), []string{"Unknown · ", "which are the only evidence"}, []string{"No visible cluster"})
}

func TestPGHADeclarationSummaries(t *testing.T) {
	w := pgHAWorkspace(map[string][]map[string]any{"clusters": {pgHAObject(t, pgHAMain)}})
	db := func(status string) map[string]any {
		return pgHAObject(t, `{"kind":"Database","metadata":{"name":"app-db","namespace":"pg","generation":3},"spec":{"cluster":{"name":"main"},"name":"app","owner":"app","databaseReclaimPolicy":"delete"},"status":`+status+`}`)
	}
	pgHAWant(t, "unreconciled", pgHADatabaseBlocks(db(`{}`), w), []string{"Applied: Pending · the operator has not reported a result yet", "drops it from PostgreSQL", "GitOps source not recorded",
		"No visible Publication declarations", "Objects created in SQL are not shown."}, []string{"Not applied"})
	pgHAWant(t, "stale", pgHADatabaseBlocks(db(`{"applied":true,"observedGeneration":2}`), w), []string{"Applied: Pending · awaiting the operator for the current spec", "Behind · observed 2, declared 3"}, nil)
	pgHAWant(t, "failed", pgHADatabaseBlocks(db(`{"applied":false,"observedGeneration":3,"message":"role \"app\" does not exist"}`), w), []string{"Not applied", "“app” is not among main's managed roles"}, nil)
	pgHAWant(t, "denied", pgHADatabaseBlocks(db(`{}`), pgHAWorkspace(nil, "publications", "subscriptions")), []string{"No access to Publications"}, []string{"No visible Publication declarations"})

	role := pgHAObject(t, `{"kind":"DatabaseRole","metadata":{"name":"reporting","namespace":"pg"},"spec":{"cluster":{"name":"main"},"login":true,"superuser":true,"passwordSecret":{"name":"rep-pw"},"clientCertificate":{}}}`)
	pgHAWant(t, "role", pgHARoleBlocks(role, w), []string{"Allowed · superuser", "From Secret rep-pw", "reporting-client-cert · expiry not reported yet", "which takes precedence: this DatabaseRole is not reconciled"}, nil)
	pgHAWant(t, "role, cluster unread", pgHARoleBlocks(role, pgHAWorkspace(nil)), []string{"whether its spec.managed.roles overrides this role is unknown"}, []string{"No spec.managed.roles entry"})

	catalog := pgHAObject(t, `{"kind":"ClusterImageCatalog","metadata":{"name":"pg"},"spec":{"images":[{"major":16,"image":"img:16"}]}}`)
	user := func(name, ns, major string) map[string]any {
		return pgHAObject(t, `{"kind":"Cluster","metadata":{"name":"`+name+`","namespace":"`+ns+`"},"spec":{"imageCatalogRef":{"kind":"ClusterImageCatalog","name":"pg","major":`+major+`}}}`)
	}
	users := pgHAWorkspace(map[string][]map[string]any{"clusters": {user("b", "y", "17"), user("a", "x", "16")}})
	pgHAWant(t, "catalog", pgHACatalogBlocks(catalog, users, "ClusterImageCatalog"), []string{"PostgreSQL 16: img:16", "x/a: Requests PostgreSQL 16\ny/b: Requests PostgreSQL 17 · not in this catalog", "clusters in namespaces you cannot read are not listed"}, nil)
	users.Coverage["clusters"] = integration.KindCoverage{State: integration.KindCoveragePartial}
	pgHAWant(t, "catalog, partial", pgHACatalogBlocks(catalog, users, "ClusterImageCatalog"), []string{"x/a", "Only clusters in namespaces you can read are listed."}, []string{"No access"})
	pgHAWant(t, "catalog, denied", pgHACatalogBlocks(catalog, pgHAWorkspace(nil, "clusters"), "ClusterImageCatalog"), []string{"No access to Clusters"}, nil)
}

func TestPGHALogicalReplication(t *testing.T) {
	u := func(s string) *unstructured.Unstructured { return pgCluster(pgHAObject(t, s)) }
	src := func(ha, status string) *unstructured.Unstructured {
		return u(`{"kind":"Cluster","metadata":{"name":"src","namespace":"src"},"spec":{"instances":3,"replicationSlots":{"highAvailability":{` + ha + `}}},"status":{` + status + `}}`)
	}
	dst := func(host string) *unstructured.Unstructured {
		return u(`{"kind":"Cluster","metadata":{"name":"dst","namespace":"dst"},"spec":{"instances":3,"externalClusters":[{"name":"src","connectionParameters":{"host":"` + host + `","dbname":"app"}}]}}`)
	}
	sub := func(params string) *unstructured.Unstructured {
		return u(`{"kind":"Subscription","metadata":{"name":"orders-sub","namespace":"dst"},"spec":{"cluster":{"name":"dst"},"name":"orders_sub","dbname":"app","publicationName":"orders_pub","externalClusterName":"src","parameters":{` + params + `}},"status":{"applied":true}}`)
	}
	pub := u(`{"kind":"Publication","metadata":{"name":"orders-pub","namespace":"src"},"spec":{"cluster":{"name":"src"},"name":"orders_pub","dbname":"app"},"status":{"applied":true}}`)
	pooler := u(`{"kind":"Pooler","metadata":{"name":"src-pooler","namespace":"src"},"spec":{"cluster":{"name":"src"}}}`)
	sync, pg17 := `"synchronizeLogicalDecoding":true`, `"pgDataImageInfo":{"majorVersion":17}`
	type objs = []*unstructured.Unstructured

	clusters := objs{src("", ""), dst("x")}
	for host, want := range map[string]string{"src-rw.src.svc": "src", "src-rw.src.svc.cluster.local": "src", "src-ro.src": "src", "SRC-R.src.svc": "src", "src-pooler.src.svc": "src", "dst-rw": "dst",
		"src-rw.example.com": "", "other-rw.src.svc": "", "": ""} {
		if p := pgHAResolvePublisher(host, "dst", clusters, objs{pooler}); p.name != want || p.known() != (want != "") {
			t.Errorf("host %q: %+v", host, p)
		}
	}

	for _, tc := range []struct {
		name    string
		pub     *unstructured.Unstructured
		params  string
		want    string
		tone    Tone
		unknown bool
	}{
		{"not synchronized", src("", ""), "", "synchronizeLogicalDecoding is off", ToneDegraded, false},
		{"17 without failover", src(sync, pg17), "", "does", ToneDegraded, false},
		{"17 with failover", src(sync, pg17), `"failover":"true"`, "Kept on standbys", ToneHealthy, false},
		{"HA slots off", src(sync+`,"enabled":false`, pg17), `"failover":"true"`, "HA replication slots are disabled", ToneDegraded, false},
		{"16", src(sync, `"pgDataImageInfo":{"majorVersion":16}`), "", "pg_failover_slots", 0, true},
		{"major unknown", src(sync, ""), "", "major is not reported", 0, true},
	} {
		f := pgHALogicalPathOf(sub(tc.params), objs{tc.pub, dst("src-rw.src.svc")}, nil, nil, nil).failover
		if !strings.Contains(f.Text, tc.want) && tc.want != "does" || f.Tone != tc.tone || f.Unknown != tc.unknown {
			t.Errorf("%s: %+v", tc.name, f)
		}
	}

	path := pgHALogicalPathOf(sub(""), objs{src(sync, pg17), dst("src-rw.src.svc")}, objs{pub}, nil, nil)
	if path.pub == nil || path.publisher.namespace != "src" || path.pubDB != "app" || path.slot != "orders_sub" {
		t.Fatalf("path %+v", path)
	}
	if p := pgHALogicalPathOf(sub(""), objs{src(sync, pg17), dst("src-rw.src.svc")}, nil, nil, func(ns string) string { return "No access to Publications" }); p.pubUnavailable == "" ||
		strings.Contains(pgHAText([]pgHABlock{{Rows: p.detail(fact{})}}), "No Publication object declares it") {
		t.Error("an unreadable Publication reads as absent")
	}
	if p := pgHALogicalPathOf(sub(`"slot_name":"NONE"`), nil, nil, nil, nil); p.slot != "" {
		t.Errorf("slot %q", p.slot)
	}

	held := 2048.0
	slot := []cnpgsvc.CNPGSlotStatus{{Name: "orders_sub", Type: "logical", Active: true, RetainedBytes: &held, WalStatus: "reserved"}}
	for _, tc := range []struct {
		name    string
		seen    pgHASlots
		want    string
		tone    Tone
		unknown bool
	}{
		{"denied", pgHASlots{state: "denied"}, "no access", 0, true},
		{"unreachable", pgHASlots{state: "unavailable", reason: "unreachable"}, "not read (unreachable)", 0, true},
		{"there", pgHASlots{state: "ok", slots: slot}, "Slot orders_sub · logical · active · retains 2.0 KiB of WAL · WAL reserved", ToneHealthy, false},
		{"inactive", pgHASlots{state: "ok", slots: []cnpgsvc.CNPGSlotStatus{{Name: "orders_sub"}}}, "inactive", ToneDegraded, false},
		{"capped", pgHASlots{state: "partial", reason: "250 replication slots"}, "not in the reported slots (report incomplete: 250 replication slots", 0, true},
		{"stale", pgHASlots{state: "ok", stale: true, slots: slot}, "from an earlier read", 0, true},
		{"gone", pgHASlots{state: "ok"}, "not found", ToneDegraded, false},
	} {
		f := pgHASlotFact(path, tc.seen)
		if !strings.Contains(f.Text, tc.want) || f.Unknown != tc.unknown || !tc.unknown && f.Tone != tc.tone {
			t.Errorf("%s: %+v", tc.name, f)
		}
	}
}

func TestPGHAObservedPause(t *testing.T) {
	state := func(permission, pods string) *cnpgOverviewState {
		ov := &cnpgOverviewState{}
		ov.poolerCaps.ok, ov.poolerState.ok = true, true
		ov.poolerState.data = pgHAJSON[cnpgsvc.CNPGPgBouncerStateResponse](t, `{"permission":{"exec":"`+permission+`"},"pods":`+pods+`}`)
		return ov
	}
	for _, tc := range []struct {
		ov      *cnpgOverviewState
		want    string
		unknown bool
	}{
		{state("denied", "[]"), "Not observable: needs create pods/exec", true},
		{state("allowed", "[]"), "No PgBouncer Pods", true},
		{state("allowed", `[{"pod":"a","state":"ok","paused":false}]`), "Serving (not paused) on 1 of 1 PgBouncers", false},
		{state("allowed", `[{"pod":"a","state":"ok","paused":false},{"pod":"b","state":"error","error":"timeout"}]`), "Serving (not paused) on 1 of 2 PgBouncers · 1 not read: b (timeout)", true},
		{state("allowed", `[{"pod":"a","state":"ok","paused":true},{"pod":"b","state":"ok","paused":false}]`), "Paused on 1 of 2 PgBouncers", false},
	} {
		if f, ok := pgHAObservedPause(tc.ov); !ok || f.Text != "Observed: "+tc.want || f.Unknown != tc.unknown {
			t.Errorf("%+v, want %q", f, tc.want)
		}
	}
	if _, ok := pgHAObservedPause(&cnpgOverviewState{}); ok {
		t.Error("an observation before the capabilities answered")
	}
}

package nativeui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/integration"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
	"github.com/skyhook-io/radar/pkg/issuesapi"
	vel "github.com/skyhook-io/radar/pkg/velero"
)

func vlAgo(d time.Duration) *time.Time { t := time.Now().Add(-d); return &t }

func vlFixSchedule(name string, edit ...func(*vel.ScheduleReading)) vel.ScheduleReading {
	run := vel.ScheduleRun{Name: name + "-1", Phase: "Completed", Created: *vlAgo(2 * time.Hour), RanAt: *vlAgo(2 * time.Hour)}
	s := vel.ScheduleReading{Namespace: "velero", Name: name, Cron: "0 2 * * *", Zone: vel.Zone{Name: "UTC", Source: "serverDefault"},
		State: vel.StateOnSchedule, LastSubmitted: vlAgo(2 * time.Hour), NextRun: vlAgo(-22*time.Hour - time.Minute), NextRunCertain: true,
		Runs: vel.ScheduleRuns{Read: vel.RunsReadFull, Kept: 1, Newest: &run, NewestCompleted: &run}, Location: vel.ScheduleLocation{Name: "default"}}
	for _, e := range edit {
		e(&s)
	}
	return s
}

func vlFixLocation(name string, edit ...func(*vel.LocationReading)) vel.LocationReading {
	l := vel.LocationReading{Namespace: "velero", Name: name, Phase: "Available", Provider: "aws", Bucket: "backups", LastValidation: vlAgo(36 * time.Second),
		Frequency: &vel.ValidationFrequency{Seconds: 60, Source: "server"}, Backups: &vel.LocationBackups{Targeting: 3, CompletedNotExpired: 2, Expired: 1},
		Schedules: []vel.ScheduleRef{{Name: "nightly"}}}
	for _, e := range edit {
		e(&l)
	}
	return l
}

func vlFixWorkspace(edit ...func(*velerosvc.WorkspaceResponse)) velerosvc.WorkspaceResponse {
	full, one := integration.KindCoverage{State: "full"}, int32(1)
	d := velerosvc.WorkspaceResponse{Installed: true, Context: "kind-demo", IssueTotals: map[string]int{},
		Coverage: map[string]integration.KindCoverage{"schedules": full, "backups": full, "backupStorageLocations": full, "restores": full, "backupRepositories": full},
		Installations: []velerosvc.Installation{{Namespace: "velero",
			Server: vel.ServerConfig{Source: vel.ServerFromDeployment, Deployment: "velero", Replicas: &one, ReadyReplicas: &one}}},
		Schedules: []vel.ScheduleReading{vlFixSchedule("nightly")}, Locations: []vel.LocationReading{vlFixLocation("default")}}
	for _, e := range edit {
		e(&d)
	}
	return d
}

func vlFixIssue(kind, name string) velerosvc.Issue {
	return velerosvc.Issue{ID: kind + "/" + name, Severity: issuesapi.SeverityCritical, Category: "backup_target_unavailable", Kind: kind, Group: veleroGroup,
		Namespace: "velero", Name: name, Reason: "BackupStorageLocationUnavailable"}
}

func vlFixAttention(state vel.ScheduleState, reason vel.ScheduleReason) func(*vel.ScheduleReading) {
	return func(s *vel.ScheduleReading) { s.State, s.Reason, s.Attention = state, reason, true }
}

func vlPartial(key string) func(*velerosvc.WorkspaceResponse) {
	return func(d *velerosvc.WorkspaceResponse) { d.Coverage[key] = integration.KindCoverage{State: "partial"} }
}

func TestVlGlob(t *testing.T) {
	for _, x := range []struct {
		pattern, name string
		want          bool
	}{
		{"shop", "shop", true}, {"shop", "shop-2", false}, {"shop-*", "shop-eu", true}, {"shop-?", "shop-1", true}, {"shop-?", "shop-12", false},
		{"db-[ab]", "db-a", true}, {"db-[a-c]", "db-b", true}, {"ns-[ab-d]-prod", "ns-c-prod", false}, {"ns-[ab-d]-prod", "ns---prod", true},
		{"*-prod-*", "eu-prod-1", true}, {"*a*", "bbb", false}, {"a.b", "axb", false},
		{"[unclosed", "[unclosed", true}, {"db-[]", "db-a", false}, {"db-[!ab]", "db-c", false}, {"{shop,db}-prod", "db-prod", false}, {"[z-a]*", "shop", false},
		{strings.Repeat("*a", 24) + "b", strings.Repeat("a", 63), false},
		{strings.Repeat("*", 10000) + "?", "shop", false}, {strings.Repeat("*", 10000) + "?", strings.Repeat("*", 10000) + "?", true},
	} {
		if got := vlScreenGlobMatch(x.pattern, x.name); got != x.want {
			t.Errorf("%.40q against %.40q is %v", x.pattern, x.name, got)
		}
	}
}

func TestVlNamespaceSelection(t *testing.T) {
	sel := func(inc, exc []string) vel.ScheduleReading {
		return vel.ScheduleReading{IncludedNamespaces: inc, ExcludedNamespaces: exc}
	}
	type l = []string
	for _, x := range []struct {
		inc, exc l
		problem  string
	}{
		{l{"*", "payments"}, nil, "it includes “*” beside other namespaces"},
		{nil, l{"*"}, "it excludes “*”"},
		{l{"shop"}, l{"shop"}, "it both includes and excludes shop"},
		{l{"Shop"}, nil, "Shop is not a namespace name or pattern Velero accepts"},
		{l{"shop-{a,b}"}, nil, "shop-{a,b} is not a namespace name or pattern Velero accepts"},
		{l{"prod-**"}, nil, "prod-** is not a namespace name or pattern Velero accepts"},
		{l{"db-[]"}, nil, "db-[] is not a namespace name or pattern Velero accepts"},
		{l{"db-a]"}, nil, "db-a] is not a namespace name or pattern Velero accepts"},
		{nil, nil, ""}, {l{"*"}, l{"kube-*"}, ""}, {l{"shop-*", "db-[ab]"}, l{""}, ""}, {l{"*", "*"}, nil, ""}, {l{"shop", "shop"}, l{"db"}, ""},
	} {
		s := sel(x.inc, x.exc)
		if got := vlScreenSelectionProblem(s); got != x.problem {
			t.Errorf("%v excluding %v: %q, want %q", x.inc, x.exc, got, x.problem)
		}
		if x.problem != "" && vlScreenIncludes(s, "shop") {
			t.Errorf("%v excluding %v still selects shop", x.inc, x.exc)
		}
	}
	for _, x := range []struct {
		inc, exc l
		ns       string
		want     bool
	}{{nil, nil, "shop", true}, {l{"*"}, nil, "shop", true}, {nil, l{"shop"}, "shop", false}, {l{"shop-*"}, l{"shop-scratch"}, "shop-scratch", false}, {l{"shop-*"}, l{"shop-scratch"}, "shop-eu", true}} {
		if got := vlScreenIncludes(sel(x.inc, x.exc), x.ns); got != x.want {
			t.Errorf("%v excluding %v selects %s: %v", x.inc, x.exc, x.ns, got)
		}
	}
	got, leftOut := vlScreenUncovered(l{"shop", "db", "web", "kube-system", "kube-flannel", "velero"},
		[]vel.ScheduleReading{sel(l{"shop"}, nil), sel(l{"d*"}, nil)}, []velerosvc.Installation{{Namespace: "velero"}})
	if !slices.Equal(got, l{"web"}) || leftOut != 3 {
		t.Errorf("uncovered %v, left out %d", got, leftOut)
	}
	if got, _ := vlScreenUncovered(l{"b", "a"}, nil, nil); !slices.Equal(got, l{"a", "b"}) {
		t.Errorf("without a schedule: %v", got)
	}
}

// The sidebar counts what the Overview lists, so it never promises a problem
// the screen does not show, or hides one it does.
func TestVlCounts(t *testing.T) {
	unread := func(d *velerosvc.WorkspaceResponse) {
		d.Installations[0].Server = vel.ServerConfig{Source: vel.ServerUnread}
	}
	several := func(d *velerosvc.WorkspaceResponse) {
		d.Schedules = append(d.Schedules, vlFixSchedule("late", vlFixAttention(vel.StateLate, "")))
		d.Locations = []vel.LocationReading{vlFixLocation("dr", func(l *vel.LocationReading) { l.Attention = true })}
		d.Issues = []velerosvc.Issue{vlFixIssue("BackupStorageLocation", "dr"), vlFixIssue("Backup", "nightly-1")}
		d.IssueTotals = map[string]int{"velero": 2}
	}
	held := func(d *velerosvc.WorkspaceResponse) {
		unread(d)
		h := vlFixAttention(vel.StateHeld, vel.ReasonUnstartedBlocker)
		d.Schedules = []vel.ScheduleReading{vlFixSchedule("a", h), vlFixSchedule("b", h), vlFixSchedule("c", h), vlFixSchedule("late", vlFixAttention(vel.StateLate, ""))}
	}
	capped := func(d *velerosvc.WorkspaceResponse) {
		d.Issues, d.IssueTotals = []velerosvc.Issue{vlFixIssue("Backup", "a")}, map[string]int{"velero": 7}
	}
	for name, x := range map[string]struct {
		d    velerosvc.WorkspaceResponse
		want string
	}{
		"everything read, nothing wrong": {vlFixWorkspace(), ""},
		"several":                        {vlFixWorkspace(several), "4"},
		"the server is unread":           {vlFixWorkspace(unread), "–"},
		"a kind read in part":            {vlFixWorkspace(vlPartial("backups")), "–"},
		"rows that may fold":             {vlFixWorkspace(held), "≥2"},
		"capped issues":                  {vlFixWorkspace(capped), "7"},
	} {
		if got := vlScreenAttentionCount(x.d); got.label != x.want {
			t.Errorf("%s: %q (%s), want %q", name, got.label, got.title, x.want)
		}
	}
	each := func(d velerosvc.WorkspaceResponse) string {
		var out []string
		for tab := range veleroTabs {
			out = append(out, vlScreenTabCount(d, tab).label)
		}
		return strings.Join(out, "|")
	}
	d := vlFixWorkspace(several)
	if got := each(d); got != "|1|1||2" {
		t.Errorf("each list: %q", got)
	}
	if got := vlScreenTabCount(d, veleroTabSchedules).title; got != "1 schedule needs attention." {
		t.Errorf("title %q", got)
	}
	if got := each(vlFixWorkspace(vlPartial("restores"))); got != "|||–|" {
		t.Errorf("restores read in part: %q", got)
	}
	d = vlFixWorkspace(capped)
	if got := each(d); got != "|≥1|–|–|–" {
		t.Errorf("capped: %q", got)
	}
	if got := vlScreenTabCount(d, veleroTabBackups).title; !strings.Contains(got, "there may be more") {
		t.Errorf("capped title %q", got)
	}
}

func TestVlAttentionOfAStoppedServer(t *testing.T) {
	zero := int32(0)
	stopped := func(scheds ...vel.ScheduleReading) []veleroProblem {
		return veleroAttention(vlFixWorkspace(func(d *velerosvc.WorkspaceResponse) {
			d.Installations[0].Server.Replicas, d.Schedules = &zero, scheds
			d.Locations = []vel.LocationReading{vlFixLocation("default", func(l *vel.LocationReading) {
				l.Attention, l.ValidationOverdue, l.Reason = true, true, vel.ReasonServerDown
			})}
		}), "")
	}
	late := vlFixAttention(vel.StateLate, vel.ReasonServerDown)
	many := make([]vel.ScheduleReading, 100)
	for i := range many {
		many[i] = vlFixSchedule(fmt.Sprintf("s%d", i), late)
	}
	if got := stopped(many...); len(got) != 1 || !strings.Contains(got[0].Detail, "100 schedules have missed runs: s0, s1, s2 and 97 more.") {
		t.Errorf("a hundred late schedules: %+v", got)
	}
	if got := stopped(vlFixSchedule("late", late), vlFixSchedule("long", vlFixAttention(vel.StateCannotRun, ""))); len(got) != 2 || got[1].Subject.Name != "long" {
		t.Errorf("a schedule wrong for another reason: %+v", got)
	}
}

func TestVlAttentionGroupsShareTheBudget(t *testing.T) {
	var rows []veleroProblem
	for i := range 12 {
		rows = append(rows, veleroProblem{ID: fmt.Sprint(i), Category: "backup_failed", Subject: veleroRef{Kind: "Backup"}})
	}
	rows = append(rows, veleroProblem{Category: "server"}, veleroProblem{Subject: veleroRef{Kind: "BackupRepository"}}, veleroProblem{Subject: veleroRef{Kind: "Schedule"}})
	var got []string
	for _, g := range vlScreenGroups(rows) {
		got = append(got, fmt.Sprintf("%s %d/%d", g.title, g.visible, len(g.rows)))
	}
	if want := "Velero server 1/1|Schedules 1/1|Storage 1/1|Backups and restores 5/12"; strings.Join(got, "|") != want {
		t.Errorf("groups %q, want %q", got, want)
	}
}

func TestVlSummaryFacts(t *testing.T) {
	say := func(f fact) string { return fmt.Sprintf("%s/%d/%v", f.Text, f.Tone, f.Unknown) }
	want := func(name string, f fact, text string, tone Tone, unknown bool) {
		t.Helper()
		if say(f) != say(fact{Text: text, Tone: tone, Unknown: unknown}) {
			t.Errorf("%s: %s", name, say(f))
		}
	}
	zero, one := int32(0), int32(1)
	in := func(ns string, replicas, ready *int32) velerosvc.Installation {
		return velerosvc.Installation{Namespace: ns, Server: vel.ServerConfig{Replicas: replicas, ReadyReplicas: ready}}
	}
	type ins = []velerosvc.Installation
	want("no installation", vlScreenServerFact(nil), "unknown", ToneNeutral, true)
	want("unread", vlScreenServerFact(ins{in("a", nil, nil)}), "unknown", ToneNeutral, true)
	want("down", vlScreenServerFact(ins{in("a", &zero, &zero)}), "not running", ToneUnhealthy, false)
	want("one of two down", vlScreenServerFact(ins{in("a", &zero, nil), in("b", &one, &one)}), "not running in a", ToneUnhealthy, false)
	want("none ready", vlScreenServerFact(ins{in("a", &one, nil)}), "not ready", ToneDegraded, false)
	want("one unread", vlScreenServerFact(ins{in("a", nil, nil), in("b", &one, &one)}), "running where Radar can read it", ToneHealthy, false)
	want("running", vlScreenServerFact(ins{in("a", &one, &one)}), "running", ToneHealthy, false)

	paused := vlFixSchedule("p", func(s *vel.ScheduleReading) { s.State = vel.StatePaused })
	odd := vlFixSchedule("u", func(s *vel.ScheduleReading) { s.State = vel.StateUnknown })
	type sc = []vel.ScheduleReading
	want("no schedules", vlScreenSchedulesFact(nil, false), "none", ToneNeutral, false)
	want("none read", vlScreenSchedulesFact(nil, true), "unknown — not read", ToneNeutral, true)
	want("fine", vlScreenSchedulesFact(sc{vlFixSchedule("a"), paused}, false), "2, 1 paused, none need attention", ToneHealthy, false)
	want("a cron Radar cannot read", vlScreenSchedulesFact(sc{odd}, true), "1 Radar can read, 1 with a cron Radar can’t read", ToneNeutral, true)
	want("late", vlScreenSchedulesFact(sc{vlFixSchedule("a", vlFixAttention(vel.StateLate, "")), paused}, false), "1 of 2 need attention, 1 paused", ToneUnhealthy, false)

	bad := vlFixLocation("b", func(l *vel.LocationReading) { l.Phase = "Unavailable" })
	fresh := vlFixLocation("n", func(l *vel.LocationReading) { l.Phase = "" })
	type lc = []vel.LocationReading
	want("no locations", vlScreenStorageFact(nil, false), "no locations", ToneUnhealthy, false)
	want("one", vlScreenStorageFact(lc{vlFixLocation("a")}, false), "1 of 1 location available", ToneHealthy, false)
	want("one, read in part", vlScreenStorageFact(lc{vlFixLocation("a")}, true), "1 of 1 Radar can read locations available", ToneHealthy, false)
	want("one bad", vlScreenStorageFact(lc{vlFixLocation("a"), bad}, false), "1 of 2 locations available", ToneUnhealthy, false)
	want("not validated", vlScreenStorageFact(lc{fresh}, false), "0 of 1 location available", ToneNeutral, true)

	newest := func(scheds sc, partial bool) string { f, _ := vlScreenNewestFact(scheds, partial); return say(f) }
	none := vlFixSchedule("x", func(s *vel.ScheduleReading) { s.Runs = vel.ScheduleRuns{Read: vel.RunsReadFull} })
	unread := vlFixSchedule("x", func(s *vel.ScheduleReading) { s.Runs = vel.ScheduleRuns{Read: vel.RunsReadUnknown} })
	for name, x := range map[string][2]string{
		"success":    {newest(sc{vlFixSchedule("a"), none}, false), say(fact{Text: "2h ago"})},
		"no runs":    {newest(sc{none}, false), say(fact{Text: "none kept", Tone: ToneDegraded})},
		"unread":     {newest(sc{unread}, false), say(fact{Text: "unknown — backups were not read", Unknown: true})},
		"none read":  {newest(nil, true), say(fact{Text: "unknown — not read", Unknown: true})},
		"none exist": {newest(nil, false), say(fact{Text: "no schedules"})},
	} {
		if x[0] != x[1] {
			t.Errorf("newest, %s: %s, want %s", name, x[0], x[1])
		}
	}
	if f, ref := vlScreenNewestFact(sc{vlFixSchedule("a"), unread}, false); ref == nil || ref.Name != "a-1" || !strings.Contains(f.Detail, "some schedules or their backups were not read") {
		t.Errorf("a partial newest: %+v %+v", f, ref)
	}
}

func TestVlSmallTexts(t *testing.T) {
	for in, want := range map[string]string{"": "", "bucket not found": "bucket not found.", "failed: ": "failed.", "Really?": "Really?", "wait…": "wait…", "x (y)": "x (y)"} {
		if got := vlScreenSentence(in); got != want {
			t.Errorf("vlScreenSentence(%q) = %q, want %q", in, got, want)
		}
	}
	for d, want := range map[time.Duration]string{0: "just now", -30 * time.Second: "just now", 90 * time.Second: "1m ago", 47*time.Hour + time.Minute: "1d ago", 50 * time.Hour: "2d ago"} {
		if got := vlScreenAgo(time.Now().Add(-d)); got != want {
			t.Errorf("%v ago reads %q, want %q", d, got, want)
		}
	}
	denied := vlFixWorkspace(vlPartial("schedules"), vlPartial("backups"))
	if got := vlScreenUnread(denied, "schedules", "backups", "restores"); !strings.HasPrefix(got, "Radar couldn’t read some of the Velero data on this screen: Schedule, Backup (") ||
		!strings.HasSuffix(got, "What it couldn’t read shows as unknown.") {
		t.Errorf("coverage notice %q", got)
	}
	if got := vlScreenUnread(denied, "restores"); got != "" {
		t.Errorf("a notice about kinds the screen does not read: %q", got)
	}
	tokyo := vlFixSchedule("b", func(s *vel.ScheduleReading) { s.Zone = vel.Zone{Name: "Asia/Tokyo", Source: "cron"} })
	guess := vlFixSchedule("c", func(s *vel.ScheduleReading) { s.Zone.Source, s.NextRunCertain = "inferred", false })
	if got := vlScreenZone([]vel.ScheduleReading{vlFixSchedule("a")}); got != "UTC" {
		t.Errorf("one zone: %q", got)
	}
	if vlScreenZone([]vel.ScheduleReading{vlFixSchedule("a"), tokyo}) != "" || vlScreenZone([]vel.ScheduleReading{guess}) != "" {
		t.Error("a zone that is mixed or guessed is shown as shared")
	}
	if got := vlScreenNextTip(guess); !strings.Contains(got, " · an estimate: An offset read from the name") {
		t.Errorf("estimate tip %q", got)
	}
	due := vlFixSchedule("d", func(s *vel.ScheduleReading) { s.State, s.NextRun = vel.StateDue, vlAgo(time.Minute) })
	if got := vlScreenNextRun(due, time.Now()); got != "due now" {
		t.Errorf("due within its grace: %q", got)
	}
}

func TestVlRunListTexts(t *testing.T) {
	r := &veleroRunList{plural: "backups"}
	const none = "No failed backups"
	say := func(want string) {
		t.Helper()
		if got := vlScreenRunsEmpty(r, none); got != want {
			t.Errorf("empty list %q, want %q", got, want)
		}
	}
	say("Loading backups…")
	r.err = errors.New("boom")
	say("Backups could not be read: boom")
	r.loaded, r.data.Coverage.State = true, "full"
	r.data.Runs = make([]velerosvc.RunRow, 5000)
	say("No failed backups.")
	if got := vlScreenRunsNotes(r); len(got) != 1 || got[0] != "The last refresh of backups failed (boom); what is shown is from before it." {
		t.Errorf("notes %q", got)
	}
	r.err, r.data.Truncated, r.data.Total = nil, true, 6000
	say("No failed backups in the newest 5,000.")
	if got := vlScreenRunsNotes(r); len(got) != 1 || got[0] != "Only the newest 5000 of 6000 backups are listed." {
		t.Errorf("notes %q", got)
	}
	if vlScreenBounded(3, r) != "≥3" || vlScreenBounded(0, r) != "0" {
		t.Error("a truncated list's counts are lower bounds, but zero is not shown as one")
	}
	r.data.Coverage.State = "denied"
	if got := vlScreenRunsEmpty(r, none); !strings.HasPrefix(got, "No failed backups in what Radar could read (") {
		t.Errorf("read in part: %q", got)
	}
}

func TestVlDraft(t *testing.T) {
	v := newVeleroView()
	v.data = vlFixWorkspace()
	if got := vlScreenDraft(veleroBackupItem, v); !strings.Contains(got, "\n  namespace: velero\n") || !strings.Contains(got, "kind: Backup") {
		t.Errorf("draft %s", got)
	}
	v.data.Installations = append(v.data.Installations, velerosvc.Installation{Namespace: "dr"})
	if got := vlScreenDraft(veleroBackupItem, v); !strings.Contains(got, "namespace: <velero-installation-namespace>") {
		t.Errorf("draft with two installations %s", got)
	}
	v.installation = "dr"
	if got := vlScreenDraft(veleroBackupItem, v); !strings.Contains(got, "\n  namespace: dr\n") {
		t.Errorf("draft in the chosen installation %s", got)
	}
}

// ---- The screens

func vlScreenHarness(t *testing.T, d any) *harness {
	h := newHarness(t)
	h.api.mu.Lock()
	h.api.velero = true
	h.api.mu.Unlock()
	if d != nil {
		h.route("/api/velero/workspace", d)
	}
	h.app.refreshCluster()
	h.settle()
	h.click("Backup & restore Velero")
	h.until("the workspace", func() bool { return h.app.velero.loaded || h.app.velero.err != nil })
	h.settle()
	return h
}

func TestVlOverviewScreen(t *testing.T) {
	h := vlScreenHarness(t, vlFixWorkspace(func(d *velerosvc.WorkspaceResponse) {
		d.Schedules = append(d.Schedules,
			vlFixSchedule("refused", func(s *vel.ScheduleReading) { s.IncludedNamespaces = []string{"*", "shop"} }),
			vlFixSchedule("resting", func(s *vel.ScheduleReading) { s.State, s.IncludedNamespaces = vel.StatePaused, []string{"shop"} }))
		d.Schedules[0].IncludedNamespaces = []string{"shop"}
	}))
	h.wantTexts("the Overview", "Overview", "Velero server:", "running", "3, 1 paused, none need attention", "Newest successful scheduled backup:", "2h ago",
		"1 of 1 location available", "Needs attention", "Nothing needs attention.", "Coverage", "Namespaces not in any schedule:", "Selects nothing:", "refused",
		"Paused:", "resting", "kept for the server’s default")
	h.tt.SetSize(1600, 900)
	h.settle()
	h.wantTexts("the wide Overview", "KEPT FOR", "server default")
	h.click("Schedules")
	if h.app.velero.tab != veleroTabSchedules {
		t.Fatalf("the Schedules fact opened screen %d", h.app.velero.tab)
	}
	h.click("nightly")
	h.settle()
	if d := h.app.detail; d == nil || d.item.Kind != "Schedule" || d.name != "nightly" {
		t.Fatalf("the schedule did not open: %+v", d)
	}
}

func TestVlScheduleAndLocationScreens(t *testing.T) {
	h := vlScreenHarness(t, vlFixWorkspace(func(d *velerosvc.WorkspaceResponse) {
		d.Schedules = append(d.Schedules,
			vlFixSchedule("expired", func(s *vel.ScheduleReading) { s.Runs = vel.ScheduleRuns{Read: vel.RunsReadFull}; s.TTL = "72h0m0s" }),
			vlFixSchedule("default-loc", func(s *vel.ScheduleReading) { s.Location.ViaDefault = true }))
		d.Locations = append(d.Locations, vlFixLocation("dr", func(l *vel.LocationReading) {
			l.Phase, l.Message, l.AccessMode, l.Frequency = "Unavailable", "rpc error: NoSuchBucket: the bucket does not exist", "ReadOnly", nil
			l.Schedules = []vel.ScheduleRef{{Name: "w1"}, {Name: "w2", ViaDefault: true}, {Name: "w3"}, {Name: "w4"}, {Name: "w5"}}
		}), vlFixLocation("unread", func(l *vel.LocationReading) { l.Phase, l.LastValidation, l.Backups, l.Schedules = "", nil, nil, nil }))
	}))
	h.app.veleroTab(veleroTabSchedules)
	h.settle()
	h.wantTexts("the narrow Schedules", "Daily at 2:00 (UTC)", "kept for 3 days")
	h.tt.SetSize(1600, 900)
	h.settle()
	h.wantTexts("Schedules", "3 schedules", "RUNS (UTC)", "Daily at 2:00", "0 2 * * *", "On schedule", "Completed", "submitted 2h ago", "None kept", "3 days",
		"the default; not set on the schedule")
	h.app.veleroTab(veleroTabLocations)
	h.settle()
	h.wantTexts("Storage locations", "3 locations", "aws · backups", "read-only", "Unavailable", "The bucket doesn’t exist", "not restorable", "frequency unknown",
		"Not validated yet", "Unknown — backups were not read", "Unknown — no access to schedules", "w3", "(as the default)", "and 2 more")
	h.wantNoTexts("before the fold opens", "w4")
	h.click("and 2 more")
	h.wantTexts("after the fold opens", "w4", "w5", "Show fewer")
}

func TestVlScreensSayWhatIsMissing(t *testing.T) {
	h := vlScreenHarness(t, vlFixWorkspace(vlPartial("schedules"), func(d *velerosvc.WorkspaceResponse) { d.Schedules = nil }))
	h.wantTexts("a partial read", "unknown — not read", "Nothing in what Radar can read needs attention.", "unknown, Radar can’t read every schedule")
	h.wantNoTexts("a partial read", "Nothing needs attention.", "none")

	h = vlScreenHarness(t, velerosvc.WorkspaceResponse{Context: "kind-demo"})
	h.wantTexts("no Velero", "Velero is not installed")
}

func TestVlSeveralInstallations(t *testing.T) {
	h := vlScreenHarness(t, vlFixWorkspace(func(d *velerosvc.WorkspaceResponse) {
		d.Installations = append(d.Installations, velerosvc.Installation{Namespace: "dr-velero", Server: vel.ServerConfig{Source: vel.ServerUnread}})
		d.Schedules = append(d.Schedules, vlFixSchedule("weekly", func(s *vel.ScheduleReading) { s.Namespace = "dr-velero" }))
	}))
	h.wantTexts("both", "All installations", "nightly", "weekly", "running where Radar can read it")
	h.click("dr-velero")
	h.wantTexts("one", "weekly")
	h.wantNoTexts("one", "nightly")
}

// The four kinds have Radar's own lists, so opening one anywhere lands there.
func TestVlKindsOpenTheirScreens(t *testing.T) {
	h := vlScreenHarness(t, vlFixWorkspace())
	item, ok := h.app.catalog.ForRef("Backup", veleroGroup)
	if !ok {
		t.Fatal("no Backup kind")
	}
	h.app.setKind("pods")
	h.app.setKind(item.ID())
	h.settle()
	if h.app.page != pageVelero || h.app.velero.tab != veleroTabBackups {
		t.Fatalf("Backup opened page %q, screen %d", h.app.page, h.app.velero.tab)
	}
	h.tt.SetSize(1600, 900)
	h.settle()
	h.wantTexts("Backups", "Create backup", "ERRORS · WARNINGS")
	h.click("Create backup")
	h.settle()
	if d := h.app.creating; d == nil || !strings.Contains(d.base, "\n  namespace: velero\n") {
		t.Fatalf("no draft in the installation: %+v", d)
	}
}

func TestVlIssueRowsLinkToIssues(t *testing.T) {
	h := vlScreenHarness(t, vlFixWorkspace(func(d *velerosvc.WorkspaceResponse) {
		d.Issues, d.IssueTotals = []velerosvc.Issue{vlFixIssue("Backup", "a")}, map[string]int{"velero": 1}
	}))
	h.click("See in Issues →")
	if h.app.page != pageIssues {
		t.Fatalf("opened %q", h.app.page)
	}
}

// The other velero.io kinds stay reachable under the entry, and a filter finds
// a screen by the kind it lists.
func TestVlSidebar(t *testing.T) {
	h := vlScreenHarness(t, vlFixWorkspace())
	if tabs, _ := h.app.vlScreenNavShown("backupstoragelocation"); !slices.Equal(tabs, []int{veleroTabLocations}) {
		t.Errorf("the filter by kind leaves %v", tabs)
	}
	if tabs, _ := h.app.vlScreenNavShown("velero"); len(tabs) != len(veleroTabs) {
		t.Errorf("the filter by name leaves %v", tabs)
	}
	if tabs, kinds := h.app.vlScreenNavShown("configmap"); len(tabs)+len(kinds) != 0 {
		t.Errorf("an unrelated filter leaves %v %v", tabs, kinds)
	}
	h.app.setKind("pods")
	h.settle()
	h.wantNoTexts("away from Velero", "Storage locations")
	h.click("Backup & restore Velero")
	h.settle()
	h.click("Storage locations")
	if h.app.page != pageVelero || h.app.velero.tab != veleroTabLocations {
		t.Fatalf("page %q, screen %d", h.app.page, h.app.velero.tab)
	}
}

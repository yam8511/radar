package nativeui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/internal/server"
	"github.com/skyhook-io/radar/pkg/capacityapi"
	"github.com/skyhook-io/radar/pkg/health"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

func TestHomeShowsTheClusterAndItsCards(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHome)
	h.settle()
	h.until("the issues to load", func() bool { return h.app.home.issueList.ok && h.app.home.helm.ok })
	h.settle()
	h.wantTexts("Home", "Kubernetes v1.31", "nodes, all ready", "ACTIVE ISSUES", "EXPLORE", "All resources", "Topology", "Live Traffic",
		"2 recent warning events", "Recent changes", "Helm", "All nodes →", "25%", "1 / 4 cpu")
	h.click("View all")
	if h.app.page != pageIssues {
		t.Errorf("View all opened %q", h.app.page)
	}
}

func TestHomeOpensAnIssueAndTheWarningEvents(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHome)
	h.settle()
	h.until("the issues to load", func() bool { return h.app.home.issueList.ok })
	h.settle()
	first := h.app.home.issueList.data.Issues[0]
	h.click(issueTitle(first))
	if h.app.page != pageIssues {
		t.Fatalf("the issue opened %q", h.app.page)
	}
	h.app.setKind(pageHome)
	h.settle()
	h.click("2 recent warning events")
	if h.app.page != pageTimeline || !h.app.tl.list || h.app.tl.filter.source != sourceEvents || !h.app.tl.filter.problems {
		t.Errorf("warning events opened %q, list %v, filter %+v", h.app.page, h.app.tl.list, h.app.tl.filter)
	}
}

func TestHomeSaysWhyThereIsNothingToRead(t *testing.T) {
	h := newHarness(t)
	h.route("/api/dashboard", map[string]any{"accessRestricted": true})
	h.app.setKind(pageHome)
	h.settle()
	h.until("the summary", func() bool { return h.app.home.dash.ok })
	h.settle()
	h.wantTexts("a caller without namespaces", "No Namespace Access")
}

func TestHomeKeepsTheLastSummaryWhenARefreshFails(t *testing.T) {
	h := newHarness(t)
	h.app.setKind(pageHome)
	h.settle()
	h.until("the summary", func() bool { return h.app.home.dash.ok })
	h.route("/api/dashboard", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "{\"error\":\"boom\"}", http.StatusInternalServerError)
	})
	h.app.refreshHome()
	h.until("the failure", func() bool { return h.app.home.dash.err != nil })
	h.settle()
	h.wantTexts("a failed refresh", "nodes, all ready")
	if !strings.Contains(h.allText(), "Couldn’t refresh") {
		t.Error("stale figures are not marked")
	}
}

func TestHomeGridAvoidsALoneLastCard(t *testing.T) {
	for _, x := range []struct {
		n          int
		width      float32
		cols, last int
	}{{4, 900, 2, 2}, {4, 1200, 4, 4}, {3, 900, 3, 3}, {1, 900, 1, 1}, {5, 900, 3, 2}, {6, 620, 2, 2}, {4, 250, 1, 1}} {
		if cols, last := homeGridColumns(x.n, x.width, 12); cols != x.cols || last != x.last {
			t.Errorf("%d cards in %v: %d columns, %d last; want %d, %d", x.n, x.width, cols, last, x.cols, x.last)
		}
	}
}

func TestSplitBarKeepsAFailureVisible(t *testing.T) {
	spans := splitWidths(200, []splitPart{{1, toneCrit}, {999, toneOK}, {0, toneWarn}})
	if len(spans) != 2 || spans[0].w != 6 || spans[1].w != 192 || spans[1].x != 8 {
		t.Errorf("spans %+v", spans)
	}
	if splitWidths(200, nil) != nil {
		t.Error("an empty bar drew parts")
	}
}

func TestCompactCountsNeverRoundAFloorUp(t *testing.T) {
	for _, x := range []struct {
		n     float64
		floor bool
		want  string
	}{{1945, false, "1,945"}, {34567, false, "34.6K"}, {34590, true, "34.5K"}, {2_000_000, false, "2M"}} {
		if got := compactCount(x.n, 10000, x.floor); got != x.want {
			t.Errorf("%v floor %v: %q, want %q", x.n, x.floor, got, x.want)
		}
	}
	if got := boundedCount(0, true); got != "–" {
		t.Errorf("a lower-bound zero reads %q", got)
	}
}

func TestPoolRequestsJoinOnlyTheSameNodes(t *testing.T) {
	pool := server.DashboardNodePool{ID: "gke-nodepool/a", CPUAllocatableMillis: 4000, MemoryAllocatableMiB: 8192, Counts: health.NodeFleetCounts{Total: 2}}
	group := capacityapi.CapacityGroupSummary{ID: "gke-nodepool/a", NodeCount: 2,
		Allocatable:       &capacityapi.QuantityObservation{Resources: capacityapi.ResourceVector{"cpu": "4", "memory": "8Gi"}, Certainty: capacityapi.CertaintyExact},
		ScheduledRequests: &capacityapi.QuantityObservation{Resources: capacityapi.ResourceVector{"cpu": "1500m", "memory": "2Gi"}, Certainty: capacityapi.CertaintyLowerBound}}
	cpu, mem, floor, ok := requestsByPool(&pool, []capacityapi.CapacityGroupSummary{group})
	if !ok || cpu != 1500 || mem != 2048 || !floor {
		t.Errorf("cpu %v mem %v floor %v ok %v", cpu, mem, floor, ok)
	}
	group.NodeCount = 3
	if _, _, _, ok := requestsByPool(&pool, []capacityapi.CapacityGroupSummary{group}); ok {
		t.Error("joined two reads of different nodes")
	}
}

func TestWorkloadRowsSayWhatWasNotCounted(t *testing.T) {
	var d Dashboard
	d.ResourceCounts.Deployments = server.ResourceCount{Total: 5, Available: 3, Unavailable: 1, ScaledToZero: 1}
	d.ResourceCounts.Restricted = []string{"statefulsets"}
	d.ResourceCounts.Jobs.Total = 4
	d.Health.Healthy, d.Health.Error = 7, 1
	got := map[string]healthRow{}
	for _, r := range workloadRows(&d) {
		got[r.label] = r
	}
	if r := got["Deployments"]; r.note != "1 unavailable · 1 scaled to 0" || r.ok != 3 {
		t.Errorf("Deployments %+v", r)
	}
	if r := got["StatefulSets"]; r.absent != "can’t list" {
		t.Errorf("StatefulSets %+v", r)
	}
	if _, ok := got["Jobs"]; ok {
		t.Error("Jobs show without a failure")
	}
	if r := got["Pods"]; r.total != 8 || r.note != "1 failing" {
		t.Errorf("Pods %+v", r)
	}
}

func TestChangeLanesKeepTheNewestAndTheBigChanges(t *testing.T) {
	now := time.Now()
	ev := func(name, typ string, age time.Duration) TimelineEvent {
		return TimelineEvent{ID: name + typ + age.String(), Kind: "Deployment", Name: name, EventType: typ, Timestamp: now.Add(-age), Source: "informer"}
	}
	events := []TimelineEvent{ev("a", "update", time.Second), ev("b", "update", time.Minute), ev("a", "add", 2*time.Second), ev("c", "delete", 25*time.Hour)}
	pod := ev("p", "update", time.Second)
	pod.Kind = "Pod"
	lanes := changeLanes(relevantChanges(append(events, pod), now))
	if len(lanes) != 2 || lanes[0].name != "a" {
		t.Fatalf("lanes %+v", lanes)
	}
	marks := laneMarks(lanes[0].events, now, homeSpans[laneSpan(lanes, now)].d)
	if len(marks) != 1 || marks[0].event.EventType != "add" {
		t.Errorf("two changes in one slot drew %+v", marks)
	}
}

func TestHelmCardVerdicts(t *testing.T) {
	a := &App{home: &homeView{}}
	release := func(name, status, health string) HelmRelease {
		return HelmRelease{Name: name, Chart: name, Status: status, ResourceHealth: health}
	}
	a.home.helm.ok = true
	if a.helmCard() != nil {
		t.Error("an empty inventory shows a card")
	}
	a.home.helm.data.Releases = []HelmRelease{release("a", "deployed", "healthy")}
	if card := a.helmCard(); !card.calm || card.partial != "" {
		t.Errorf("all healthy: %+v", card)
	}
	a.home.helm.data.Releases = append(a.home.helm.data.Releases, release("b", "failed", ""), release("c", "pending-upgrade", ""))
	if card := a.helmCard(); card.calm || card.status != "1 failed" || card.tone != toneCrit {
		t.Errorf("a failure: %+v", card)
	}
	a.home.helm.data.Releases = []HelmRelease{release("a", "deployed", "unknown")}
	if card := a.helmCard(); card.calm && card.partial == "" {
		t.Error("unknown health went calm")
	}
}

func TestIssueChips(t *testing.T) {
	for _, x := range []struct {
		is   issuesapi.Issue
		want string
	}{
		{issuesapi.Issue{IssueTiming: "started_after_resource_was_healthy", IssueTimingBasis: "owner_condition"}, "health regressed"},
		{issuesapi.Issue{IssueTiming: "started_at_resource_creation", IssueTimingBasis: "condition", Kind: "Deployment", Group: "apps"}, "since deploy"},
		{issuesapi.Issue{IssueTiming: "started_at_resource_creation", IssueTimingBasis: "condition", OnsetUnknown: true}, ""},
		{issuesapi.Issue{}, ""},
	} {
		if got := issueChip(x.is); got != x.want {
			t.Errorf("%s/%s: %q, want %q", x.is.IssueTiming, x.is.IssueTimingBasis, got, x.want)
		}
	}
}

func TestEveryHomeDrawingParses(t *testing.T) {
	if len(homeDrawings) != 21 {
		t.Fatalf("%d drawings", len(homeDrawings))
	}
	for name := range homeDrawings {
		for tone := toneOK; tone <= toneQuiet; tone++ {
			for _, dark := range []bool{false, true} {
				s := drawingSVG(name, tone, dark)
				if strings.Contains(s, "class=") {
					t.Errorf("%s keeps a class", name)
				}
				if _, err := ui.ParseSVG([]byte(s)); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}
		}
	}
}

func TestABusyHomeNamesWhatNeedsAttention(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1500, 1600)
	showBusyHome(h)
	h.wantTexts("the cluster", "prod-east", "Google Kubernetes Engine", "acme-prod · us-east1", "Kubernetes v1.31.4-gke.1 · Upgrade impact", "nodes, 8 ready", "1 not healthy")
	h.wantTexts("the pools", "default", "batch", "v1.30", "All 2 pools →", "64%", "Cordoned", "Under pressure")
	h.wantTexts("the workloads", "2 unavailable · 3 scaled to 0", "1 failing · 3 degraded", "1 pending")
	h.wantTexts("the cards", "From Hubble", "6 changes in 24h", "1 expires within a week", "18 cert-manager certificates", "38 high", "22 of 76 covered", "Rightsizing")
	h.click("Certificates")
	if h.app.page == pageHome {
		t.Error("the card opened nothing")
	}
}

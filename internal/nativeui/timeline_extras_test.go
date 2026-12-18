package nativeui

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func eventsAnswer(lines ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("since") == "" {
			for _, l := range lines {
				fmt.Fprintln(w, l)
			}
		}
		fmt.Fprint(w, `{"type":"end","cursor":"e:1"}`+"\n")
	}
}

func agoStamp(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }

// runningCodeEvent is a rebuilt RunningCodeChanged row of one container.
func runningCodeEvent() string {
	return `{"id":"rc","timestamp":"` + agoStamp(2*time.Minute) + `","kind":"Deployment","apiVersion":"apps/v1","namespace":"default","name":"api",` +
		`"eventType":"update","source":"informer","reason":"RunningCodeChanged","diff":{"summary":"running code","fields":[{"path":"running.app",` +
		`"oldValue":{"image":"ghcr.io/x/api:1","digest":"sha256:aaaaaaaaaaaaaaaa"},` +
		`"newValue":{"image":"ghcr.io/x/api:2","digest":"sha256:bbbbbbbbbbbbbbbb","revision":{"value":"0123456789abcdef0123"},"repository":{"value":"https://github.com/acme/api.git"},` +
		`"reconstructed":true,"approximateTime":true,"setBy":{"manager":"kubectl-client-side-apply"}}}]}}`
}

func TestTimelineListShowsARunningCodeChange(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1700, 900)
	h.route("/api/timeline/events", eventsAnswer(runningCodeEvent()))
	h.app.setKind(pageTimeline)
	h.settle()
	h.click("List view")
	h.settle()
	h.wantTexts("the card", "update", "acme/api", "From ReplicaSet history", "image set by kubectl", "time approximate", "after 2m ago", "Showing 1 event")
	h.wantNoTexts("the card", "running code")
	h.click("Expand changes")
	h.settle()
	h.wantTexts("the diff", "Running code · app", "from ReplicaSet history", "Old image: image names a repository but no commit")
	h.click("Collapse changes")
}

func TestTimelineDiffShowsHiddenValues(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1700, 900)
	h.route("/api/timeline/events", eventsAnswer(`{"id":"s","timestamp":"`+agoStamp(time.Minute)+`","kind":"Deployment","apiVersion":"apps/v1","namespace":"default","name":"api",`+
		`"eventType":"update","source":"informer","diff":{"summary":"2 fields","fields":[{"path":"spec.token","oldValue":"(value hidden)","newValue":"(value hidden)"},{"path":"spec.extra","oldValue":null,"newValue":"(set)"}]}}`))
	h.app.setKind(pageTimeline)
	h.settle()
	h.click("List view")
	h.settle()
	h.click("Expand changes")
	h.settle()
	h.wantTexts("the rows", "spec.token", "Changed", "Set", "value hidden")
	h.wantNoTexts("the rows", "(value hidden)", "(set)")
}

func TestTimelineListCardSelectsAndCarriesToTheLanes(t *testing.T) {
	h := timelineHarness(t)
	tv := h.app.tl
	h.click("List view")
	h.settle()
	ev := tv.listView.items[1].event
	h.click(ev.Kind + " " + ev.Name)
	h.settle()
	if tv.selected != ev.ID {
		t.Fatalf("selected %q, want %q", tv.selected, ev.ID)
	}
	h.click("Timeline view")
	h.settle()
	h.wantTexts("the drawer", "WITHIN ±15 MIN")
	h.click("List view")
	h.settle()
	h.click(ev.Kind + " " + ev.Name)
	h.settle()
	if tv.selected != "" {
		t.Errorf("a second click left %q chosen", tv.selected)
	}
}

func TestTimelineListOnlyRoutineSaysWhatMatches(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1700, 900)
	h.route("/api/timeline/events", eventsAnswer(
		`{"id":"p1","timestamp":"`+agoStamp(time.Minute)+`","kind":"Pod","apiVersion":"v1","namespace":"default","name":"web-1","eventType":"add","source":"informer"}`,
		`{"id":"p2","timestamp":"`+agoStamp(2*time.Minute)+`","kind":"Pod","apiVersion":"v1","namespace":"default","name":"web-2","eventType":"add","source":"informer"}`))
	h.app.setKind(pageTimeline)
	h.settle()
	h.click("List view")
	h.settle()
	h.wantTexts("the empty list", "All matching activity is routine", "2 routine events match. Warnings and failures would show here.", "Show routine activity")
	h.wantNoTexts("the empty list", "Clear filters")
	h.app.tl.filter.hideDeleted = true
	h.settle()
	h.wantTexts("the empty list", "Clear filters")
}

func TestTimelineEmptyListNotesRBACAndNamespace(t *testing.T) {
	h := newHarness(t)
	h.tt.SetSize(1700, 900)
	h.route("/api/capabilities", map[string]any{"resources": map[string]any{"pods": true, "secrets": false, "gateways": false}})
	h.route("/api/timeline/events", eventsAnswer())
	h.app.refreshCluster()
	h.app.setNamespaces([]string{"default"})
	h.app.setKind(pageTimeline)
	h.settle()
	h.click("List view")
	h.settle()
	h.wantTexts("the empty list", "No activity found", "Some resource types are not monitored due to RBAC restrictions", "Filtering by namespace: ", "default")
}

func TestTimelineRBACNoteIgnoresOptionalKinds(t *testing.T) {
	h := newHarness(t)
	h.route("/api/capabilities", map[string]any{"resources": map[string]any{"pods": true, "gateways": false, "httpRoutes": false}})
	h.app.refreshCluster()
	h.settle()
	if h.app.limitedAccess() {
		t.Error("optional CRDs read as a restriction")
	}
}

func TestTimelineLargeClusterPicksANamespace(t *testing.T) {
	h := timelineHarness(t)
	tv := h.app.tl
	tv.topo = &Topology{RequiresNamespaceFilter: true}
	h.settle()
	h.wantTexts("the picker", "Large Cluster Detected", "Switch to list view")
	tv.nsQuery = "zzz"
	h.settle()
	h.wantTexts("the picker", "No namespaces match “zzz”")
	tv.nsQuery = ""
	h.settle()
	if len(h.app.namespaces) == 0 {
		t.Fatal("no namespaces to pick")
	}
	n := h.app.namespaces[0]
	h.click(n)
	h.settle()
	if got := h.app.timelineNamespaces(); len(got) != 1 || got[0] != n {
		t.Errorf("picked %v", got)
	}
}

func TestTimelineToolbarTipsFollowTheSource(t *testing.T) {
	for src, want := range map[eventSource]string{
		sourceChanges: "Only changes that left the resource unhealthy or degraded.",
		sourceEvents:  "Only Warning-type events (e.g. ImagePullBackOff, FailedScheduling).",
		sourceAll:     "Only problem activity: Warning events and changes that left a resource unhealthy or degraded. Combines with the source pick.",
	} {
		if got := problemsTip(src); got != want {
			t.Errorf("%v: %q", src, got)
		}
	}
}

package nativeui

import (
	"strings"
	"testing"
	"time"
)

const fakeSHA = "52474dc896abb91b498254d8b5bf9e76ad8dd84a"

func TestSourceRows(t *testing.T) {
	img := func(container, repo, rev, reason string) ImageSource {
		var i ImageSource
		i.Container, i.Image = container, container+":1"
		if repo != "" {
			i.Source.Repository = &SourceValue{Value: repo}
			i.Source.Revision = &SourceValue{Value: rev}
		}
		if reason != "" {
			i.Unknown = &struct {
				Reason string `json:"reason"`
			}{reason}
		}
		return i
	}
	rows := sourceRows(WorkloadSource{
		TemplateContainers: []string{"api", "worker", "migrate", "cache"},
		Images: []ImageSource{
			img("api", "https://g/x/app", "a", ""),
			img("worker", "https://g/x/app", "a", ""),
			img("migrate", "https://g/x/app", "b", ""),
			img("cache", "", "", "no_source_metadata"),
			img("istio-proxy", "", "", "no_source_metadata"),
		},
	})
	if len(rows) != 3 {
		t.Fatalf("got %d rows: %+v", len(rows), rows)
	}
	if strings.Join(rows[0].containers, ",") != "api,worker" || rows[1].revision != "b" || rows[2].unknown != "no_source_metadata" {
		t.Errorf("rows %+v %+v %+v", rows[0], rows[1], rows[2])
	}
	for _, r := range rows {
		for _, c := range r.containers {
			if c == "istio-proxy" {
				t.Error("an injected sidecar is shown as the workload's source")
			}
		}
	}
}

func openDeploymentWithGitea(t *testing.T, h *harness) {
	t.Helper()
	h.app.loadGitea()
	h.settle()
	openDeployment(t, h)
	h.until("the runs", func() bool {
		v := h.app.detail.source
		return v != nil && v.loaded && len(v.rows) == 1 && v.rows[0].runsLoaded
	})
	h.settle()
}

func TestDeploymentShowsTheRunThatBuiltItsCommit(t *testing.T) {
	h := newHarness(t)
	openDeploymentWithGitea(t, h)
	for _, want := range []string{"Source", "admin/app", "52474dc", "#2 deploy.yaml · Ship it", "success", "Re-run"} {
		if !h.tt.HasText(want) {
			t.Errorf("Overview lacks %q; texts %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("istio-proxy") {
		t.Error("the injected sidecar is listed")
	}

	var opened string
	h.app.OpenURL = func(u string) error { opened = u; return nil }
	h.tt.Frame()
	if err := h.tt.Click("52474dc"); err != nil {
		t.Fatal(err)
	}
	if opened != "https://git.example.com/admin/app/commit/"+fakeSHA {
		t.Errorf("opened %q", opened)
	}
}

func TestRerunAsksFirstThenFollowsTheRun(t *testing.T) {
	prev := followRunsEvery
	followRunsEvery = 20 * time.Millisecond
	t.Cleanup(func() { followRunsEvery = prev })
	h := newHarness(t)
	openDeploymentWithGitea(t, h)
	if err := h.tt.Click("Re-run"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tt.HasText("Run #2 deploy.yaml again?") {
		t.Fatalf("no confirmation; texts %q", h.tt.Texts())
	}
	if _, ok := h.api.lastWrite("/api/gitea/runs/rerun"); ok {
		t.Fatal("re-ran before confirming")
	}
	if err := h.tt.Click("Run again"); err != nil {
		t.Fatal(err)
	}
	h.until("the re-run", func() bool { _, ok := h.api.lastWrite("/api/gitea/runs/rerun"); return ok })
	wr, _ := h.api.lastWrite("/api/gitea/runs/rerun")
	for _, want := range []string{`"runId":2`, `"revision":"` + fakeSHA + `"`, `"repository":"http://gitea.ci.svc:3000/admin/app"`} {
		if !strings.Contains(wr.body, want) {
			t.Errorf("re-run body %s lacks %s", wr.body, want)
		}
	}
	h.until("the run to show as running", func() bool {
		r := h.app.detail.source.rows[0]
		return r.runs != nil && len(r.runs.Runs) == 1 && !r.runs.Runs[0].Finished()
	})
	before := h.api.hits("/api/gitea/runs")
	h.tt.Frame()
	if h.tt.HasText("Re-run") {
		t.Error("a running run offers Re-run")
	}
	h.until("the running run to be re-read", func() bool { return h.api.hits("/api/gitea/runs") > before })
	// The run finishes; following it stops once a re-read sees that.
	h.api.mu.Lock()
	h.api.giteaRunning = false
	h.api.mu.Unlock()
	h.until("the run to finish", func() bool { return h.app.detail.source.rows[0].runs.Runs[0].Finished() })
	h.settle()
	if !h.tt.HasText("Re-run") {
		t.Error("a finished run does not offer Re-run")
	}
}

func TestWithoutGiteaTheSourceOffersSetup(t *testing.T) {
	h := newHarness(t)
	h.api.giteaUnset = true
	h.app.loadGitea()
	h.settle()
	openDeployment(t, h)
	h.until("the source", func() bool { return h.app.detail.source != nil && h.app.detail.source.loaded })
	h.settle()
	if !h.tt.HasText("http://gitea.ci.svc:3000/admin/app") || !h.tt.HasText("52474dc") {
		t.Errorf("the source is not shown without Gitea; texts %q", h.tt.Texts())
	}
	if h.api.hits("/api/gitea/runs") > 0 {
		t.Error("looked up runs with no Gitea server saved")
	}
	if err := h.tt.Click("Set up Gitea to see the runs that built these commits"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.page != pageGitea || !h.tt.HasText("No Gitea server") {
		t.Errorf("page %q; texts %q", h.app.page, h.tt.Texts())
	}
}

func TestGiteaSettingsSave(t *testing.T) {
	h := newHarness(t)
	h.api.giteaUnset = true
	h.app.showPage(pageGitea)
	h.settle()
	if err := h.tt.Click("Add server"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	d := &h.app.gitea.editing[0]
	d.url, d.tokenFile, d.aliases = " https://git.example.com ", "~/.radar/gitea-token", "http://gitea.ci.svc:3000\n\nssh://git@git.example.com:2222"
	// The alias box grows; Click must see the layout these values make.
	h.tt.Frame()
	if err := h.tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.until("the save", func() bool {
		if g := h.app.gitea; g.saveErr != nil {
			t.Fatalf("save failed: %v", g.saveErr)
		}
		return h.app.gitea.saved
	})
	wr, _ := h.api.lastWrite("/api/gitea/connection")
	for _, want := range []string{`"revision":"r1"`, `"url":"https://git.example.com"`, `"aliases":["http://gitea.ci.svc:3000","ssh://git@git.example.com:2222"]`} {
		if !strings.Contains(wr.body, want) {
			t.Errorf("save body %s lacks %s", wr.body, want)
		}
	}
	h.settle()
	if !h.tt.HasText("Saved. Radar reached every server with its token.") {
		t.Errorf("texts %q", h.tt.Texts())
	}
}

func TestGiteaPageSaysWhyItIsOff(t *testing.T) {
	h := newHarness(t)
	h.app.gitea = &giteaState{loaded: true, conn: GiteaConnection{Reason: "only local"}}
	h.app.page = pageGitea
	h.tt.Frame()
	if !h.tt.HasText("Gitea Actions are off in this Radar") || !h.tt.HasText("only local") {
		t.Errorf("texts %q", h.tt.Texts())
	}
}

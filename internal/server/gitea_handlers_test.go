package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/skyhook-io/radar/internal/auth"
	"github.com/skyhook-io/radar/internal/gitea"
	"github.com/skyhook-io/radar/internal/k8s"
)

const giteaTestSHA = "52474dc896abb91b498254d8b5bf9e76ad8dd84a"

// fakeGiteaAPI serves the few Gitea API calls Radar makes. Runs maps a run id
// to its head commit and status.
type fakeGiteaAPI struct {
	token string
	runs  map[string][2]string
	mu    sync.Mutex
	reran []string
}

func (f *fakeGiteaAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "token "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	run := func(id string) string {
		v := f.runs[id]
		return `{"id":` + id + `,"run_number":` + id + `,"run_attempt":1,"path":"deploy.yaml@refs/heads/main","status":"` + v[1] + `","conclusion":"success","head_sha":"` + v[0] + `"}`
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	switch {
	case p == "/user":
		_, _ = w.Write([]byte(`{"login":"admin"}`))
	case p == "/repos/admin/app/actions/runs":
		var items []string
		for id, v := range f.runs {
			if v[0] == r.URL.Query().Get("head_sha") {
				items = append(items, run(id))
			}
		}
		_, _ = w.Write([]byte(`{"workflow_runs":[` + strings.Join(items, ",") + `]}`))
	case strings.HasPrefix(p, "/repos/admin/app/actions/runs/") && strings.HasSuffix(p, "/rerun") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/repos/admin/app/actions/runs/"), "/rerun")
		f.mu.Lock()
		f.reran = append(f.reran, id)
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(run(id)))
	case strings.HasPrefix(p, "/repos/admin/app/actions/runs/"):
		id := strings.TrimPrefix(p, "/repos/admin/app/actions/runs/")
		if _, ok := f.runs[id]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(run(id)))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type giteaFixture struct {
	s       *Server
	api     *fakeGiteaAPI
	url     string
	tokFile string
	dir     string
}

func newGiteaFixture(t *testing.T, listen string, authMode string) *giteaFixture {
	t.Helper()
	t.Cleanup(k8s.SetTestLocalMode())
	previous := k8s.SetTestClient(nil)
	t.Cleanup(func() { k8s.SetTestClient(previous) })
	api := &fakeGiteaAPI{token: "good", runs: map[string][2]string{
		"2": {giteaTestSHA, "completed"},
		"3": {"0000000000000000000000000000000000000000", "completed"},
		"4": {giteaTestSHA, "running"},
	}}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	tok := filepath.Join(dir, "token")
	if err := os.WriteFile(tok, []byte("good\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &giteaFixture{
		s:   &Server{listenAddress: listen, authConfig: auth.Config{Mode: authMode}, giteaStore: gitea.NewStore(filepath.Join(dir, "config.json"))},
		api: api, url: srv.URL, tokFile: tok, dir: dir,
	}
}

func (f *giteaFixture) do(t *testing.T, h http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
	return rec
}

func (f *giteaFixture) save(t *testing.T, aliases ...string) {
	t.Helper()
	st := gitea.Settings{Servers: []gitea.Server{{URL: f.url, TokenFile: f.tokFile, Aliases: aliases}}}
	_, rev, _ := f.s.giteaStore.Get()
	if _, err := f.s.giteaStore.Update(t.Context(), rev, st); err != nil {
		t.Fatal(err)
	}
}

func errCode(rec *httptest.ResponseRecorder) string {
	var body struct {
		Code string `json:"error_code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Code
}

func TestGiteaRoutesServeOnlyAPrivateLocalRadar(t *testing.T) {
	for _, tc := range []struct {
		name, listen, auth string
		local              bool
	}{
		{name: "private local", listen: "127.0.0.1", local: true},
		{name: "shared without sign-in", listen: "0.0.0.0"},
		{name: "signed in", listen: "127.0.0.1", auth: "proxy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGiteaFixture(t, tc.listen, tc.auth)
			var conn giteaConnectionResponse
			rec := f.do(t, f.s.handleGetGiteaConnection, http.MethodGet, "/api/gitea/connection", "")
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conn) != nil || conn.Available != tc.local || (!tc.local && conn.Reason == "") {
				t.Fatalf("GET connection = %d %s", rec.Code, rec.Body)
			}
			if tc.local {
				return
			}
			calls := map[string]*httptest.ResponseRecorder{
				"PUT connection": f.do(t, f.s.handlePutGiteaConnection, http.MethodPut, "/api/gitea/connection", `{"servers":[]}`),
				"runs":           f.do(t, f.s.handleGiteaRuns, http.MethodGet, "/api/gitea/runs?repository=x&revision="+giteaTestSHA, ""),
				"rerun":          f.do(t, f.s.handleGiteaRerun, http.MethodPost, "/api/gitea/runs/rerun", `{}`),
			}
			for name, rec := range calls {
				if rec.Code != http.StatusForbidden || errCode(rec) != giteaCodeLocalOnly {
					t.Errorf("%s = %d %s", name, rec.Code, rec.Body)
				}
			}
			if len(f.api.reran) > 0 {
				t.Error("a shared Radar re-ran a run")
			}
		})
	}
}

func TestGiteaCapability(t *testing.T) {
	for _, local := range []bool{true, false} {
		listen := "0.0.0.0"
		if local {
			listen = "127.0.0.1"
		}
		f := newGiteaFixture(t, listen, "")
		var caps struct {
			GiteaLocalConnection *bool `json:"giteaLocalConnection"`
			Features             struct {
				GiteaActions bool `json:"giteaActions"`
			} `json:"features"`
		}
		rec := f.do(t, f.s.handleCapabilities, http.MethodGet, "/api/capabilities", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil || caps.GiteaLocalConnection == nil || *caps.GiteaLocalConnection != local || !caps.Features.GiteaActions {
			t.Errorf("local=%t: capabilities %d %s", local, rec.Code, rec.Body)
		}
	}
}

func TestGiteaSaveTriesTheTokenFirst(t *testing.T) {
	f := newGiteaFixture(t, "127.0.0.1", "")
	bad := filepath.Join(f.dir, "bad")
	_ = os.WriteFile(bad, []byte("wrong"), 0o600)
	rec := f.do(t, f.s.handlePutGiteaConnection, http.MethodPut, "/api/gitea/connection", `{"servers":[{"url":"`+f.url+`/","tokenFile":"`+filepath.ToSlash(bad)+`"}]}`)
	if rec.Code != http.StatusBadGateway || errCode(rec) != giteaCodeToken {
		t.Fatalf("rejected token = %d %s", rec.Code, rec.Body)
	}
	if st, _, _ := f.s.giteaStore.Get(); len(st.Servers) != 0 {
		t.Fatal("a server whose token was rejected was saved")
	}

	_, rev, _ := f.s.giteaStore.Get()
	rec = f.do(t, f.s.handlePutGiteaConnection, http.MethodPut, "/api/gitea/connection", `{"revision":"`+rev+`","servers":[{"url":"`+f.url+`/","tokenFile":"`+filepath.ToSlash(f.tokFile)+`","aliases":["http://gitea.ci.svc:3000"]}]}`)
	var conn giteaConnectionResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conn) != nil || len(conn.Servers) != 1 || conn.Servers[0].URL != f.url || conn.Revision == "" {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "good") {
		t.Error("the response carries the token")
	}
	stale := f.do(t, f.s.handlePutGiteaConnection, http.MethodPut, "/api/gitea/connection", `{"revision":"stale","servers":[]}`)
	if stale.Code != http.StatusConflict {
		t.Errorf("stale save = %d %s", stale.Code, stale.Body)
	}

	_ = os.Remove(f.tokFile)
	rec = f.do(t, f.s.handleGetGiteaConnection, http.MethodGet, "/api/gitea/connection", "")
	if json.Unmarshal(rec.Body.Bytes(), &conn) != nil || conn.Servers[0].TokenError == "" {
		t.Errorf("a missing token file is not reported: %s", rec.Body)
	}
}

func TestGiteaRunsForACommit(t *testing.T) {
	f := newGiteaFixture(t, "127.0.0.1", "")
	if rec := f.do(t, f.s.handleGiteaRuns, http.MethodGet, "/api/gitea/runs?repository=x&revision="+giteaTestSHA, ""); rec.Code != http.StatusNotFound || errCode(rec) != giteaCodeNotSet {
		t.Errorf("nothing saved = %d %s", rec.Code, rec.Body)
	}
	f.save(t, "http://gitea.ci.svc.cluster.local:3000")

	rec := f.do(t, f.s.handleGiteaRuns, http.MethodGet, "/api/gitea/runs?repository=http://gitea.ci.svc.cluster.local:3000/admin/app&revision="+strings.ToUpper(giteaTestSHA), "")
	var out giteaRunsResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("runs = %d %s", rec.Code, rec.Body)
	}
	if out.Owner != "admin" || out.Repo != "app" || out.CommitURL != f.url+"/admin/app/commit/"+giteaTestSHA || len(out.Runs) != 2 {
		t.Errorf("got %+v", out)
	}

	for name, target := range map[string]string{
		"short revision": "/api/gitea/runs?repository=" + f.url + "/admin/app&revision=52474dc",
		"no repository":  "/api/gitea/runs?revision=" + giteaTestSHA,
	} {
		if rec := f.do(t, f.s.handleGiteaRuns, http.MethodGet, target, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := f.do(t, f.s.handleGiteaRuns, http.MethodGet, "/api/gitea/runs?repository=https://other.example.com/admin/app&revision="+giteaTestSHA, ""); rec.Code != http.StatusNotFound || errCode(rec) != giteaCodeNotSet {
		t.Errorf("unknown server = %d %s", rec.Code, rec.Body)
	}
}

func TestGiteaRerunIsBoundToTheReviewedRun(t *testing.T) {
	f := newGiteaFixture(t, "127.0.0.1", "")
	f.save(t)
	rerun := func(id string) *httptest.ResponseRecorder {
		return f.do(t, f.s.handleGiteaRerun, http.MethodPost, "/api/gitea/runs/rerun", `{"repository":"`+f.url+`/admin/app","revision":"`+giteaTestSHA+`","runId":`+id+`}`)
	}
	for id, want := range map[string]int{"3": http.StatusConflict, "4": http.StatusConflict, "9": http.StatusNotFound} {
		if rec := rerun(id); rec.Code != want {
			t.Errorf("run %s = %d %s, want %d", id, rec.Code, rec.Body, want)
		}
	}
	if len(f.api.reran) > 0 {
		t.Fatalf("re-ran %v: another commit's run, an unfinished run or a missing run", f.api.reran)
	}
	rec := rerun("2")
	if rec.Code != http.StatusCreated || rec.Header().Get("Content-Type") != "application/json" || len(f.api.reran) != 1 || f.api.reran[0] != "2" {
		t.Errorf("rerun = %d %s; reran %v", rec.Code, rec.Body, f.api.reran)
	}
}

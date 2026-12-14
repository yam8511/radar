package gitea

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tokenFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMatch(t *testing.T) {
	s := Settings{Servers: []Server{
		{URL: "https://git.example.com", Aliases: []string{"http://gitea.ci.svc.cluster.local:3000", "ssh://git@git-ssh.example.com:2222"}},
		{URL: "https://example.com/gitea"},
	}}
	cases := []struct {
		repo, server, owner, name string
	}{
		{"https://git.example.com/LEDA/nomos", "https://git.example.com", "LEDA", "nomos"},
		{"http://git.example.com/LEDA/nomos.git", "https://git.example.com", "LEDA", "nomos"},
		{"https://GIT.example.com:443/LEDA/nomos/", "https://git.example.com", "LEDA", "nomos"},
		{"http://gitea.ci.svc.cluster.local:3000/LEDA/AI-EDA", "https://git.example.com", "LEDA", "AI-EDA"},
		{"ssh://git@git-ssh.example.com:2222/LEDA/gravity.git", "https://git.example.com", "LEDA", "gravity"},
		{"https://example.com/gitea/team/app", "https://example.com/gitea", "team", "app"},
		// Not a repository: one segment too many or too few, another port, another host.
		{"https://git.example.com/LEDA/nomos/src/branch/main", "", "", ""},
		{"https://git.example.com/LEDA", "", "", ""},
		{"https://git.example.com:8443/LEDA/nomos", "", "", ""},
		{"https://example.com/team/app", "", "", ""},
		{"not a url", "", "", ""},
	}
	for _, c := range cases {
		got, ok := Match(s, c.repo)
		if c.server == "" {
			if ok {
				t.Errorf("%s matched %+v", c.repo, got)
			}
			continue
		}
		if !ok || got.Server.URL != c.server || got.Owner != c.owner || got.Name != c.name {
			t.Errorf("%s: got %+v %v, want %s %s/%s", c.repo, got, ok, c.server, c.owner, c.name)
		}
	}
	scp, ok := Match(Settings{Servers: []Server{{URL: "https://git.example.com", Aliases: []string{"ssh://git@git.example.com"}}}}, "git@git.example.com:team/app.git")
	if !ok || scp.Owner != "team" || scp.Name != "app" {
		t.Errorf("scp-like address: %+v %v", scp, ok)
	}
	if r, _ := Match(s, "https://git.example.com/LEDA/nomos"); r.CommitURL("abc") != "https://git.example.com/LEDA/nomos/commit/abc" {
		t.Errorf("commit URL %q", r.CommitURL("abc"))
	}
}

func TestValidate(t *testing.T) {
	tf := tokenFile(t, "secret")
	ok := Settings{Servers: []Server{{URL: "https://a.example.com", TokenFile: tf}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Settings{
		"ftp URL":          {Servers: []Server{{URL: "ftp://a.example.com", TokenFile: tf}}},
		"user in URL":      {Servers: []Server{{URL: "https://me@a.example.com", TokenFile: tf}}},
		"relative token":   {Servers: []Server{{URL: "https://a.example.com", TokenFile: "token"}}},
		"missing token":    {Servers: []Server{{URL: "https://a.example.com", TokenFile: tf + ".gone"}}},
		"same address":     {Servers: []Server{{URL: "https://a.example.com", TokenFile: tf}, {URL: "http://a.example.com", TokenFile: tf}}},
		"alias of another": {Servers: []Server{{URL: "https://a.example.com", TokenFile: tf}, {URL: "https://b.example.com", TokenFile: tf, Aliases: []string{"https://a.example.com"}}}},
	}
	for name, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNormalize(t *testing.T) {
	home, _ := os.UserHomeDir()
	got := Settings{Servers: []Server{{URL: " https://a.example.com/ ", TokenFile: "~/t", Aliases: []string{" ", "http://x/ "}}}}.Normalize()
	sv := got.Servers[0]
	if sv.URL != "https://a.example.com" || sv.TokenFile != filepath.Join(home, "t") || len(sv.Aliases) != 1 || sv.Aliases[0] != "http://x" {
		t.Errorf("got %+v", sv)
	}
}

func TestReadToken(t *testing.T) {
	if tok, err := (Server{TokenFile: tokenFile(t, "  abc\n")}).ReadToken(); err != nil || tok != "abc" {
		t.Errorf("got %q %v", tok, err)
	}
	for _, content := range []string{"", "\n", "a b"} {
		if _, err := (Server{TokenFile: tokenFile(t, content)}).ReadToken(); err == nil {
			t.Errorf("%q accepted", content)
		}
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(filepath.Join(dir, "config.json"))
	got, rev, err := st.Get()
	if err != nil || len(got.Servers) != 0 {
		t.Fatalf("empty store: %+v %v", got, err)
	}
	s := Settings{Servers: []Server{{URL: "https://a.example.com", TokenFile: filepath.Join(dir, "token")}}}
	rev2, err := st.Update(context.Background(), rev, s)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _ := st.Get(); len(got.Servers) != 1 || got.Servers[0].URL != "https://a.example.com" {
		t.Errorf("read back %+v", got)
	}
	if _, err := st.Update(context.Background(), rev, Settings{}); !errors.Is(err, ErrConflict) {
		t.Errorf("stale revision: %v", err)
	}
	if _, err := st.Update(context.Background(), rev2, Settings{}); err != nil {
		t.Errorf("current revision: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "gitea.json"))
	if strings.Contains(string(data), "secret") {
		t.Error("the store holds a token")
	}
	_ = os.WriteFile(filepath.Join(dir, "gitea.json"), []byte(`{"version":1,"servers":[],"extra":1}`), 0o600)
	if _, _, err := st.Get(); err == nil {
		t.Error("unknown field accepted")
	}
}

const sha = "52474dc896abb91b498254d8b5bf9e76ad8dd84a"

func fakeGitea(t *testing.T, handler http.HandlerFunc) (Repo, *Client) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	sv := Server{URL: srv.URL, TokenFile: tokenFile(t, "tok")}
	return Repo{Server: sv, Owner: "admin", Name: "app"}, NewClient(sv)
}

func TestRunsForCommit(t *testing.T) {
	repo, c := fakeGitea(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token tok" || r.URL.Path != "/api/v1/repos/admin/app/actions/runs" || r.URL.Query().Get("head_sha") != sha {
			http.Error(w, "unexpected", http.StatusTeapot)
			return
		}
		_, _ = w.Write([]byte(`{"workflow_runs":[
			{"id":2,"run_number":2,"run_attempt":1,"display_title":"Deploy","path":"deploy.yaml@refs/heads/main","event":"push","status":"completed","conclusion":"success","head_sha":"` + sha + `","head_branch":"main","started_at":"2026-12-14T00:10:00Z","completed_at":"0001-01-01T00:00:00Z","html_url":"http://gitea.svc:3000/admin/app/actions/runs/2"},
			{"id":3,"head_sha":"0000000000000000000000000000000000000000"}]}`))
	})
	runs, err := c.RunsForCommit(context.Background(), repo, sha)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("a run for another commit was kept: %+v", runs)
	}
	r := runs[0]
	if r.Workflow != "deploy.yaml" || r.Conclusion != "success" || r.CompletedAt != "" || r.URL != repo.Server.URL+"/admin/app/actions/runs/2" {
		t.Errorf("got %+v", r)
	}
}

func TestClientErrors(t *testing.T) {
	cases := map[int]error{
		http.StatusUnauthorized: ErrToken, http.StatusForbidden: ErrToken, http.StatusNotFound: ErrNotFound,
		http.StatusBadRequest: ErrRefused, http.StatusBadGateway: ErrUnavailable, http.StatusFound: ErrUnavailable,
	}
	for status, want := range cases {
		repo, c := fakeGitea(t, func(w http.ResponseWriter, r *http.Request) {
			if status == http.StatusFound {
				// The client must not carry the token to where this points.
				w.Header().Set("Location", "http://elsewhere.invalid/")
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"nope"}`))
		})
		if _, err := c.GetRun(context.Background(), repo, 1); !errors.Is(err, want) {
			t.Errorf("%d: got %v, want %v", status, err, want)
		}
	}
	repo, _ := fakeGitea(t, func(http.ResponseWriter, *http.Request) {})
	repo.Server.TokenFile = filepath.Join(t.TempDir(), "gone")
	if _, err := NewClient(repo.Server).GetRun(context.Background(), repo, 1); !errors.Is(err, ErrToken) {
		t.Errorf("missing token file: %v", err)
	}
}

func TestRerun(t *testing.T) {
	var method, path string
	repo, c := fakeGitea(t, func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":2,"run_attempt":2,"status":"queued","head_sha":"` + sha + `"}`))
	})
	run, err := c.Rerun(context.Background(), repo, 2)
	if err != nil || method != http.MethodPost || path != "/api/v1/repos/admin/app/actions/runs/2/rerun" || run.Attempt != 2 || run.Finished() {
		t.Errorf("got %+v %v (%s %s)", run, err, method, path)
	}
}

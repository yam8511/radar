package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Errors a call can end in, so handlers can tell the person what to fix.
var (
	// ErrToken is a token Radar could not read, or one the server rejected.
	ErrToken = errors.New("gitea token")
	// ErrNotFound is a repository or run the token cannot see; Gitea answers
	// the same for both.
	ErrNotFound = errors.New("gitea not found")
	// ErrUnavailable is a server that did not answer, or answered with
	// something other than its API.
	ErrUnavailable = errors.New("gitea unavailable")
	// ErrRefused is a request Gitea understood and refused, such as a re-run
	// of a run that has not finished.
	ErrRefused = errors.New("gitea refused")
)

// maxResponseBytes bounds what Radar reads of one answer: a page of runs
// with their actors and repository is tens of KiB.
const maxResponseBytes = 4 << 20

// Run is one Gitea Actions workflow run.
type Run struct {
	ID          int64  `json:"id"`
	RunNumber   int64  `json:"runNumber"`
	Attempt     int64  `json:"attempt"`
	Title       string `json:"title"`
	Workflow    string `json:"workflow"`
	Event       string `json:"event"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion,omitempty"`
	HeadSHA     string `json:"headSha"`
	Branch      string `json:"branch,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	CompletedAt string `json:"completedAt,omitempty"`
	URL         string `json:"url"`
}

// Finished reports a run that is no longer queued or running, the only kind
// Gitea re-runs.
func (r Run) Finished() bool { return r.Status == "completed" }

type wireRun struct {
	ID           int64  `json:"id"`
	RunNumber    int64  `json:"run_number"`
	RunAttempt   int64  `json:"run_attempt"`
	DisplayTitle string `json:"display_title"`
	Path         string `json:"path"`
	Event        string `json:"event"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	HeadSHA      string `json:"head_sha"`
	HeadBranch   string `json:"head_branch"`
	StartedAt    string `json:"started_at"`
	CompletedAt  string `json:"completed_at"`
	HTMLURL      string `json:"html_url"`
}

func (w wireRun) run(repo Repo) Run {
	// path is "<file>@<ref>"; the file is the workflow's name in Gitea's UI.
	workflow, _, _ := strings.Cut(w.Path, "@")
	return Run{
		ID: w.ID, RunNumber: w.RunNumber, Attempt: w.RunAttempt,
		Title: w.DisplayTitle, Workflow: workflow, Event: w.Event,
		Status: w.Status, Conclusion: w.Conclusion, HeadSHA: w.HeadSHA, Branch: w.HeadBranch,
		StartedAt: zeroTime(w.StartedAt), CompletedAt: zeroTime(w.CompletedAt),
		// Links use the configured URL, not the one Gitea reports, which is its
		// ROOT_URL and may be an address only the cluster resolves.
		URL: repo.WebURL() + "/actions/runs/" + strconv.FormatInt(w.ID, 10),
	}
}

func zeroTime(t string) string {
	if strings.HasPrefix(t, "0001-01-01") {
		return ""
	}
	return t
}

// Client calls one Gitea server's API.
type Client struct {
	server Server
	http   *http.Client
}

func NewClient(server Server) *Client {
	return &Client{server: server, http: &http.Client{
		Timeout: 15 * time.Second,
		// A redirect would carry the token to wherever it points.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, out any) error {
	token, err := c.server.ReadToken()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrToken, err)
	}
	u := c.server.URL + "/api/v1" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %s did not answer", ErrUnavailable, c.server.URL)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("%w: reading %s's answer: %v", ErrUnavailable, c.server.URL, err)
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("%w: %s answered with more than 4 MiB", ErrUnavailable, c.server.URL)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%w: %s rejected the token", ErrToken, c.server.URL)
	case resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: the token may not do this on %s%s", ErrToken, c.server.URL, giteaMessage(body))
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w%s", ErrRefused, giteaMessage(body))
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return fmt.Errorf("%w: %s redirected to %s; save the address it redirects to", ErrUnavailable, c.server.URL, resp.Header.Get("Location"))
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return fmt.Errorf("%w: %s answered %d", ErrUnavailable, c.server.URL, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: %s did not answer like a Gitea API", ErrUnavailable, c.server.URL)
	}
	return nil
}

func giteaMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) != nil || m.Message == "" {
		return ""
	}
	if len(m.Message) > 300 {
		m.Message = m.Message[:300] + "…"
	}
	return ": " + m.Message
}

// User returns the login the token belongs to, which proves it works.
func (c *Client) User(ctx context.Context) (string, error) {
	var u struct {
		Login string `json:"login"`
	}
	if err := c.do(ctx, http.MethodGet, "/user", nil, &u); err != nil {
		return "", err
	}
	if u.Login == "" {
		return "", fmt.Errorf("%w: %s did not answer like a Gitea API", ErrUnavailable, c.server.URL)
	}
	return u.Login, nil
}

// MaxRuns is how many of a commit's runs Radar lists, newest first.
const MaxRuns = 20

// RunsForCommit lists the repository's runs for one commit, newest first.
func (c *Client) RunsForCommit(ctx context.Context, repo Repo, sha string) ([]Run, error) {
	var out struct {
		Runs []wireRun `json:"workflow_runs"`
	}
	q := url.Values{"head_sha": {sha}, "limit": {strconv.Itoa(MaxRuns)}}
	if err := c.do(ctx, http.MethodGet, repoPath(repo)+"/actions/runs", q, &out); err != nil {
		return nil, err
	}
	runs := make([]Run, 0, len(out.Runs))
	for _, w := range out.Runs {
		// Gitea filters by head_sha, but a run for another commit must never
		// be shown as having built this one.
		if strings.EqualFold(w.HeadSHA, sha) {
			runs = append(runs, w.run(repo))
		}
	}
	return runs, nil
}

// GetRun reads one run.
func (c *Client) GetRun(ctx context.Context, repo Repo, id int64) (Run, error) {
	var w wireRun
	if err := c.do(ctx, http.MethodGet, repoPath(repo)+"/actions/runs/"+strconv.FormatInt(id, 10), nil, &w); err != nil {
		return Run{}, err
	}
	return w.run(repo), nil
}

// Rerun runs a finished run again, as a new attempt of the same run.
func (c *Client) Rerun(ctx context.Context, repo Repo, id int64) (Run, error) {
	var w wireRun
	if err := c.do(ctx, http.MethodPost, repoPath(repo)+"/actions/runs/"+strconv.FormatInt(id, 10)+"/rerun", nil, &w); err != nil {
		return Run{}, err
	}
	return w.run(repo), nil
}

func repoPath(r Repo) string {
	return "/repos/" + url.PathEscape(r.Owner) + "/" + url.PathEscape(r.Name)
}

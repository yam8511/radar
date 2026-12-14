package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SourceValue is one piece of source evidence and where Radar found it.
type SourceValue struct {
	Value string `json:"value"`
	From  string `json:"from"`
}

// ImageSource is one container image's source evidence
// (internal/images.ImageSource).
type ImageSource struct {
	Container string `json:"container"`
	Kind      string `json:"kind"`
	Image     string `json:"image"`
	Source    struct {
		Repository *SourceValue `json:"repository"`
		Revision   *SourceValue `json:"revision"`
	} `json:"source"`
	Unknown *struct {
		Reason string `json:"reason"`
	} `json:"unknown"`
}

type WorkloadSource struct {
	Images             []ImageSource `json:"images"`
	TemplateContainers []string      `json:"templateContainers"`
}

// sourceKinds are the kinds /workloads/{kind}/…/source reads, by the path
// segment it takes.
var sourceKinds = map[string]string{
	"Deployment": "deployments", "StatefulSet": "statefulsets", "DaemonSet": "daemonsets",
	"ReplicaSet": "replicasets", "Job": "jobs", "CronJob": "cronjobs", "Rollout": "rollouts",
}

func hasSource(item KindItem) bool {
	_, ok := sourceKinds[item.Kind]
	if item.Kind == "Rollout" {
		return ok && item.Group == "argoproj.io"
	}
	return ok && (item.Group == "apps" || item.Group == "batch")
}

func (c *Client) WorkloadSource(ctx context.Context, kind, namespace, name string) (WorkloadSource, error) {
	var out WorkloadSource
	err := c.do(ctx, http.MethodGet, "/workloads/"+sourceKinds[kind]+"/"+url.PathEscape(namespace)+"/"+url.PathEscape(name)+"/source", nil, &out)
	return out, err
}

type GiteaServer struct {
	URL        string   `json:"url"`
	TokenFile  string   `json:"tokenFile"`
	Aliases    []string `json:"aliases"`
	TokenError string   `json:"tokenError,omitempty"`
}

type GiteaConnection struct {
	Available bool          `json:"available"`
	Reason    string        `json:"reason"`
	Revision  string        `json:"revision"`
	Servers   []GiteaServer `json:"servers"`
}

func (c *Client) GiteaConnection(ctx context.Context) (GiteaConnection, error) {
	var out GiteaConnection
	err := c.do(ctx, http.MethodGet, "/gitea/connection", nil, &out)
	return out, err
}

// SaveGiteaConnection replaces the saved servers. The server tries each
// token first and refuses the save if one is rejected.
func (c *Client) SaveGiteaConnection(ctx context.Context, revision string, servers []GiteaServer) (GiteaConnection, error) {
	var out GiteaConnection
	type server struct {
		URL       string   `json:"url"`
		TokenFile string   `json:"tokenFile"`
		Aliases   []string `json:"aliases,omitempty"`
	}
	body := struct {
		Revision string   `json:"revision"`
		Servers  []server `json:"servers"`
	}{Revision: revision, Servers: []server{}}
	for _, s := range servers {
		body.Servers = append(body.Servers, server{s.URL, s.TokenFile, s.Aliases})
	}
	err := c.sendTimeout(ctx, 40*time.Second, http.MethodPut, "/gitea/connection", nil, body, &out)
	return out, err
}

type GiteaRun struct {
	ID          int64  `json:"id"`
	RunNumber   int64  `json:"runNumber"`
	Attempt     int64  `json:"attempt"`
	Title       string `json:"title"`
	Workflow    string `json:"workflow"`
	Event       string `json:"event"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion"`
	HeadSHA     string `json:"headSha"`
	Branch      string `json:"branch"`
	StartedAt   string `json:"startedAt"`
	CompletedAt string `json:"completedAt"`
	URL         string `json:"url"`
}

func (r GiteaRun) Finished() bool { return r.Status == "completed" }

type GiteaRuns struct {
	Server    string     `json:"server"`
	Owner     string     `json:"owner"`
	Repo      string     `json:"repo"`
	RepoURL   string     `json:"repoUrl"`
	CommitURL string     `json:"commitUrl"`
	Runs      []GiteaRun `json:"runs"`
	MaxRuns   int        `json:"maxRuns"`
}

func (c *Client) GiteaRuns(ctx context.Context, repository, revision string) (GiteaRuns, error) {
	var out GiteaRuns
	err := c.do(ctx, http.MethodGet, "/gitea/runs", url.Values{"repository": {repository}, "revision": {revision}}, &out)
	return out, err
}

// GiteaRerun runs a finished run again. The server refuses it when the run
// no longer belongs to that repository and commit.
func (c *Client) GiteaRerun(ctx context.Context, repository, revision string, runID int64) (GiteaRun, error) {
	var out GiteaRun
	err := c.send(ctx, http.MethodPost, "/gitea/runs/rerun", nil, map[string]any{"repository": repository, "revision": revision, "runId": runID}, &out)
	return out, err
}

// sourceRow is one source the workload's images were built from. Containers
// built from the same commit of the same repository share a row.
type sourceRow struct {
	containers []string
	images     []string
	repository string
	revision   string
	unknown    string // why the source is not known; empty when it is
	runs       *GiteaRuns
	runsErr    error
	runsLoaded bool
	following  bool // a re-read of an unfinished run is scheduled
}

func (r *sourceRow) key() string { return r.repository + "@" + r.revision }

type sourceView struct {
	rows   []*sourceRow
	err    error
	loaded bool
	gen    int
}

// sourceRows groups a workload's images by where they were built from. Images
// the workload's own template does not declare, such as an injected mesh
// sidecar, are left out: they say nothing about this workload's code.
func sourceRows(s WorkloadSource) []*sourceRow {
	declared := map[string]bool{}
	for _, c := range s.TemplateContainers {
		declared[c] = true
	}
	var rows []*sourceRow
	byKey := map[string]*sourceRow{}
	for _, img := range s.Images {
		if len(declared) > 0 && !declared[img.Container] {
			continue
		}
		r := &sourceRow{}
		if img.Source.Repository != nil {
			r.repository = img.Source.Repository.Value
		}
		if img.Source.Revision != nil {
			r.revision = img.Source.Revision.Value
		}
		if r.repository == "" || r.revision == "" {
			r.unknown = "unknown"
			if img.Unknown != nil && img.Unknown.Reason != "" {
				r.unknown = img.Unknown.Reason
			}
			r.repository, r.revision = "", ""
		}
		k := r.key() + "|" + r.unknown
		if r.unknown != "" {
			k += "|" + img.Container
		}
		if prev, ok := byKey[k]; ok {
			prev.containers = append(prev.containers, img.Container)
			prev.images = append(prev.images, img.Image)
			continue
		}
		r.containers, r.images = []string{img.Container}, []string{img.Image}
		byKey[k] = r
		rows = append(rows, r)
	}
	return rows
}

// unknownSourceText says why Radar can't tell what an image was built from
// (docs/workload-source.md has the full list).
func unknownSourceText(reason string) string {
	switch reason {
	case "no_source_metadata":
		return "The image records no source repository or commit."
	case "registry_auth_required":
		return "The registry needs credentials Radar does not have."
	case "registry_blocked":
		return "Radar's network rules do not allow reading this image's registry."
	case "registry_unavailable":
		return "The image's registry did not answer."
	case "image_not_found":
		return "The registry no longer has this image."
	case "image_identity_unknown":
		return "The Pod has not pulled its image yet."
	case "rate_limited":
		return "The registry is limiting requests; try again later."
	case "budget_exhausted":
		return "Reading the registry took too long; try again."
	}
	return "Radar cannot tell what this image was built from (" + reason + ")."
}

type giteaState struct {
	conn    GiteaConnection
	err     error
	loaded  bool
	gen     int
	editing []giteaDraft
	saving  bool
	saveErr error
	saved   bool
}

// giteaDraft is one server as typed in the settings form.
type giteaDraft struct {
	url, tokenFile, aliases string
	tokenError              string
}

func draftsOf(conn GiteaConnection) []giteaDraft {
	out := make([]giteaDraft, 0, len(conn.Servers))
	for _, s := range conn.Servers {
		out = append(out, giteaDraft{url: s.URL, tokenFile: s.TokenFile, aliases: strings.Join(s.Aliases, "\n"), tokenError: s.TokenError})
	}
	return out
}

func (d giteaDraft) server() GiteaServer {
	s := GiteaServer{URL: strings.TrimSpace(d.url), TokenFile: strings.TrimSpace(d.tokenFile)}
	for _, a := range strings.FieldsFunc(d.aliases, func(r rune) bool { return r == '\n' || r == ',' }) {
		if a = strings.TrimSpace(a); a != "" {
			s.Aliases = append(s.Aliases, a)
		}
	}
	return s
}

// loadGitea reads the saved Gitea servers, which decide whether workload
// sources look up their runs.
func (a *App) loadGitea() {
	if a.gitea == nil {
		a.gitea = &giteaState{}
	}
	g := a.gitea
	g.gen++
	gen := g.gen
	go func() {
		conn, err := a.client.GiteaConnection(context.Background())
		a.post(func() {
			if a.gitea != g || g.gen != gen {
				return
			}
			g.conn, g.err, g.loaded = conn, err, true
			if !g.saving {
				g.editing = draftsOf(conn)
			}
		})
	}()
}

func (a *App) giteaReady() bool {
	return a.gitea != nil && a.gitea.loaded && a.gitea.err == nil && a.gitea.conn.Available && len(a.gitea.conn.Servers) > 0
}

func (a *App) saveGitea() {
	g := a.gitea
	if g == nil || g.saving {
		return
	}
	servers := make([]GiteaServer, 0, len(g.editing))
	for _, d := range g.editing {
		if s := d.server(); s.URL != "" || s.TokenFile != "" {
			servers = append(servers, s)
		}
	}
	g.saving, g.saveErr, g.saved = true, nil, false
	revision := g.conn.Revision
	go func() {
		conn, err := a.client.SaveGiteaConnection(context.Background(), revision, servers)
		a.post(func() {
			g.saving = false
			if err != nil {
				g.saveErr = err
				return
			}
			g.conn, g.editing, g.saved = conn, draftsOf(conn), true
			g.gen++
			if d := a.detail; d != nil && d.source != nil {
				a.loadSource()
			}
		})
	}()
}

// loadSource reads what the open workload's images were built from, then,
// with Gitea set up, the runs that built each commit.
func (a *App) loadSource() {
	d := a.detail
	if d == nil || !d.loaded || d.err != nil || !hasSource(d.item) {
		return
	}
	if d.source == nil {
		d.source = &sourceView{}
	}
	v := d.source
	v.gen++
	gen := v.gen
	kind, ns, name := d.item.Kind, d.namespace, d.name
	lookRuns := a.giteaReady()
	go func() {
		src, err := a.client.WorkloadSource(context.Background(), kind, ns, name)
		rows := sourceRows(src)
		a.post(func() {
			if d.source != v || v.gen != gen {
				return
			}
			// Keep the runs already shown for a source that did not change, so
			// a refresh does not blank the section.
			old := map[string]*sourceRow{}
			for _, r := range v.rows {
				old[r.key()] = r
			}
			for _, r := range rows {
				if prev, ok := old[r.key()]; ok && r.unknown == "" {
					r.runs, r.runsErr, r.runsLoaded = prev.runs, prev.runsErr, prev.runsLoaded
				}
			}
			v.rows, v.err, v.loaded = rows, err, true
			if lookRuns {
				for _, r := range rows {
					if r.unknown == "" {
						a.loadRuns(d, v, r)
					}
				}
			}
		})
	}()
}

func (a *App) loadRuns(d *detailState, v *sourceView, r *sourceRow) {
	gen := v.gen
	repository, revision := r.repository, r.revision
	go func() {
		runs, err := a.client.GiteaRuns(context.Background(), repository, revision)
		a.post(func() {
			if d.source != v || v.gen != gen {
				return
			}
			r.runs, r.runsErr, r.runsLoaded = &runs, err, true
			if err == nil && anyUnfinished(runs.Runs) {
				a.followRuns(d, v, r)
			}
		})
	}()
}

func anyUnfinished(runs []GiteaRun) bool {
	for _, r := range runs {
		if !r.Finished() {
			return true
		}
	}
	return false
}

// followRunsEvery is how often an open workload re-reads a run that has not
// finished.
var followRunsEvery = 4 * time.Second

func (a *App) followRuns(d *detailState, v *sourceView, r *sourceRow) {
	if r.following {
		return
	}
	r.following = true
	gen := v.gen
	time.AfterFunc(followRunsEvery, func() {
		a.post(func() {
			r.following = false
			if a.detail == d && d.source == v && v.gen == gen {
				a.loadRuns(d, v, r)
			}
		})
	})
}

// rerunState is the open confirmation to run a run again.
type rerunState struct {
	open bool
	row  *sourceRow
	run  GiteaRun
	busy bool
	err  error
}

func (a *App) runRerun() {
	rs := a.rerun
	d := a.detail
	if rs == nil || rs.busy || d == nil || d.source == nil {
		return
	}
	rs.busy, rs.err = true, nil
	v, row, run := d.source, rs.row, rs.run
	go func() {
		next, err := a.client.GiteaRerun(context.Background(), row.repository, row.revision, run.ID)
		a.post(func() {
			rs.busy = false
			if err != nil {
				rs.err = err
				return
			}
			rs.open = false
			a.notice = fmt.Sprintf("Run #%d is running again (attempt %d)", run.RunNumber, next.Attempt)
			if d.source == v {
				a.loadRuns(d, v, row)
			}
		})
	}()
}

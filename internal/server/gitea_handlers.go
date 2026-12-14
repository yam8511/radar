package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/gitea"
)

// The Gitea routes call Gitea with a token from a file on the machine Radar
// runs on, so only a private local Radar (local config, auth off, loopback
// listener) serves them. Anywhere else the token would act for whoever
// reaches Radar: everyone on a shared listener, every signed-in user, every
// Hub member. The routes read nothing from the cluster; the UI reads a
// workload's source repository and commit from /workloads/.../source, which
// carries the caller's own access checks, and passes them here.

const (
	giteaCodeLocalOnly   = "localOnly"
	giteaCodeNotSet      = "notConfigured"
	giteaCodeToken       = "giteaToken"
	giteaCodeNotFound    = "giteaNotFound"
	giteaCodeUnavailable = "giteaUnavailable"
	giteaCodeRefused     = "giteaRefused"
	giteaCodeChanged     = "runChanged"
	giteaCodeInvalid     = "invalidSettings"
)

const giteaLocalOnlyReason = "Gitea Actions are available only in Radar running on your own machine with sign-in off: the token Radar uses would otherwise act for everyone who can reach this Radar."

func (s *Server) giteaLocal() bool { return s.substrateLocal() }

func (s *Server) gitea() *gitea.Store {
	if s.giteaStore != nil {
		return s.giteaStore
	}
	return gitea.NewStore(config.Path())
}

func (s *Server) requireGiteaLocal(w http.ResponseWriter) bool {
	if !s.giteaLocal() {
		s.writeErrorCode(w, http.StatusForbidden, giteaCodeLocalOnly, giteaLocalOnlyReason)
		return false
	}
	return true
}

type giteaServerView struct {
	URL       string   `json:"url"`
	TokenFile string   `json:"tokenFile"`
	Aliases   []string `json:"aliases"`
	// TokenError says why the token file can't be used; empty when it can.
	// It never carries the token.
	TokenError string `json:"tokenError,omitempty"`
}

type giteaConnectionResponse struct {
	Available bool              `json:"available"`
	Reason    string            `json:"reason,omitempty"`
	Revision  string            `json:"revision,omitempty"`
	Servers   []giteaServerView `json:"servers"`
}

func giteaView(st gitea.Settings, revision string) giteaConnectionResponse {
	out := giteaConnectionResponse{Available: true, Revision: revision, Servers: []giteaServerView{}}
	for _, sv := range st.Servers {
		v := giteaServerView{URL: sv.URL, TokenFile: sv.TokenFile, Aliases: sv.Aliases}
		if v.Aliases == nil {
			v.Aliases = []string{}
		}
		if _, err := sv.ReadToken(); err != nil {
			v.TokenError = err.Error()
		}
		out.Servers = append(out.Servers, v)
	}
	return out
}

// handleGetGiteaConnection answers in every run mode, so the UI can say why
// Gitea Actions are off rather than show an error.
func (s *Server) handleGetGiteaConnection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.giteaLocal() {
		s.writeJSON(w, giteaConnectionResponse{Reason: giteaLocalOnlyReason, Servers: []giteaServerView{}})
		return
	}
	st, revision, err := s.gitea().Get()
	if err != nil {
		s.writeErrorCode(w, http.StatusInternalServerError, giteaCodeInvalid, err.Error())
		return
	}
	s.writeJSON(w, giteaView(st, revision))
}

type giteaConnectionRequest struct {
	Revision string         `json:"revision"`
	Servers  []gitea.Server `json:"servers"`
}

// handlePutGiteaConnection replaces the saved servers. Each server's token is
// tried first; a server that rejects it blocks the save and keeps what was
// saved before.
func (s *Server) handlePutGiteaConnection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireGiteaLocal(w) {
		return
	}
	var req giteaConnectionRequest
	if err := decodeBoundedJSONBody(w, r, 64*1024, &req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.writeError(w, http.StatusRequestEntityTooLarge, "Gitea settings request is too large")
			return
		}
		s.writeErrorCode(w, http.StatusBadRequest, giteaCodeInvalid, "invalid Gitea settings request")
		return
	}
	settings := gitea.Settings{Servers: req.Servers}.Normalize()
	if err := settings.Validate(); err != nil {
		s.writeErrorCode(w, http.StatusBadRequest, giteaCodeInvalid, err.Error())
		return
	}
	for _, sv := range settings.Servers {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		_, err := gitea.NewClient(sv).User(ctx)
		cancel()
		if err != nil {
			s.writeGiteaError(w, "check "+sv.URL, err)
			return
		}
	}
	revision, err := s.gitea().Update(r.Context(), req.Revision, settings)
	switch {
	case errors.Is(err, gitea.ErrConflict):
		s.writeErrorCode(w, http.StatusConflict, "conflict", err.Error())
		return
	case errors.Is(err, gitea.ErrBusy):
		s.writeErrorCode(w, http.StatusServiceUnavailable, "busy", err.Error())
		return
	case err != nil:
		log.Printf("[gitea] Failed to save Gitea settings: %v", err)
		s.writeErrorCode(w, http.StatusInternalServerError, giteaCodeInvalid, err.Error())
		return
	}
	s.writeJSON(w, giteaView(settings, revision))
}

// commitSHA is a full SHA-1 or SHA-256 commit id. Gitea filters runs by the
// whole id only, and an abbreviation could name more than one commit.
var commitSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// giteaRepo resolves a source repository address to a saved server. ok=false
// means the response was written.
func (s *Server) giteaRepo(w http.ResponseWriter, repository string) (gitea.Repo, bool) {
	st, _, err := s.gitea().Get()
	if err != nil {
		s.writeErrorCode(w, http.StatusInternalServerError, giteaCodeInvalid, err.Error())
		return gitea.Repo{}, false
	}
	if len(st.Servers) == 0 {
		s.writeErrorCode(w, http.StatusNotFound, giteaCodeNotSet, "No Gitea server is set up in Radar")
		return gitea.Repo{}, false
	}
	repo, ok := gitea.Match(st, repository)
	if !ok {
		s.writeErrorCode(w, http.StatusNotFound, giteaCodeNotSet, "No saved Gitea server serves "+repository+"; add its address, or the address images record, as an alias")
		return gitea.Repo{}, false
	}
	return repo, true
}

type giteaRunsResponse struct {
	Server     string      `json:"server"`
	Owner      string      `json:"owner"`
	Repo       string      `json:"repo"`
	RepoURL    string      `json:"repoUrl"`
	CommitURL  string      `json:"commitUrl"`
	Runs       []gitea.Run `json:"runs"`
	MaxRuns    int         `json:"maxRuns"`
	ObservedAt string      `json:"observedAt"`
}

// handleGiteaRuns lists the Gitea Actions runs for one commit of a repository
// on a saved server: GET /api/gitea/runs?repository=<address>&revision=<sha>.
// 404 notConfigured when no saved server serves the address.
func (s *Server) handleGiteaRuns(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireGiteaLocal(w) {
		return
	}
	repository := strings.TrimSpace(r.URL.Query().Get("repository"))
	revision := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("revision")))
	if repository == "" || !commitSHA.MatchString(revision) {
		s.writeError(w, http.StatusBadRequest, "repository and a full commit revision are required")
		return
	}
	repo, ok := s.giteaRepo(w, repository)
	if !ok {
		return
	}
	runs, err := gitea.NewClient(repo.Server).RunsForCommit(r.Context(), repo, revision)
	if err != nil {
		s.writeGiteaError(w, "list runs of "+repo.Owner+"/"+repo.Name, err)
		return
	}
	s.writeJSON(w, giteaRunsResponse{
		Server: repo.Server.URL, Owner: repo.Owner, Repo: repo.Name,
		RepoURL: repo.WebURL(), CommitURL: repo.CommitURL(revision),
		Runs: runs, MaxRuns: gitea.MaxRuns, ObservedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

type giteaRerunRequest struct {
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
	RunID      int64  `json:"runId"`
}

// handleGiteaRerun runs a finished run again. It is bound to what the person
// reviewed: the run must still be in that repository and for that commit,
// or the answer is 409 runChanged and nothing runs.
func (s *Server) handleGiteaRerun(w http.ResponseWriter, r *http.Request) {
	if !s.requireGiteaLocal(w) {
		return
	}
	var req giteaRerunRequest
	if err := decodeBoundedJSONBody(w, r, 8*1024, &req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.writeError(w, http.StatusRequestEntityTooLarge, "re-run request is too large")
			return
		}
		s.writeError(w, http.StatusBadRequest, "invalid re-run request")
		return
	}
	revision := strings.ToLower(strings.TrimSpace(req.Revision))
	if strings.TrimSpace(req.Repository) == "" || !commitSHA.MatchString(revision) || req.RunID <= 0 {
		s.writeError(w, http.StatusBadRequest, "repository, a full commit revision and runId are required")
		return
	}
	repo, ok := s.giteaRepo(w, req.Repository)
	if !ok {
		return
	}
	client := gitea.NewClient(repo.Server)
	run, err := client.GetRun(r.Context(), repo, req.RunID)
	if err != nil {
		s.writeGiteaError(w, "read the run", err)
		return
	}
	if !strings.EqualFold(run.HeadSHA, revision) {
		s.writeErrorCode(w, http.StatusConflict, giteaCodeChanged, "That run built another commit, so Radar did not run it again")
		return
	}
	if !run.Finished() {
		s.writeErrorCode(w, http.StatusConflict, giteaCodeChanged, "That run has not finished; wait for it before running it again")
		return
	}
	run, err = client.Rerun(r.Context(), repo, req.RunID)
	if err != nil {
		s.writeGiteaError(w, "re-run the run", err)
		return
	}
	log.Printf("[gitea] Re-ran %s/%s run %d (commit %s)", repo.Owner, repo.Name, req.RunID, revision)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	s.writeJSON(w, run)
}

func (s *Server) writeGiteaError(w http.ResponseWriter, action string, err error) {
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, gitea.ErrToken):
		s.writeErrorCode(w, http.StatusBadGateway, giteaCodeToken, strings.TrimPrefix(err.Error(), gitea.ErrToken.Error()+": "))
	case errors.Is(err, gitea.ErrNotFound):
		s.writeErrorCode(w, http.StatusNotFound, giteaCodeNotFound, "Gitea has no such repository or run, or the token cannot see it")
	case errors.Is(err, gitea.ErrRefused):
		s.writeErrorCode(w, http.StatusConflict, giteaCodeRefused, "Gitea refused to "+action+strings.TrimPrefix(err.Error(), gitea.ErrRefused.Error()))
	default:
		log.Printf("[gitea] Failed to %s: %v", action, err)
		s.writeErrorCode(w, http.StatusBadGateway, giteaCodeUnavailable, strings.TrimPrefix(err.Error(), gitea.ErrUnavailable.Error()+": "))
	}
}

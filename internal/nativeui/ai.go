package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const pageAI = "page:ai"

// AIAgent is one agent CLI on this machine, as GET /api/agents reports it.
type AIAgent struct {
	Name            string            `json:"name"`
	Label           string            `json:"label"`
	Path            string            `json:"path"`
	Version         string            `json:"version"`
	Present         bool              `json:"present"`
	Supported       bool              `json:"supported"`
	Profiles        []string          `json:"profiles"`
	ConsentSurfaces map[string]string `json:"consentSurfaces"`
	// Questions says the agent takes a question without a resource.
	Questions bool `json:"questions"`
}

type AIAgents struct {
	Agents            []AIAgent       `json:"agents"`
	Enabled           bool            `json:"enabled"`
	Eligible          bool            `json:"eligible"`
	UnavailableReason string          `json:"unavailableReason"`
	CLIOverride       bool            `json:"cliOverride"`
	Consented         map[string]bool `json:"consented"`
}

// AIRun is a run's summary: GET /api/diagnose/runs and /runs/{id}.
type AIRun struct {
	ID                    string    `json:"id"`
	Kind                  string    `json:"kind"`
	Group                 string    `json:"group"`
	Namespace             string    `json:"namespace"`
	Name                  string    `json:"name"`
	Question              string    `json:"question"`
	Namespaces            []string  `json:"namespaces"`
	Context               string    `json:"context"`
	Agent                 string    `json:"agent"`
	Profile               string    `json:"profile"`
	Model                 string    `json:"model"`
	ManagedBy             string    `json:"managedBy"`
	Status                string    `json:"status"`
	Preview               string    `json:"preview"`
	CreatedAt             time.Time `json:"createdAt"`
	UpdatedAt             time.Time `json:"updatedAt"`
	CanContinue           *bool     `json:"canContinue"`
	ContinueBlockedReason string    `json:"continueBlockedReason"`
}

func (r AIRun) running() bool { return r.Status == "running" || r.Status == "stopping" }

// title names what the run is about: its resource, else its question.
func (r AIRun) title() string {
	if r.Name != "" {
		t := r.Kind + " "
		if r.Namespace != "" {
			t += r.Namespace + "/"
		}
		return t + r.Name
	}
	return r.Question
}

// continuable is whether the run takes a follow-up now. A server that does
// not say leaves it to the run's state.
func (r AIRun) continuable() bool {
	if r.running() || r.Status == "stale" {
		return false
	}
	return r.CanContinue == nil || *r.CanContinue
}

type AIRuns struct {
	Runs            []AIRun `json:"runs"`
	HistoryDegraded bool    `json:"historyDegraded"`
}

type AIStep struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	Status  string `json:"status"`
	Ms      int64  `json:"ms"`
	Summary string `json:"summary"`
	Result  string `json:"result"`
	IsError *bool  `json:"isError"`
}

type AIDiagnosisStep struct {
	Text         string `json:"text"`
	Kind         string `json:"kind"`
	Precondition string `json:"precondition"`
}

type AIDiagnosis struct {
	Healthy      bool              `json:"healthy"`
	Inconclusive bool              `json:"inconclusive"`
	RootCause    string            `json:"rootCause"`
	Summary      string            `json:"summary"`
	Certainty    string            `json:"certainty"`
	Unresolved   []string          `json:"unresolved"`
	Steps        []AIDiagnosisStep `json:"steps"`
	RuledOut     []struct {
		Hypothesis string `json:"hypothesis"`
	} `json:"ruledOut"`
	Report      string   `json:"report"`
	Remediation []string `json:"remediation"`
}

// AIStreamEvent is one frame of a run's event stream.
type AIStreamEvent struct {
	Type       string `json:"type"`
	Phase      string `json:"phase"`
	Model      string `json:"model"`
	ToolCount  int    `json:"toolCount"`
	MCPServers []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcpServers"`
	Step      *AIStep      `json:"step"`
	Token     string       `json:"token"`
	Diagnosis *AIDiagnosis `json:"diagnosis"`
	Error     string       `json:"error"`
	Question  string       `json:"question"`
	Apply     bool         `json:"apply"`
	Verify    bool         `json:"verify"`
	Retryable bool         `json:"retryable"`
}

// aiStart is what starts a run: a resource, a question, or both.
type aiStart struct {
	Kind       string   `json:"kind,omitempty"`
	Group      string   `json:"group"`
	Namespace  string   `json:"namespace,omitempty"`
	Name       string   `json:"name,omitempty"`
	IssueID    string   `json:"issueId,omitempty"`
	Question   string   `json:"question,omitempty"`
	Namespaces []string `json:"namespaces,omitempty"`
	Agent      string   `json:"agent,omitempty"`
	Profile    string   `json:"profile,omitempty"`
	Model      string   `json:"model,omitempty"`
	Effort     string   `json:"effort,omitempty"`
}

func (c *Client) AIAgents(ctx context.Context, versions bool) (AIAgents, error) {
	var out AIAgents
	var q url.Values
	if versions {
		q = url.Values{"versions": {"1"}}
	}
	err := c.do(ctx, http.MethodGet, "/agents", q, &out)
	return out, err
}

func (c *Client) AIConsent(ctx context.Context, surface string) (map[string]bool, error) {
	var out struct {
		Consented map[string]bool `json:"consented"`
	}
	err := c.send(ctx, http.MethodPost, "/diagnose/consent", nil, map[string]string{"surface": surface}, &out)
	return out.Consented, err
}

func (c *Client) AIRuns(ctx context.Context) (AIRuns, error) {
	var out AIRuns
	err := c.do(ctx, http.MethodGet, "/diagnose/runs", nil, &out)
	return out, err
}

func (c *Client) AIRun(ctx context.Context, id string) (AIRun, error) {
	var out AIRun
	err := c.do(ctx, http.MethodGet, "/diagnose/runs/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c *Client) AIStart(ctx context.Context, s aiStart) (AIRun, error) {
	var out AIRun
	err := c.send(ctx, http.MethodPost, "/diagnose/runs", nil, s, &out)
	return out, err
}

func (c *Client) AIFollowUp(ctx context.Context, id, question string) error {
	return c.send(ctx, http.MethodPost, "/diagnose/runs/"+url.PathEscape(id)+"/turns", nil, map[string]string{"question": question}, nil)
}

func (c *Client) AIStop(ctx context.Context, id string) error {
	return c.send(ctx, http.MethodPost, "/diagnose/runs/"+url.PathEscape(id)+"/stop", nil, nil, nil)
}

func (c *Client) AIClearHistory(ctx context.Context) error {
	return c.send(ctx, http.MethodPost, "/diagnose/history/clear", nil, nil, nil)
}

// MCPTool is one tool the MCP endpoint lists.
type MCPTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Annotations struct {
		ReadOnly    bool  `json:"readOnlyHint"`
		Destructive *bool `json:"destructiveHint"`
	} `json:"annotations"`
}

// write reports a tool that can change the cluster: MCP's default for a tool
// not marked read-only is destructive.
func (t MCPTool) write() bool {
	if t.Annotations.ReadOnly {
		return false
	}
	return t.Annotations.Destructive == nil || *t.Annotations.Destructive
}

// MCPTools asks the MCP endpoint for its tools, as an AI client would, so the
// list is what this Radar serves rather than a copy that can drift.
func (c *Client) MCPTools(ctx context.Context) ([]MCPTool, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", strings.NewReader(body))
	req.Host = c.host
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	res := rec.Result()
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, &APIError{Status: res.StatusCode, Message: strings.TrimSpace(string(data))}
	}
	// A streamable-HTTP server answers either as JSON or as one SSE message.
	if mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); mt == "text/event-stream" {
		var msg []byte
		if err := readSSE(bytes.NewReader(data), func(ev StreamEvent) {
			if msg == nil {
				msg = ev.Data
			}
		}); err != nil {
			return nil, err
		}
		data = msg
	}
	var out struct {
		Result struct {
			Tools []MCPTool `json:"tools"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("the MCP endpoint answered in a form Radar did not expect: %w", err)
	}
	if out.Error != nil {
		return nil, errors.New(out.Error.Message)
	}
	slices.SortFunc(out.Result.Tools, func(x, y MCPTool) int { return strings.Compare(x.Name, y.Name) })
	return out.Result.Tools, nil
}

// aiView is the AI investigations page, and the state a start from a
// resource's page shares with it.
type aiView struct {
	agents        AIAgents
	agentsErr     error
	agentsLoaded  bool
	agentsLoading bool
	agentsGen     int
	agent         string
	profile       string
	model         string
	effort        string

	runs            []AIRun
	runsErr         error
	runsLoaded      bool
	historyDegraded bool
	runsGen         int
	confirmClear    bool
	clearing        bool

	question string
	// scope is where the question starts looking when it came from the search
	// box, which names its own namespaces; nil follows the picker.
	scope    *[]string
	starting bool
	startErr error

	consent *aiConsent
	open    *aiRunView
	mcp     *mcpDialog
	scroll  ui.ScrollState
}

func newAIView() *aiView { return &aiView{} }

// aiConsent is a start waiting for the one-time disclosure to be acknowledged.
type aiConsent struct {
	start   aiStart
	surface string
	label   string
	busy    bool
	err     error
}

type aiRunView struct {
	run       AIRun
	turns     []*aiTurn
	phase     string
	model     string
	closed    bool
	closedMsg string
	cancel    context.CancelFunc
	followUp  string
	sending   bool
	sendErr   error
	stopping  bool
	scroll    ui.ScrollState
}

// aiActivity is a tool call, or the agent's text until its next call.
type aiActivity struct {
	step *AIStep
	text strings.Builder
}

type aiTurn struct {
	question string
	apply    bool
	// activity is what the agent did, in order: tool calls and the text
	// between them.
	activity  []*aiActivity
	diagnosis *AIDiagnosis
	err       string
	done      bool
	report    map[string]bool
}

// usableAgents are the CLIs Radar can drive here.
func (v *aiView) usableAgents() []AIAgent {
	var out []AIAgent
	for _, ag := range v.agents.Agents {
		if ag.Present && ag.Supported && len(ag.Profiles) > 0 {
			out = append(out, ag)
		}
	}
	return out
}

// chosen is the agent and profile a start uses: the picked ones while they
// are still usable, else the first agent and its default profile.
func (v *aiView) chosen() (AIAgent, string, bool) {
	agents := v.usableAgents()
	if len(agents) == 0 {
		return AIAgent{}, "", false
	}
	ag := agents[0]
	for _, x := range agents {
		if x.Name == v.agent {
			ag = x
		}
	}
	profile := ag.Profiles[0]
	if slices.Contains(ag.Profiles, v.profile) {
		profile = v.profile
	}
	return ag, profile, true
}

func (a *App) loadAIAgents(versions bool) {
	v := a.ai
	v.agentsGen++
	gen := v.agentsGen
	v.agentsLoading = true
	go func() {
		agents, err := a.client.AIAgents(context.Background(), versions)
		a.post(func() {
			if gen != v.agentsGen {
				return
			}
			v.agentsLoading = false
			v.agentsLoaded = true
			v.agentsErr = err
			if err == nil {
				v.agents = agents
			}
		})
	}()
}

func (a *App) loadAIRuns() {
	v := a.ai
	v.runsGen++
	gen := v.runsGen
	go func() {
		runs, err := a.client.AIRuns(context.Background())
		a.post(func() {
			if gen != v.runsGen {
				return
			}
			v.runsLoaded = true
			v.runsErr = err
			if err == nil {
				v.runs = runs.Runs
				v.historyDegraded = runs.HistoryDegraded
			}
		})
	}()
}

func (a *App) loadAI() {
	a.loadAIAgents(!a.ai.agentsLoaded)
	a.loadAIRuns()
	if r := a.ai.open; r != nil {
		a.refreshAIRun(r)
	}
}

// startInvestigation starts a run with the chosen agent, first asking for the
// disclosure the server requires once per agent and profile.
func (a *App) startInvestigation(s aiStart) {
	v := a.ai
	if v.starting {
		return
	}
	ag, profile, ok := v.chosen()
	if !ok {
		a.toast = "No AI agent CLI is installed. Open AI investigations to set one up."
		return
	}
	s.Agent, s.Profile = ag.Name, profile
	// The chosen agent may be gone; its model means nothing to another one.
	if ag.Name == v.agent {
		s.Model, s.Effort = v.model, cond(ag.Name == "codex", v.effort, "")
	}
	surface := ag.ConsentSurfaces[profile]
	if surface == "" {
		a.toast = "Radar cannot record consent for " + ag.Label
		return
	}
	if !v.agents.Consented[surface] {
		v.consent = &aiConsent{start: s, surface: surface, label: orDefault(ag.Label, ag.Name)}
		return
	}
	v.starting, v.startErr = true, nil
	go func() {
		run, err := a.client.AIStart(context.Background(), s)
		a.post(func() {
			v.starting = false
			if err != nil {
				v.startErr = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				if a.page != pageAI {
					a.toast = "The investigation did not start: " + err.Error()
				}
				return
			}
			if s.Question != "" && s.Name == "" {
				v.question, v.scope = "", nil
			}
			a.showPage(pageAI)
			a.openAIRun(run)
			a.loadAIRuns()
		})
	}()
}

func (a *App) approveConsent() {
	cn := a.ai.consent
	if cn == nil || cn.busy {
		return
	}
	cn.busy, cn.err = true, nil
	go func() {
		consented, err := a.client.AIConsent(context.Background(), cn.surface)
		a.post(func() {
			cn.busy = false
			if err != nil {
				cn.err = err
				return
			}
			if a.ai.consent == cn {
				a.ai.consent = nil
			}
			if consented == nil {
				consented = map[string]bool{}
			}
			consented[cn.surface] = true
			a.ai.agents.Consented = consented
			a.startInvestigation(cn.start)
		})
	}()
}

// openAIRun shows a run and follows its event stream; the run itself keeps
// going on the server whatever the window does.
func (a *App) openAIRun(run AIRun) {
	a.closeAIRun()
	r := &aiRunView{run: run}
	a.ai.open = r
	a.followAIRun(r)
}

func (a *App) closeAIRun() {
	if r := a.ai.open; r != nil && r.cancel != nil {
		r.cancel()
	}
	a.ai.open = nil
}

func (a *App) followAIRun(r *aiRunView) {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	path := "/diagnose/runs/" + url.PathEscape(r.run.ID) + "/stream"
	go func() {
		after := 0
		for ctx.Err() == nil {
			var q url.Values
			if after > 0 {
				q = url.Values{"after": {strconv.Itoa(after)}}
			} else {
				// The server replays the whole run first.
				a.post(func() { r.turns, r.phase = nil, "" })
			}
			closed := false
			err := a.client.Stream(ctx, path, q, func(ev StreamEvent) {
				if n, err := strconv.Atoi(ev.ID); err == nil && n > after {
					after = n
				}
				var e AIStreamEvent
				if err := json.Unmarshal(ev.Data, &e); err != nil {
					log.Printf("[nativeui] Unreadable investigation event %q: %v", ev.Name, err)
					return
				}
				if e.Type == "closed" || (e.Type == "history_unavailable" && !e.Retryable) {
					closed = true
				}
				a.post(func() { a.applyAIEvent(r, e) })
			})
			if ctx.Err() != nil {
				return
			}
			var ae *APIError
			if errors.As(err, &ae) {
				a.post(func() {
					r.closed, r.closedMsg = true, "This investigation is no longer available."
				})
				return
			}
			if err != nil {
				log.Printf("[nativeui] Investigation stream ended: %v", err)
			}
			if closed {
				a.post(func() { r.closed = true; a.refreshAIRun(r) })
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

func (r *aiRunView) current() *aiTurn {
	if len(r.turns) == 0 || r.turns[len(r.turns)-1].done {
		r.turns = append(r.turns, &aiTurn{})
	}
	return r.turns[len(r.turns)-1]
}

func (a *App) applyAIEvent(r *aiRunView, e AIStreamEvent) {
	switch e.Type {
	case "turn":
		r.turns = append(r.turns, &aiTurn{question: e.Question, apply: e.Apply})
		r.phase = ""
	case "phase":
		r.phase = e.Phase
		if e.Model != "" {
			r.model = e.Model
		}
	case "step":
		if e.Step == nil {
			return
		}
		t := r.current()
		for _, it := range t.activity {
			if s := it.step; s != nil && s.ID == e.Step.ID && e.Step.ID != "" {
				// A finished step names neither its tool nor its arguments again.
				tool, args := s.Tool, s.Summary
				*s = *e.Step
				s.Tool, s.Summary = orDefault(s.Tool, tool), orDefault(s.Summary, args)
				return
			}
		}
		step := *e.Step
		t.activity = append(t.activity, &aiActivity{step: &step})
	case "thinking":
		t := r.current()
		if n := len(t.activity); n == 0 || t.activity[n-1].step != nil {
			t.activity = append(t.activity, &aiActivity{})
		}
		t.activity[len(t.activity)-1].text.WriteString(e.Token)
	case "done":
		t := r.current()
		t.diagnosis, t.done = e.Diagnosis, true
		a.refreshAIRun(r)
	case "error":
		t := r.current()
		t.err, t.done = orDefault(e.Error, "The agent stopped with an error."), true
		a.refreshAIRun(r)
	case "history_unavailable":
		r.closedMsg = "Radar could not read this investigation's history: " + e.Error
	case "closed":
		r.closed = true
	}
}

// refreshAIRun rereads the run's summary: its status and whether it takes a
// follow-up come from the server, not from the events.
func (a *App) refreshAIRun(r *aiRunView) {
	id := r.run.ID
	go func() {
		run, err := a.client.AIRun(context.Background(), id)
		a.post(func() {
			if err != nil {
				log.Printf("[nativeui] Failed to read investigation %s: %v", id, err)
				return
			}
			r.run = run
			r.stopping = false
			a.loadAIRuns()
		})
	}()
}

func (a *App) sendFollowUp(r *aiRunView) {
	q := strings.TrimSpace(r.followUp)
	if q == "" || r.sending {
		return
	}
	r.sending, r.sendErr = true, nil
	go func() {
		err := a.client.AIFollowUp(context.Background(), r.run.ID, q)
		a.post(func() {
			r.sending = false
			if err != nil {
				r.sendErr = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			r.followUp = ""
			r.run.Status = "running"
			if r.closed {
				r.closed = false
				a.followAIRun(r)
			}
		})
	}()
}

func (a *App) stopAIRun(r *aiRunView) {
	if r.stopping {
		return
	}
	r.stopping = true
	go func() {
		err := a.client.AIStop(context.Background(), r.run.ID)
		a.post(func() {
			if err != nil {
				r.stopping = false
				a.toast = "Could not stop the investigation: " + err.Error()
				return
			}
			a.refreshAIRun(r)
		})
	}()
}

func (a *App) clearAIHistory() {
	v := a.ai
	if v.clearing {
		return
	}
	v.clearing = true
	go func() {
		err := a.client.AIClearHistory(context.Background())
		a.post(func() {
			v.clearing, v.confirmClear = false, false
			if err != nil {
				a.toast = "Could not clear the history: " + err.Error()
				return
			}
			a.notice = "Cleared the finished investigations"
			a.loadAIRuns()
		})
	}()
}

// mcpDialog is the MCP server's address and how to connect AI tools to it.
type mcpDialog struct {
	open     bool
	tools    []MCPTool
	toolsErr error
	loaded   bool
	pinning  bool
	pinErr   error
	pinned   bool
	scroll   ui.ScrollState
	sections map[string]bool
}

func (a *App) openMCPDialog() {
	if a.ai.mcp == nil {
		a.ai.mcp = &mcpDialog{sections: map[string]bool{}}
	}
	m := a.ai.mcp
	m.open, m.pinErr = true, nil
	if m.loaded {
		return
	}
	go func() {
		tools, err := a.client.MCPTools(context.Background())
		a.post(func() {
			m.loaded, m.tools, m.toolsErr = true, tools, err
		})
	}()
}

// mcpPort is the port the server listens on now.
func (a *App) mcpPort() int {
	_, p, err := net.SplitHostPort(a.client.host)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

func (a *App) mcpURL() string { return "http://" + a.client.host + "/mcp" }

func (a *App) pinMCPPort() {
	m := a.ai.mcp
	if m == nil || a.PinPort == nil || m.pinning {
		return
	}
	port := a.mcpPort()
	m.pinning, m.pinErr = true, nil
	go func() {
		err := a.PinPort(port)
		a.post(func() {
			m.pinning = false
			if err != nil {
				m.pinErr = err
				return
			}
			m.pinned = true
			a.PinnedPort = port
		})
	}()
}

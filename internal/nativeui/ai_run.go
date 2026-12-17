package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// One open investigation: its transcript, what may be done with it now, and
// the turns sent to it (web/src/components/diagnose/investigationState.ts and
// InvestigationView.tsx).

const (
	paneActivity = "activity"
	paneFindings = "findings"
)

const recheckQuestion = "Did the fix resolve the issue? Re-check the resource's current status and health now, and say whether it's healthy."

const runGone = "This investigation is no longer available. Start a new investigation to analyze the current cluster."

// aiTurnBody is POST /api/diagnose/runs/{id}/turns.
type aiTurnBody struct {
	Question string `json:"question,omitempty"`
	Apply    bool   `json:"apply,omitempty"`
	Fix      string `json:"fix,omitempty"`
	Verify   bool   `json:"verify,omitempty"`
	// ExplainAssessment is the event that ended the turn to explain.
	ExplainAssessment int `json:"explainAssessment,omitempty"`
}

type aiRunView struct {
	run   AIRun
	turns []*aiTurn
	model string

	replayed     bool // the stream has caught up with what had happened
	closed       bool // the stream is over
	gone         bool // the server no longer holds the run
	historyErr   string
	historyRetry bool
	cancel       context.CancelFunc

	followUp string
	input    ui.Handle
	sending  string // the kind of turn being sent: question, verify, apply, explain
	sendErr  error
	stopping bool

	// applied is the assessment an Apply was sent for, until a check after it.
	applied       int
	awaitVerify   bool // the server checks by itself after this Apply
	verifyErr     string
	applying      *aiApply
	originalIssue *aiOriginalIssue
	issueErr      error
	issueLoading  bool
	issueRead     time.Time
	issueGen      int

	pane        string
	paneSet     bool // the user chose the pane
	unread      bool
	stick       bool // Activity follows its end
	activity    ui.ScrollState
	findings    ui.ScrollState
	opens       map[string]bool
	payload     *aiStep // a result shown whole
	payloadRows ui.ListState
	jump        string // the evidence to show when Findings is next laid out
	lit         string
	litUntil    time.Time
	// findingsTop is where Findings stood in the last frame.
	findingsTop ui.Rect

	evidence *aiEvidence
	rev      int // counts what can change the evidence
}

type aiStep = AIStep

func newAIRunView(run AIRun) *aiRunView {
	return &aiRunView{run: run, applied: -1, pane: paneActivity, stick: true, opens: map[string]bool{}}
}

// aiActivity is a tool call, or the agent's text until its next call.
type aiActivity struct {
	step *AIStep
	text strings.Builder
}

type aiTurn struct {
	question string
	apply    bool
	verify   bool
	// explains is the event that ended the turn this one explains.
	explains int
	// activity is what the agent did, in order: tool calls and the text
	// between them.
	activity  []*aiActivity
	diagnosis *AIDiagnosis
	err       string
	done      bool
	ended     int // the event that ended it
	outcome   string
	phase     string
	model     string
	tools     int
	servers   []aiServer
	heard     time.Time
	began     time.Time
}

type aiServer struct{ Name, Status string }

func (t *aiTurn) calls() int {
	n := 0
	for _, it := range t.activity {
		if it.step != nil {
			n++
		}
	}
	return n
}

// assesses is whether the turn ended in a verdict of the whole investigation.
// A follow-up's answer is one only when it says it replaces the assessment.
func (t *aiTurn) assesses() bool {
	d := t.diagnosis
	if !t.done || d == nil || t.apply || t.explains > 0 {
		return false
	}
	if d.RootCause == "" && len(d.Remediation) == 0 && len(d.Steps) == 0 && !d.Healthy && !d.Inconclusive {
		return false
	}
	if t.question == "" || t.verify {
		return true
	}
	return d.Revises && d.Summary != "" && (d.RootCause != "" || d.Healthy || d.Inconclusive)
}

func (d *AIDiagnosis) steps() []AIDiagnosisStep {
	if d == nil {
		return nil
	}
	if len(d.Steps) > 0 {
		return d.Steps
	}
	out := make([]AIDiagnosisStep, len(d.Remediation))
	for i, s := range d.Remediation {
		out[i].Text = s
	}
	return out
}

// recommended is the index of the step the agent would take, or -1.
func (d *AIDiagnosis) recommended() int {
	if d == nil || d.RecommendedIndex < 1 || d.RecommendedIndex > len(d.steps()) {
		return -1
	}
	return d.RecommendedIndex - 1
}

func (r *aiRunView) lastTurn() *aiTurn {
	if len(r.turns) == 0 {
		return nil
	}
	return r.turns[len(r.turns)-1]
}

func (r *aiRunView) lastWhere(f func(*aiTurn) bool) int {
	for i := len(r.turns) - 1; i >= 0; i-- {
		if f(r.turns[i]) {
			return i
		}
	}
	return -1
}

func (r *aiRunView) assessment() int { return r.lastWhere((*aiTurn).assesses) }

func (r *aiRunView) lastApply() int {
	return r.lastWhere(func(t *aiTurn) bool { return t.apply })
}

func (r *aiRunView) example() bool { return r.run.ID == exampleRunID }
func (r *aiRunView) stale() bool   { return r.run.Status == "stale" }

// busy is a turn at work, or one being sent.
func (r *aiRunView) busy() bool {
	t := r.lastTurn()
	return r.sending != "" || r.awaitVerify || (t != nil && !t.done && !r.dead()) || (r.run.running() && (t == nil || !t.done))
}

// dead is a run that takes nothing more, whatever its transcript says.
func (r *aiRunView) dead() bool { return r.gone || r.stale() || r.example() }

// settled is a transcript that reached its end, though the run's own status
// may lag behind it.
func (r *aiRunView) settled() bool {
	t := r.lastTurn()
	return t != nil && t.done
}

func (r *aiRunView) readOnly() bool {
	if r.dead() || r.run.Status == "stopping" || r.stopping {
		return true
	}
	if r.run.CanContinue == nil || *r.run.CanContinue {
		return false
	}
	return !(r.run.Status == "running" && r.settled())
}

func (r *aiRunView) blocked() bool {
	return !r.replayed || r.historyErr != "" || r.busy() || r.readOnly()
}

func (r *aiRunView) canStop() bool {
	t := r.lastTurn()
	if r.run.Trigger == "background" || r.dead() || r.stopping || r.run.Status == "stopping" || (t != nil && t.done) {
		return false
	}
	return r.run.Status == "running"
}

func (r *aiRunView) handoffAllowed() bool {
	return r.replayed && !r.busy() && !r.dead() && !r.stopping && r.run.Status != "stopping" && (r.settled() || r.run.Status != "running")
}

// endedEarly is a run over before it assessed anything.
func (r *aiRunView) endedEarly() bool {
	if r.run.Status != "error" && r.run.Status != "stopped" {
		return false
	}
	t := r.lastTurn()
	return t == nil || (t.err != "" && !t.apply && t.explains == 0)
}

// needsCheck is a change made after the assessment, and not looked at since.
func (r *aiRunView) needsCheck() bool {
	cur, apply := r.assessment(), r.lastApply()
	if apply > cur {
		return r.turns[apply].outcome != "failed"
	}
	return r.applied >= 0 && r.applied >= cur
}

// newerEvidence is Radar results read after the current assessment by
// something other than a question it already answered.
func (r *aiRunView) newerEvidence() bool {
	cur := r.assessment()
	if cur < 0 {
		return false
	}
	concluded := r.turns[cur].diagnosis.Summary != ""
	for _, t := range r.turns[cur+1:] {
		if t.explains > 0 || (concluded && t.done && t.err == "" && t.question != "" && !t.verify && !t.apply) {
			continue
		}
		for _, it := range t.activity {
			if it.step != nil && it.step.RadarEvidence && it.step.Status != "running" {
				return true
			}
		}
	}
	return false
}

// tracksIssue is whether Radar can say how the issue that opened this run is
// doing now.
func (r *aiRunView) tracksIssue() bool { return r.run.IssueID != "" && !r.dead() }

// superseded is an assessment of an issue that is over.
func (r *aiRunView) superseded() bool {
	s := r.originalIssue
	return s != nil && (s.Status == "cleared" || s.Reason == "different_occurrence")
}

// applyOffer is whether the recommended step may be applied, or why not.
func (r *aiRunView) applyOffer(agentApplies bool) (ok bool, why string) {
	cur := r.assessment()
	if cur < 0 || r.dead() {
		return false, ""
	}
	if r.turns[cur].diagnosis.recommended() < 0 {
		return false, ""
	}
	switch {
	case r.lastApply() > cur || r.applied >= cur:
		return false, "Proposed before the apply attempt. Current state has not been verified."
	case r.run.questionOnly():
		return false, "To apply a fix, investigate the resource it changes from Focused on above."
	case r.newerEvidence():
		return false, "Proposed before the latest evidence. Reassess before applying."
	case r.superseded():
		return false, "Start a new investigation on the current issue before applying a fix."
	}
	if r.tracksIssue() {
		switch s := r.originalIssue; {
		case s == nil && r.issueErr == nil:
			return false, "Checking the original issue before offering Apply."
		case s == nil || (s.Status != "active" && s.Reason != "recently_stable"):
			return false, "Radar could not confirm the original issue is still active. Check the current state before applying a fix."
		case s.Reason == "recently_stable":
			why = "The containers are stable at this check. Confirm the proposed change still addresses the earlier failure."
		}
	}
	return agentApplies && !r.blocked(), why
}

// explanation is the newest explanation of the turn that ended at event, and
// whether one is being written.
func (r *aiRunView) explanation(event int) *aiTurn {
	if event == 0 {
		return nil
	}
	i := r.lastWhere(func(t *aiTurn) bool { return t.explains == event })
	if i < 0 {
		return nil
	}
	return r.turns[i]
}

func (t *aiTurn) answer() string {
	d := t.diagnosis
	if d == nil {
		return ""
	}
	return strings.TrimSpace(storyPlain(firstNonEmpty(d.Report, d.RootCause, d.Summary, d.Notes)))
}

// openingPane is where a run opens: a conclusion is what one comes back for,
// unless the last thing said was the answer to a question.
func (r *aiRunView) openingPane() string {
	t := r.lastTurn()
	switch {
	case t != nil && t.explains > 0:
		return paneFindings
	case t != nil && t.done && t.question != "" && !t.verify && !t.assesses() && r.assessment() >= 0:
		return paneActivity
	case !r.run.running() || r.assessment() >= 0:
		return paneFindings
	}
	return paneActivity
}

// --- The stream ---

// turn is the turn at work; events without one open it.
func (r *aiRunView) turn() *aiTurn {
	if t := r.lastTurn(); t != nil && !t.done {
		return t
	}
	t := &aiTurn{began: time.Now(), heard: time.Now()}
	r.turns = append(r.turns, t)
	return t
}

var boldHeading = regexp.MustCompile(`^\*\*[^*\n]+\*\*$`)

// say adds the agent's words. Some agents send a bold heading per thought,
// each a paragraph of its own and the same one again when nothing changed.
func (t *aiTurn) say(token string) {
	n := len(t.activity)
	if n == 0 || t.activity[n-1].step != nil {
		t.activity = append(t.activity, &aiActivity{})
		n++
	}
	b := &t.activity[n-1].text
	if s := strings.TrimSpace(token); boldHeading.MatchString(s) && b.Len() > 0 {
		if strings.HasSuffix(strings.TrimSpace(b.String()), s) {
			return
		}
		b.WriteString("\n\n")
	}
	b.WriteString(token)
}

func (t *aiTurn) step(s AIStep) {
	for _, it := range t.activity {
		if old := it.step; old != nil && s.ID != "" && old.ID == s.ID {
			// A finished step names neither its tool nor its arguments again.
			tool, args := old.Tool, old.Summary
			*old = s
			old.Tool, old.Summary = orDefault(s.Tool, tool), orDefault(s.Summary, args)
			return
		}
	}
	t.activity = append(t.activity, &aiActivity{step: &s})
}

func (a *App) applyAIEvent(r *aiRunView, e AIStreamEvent, event int) {
	if e.Type != "history_unavailable" {
		r.historyErr, r.historyRetry = "", false
	}
	live := r.replayed
	if t := r.lastTurn(); t != nil {
		t.heard = time.Now()
	}
	switch e.Type {
	case "turn":
		now := time.Now()
		r.turns = append(r.turns, &aiTurn{question: e.Question, apply: e.Apply, verify: e.Verify, explains: e.ExplainAssessment, began: now, heard: now})
		if e.Verify {
			r.awaitVerify = false
		}
		r.stick = true
	case "phase":
		t := r.turn()
		t.phase = e.Phase
		if e.Model != "" {
			t.model, r.model = e.Model, e.Model
		}
		if e.ToolCount > 0 {
			t.tools = e.ToolCount
		}
		if len(e.MCPServers) > 0 {
			t.servers = nil
			for _, s := range e.MCPServers {
				t.servers = append(t.servers, aiServer{s.Name, s.Status})
			}
		}
	case "step":
		if e.Step != nil {
			r.turn().step(*e.Step)
			r.rev++
		}
	case "thinking":
		r.turn().say(e.Token)
	case "done", "error":
		a.endAITurn(r, e, event, live)
	case "history_unavailable":
		r.historyErr = orDefault(e.Error, "Radar could not restore this run from its saved history.")
		r.historyRetry = e.Retryable
	case "replay_complete":
		r.replayed = true
		if !r.paneSet {
			r.pane = r.openingPane()
		}
		a.checkOriginalIssue(r)
	case "closed":
		r.closed = true
	}
}

func (a *App) endAITurn(r *aiRunView, e AIStreamEvent, event int, live bool) {
	t := r.turn()
	t.diagnosis, t.done, t.ended, t.outcome = e.Diagnosis, true, event, e.ApplyOutcome
	if e.Type == "error" {
		t.err = orDefault(e.Error, "The agent stopped with an error.")
	}
	r.rev++
	if t.apply && e.VerificationScheduled {
		r.awaitVerify = true
	}
	if t.verify {
		r.verifyErr = ""
		if t.err != "" {
			r.verifyErr = t.err
		} else if t.assesses() {
			r.applied = -1
		}
	}
	if live {
		if r.pane != paneFindings && (t.assesses() || t.explains > 0) {
			r.unread = true
		}
		a.checkOriginalIssue(r)
	}
	if !r.example() {
		a.refreshAIRun(r)
	}
}

// openAIRun shows a run and follows its event stream; the run itself keeps
// going on the server whatever the window does.
func (a *App) openAIRun(run AIRun) {
	a.closeAIRun()
	r := newAIRunView(run)
	v := a.ai
	v.open, v.startErr, v.capacity, v.historyOpen, v.handoff = r, nil, nil, false, false
	if !run.running() {
		r.pane = paneFindings
	}
	if r.example() {
		for i, e := range exampleEvents() {
			a.applyAIEvent(r, e, i+1)
		}
		a.applyAIEvent(r, AIStreamEvent{Type: "replay_complete"}, 0)
		return
	}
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
				a.post(func() { r.turns, r.replayed = nil, false; r.rev++ })
			}
			closed, permanent := false, false
			wait := 2 * time.Second
			err := a.client.Stream(ctx, path, q, func(ev StreamEvent) {
				if closed {
					return
				}
				event, _ := strconv.Atoi(ev.ID)
				after = max(after, event)
				var e AIStreamEvent
				if err := json.Unmarshal(ev.Data, &e); err != nil {
					log.Printf("[nativeui] Unreadable investigation event %q: %v", ev.Name, err)
					return
				}
				switch {
				case e.Type == "closed":
					closed = true
				case e.Type == "history_unavailable" && !e.Retryable:
					closed, permanent = true, true
				case e.Type == "history_unavailable":
					wait = 10 * time.Second
				}
				a.post(func() { a.applyAIEvent(r, e, event) })
			})
			if ctx.Err() != nil {
				return
			}
			var ae *APIError
			if errors.As(err, &ae) {
				a.post(func() { r.lost() })
				return
			}
			if err != nil {
				log.Printf("[nativeui] Investigation stream ended: %v", err)
			}
			if closed {
				a.post(func() {
					r.closed = true
					if !permanent && !r.stale() {
						r.lost()
					}
				})
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
}

// lost is the server no longer holding the run: what was read stays readable.
func (r *aiRunView) lost() {
	r.closed, r.gone, r.replayed, r.awaitVerify = true, true, true, false
	if t := r.lastTurn(); t != nil && !t.done {
		t.done, t.err = true, runGone
		if t.apply {
			t.outcome = orDefault(t.outcome, "unknown")
			t.err = "This investigation closed while the change was being applied. Check the resource's current state before applying it again."
		}
	}
}

// refreshAIRun rereads the run's summary: its status and whether it takes a
// follow-up come from the server, not from the events.
func (a *App) refreshAIRun(r *aiRunView) {
	id := r.run.ID
	if id == exampleRunID {
		return
	}
	go func() {
		run, err := a.client.AIRun(context.Background(), id)
		a.post(func() {
			if err != nil {
				log.Printf("[nativeui] Failed to read investigation %s: %v", id, err)
				return
			}
			r.run, r.stopping = run, false
			a.loadAIRuns()
		})
	}()
}

// --- Turns ---

func (c *Client) AITurn(ctx context.Context, id string, body aiTurnBody) error {
	return c.send(ctx, http.MethodPost, "/diagnose/runs/"+url.PathEscape(id)+"/turns", nil, body, nil)
}

// sendAITurn adds a turn to the run; kind names it while it is being sent, and
// done hears how that went.
func (a *App) sendAITurn(r *aiRunView, kind string, body aiTurnBody, done func(error)) {
	if r.blocked() {
		return
	}
	r.sending = kind
	go func() {
		err := a.client.AITurn(context.Background(), r.run.ID, body)
		a.post(func() {
			r.sending = ""
			if err == nil {
				r.run.Status = "running"
			} else if IsContextChanged(err) {
				a.refreshCluster()
			}
			done(err)
		})
	}()
}

func (a *App) sendFollowUp(r *aiRunView) {
	q := strings.TrimSpace(r.followUp)
	if q == "" || r.blocked() {
		return
	}
	r.followUp, r.sendErr = "", nil
	a.showPane(r, paneActivity)
	a.sendAITurn(r, "question", aiTurnBody{Question: q}, func(err error) {
		r.sendErr = err
		// Only a refusal means the question did not arrive; sending one that may
		// have would ask it twice.
		var ae *APIError
		if errors.As(err, &ae) && r.followUp == "" {
			r.followUp = q
		}
	})
}

// checkStatus asks the agent to look at the object again after a change.
func (a *App) checkStatus(r *aiRunView) {
	r.verifyErr = ""
	a.showPane(r, paneActivity)
	a.sendAITurn(r, "verify", aiTurnBody{Question: recheckQuestion, Verify: true}, func(err error) {
		if err != nil {
			r.verifyErr = "Couldn't start the check: " + err.Error()
		}
	})
}

func (a *App) explainAssessment(r *aiRunView, t *aiTurn) {
	r.sendErr = nil
	a.sendAITurn(r, "explain", aiTurnBody{ExplainAssessment: t.ended}, func(err error) { r.sendErr = err })
}

// aiApply is a fix waiting for the user to confirm it.
type aiApply struct {
	turn *aiTurn
	step int
	// acknowledged is that the user accepted the object's owner may undo it.
	acknowledged bool
}

// confirmApply sends the fix the user read. The assessment is spent before
// the request goes out: an answer that never comes must not offer it again.
func (a *App) confirmApply(r *aiRunView) {
	ap := r.applying
	if ap == nil || r.blocked() {
		return
	}
	r.applying = nil
	before := r.applied
	r.applied, r.sendErr = r.assessment(), nil
	a.showPane(r, paneActivity)
	a.sendAITurn(r, "apply", aiTurnBody{Apply: true, Fix: ap.turn.diagnosis.steps()[ap.step].Text}, func(err error) {
		if err == nil {
			return
		}
		var ae *APIError
		if errors.As(err, &ae) && ae.Status < 500 {
			r.applied = before
			r.sendErr = errors.New("Couldn't apply. " + ae.Error())
			return
		}
		r.verifyErr = "Radar couldn't confirm whether the apply request completed. Check current status before applying again."
		a.refreshAIRun(r)
	})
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

func (a *App) showPane(r *aiRunView, pane string) {
	r.pane, r.paneSet = pane, true
	if pane == paneFindings {
		r.unread = false
	} else {
		r.stick = true
	}
}

// originalIssueEvery is how often an open run asks after the issue behind it.
const originalIssueEvery = 30 * time.Second

func (a *App) checkOriginalIssue(r *aiRunView) {
	if !r.tracksIssue() || r.issueLoading {
		return
	}
	r.issueLoading, r.issueRead = true, time.Now()
	go func() {
		s, err := a.client.AIOriginalIssue(context.Background(), r.run.ID)
		a.post(func() {
			r.issueLoading, r.issueErr = false, err
			if err != nil {
				// An old answer must not keep offering a change.
				r.originalIssue = nil
				log.Printf("[nativeui] Failed to check the original issue of %s: %v", r.run.ID, err)
				return
			}
			r.originalIssue = &s
		})
	}()
}

package nativeui

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	mathrand "math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/poll"
)

// The "help us improve Radar OSS" poll, the web UI's OssPoll: a card in the
// corner that opens a dialog of short screens. The questions are the ones the
// server validates answers against.

const (
	pollDelay      = 60 * time.Second
	pollCooldown   = 90 * 24 * time.Hour
	pollActiveDays = 5
)

type pollQuestion struct {
	ID              string          `json:"id"`
	Kind            string          `json:"kind"` // single, multi or text
	Title           string          `json:"title"`
	Hint            string          `json:"hint"`
	TextOption      string          `json:"textOption"`
	TextPlaceholder string          `json:"textPlaceholder"`
	Exclusive       string          `json:"exclusive"`
	ShowIf          *poll.Condition `json:"showIf"`
	Screen          string          `json:"screen"`
	ScreenTitle     string          `json:"screenTitle"`
	Shuffle         bool            `json:"shuffle"`
	Options         []pollOption    `json:"options"`
}

type pollOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type pollRound struct {
	ID        string         `json:"id"`
	EndsAt    time.Time      `json:"endsAt"`
	Questions []pollQuestion `json:"questions"`
}

var currentPoll = func() pollRound {
	var r pollRound
	if err := json.Unmarshal(poll.RoundJSON(), &r); err != nil {
		panic("nativeui: poll round: " + err.Error())
	}
	return r
}()

type pollAnswers map[string]poll.Answer

// visibleQuestions are the ones this person is asked. Conditions read only
// answers to questions still asked: one left behind by going Back and
// changing an earlier answer must not show another.
func visibleQuestions(r pollRound, answers pollAnswers) []pollQuestion {
	onPath := pollAnswers{}
	var out []pollQuestion
	for _, q := range r.Questions {
		if q.ShowIf != nil && !slices.ContainsFunc(onPath[q.ShowIf.Question].Choices, func(id string) bool { return slices.Contains(q.ShowIf.AnyOf, id) }) {
			continue
		}
		out = append(out, q)
		if a, ok := answers[q.ID]; ok {
			onPath[q.ID] = a
		}
	}
	return out
}

// pruneAnswers drops what the person left behind on the way, and empty
// answers.
func pruneAnswers(r pollRound, answers pollAnswers) pollAnswers {
	out := pollAnswers{}
	for _, q := range visibleQuestions(r, answers) {
		a := answers[q.ID]
		var clean poll.Answer
		for _, id := range a.Choices {
			if slices.ContainsFunc(q.Options, func(o pollOption) bool { return o.ID == id }) {
				clean.Choices = append(clean.Choices, id)
			}
		}
		if q.Kind == "text" || q.TextOption != "" && slices.Contains(clean.Choices, q.TextOption) {
			clean.Text = strings.TrimSpace(a.Text)
		}
		if len(clean.Choices) > 0 || clean.Text != "" {
			out[q.ID] = clean
		}
	}
	return out
}

// toggleChoice applies a click on an option. An exclusive one, such as "None
// of these", clears the others.
func toggleChoice(q pollQuestion, chosen []string, id string) []string {
	on := slices.Contains(chosen, id)
	switch {
	case q.Kind == "single" && on:
		return nil
	case q.Kind == "single" || !on && q.Exclusive == id:
		return []string{id}
	}
	var out []string
	for _, c := range chosen {
		if c != id && (on || c != q.Exclusive) {
			out = append(out, c)
		}
	}
	if !on {
		out = append(out, id)
	}
	return out
}

type pollScreen struct {
	id, title string
	questions []pollQuestion
}

func pollScreens(r pollRound, answers pollAnswers) []pollScreen {
	var out []pollScreen
	for _, q := range visibleQuestions(r, answers) {
		if n := len(out); q.Screen != "" && n > 0 && out[n-1].id == q.Screen {
			out[n-1].questions = append(out[n-1].questions, q)
			continue
		}
		out = append(out, pollScreen{firstNonEmpty(q.Screen, q.ID), q.ScreenTitle, []pollQuestion{q}})
	}
	return out
}

// orderedOptions shuffles a question's options in an order that seed fixes
// for the whole poll. The exclusive one stays last.
func orderedOptions(q pollQuestion, seed uint64) []pollOption {
	if !q.Shuffle {
		return q.Options
	}
	var rest, last []pollOption
	for _, o := range q.Options {
		if o.ID == q.Exclusive {
			last = append(last, o)
		} else {
			rest = append(rest, o)
		}
	}
	h := fnv.New64a()
	h.Write([]byte(q.ID))
	mathrand.New(mathrand.NewPCG(seed, h.Sum64())).Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	return append(rest, last...)
}

type closingLine string

const (
	closeNone     closingLine = ""
	closeEnough   closingLine = "enough"
	closeSelfHost closingLine = "self_host"
	closeFreeTier closingLine = "free_tier"
	closeFirst    closingLine = "first_heard"
	closeHeard    closingLine = "heard"
	closeLooked   closingLine = "looked"
	closePlain    closingLine = "plain"
)

// closingLineFor picks the one line under the thanks from the Radar Cloud
// answers. Lines that mention Radar Cloud need its hints to be on.
func closingLineFor(answers pollAnswers, hints bool) closingLine {
	status := ""
	if c := answers["cloud"].Choices; len(c) > 0 {
		status = c[0]
	}
	blocked := func(id string) bool { return slices.Contains(answers["cloud_blocker"].Choices, id) }
	switch {
	case status == "use" || blocked("oss_enough"):
		return closeEnough
	case !hints:
		return closeNone
	case blocked("cant_connect") || blocked("not_comfortable"):
		return closeSelfHost
	case blocked("price"):
		return closeFreeTier
	case status == "first_heard":
		return closeFirst
	case status == "heard":
		return closeHeard
	case status == "looked" || status == "tried":
		return closeLooked
	}
	return closePlain
}

var emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

func looksLikeEmail(s string) bool { return emailPattern.MatchString(strings.TrimSpace(s)) }

func newSubmissionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// PollState is what this app remembers about the poll between runs.
type PollState struct {
	ActiveDays     int       `json:"activeDays,omitempty"`
	LastActiveDay  string    `json:"lastActiveDay,omitempty"`
	LastShownAt    time.Time `json:"lastShownAt,omitzero"`
	Never          bool      `json:"never,omitempty"`
	SubmittedRound string    `json:"submittedRound,omitempty"`
}

func (s PollState) allows(round string, now time.Time) bool {
	return !s.Never && s.SubmittedRound != round && s.ActiveDays >= pollActiveDays &&
		(s.LastShownAt.IsZero() || now.Sub(s.LastShownAt) >= pollCooldown)
}

type pollStatus struct {
	Eligible       bool   `json:"eligible"`
	Round          string `json:"round"`
	ContactAllowed bool   `json:"contactAllowed"`
}

type pollSubmission struct {
	Round        string      `json:"round"`
	SubmissionID string      `json:"submissionId"`
	Seq          int         `json:"seq"`
	Complete     bool        `json:"complete,omitempty"`
	Answers      pollAnswers `json:"answers"`
	Email        string      `json:"email,omitempty"`
	WantsCall    bool        `json:"wantsCall,omitempty"`
	ContactOnly  bool        `json:"contactOnly,omitempty"`
}

type pollResult struct {
	Answers string `json:"answers"`
	Contact string `json:"contact"`
}

func (c *Client) PollStatus(ctx context.Context) (pollStatus, error) {
	var out pollStatus
	err := c.do(ctx, http.MethodGet, "/poll", nil, &out)
	return out, err
}

func (c *Client) PollShown(ctx context.Context) error {
	return c.send(ctx, http.MethodPost, "/poll/shown", nil, struct{}{}, nil)
}

func (c *Client) DismissPoll(ctx context.Context, kind string) error {
	return c.send(ctx, http.MethodPost, "/poll/dismiss", nil, map[string]string{"kind": kind}, nil)
}

func (c *Client) SubmitPoll(ctx context.Context, s pollSubmission) (pollResult, error) {
	var out pollResult
	err := c.send(ctx, http.MethodPost, "/poll/submit", nil, s, &out)
	return out, err
}

type pollPhase int

const (
	pollIdle pollPhase = iota
	pollCard
	pollDialog
	pollDone
)

type pollState struct {
	status  loaded[pollStatus]
	counted bool // today was counted when the status arrived
	readyAt time.Time
	phase   pollPhase
	dlg     *pollForm
}

func (a *App) loadPoll() { load(a, &a.nudge.poll.status, a.client.PollStatus) }

// countPollDay counts today as a day of use, once, where the poll is on.
func (a *App) countPollDay() {
	if !a.nudge.poll.status.data.Eligible {
		return
	}
	s := &a.nudge.saved.Poll
	day := time.Now().Format(time.DateOnly)
	if s.LastActiveDay == day {
		return
	}
	s.LastActiveDay = day
	s.ActiveDays++
	a.saveNudges()
}

// advancePoll shows the card once Radar has been open for a while and nothing
// else asked for attention in this run. It returns how long until it has
// something to do again.
func (a *App) advancePoll(now time.Time) time.Duration {
	s := &a.nudge.poll
	if !s.status.ok || s.phase != pollIdle {
		return 0
	}
	if !s.counted {
		s.counted = true
		a.countPollDay()
	}
	st := s.status.data
	today := time.Now()
	if !st.Eligible || st.Round != currentPoll.ID || !today.Before(currentPoll.EndsAt) || !a.nudge.saved.Poll.allows(currentPoll.ID, today) {
		return 0
	}
	if s.readyAt.IsZero() {
		s.readyAt = now.Add(pollDelay)
	}
	if left := s.readyAt.Sub(now); left > 0 {
		return left
	}
	if a.nudgeShowing(nudgePoll) || a.nudgeSeen(nudgePoll) {
		return 0
	}
	s.phase = pollCard
	a.nudge.saved.Poll.LastShownAt = today
	a.saveNudges()
	go func() {
		if err := a.client.PollShown(context.Background()); err != nil {
			log.Printf("[nativeui] Failed to record the poll as shown: %v", err)
		}
	}()
	return 0
}

// dismissPoll closes the card: "snooze" asks again in some months, "never"
// not at all.
func (a *App) dismissPoll(kind string) {
	a.nudge.poll.phase = pollDone
	if kind == "never" {
		a.nudge.saved.Poll.Never = true
		a.saveNudges()
	}
	go func() {
		if err := a.client.DismissPoll(context.Background(), kind); err != nil {
			log.Printf("[nativeui] Failed to record the poll as dismissed: %v", err)
		}
	}()
}

// pollPointsAtCloud is whether the thanks name the top bar's cloud button.
func (a *App) pollPointsAtCloud() bool {
	s := &a.nudge.poll
	if s.phase != pollDialog || s.dlg.phase != pollThanks {
		return false
	}
	line := closingLineFor(s.dlg.sent, a.cloudHints())
	return line != closeNone && line != closeEnough
}

type pollStep int

const (
	pollQuestions pollStep = iota
	pollContact
	pollThanks
)

type contactSend int

const (
	contactNone contactSend = iota
	contactOK
	contactFailed
	contactSending
)

// pollForm is the open dialog.
type pollForm struct {
	answers pollAnswers
	texts   map[string]*string
	seed    uint64
	step    int
	phase   pollStep

	email        string
	emailMissing bool
	contactAsked bool // the server may pass on an email

	sending, closed bool
	failed          string
	contact         contactSend
	sent            pollAnswers

	// Every send carries all answers so far under one id and a rising number,
	// and the receiver keeps the highest: an unfinished poll still counts and
	// a changed answer replaces the earlier one.
	id       string
	seq      int
	running  bool
	waiting  pollAnswers
	held     string // what the receiver is known to have, "" for unknown
	finished bool
}

func (a *App) openPoll() {
	s := &a.nudge.poll
	s.phase = pollDialog
	s.dlg = &pollForm{
		answers: pollAnswers{}, texts: map[string]*string{}, seed: mathrand.Uint64(), id: newSubmissionID(), held: "{}",
		contactAsked: s.status.data.ContactAllowed,
	}
}

func (f *pollForm) screens() []pollScreen { return pollScreens(currentPoll, f.answers) }

func (f *pollForm) screen() (pollScreen, int) {
	all := f.screens()
	f.step = min(f.step, len(all)-1)
	return all[f.step], len(all)
}

func (f *pollForm) text(id string) *string {
	t := f.texts[id]
	if t == nil {
		t = new(string)
		f.texts[id] = t
	}
	return t
}

func (f *pollForm) keepText(id string) {
	t := f.texts[id]
	if r := []rune(*t); len(r) > poll.MaxTextRunes {
		*t = string(r[:poll.MaxTextRunes])
	}
	ans := f.answers[id]
	ans.Text = *t
	f.answers[id] = ans
}

func (a *App) pollNext() {
	f := a.nudge.poll.dlg
	_, n := f.screen()
	last := f.step+1 >= n
	if last && !f.contactAsked {
		a.finishPoll(false)
		return
	}
	a.pollProgress(f, pruneAnswers(currentPoll, f.answers))
	if last {
		f.phase = pollContact
	} else {
		f.step++
	}
}

func (f *pollForm) back() {
	f.failed = ""
	if f.phase == pollContact {
		f.phase = pollQuestions
	} else if f.step > 0 {
		f.step--
	}
}

// pollProgress sends the answers so far quietly, one send at a time; the
// newest wait for the one in flight, so an older one never lands last.
func (a *App) pollProgress(f *pollForm, answers pollAnswers) {
	if f.finished {
		return
	}
	f.waiting = answers
	a.sendPollProgress(f)
}

func (a *App) sendPollProgress(f *pollForm) {
	if f.running || f.waiting == nil || f.finished {
		return
	}
	answers := f.waiting
	f.waiting = nil
	data, err := json.Marshal(answers)
	if err != nil || string(data) == f.held {
		return
	}
	f.seq++
	f.running = true
	s := pollSubmission{Round: currentPoll.ID, SubmissionID: f.id, Seq: f.seq, Answers: answers}
	go func() {
		_, err := a.client.SubmitPoll(context.Background(), s)
		a.post(func() {
			f.running = false
			f.held = string(data)
			if err != nil {
				// It may have landed all the same, so the next one is sent even
				// when it looks the same as an earlier one.
				f.held = ""
				log.Printf("[nativeui] Failed to send the poll's answers so far: %v", err)
				f.closed = f.closed || pollClosed(err)
			}
			a.sendPollProgress(f)
		})
	}()
}

// pollClosed is whether the round ended while it was being answered.
func pollClosed(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusGone
}

func (a *App) finishPoll(call bool) {
	f := a.nudge.poll.dlg
	if f.sending {
		return
	}
	if call && !looksLikeEmail(f.email) {
		f.emailMissing = true
		return
	}
	// After a finish only finishes follow: a partial send could undo one.
	f.finished, f.waiting = true, nil
	f.sending, f.failed = true, ""
	f.seq++
	s := pollSubmission{Round: currentPoll.ID, SubmissionID: f.id, Seq: f.seq, Complete: true, Answers: pruneAnswers(currentPoll, f.answers)}
	if call {
		s.Email, s.WantsCall = strings.TrimSpace(f.email), true
	}
	go func() {
		res, err := a.client.SubmitPoll(context.Background(), s)
		a.post(func() {
			f.sending = false
			if err != nil {
				log.Printf("[nativeui] Failed to send the poll's answers: %v", err)
				var ae *APIError
				switch {
				case pollClosed(err):
					f.closed = true
				case errors.As(err, &ae) && ae.Status == http.StatusRequestEntityTooLarge:
					f.failed = pollTooLong
				default:
					f.failed = pollSendFailed
				}
				return
			}
			f.sent, f.phase = s.Answers, pollThanks
			if call {
				f.contact = cond(res.Contact == "ok", contactOK, contactFailed)
			}
			a.nudge.saved.Poll.SubmittedRound = currentPoll.ID
			a.saveNudges()
		})
	}()
}

// resendPollContact sends only the email, whose hand-over failed after the
// answers arrived.
func (a *App) resendPollContact() {
	f := a.nudge.poll.dlg
	if f.contact == contactSending {
		return
	}
	f.contact = contactSending
	s := pollSubmission{Round: currentPoll.ID, SubmissionID: f.id, Answers: pollAnswers{}, Email: strings.TrimSpace(f.email), WantsCall: true, ContactOnly: true}
	go func() {
		res, err := a.client.SubmitPoll(context.Background(), s)
		a.post(func() {
			if err != nil {
				log.Printf("[nativeui] Failed to send the poll's email again: %v", err)
			}
			f.contact = cond(err == nil && res.Contact == "ok", contactOK, contactFailed)
		})
	}()
}

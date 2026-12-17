package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/internal/poll"
)

func TestRailKeepsItsStateAndNarrowsByItself(t *testing.T) {
	h := newHarness(t)
	var saved []bool
	h.app.SaveRailCollapsed = func(on bool) error { saved = append(saved, on); return nil }
	h.app.SetRailCollapsed(true)
	h.tt.Frame()
	if !h.app.shell.slim() {
		t.Fatal("not restored")
	}
	h.app.toggleRail()
	if h.app.shell.slim() || !slices.Equal(saved, []bool{false}) {
		t.Fatalf("slim %v, saved %v", h.app.shell.slim(), saved)
	}
	h.tt.SetSize(960, 800)
	h.tt.Frame()
	if !h.app.shell.slim() {
		t.Error("labels in a narrow window")
	}
	h.tt.SetSize(1280, 800)
	h.tt.Frame()
	if h.app.shell.slim() || len(saved) != 1 {
		t.Error("the narrow window changed the user's choice")
	}
}

func nudgeHarness(t *testing.T) (h *harness, opened *[]string) {
	h = newHarness(t)
	h.tt.SetSize(1400, 1000)
	opened = new([]string)
	h.app.OpenURL = func(u string) error { *opened = append(*opened, u); return nil }
	h.api.answers = map[string]func(string) (int, any){}
	for _, path := range []string{"/api/github/star", "/api/github/dismiss", "/api/poll/shown", "/api/poll/dismiss", "/api/usage-data/prompt-shown"} {
		h.api.answers["POST "+path] = func(string) (int, any) { return 204, nil }
	}
	delay := starCalloutDelay
	starCalloutDelay = 0
	t.Cleanup(func() { starCalloutDelay = delay })
	return h, opened
}

func TestStarCallout(t *testing.T) {
	h, opened := nudgeHarness(t)
	h.route("/api/github/starred", map[string]any{"ghAvailable": true, "shouldPrompt": true})
	h.app.FetchURL = func(context.Context, string) ([]byte, error) { return []byte(`{"stargazers_count": 12345}`), nil }
	h.app.loadStar()
	h.settle()
	h.settle()
	h.wantTexts("the callout", "12,345", "Enjoying Radar? Show your support with a star!")
	h.click("Star on GitHub")
	h.settle()
	h.wantTexts("after", "12,346")
	h.wantNoTexts("after", "Maybe later")
	if len(h.postsOf("/api/github/star")) != 1 || len(h.postsOf("/api/github/dismiss")) != 0 || len(*opened) != 0 {
		t.Errorf("opened %v, dismissed %d", *opened, len(h.postsOf("/api/github/dismiss")))
	}
	h.click("Open Radar on GitHub")
	if !slices.Equal(*opened, []string{githubRepoURL}) {
		t.Errorf("opened %v", *opened)
	}
}

func TestStarCalloutDismissed(t *testing.T) {
	h, _ := nudgeHarness(t)
	h.route("/api/github/starred", map[string]any{"shouldPrompt": true})
	h.app.loadStar()
	h.settle()
	h.settle()
	h.click("Maybe later")
	h.settle()
	h.wantNoTexts("after", "Maybe later")
	if len(h.postsOf("/api/github/dismiss")) != 1 {
		t.Error("not recorded")
	}
}

func TestUpdateNoticeIsPerRelease(t *testing.T) {
	h, opened := nudgeHarness(t)
	h.route("/api/version-check", map[string]any{"currentVersion": "1.8.0", "latestVersion": "1.9.0", "updateAvailable": true, "releaseUrl": "https://example.test/r"})
	var saved NudgeState
	h.app.SaveNudgeState = func(s NudgeState) error { saved = s; return nil }
	h.app.CheckForUpdates = func() {}
	h.app.checkUpdate()
	h.settle()
	h.wantTexts("the notice", "Update Available", "Radar 1.9.0 is available. You're on 1.8.0.")
	h.wantNoTexts("a build that cannot update itself", "Update Now")
	h.click("Download from GitHub →")
	if !slices.Equal(*opened, []string{"https://example.test/r"}) {
		t.Errorf("opened %v", *opened)
	}
	h.click("Dismiss")
	h.tt.Frame()
	h.wantNoTexts("after", "Update Available")
	if saved.DismissedUpdate != "1.9.0" {
		t.Errorf("saved %+v", saved)
	}
	h.app.SelfUpdateReady = func() bool { return true }
	h.app.nudge.update.data.LatestVersion = "1.10.0"
	h.tt.Frame()
	h.wantTexts("the next release", "Update Now")
}

func TestFirstRunUsageCard(t *testing.T) {
	h, _ := nudgeHarness(t)
	h.route("/api/whats-new", map[string]any{"currentVersion": "1.18.0", "storage": "server"})
	h.route("/api/usage-data", map[string]any{"state": "undecided", "canChange": true, "firstRunPrompt": true})
	h.api.answers["PUT /api/usage-data"] = func(string) (int, any) { return 200, map[string]any{"state": "off", "canChange": true} }
	h.app.loadWhatsNew()
	h.settle()
	h.wantNoTexts("at once", "Help improve Radar")
	h.tt.Advance(firstRunDelay + time.Second)
	h.tt.Frame()
	h.settle()
	h.wantTexts("later", "Help improve Radar")
	if len(h.postsOf("/api/usage-data/prompt-shown")) != 1 {
		t.Error("not recorded as shown")
	}
	h.click("No thanks")
	h.settle()
	h.wantTexts("the answer", "Nothing will be sent. Change this any time in Settings > Privacy.")
	h.tt.Advance(thanksFor + time.Second)
	h.tt.Frame()
	h.tt.Frame()
	h.wantNoTexts("in the end", "Nothing will be sent. Change this any time in Settings > Privacy.")
}

func answersOf(pairs ...string) pollAnswers {
	out := pollAnswers{}
	for i := 0; i < len(pairs); i += 2 {
		a := out[pairs[i]]
		a.Choices = append(a.Choices, pairs[i+1])
		out[pairs[i]] = a
	}
	return out
}

func TestPollFlowRules(t *testing.T) {
	q := pollQuestion{ID: "q", Kind: "multi", Exclusive: "none", TextOption: "other", Shuffle: true,
		Options: []pollOption{{ID: "a"}, {ID: "none"}, {ID: "b"}, {ID: "c"}, {ID: "other"}}}
	if got := toggleChoice(q, []string{"a", "b"}, "none"); !slices.Equal(got, []string{"none"}) {
		t.Errorf("none: %v", got)
	}
	if got := toggleChoice(q, []string{"none"}, "a"); !slices.Equal(got, []string{"a"}) {
		t.Errorf("after none: %v", got)
	}
	if got := toggleChoice(q, []string{"a", "b"}, "a"); !slices.Equal(got, []string{"b"}) {
		t.Errorf("off: %v", got)
	}
	if got := toggleChoice(pollQuestion{Kind: "single"}, []string{"a"}, "a"); len(got) != 0 {
		t.Errorf("a single answer stays: %v", got)
	}
	first := orderedOptions(q, 7)
	if first[len(first)-1].ID != "none" || !slices.Equal(first, orderedOptions(q, 7)) {
		t.Errorf("order %v", first)
	}

	r := pollRound{Questions: []pollQuestion{
		{ID: "one", Kind: "single", Options: []pollOption{{ID: "y"}, {ID: "n"}}},
		{ID: "two", Kind: "single", Options: []pollOption{{ID: "y"}}, ShowIf: &poll.Condition{Question: "one", AnyOf: []string{"y"}}},
		{ID: "three", Kind: "text", ShowIf: &poll.Condition{Question: "two", AnyOf: []string{"y"}}},
		q,
	}}
	a := answersOf("one", "n", "two", "y", "q", "a", "q", "gone")
	a["three"] = poll.Answer{Text: "hi"}
	if got := visibleQuestions(r, a); len(got) != 2 {
		t.Errorf("a question behind an abandoned one shows: %v", got)
	}
	kept := pruneAnswers(r, a)
	if len(kept) != 2 || !slices.Equal(kept["q"].Choices, []string{"a"}) {
		t.Errorf("kept %v", kept)
	}
}

func TestPollClosingLine(t *testing.T) {
	for _, tc := range []struct {
		answers pollAnswers
		hints   bool
		want    closingLine
	}{
		{answersOf("cloud", "use"), true, closeEnough},
		{answersOf("cloud_blocker", "oss_enough"), false, closeEnough},
		{answersOf("cloud", "heard"), false, closeNone},
		{answersOf("cloud", "looked", "cloud_blocker", "cant_connect"), true, closeSelfHost},
		{answersOf("cloud_blocker", "price"), true, closeFreeTier},
		{answersOf("cloud", "tried"), true, closeLooked},
		{pollAnswers{}, true, closePlain},
	} {
		if got := closingLineFor(tc.answers, tc.hints); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.answers, got, tc.want)
		}
	}
}

func TestPollStateAllows(t *testing.T) {
	now := time.Now()
	ready := PollState{ActiveDays: 5}
	for name, tc := range map[string]struct {
		edit func(*PollState)
		want bool
	}{
		"ready":     {func(*PollState) {}, true},
		"new":       {func(s *PollState) { s.ActiveDays = 4 }, false},
		"never":     {func(s *PollState) { s.Never = true }, false},
		"answered":  {func(s *PollState) { s.SubmittedRound = "r" }, false},
		"recent":    {func(s *PollState) { s.LastShownAt = now.Add(-89 * 24 * time.Hour) }, false},
		"long ago":  {func(s *PollState) { s.LastShownAt = now.Add(-91 * 24 * time.Hour) }, true},
		"old round": {func(s *PollState) { s.SubmittedRound = "q" }, true},
	} {
		s := ready
		tc.edit(&s)
		if got := s.allows("r", now); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func pollHarness(t *testing.T) *harness {
	h, _ := nudgeHarness(t)
	// The rounds end on a date of their own; these tests do not.
	round := currentPoll
	currentPoll.EndsAt = time.Now().Add(24 * time.Hour)
	t.Cleanup(func() { currentPoll = round })
	h.app.SetNudgeState(NudgeState{Poll: PollState{ActiveDays: 9}})
	h.route("/api/poll", map[string]any{"eligible": true, "round": currentPoll.ID, "contactAllowed": true})
	h.api.answers["POST /api/poll/submit"] = func(string) (int, any) { return 200, map[string]any{"answers": "ok", "contact": "none"} }
	h.app.loadPoll()
	h.settle()
	return h
}

func (h *harness) showPoll() {
	h.tt.Advance(pollDelay + time.Second)
	h.tt.Frame()
	h.settle()
}

func TestPollWaitsForEverythingElse(t *testing.T) {
	h := pollHarness(t)
	h.app.nudge.seen = map[string]bool{nudgeUpdate: true}
	h.showPoll()
	h.wantNoTexts("after another notice", "Got two minutes to help us improve Radar OSS?")
	if h.app.nudge.saved.Poll.ActiveDays != 10 {
		t.Errorf("%d days", h.app.nudge.saved.Poll.ActiveDays)
	}
}

func TestPollNeverAgain(t *testing.T) {
	h := pollHarness(t)
	h.showPoll()
	h.wantTexts("the card", "Got two minutes to help us improve Radar OSS?")
	if h.app.nudge.saved.Poll.LastShownAt.IsZero() || len(h.postsOf("/api/poll/shown")) != 1 {
		t.Error("not recorded as shown")
	}
	h.click("Don't ask again")
	h.settle()
	w := h.postsOf("/api/poll/dismiss")
	if !h.app.nudge.saved.Poll.Never || len(w) != 1 || !strings.Contains(w[0].body, `"never"`) {
		t.Errorf("saved %+v, sent %+v", h.app.nudge.saved.Poll, w)
	}
	h.wantNoTexts("after", "Got two minutes to help us improve Radar OSS?")
}

func (h *harness) submissions() []pollSubmission {
	h.t.Helper()
	var out []pollSubmission
	for _, w := range h.postsOf("/api/poll/submit") {
		var s pollSubmission
		if err := json.Unmarshal([]byte(w.body), &s); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestPollAnsweredToTheEnd(t *testing.T) {
	h := pollHarness(t)
	h.showPoll()
	h.click("Sure")
	h.tt.Frame()
	first := currentPoll.Questions[0]
	h.wantTexts("the first screen", first.Title, "Every question is optional. Answers are anonymous, and Radar never sends cluster data.")
	h.click(first.Options[0].Label)
	h.tt.Frame()
	f := h.app.nudge.poll.dlg
	if !slices.Equal(f.answers[first.ID].Choices, []string{first.Options[0].ID}) {
		t.Fatalf("answers %v", f.answers)
	}
	for i := 0; f.phase == pollQuestions && i < 20; i++ {
		h.click("Next")
		h.settle()
	}
	h.wantTexts("the contact step", "Almost done")
	sent := h.submissions()
	if len(sent) != 1 || sent[0].Complete || sent[0].Seq != 1 {
		t.Fatalf("on the way: %+v", sent)
	}

	h.click("Sure, get in touch")
	h.settle()
	h.wantTexts("no email", "Add your email so we can reach you.")
	f.email = "me@example.com"
	h.api.answers["POST /api/poll/submit"] = func(string) (int, any) { return 200, map[string]any{"answers": "ok", "contact": "failed"} }
	h.click("Sure, get in touch")
	h.settle()
	h.wantTexts("the thanks", "Thanks. This goes straight into what we build next.", "Your answers arrived, but your email didn't go through.")
	sent = h.submissions()
	last := sent[len(sent)-1]
	if !last.Complete || last.Seq != 2 || last.Email != "me@example.com" || !last.WantsCall || last.SubmissionID != sent[0].SubmissionID {
		t.Errorf("the end: %+v", last)
	}
	h.api.answers["POST /api/poll/submit"] = func(string) (int, any) { return 200, map[string]any{"answers": "ok", "contact": "ok"} }
	h.click("Send the email again")
	h.settle()
	sent = h.submissions()
	if last := sent[len(sent)-1]; !last.ContactOnly || len(last.Answers) != 0 {
		t.Errorf("the email again: %+v", last)
	}
	h.wantNoTexts("after", "Your answers arrived, but your email didn't go through.")
	if h.app.nudge.saved.Poll.SubmittedRound != currentPoll.ID {
		t.Error("the round is asked again")
	}
	h.click("Done")
	h.tt.Frame()
	h.wantNoTexts("closed", "Thanks. This goes straight into what we build next.")
}

func TestPollSaysWhyItCannotSend(t *testing.T) {
	for status, want := range map[int]string{http.StatusGone: pollClosedText, http.StatusRequestEntityTooLarge: pollTooLong, 502: pollSendFailed} {
		h := pollHarness(t)
		h.app.openPoll()
		h.app.nudge.poll.dlg.phase = pollContact
		h.api.answers["POST /api/poll/submit"] = func(string) (int, any) { return status, map[string]any{"error": "x"} }
		h.tt.Frame()
		h.click("No thanks")
		h.settle()
		h.wantTexts("the failure", want)
		if h.app.nudge.saved.Poll.SubmittedRound != "" {
			t.Error("counted as answered")
		}
	}
}

func TestPollClosed(t *testing.T) {
	if !pollClosed(&APIError{Status: http.StatusGone}) || pollClosed(errors.New("x")) {
		t.Error("misread")
	}
}

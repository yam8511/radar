package nativeui

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// What an investigation is about, how one starts, and how it is handed to the
// user's own agent: the rules of web/src/components/diagnose (target.ts,
// questionSuggestions.ts, launch.ts).

// aiPin is the one resource a question is about.
type aiPin struct {
	Kind, Group, Namespace, Name string
}

func aiKindLabel(kind, group string) string {
	if group != "" && !slices.Contains(wellKnownGroups, group) {
		return kind + "." + group
	}
	return kind
}

func (t aiPin) String() string {
	s := aiKindLabel(t.Kind, t.Group) + " "
	if t.Namespace != "" {
		s += t.Namespace + "/"
	}
	return s + t.Name
}

func (r AIRun) pin() aiPin { return aiPin{r.Kind, r.Group, r.Namespace, r.Name} }

// questionOnly is a run a question alone opened: no Apply, and its question is
// its title.
func (r AIRun) questionOnly() bool { return r.Name == "" && r.Question != "" }

// title names what the run is about: its resource, else its question.
func (r AIRun) title() string {
	if r.Name != "" {
		return r.pin().String()
	}
	return strings.Join(strings.Fields(r.Question), " ")
}

func shortClock(t, now time.Time) string {
	t = t.Local()
	if sameDay(t, now) {
		return t.Format("3:04 PM")
	}
	if t.Year() == now.Year() {
		return t.Format("Jan 2, 3:04 PM")
	}
	return t.Format("Jan 2, 2006, 3:04 PM")
}

//go:embed example_investigation.json
var exampleInvestigation []byte

func sameDay(a, b time.Time) bool {
	return a.Local().Format(time.DateOnly) == b.Local().Format(time.DateOnly)
}

// questionScope is where and since when a question said to start. One asked
// earlier looks back from then, so it says when.
func (r AIRun) questionScope(now time.Time) string {
	where := "All namespaces"
	if len(r.Namespaces) > 0 {
		where = strings.Join(r.Namespaces, ", ")
	}
	switch {
	case r.LookBack == "":
		return where
	case r.AskedAt.IsZero():
		return where + " · last " + r.LookBack
	}
	return where + " · " + r.LookBack + " before " + shortClock(r.AskedAt, now)
}

// askedAtLimit stays inside the 30 days the server accepts; an older question
// is asked again from now rather than refused.
const askedAtLimit = 29 * 24 * time.Hour

// rerun starts the same investigation over: it carries the issue and the
// question, and nothing the earlier run found.
func (r AIRun) rerun(now time.Time) aiStart {
	s := aiStart{
		Kind: r.Kind, Group: r.Group, Namespace: r.Namespace, Name: r.Name, IssueID: r.IssueID, Fresh: true,
		Question: r.Question, Namespaces: r.Namespaces, LookBack: r.LookBack,
	}
	if r.Question != "" {
		at := r.AskedAt
		if at.IsZero() {
			at = r.CreatedAt
		}
		if age := now.Sub(at); age >= 0 && age < askedAtLimit {
			s.AskedAt = at.UTC().Format(time.RFC3339Nano)
		}
	}
	return s
}

type aiSuggestion struct {
	key, title, where, question string
	severity                    issuesapi.Severity
	namespaces                  []string
	pin                         *aiPin
}

const maxAskSuggestions = 3

func issuePin(is issuesapi.Issue) aiPin { return aiPin{is.Kind, is.Group, is.Namespace, is.Name} }

func criticalFirst(issues []issuesapi.Issue) []issuesapi.Issue {
	out := slices.Clone(issues)
	rank := func(is issuesapi.Issue) int { return cond(is.Severity == issuesapi.SeverityCritical, 0, 1) }
	slices.SortStableFunc(out, func(a, b issuesapi.Issue) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

func suggestedSeverity(is issuesapi.Issue) issuesapi.Severity {
	return cond(is.Severity == issuesapi.SeverityCritical, issuesapi.SeverityCritical, issuesapi.SeverityWarning)
}

// suggestionsFromIssues asks about what Radar sees now, one per problem per
// namespace, each kind of problem once before any repeats.
func suggestionsFromIssues(issues []issuesapi.Issue) []aiSuggestion {
	groups := map[string][]issuesapi.Issue{}
	var order []string
	for _, is := range criticalFirst(issues) {
		key := issueTitle(is) + "\x00" + is.Namespace
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], is)
	}
	seen := map[issuesapi.Category]bool{}
	var first, rest []string
	for _, key := range order {
		if cat := groups[key][0].Category; seen[cat] {
			rest = append(rest, key)
		} else {
			seen[cat] = true
			first = append(first, key)
		}
	}
	var out []aiSuggestion
	for _, key := range append(first, rest...) {
		if len(out) == maxAskSuggestions {
			break
		}
		members := groups[key]
		is := members[0]
		s := aiSuggestion{key: key, title: issueTitle(is), severity: suggestedSeverity(is)}
		if is.Namespace != "" {
			s.namespaces = []string{is.Namespace}
		}
		distinct := map[aiPin]bool{}
		for _, m := range members {
			distinct[issuePin(m)] = true
		}
		n := strconv.Itoa(len(distinct))
		switch {
		case len(distinct) == 1:
			pin := issuePin(is)
			s.pin, s.where, s.question = &pin, pin.String(), "What's causing “"+s.title+"”?"
		case is.Namespace != "":
			s.where = n + " resources · " + is.Namespace
			s.question = "What's causing “" + s.title + "” on " + n + " resources in " + is.Namespace + "?"
		default:
			s.where = n + " resources across the cluster"
			s.question = "What's causing “" + s.title + "” on " + n + " resources across the cluster?"
		}
		out = append(out, s)
	}
	return out
}

// suggestionsForPin asks about the issues Radar reports for one resource,
// naming the object a problem is on when that is another one.
func suggestionsForPin(issues []issuesapi.Issue, pin aiPin) []aiSuggestion {
	seen := map[string]bool{}
	var out []aiSuggestion
	for _, is := range criticalFirst(issues) {
		if len(out) == maxAskSuggestions {
			break
		}
		title, on := issueTitle(is), issuePin(is).String()
		key := title + "\x00" + on
		if seen[key] {
			continue
		}
		seen[key] = true
		q := "What's causing “" + title + "”?"
		if on != pin.String() {
			q = "What's causing “" + title + "” on " + on + "?"
		}
		out = append(out, aiSuggestion{key: key, title: title, where: on, severity: suggestedSeverity(is), question: q, pin: &pin})
	}
	return out
}

func agentLabel(name string) string {
	if l, ok := map[string]string{
		"": "Claude Code", "claude": "Claude Code", "codex": "Codex", "cursor-agent": "Cursor CLI", "opencode": "OpenCode",
	}[name]; ok {
		return l
	}
	return name
}

func posixQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

var plainSessionID = regexp.MustCompile(`^[\w-]+$`)

// resumeCommand resumes the run's own agent session, with Radar's MCP
// attached again: the agent does not store that in the session. It is empty
// where nothing can be resumed. Cursor's sessions belong to a folder Radar
// throws away, and OpenCode has no per-launch MCP setting.
func resumeCommand(r AIRun, mcpURL string, powershell bool) string {
	if r.SessionID == "" || r.Status == "stale" {
		return ""
	}
	// What follows --% cannot carry a quote, a % or a backslash.
	if powershell && (!plainSessionID.MatchString(r.SessionID) || strings.ContainsAny(mcpURL, `"%\`)) {
		return ""
	}
	// Windows PowerShell drops the quotes inside an argument; --% passes the
	// rest of the line as it is, to programs but not to npm's .ps1 shims.
	native := func(program, args string) string {
		return "& (Get-Command " + program + " -CommandType Application -ErrorAction Stop)[0].Source --% " + args
	}
	switch r.Agent {
	case "codex":
		if powershell {
			return native("codex", `resume `+r.SessionID+` -c "mcp_servers.radar.url=\"`+mcpURL+`\""`)
		}
		return "codex resume " + posixQuote(r.SessionID) + " -c " + posixQuote(`mcp_servers.radar.url="`+mcpURL+`"`)
	case "", "claude":
		cfg := `{"mcpServers":{"radar":{"type":"http","url":` + strconv.Quote(mcpURL) + `}}}`
		// The folder Radar runs Claude in: older versions find a session only
		// from there, and the trust answer is kept with it.
		if powershell {
			dir := `"$HOME\.radar\agent"`
			return "New-Item -ItemType Directory -Force -Path " + dir + " -ErrorAction Stop | Out-Null; Set-Location -LiteralPath " + dir +
				" -ErrorAction Stop; " + native("claude", "--resume "+r.SessionID+` --mcp-config "`+strings.ReplaceAll(cfg, `"`, `\"`)+`"`)
		}
		return "mkdir -p -m 700 ~/.radar/agent && cd ~/.radar/agent && claude --resume " + posixQuote(r.SessionID) + " --mcp-config " + posixQuote(cfg)
	}
	return ""
}

// handoffURL is the MCP endpoint a resumed session gets, read-only where
// Radar's MCP server is.
func (a *App) handoffURL() string {
	if a.mcpReadOnly {
		return a.mcpURL() + "-readonly"
	}
	return a.mcpURL()
}

// aiComposer is the question being written. It outlives the page.
type aiComposer struct {
	text     string
	pin      *aiPin
	nss      *[]string // nil follows the namespace picker
	lookBack string
	// askedText was first asked at askedAt, which holds until it is edited.
	askedText string
	askedAt   string
	context   string
	dropped   bool // a cluster switch cleared the pin or the namespaces

	input  ui.Handle
	focus  bool
	toEnd  bool
	nsMenu bool

	picker aiPicker

	issues   []issuesapi.Issue
	issuesOf string
	issueGen int
}

type aiPicker struct {
	open    bool
	focus   bool
	input   ui.Handle
	query   string
	typed   time.Time
	asked   string
	active  int
	gen     int
	loading bool
	result  *SearchResult
	of      string
	err     error
	since   time.Time
	again   time.Time
	spent   bool
}

var aiLookBacks = []string{"15m", "1h", "6h", "24h"}

const (
	defaultLookBack    = "1h"
	maxStartNamespaces = 20
	maxQuestionLength  = 2000
)

// startIn is where the question starts looking; past the server's limit the
// whole cluster is the honest place to start.
func (a *App) startIn() (nss []string, tooMany int) {
	q := &a.ai.ask
	nss = a.selectedNamespaces()
	if q.nss != nil {
		nss = *q.nss
	}
	if len(nss) > maxStartNamespaces {
		return nil, len(nss)
	}
	return nss, 0
}

// keepComposer drops what names things in a cluster Radar has left; the same
// names in another one would be other objects.
func (a *App) keepComposer() {
	q := &a.ai.ask
	if a.context == "" || q.context == a.context {
		return
	}
	if q.context != "" && (q.pin != nil || q.nss != nil) {
		q.pin, q.nss, q.dropped = nil, nil, true
	}
	q.context = a.context
	q.issues, q.issuesOf = nil, ""
}

// askAbout puts a question, a resource or both in the composer.
func (a *App) askAbout(text string, pin *aiPin, nss *[]string) {
	q := &a.ai.ask
	q.text, q.pin, q.nss, q.context, q.dropped = text, pin, nss, a.context, false
	q.askedText, q.askedAt = "", ""
	q.picker = aiPicker{}
	q.focus, q.toEnd = true, true
}

func (a *App) submitQuestion() {
	q := &a.ai.ask
	text := strings.TrimSpace(q.text)
	if text == "" || len([]rune(text)) > maxQuestionLength {
		return
	}
	s := aiStart{Question: text, LookBack: orDefault(q.lookBack, defaultLookBack), composed: true}
	if text == q.askedText {
		s.AskedAt = q.askedAt
	}
	if q.pin != nil {
		s.Kind, s.Group, s.Namespace, s.Name = q.pin.Kind, q.pin.Group, q.pin.Namespace, q.pin.Name
	} else {
		s.Namespaces, _ = a.startIn()
	}
	a.startInvestigation(s)
}

// loadSuggestions follows what the question is about: the pinned resource's
// issues, or those where it starts.
func (a *App) loadSuggestions() {
	q := &a.ai.ask
	nss, _ := a.startIn()
	key := "ns\x00" + strings.Join(nss, ",")
	if q.pin != nil {
		key = "pin\x00" + q.pin.String()
	}
	if q.issuesOf == key {
		return
	}
	q.issuesOf, q.issues = key, nil
	q.issueGen++
	gen, pin := q.issueGen, q.pin
	go func() {
		var issues []issuesapi.Issue
		var err error
		if pin != nil {
			issues, err = a.client.ResourceIssues(context.Background(), *pin)
		} else {
			var res issuesapi.Response
			res, err = a.client.Issues(context.Background(), nss)
			issues = res.Issues
		}
		a.post(func() {
			if gen != q.issueGen {
				return
			}
			if err != nil {
				log.Printf("[nativeui] Failed to read issues for question suggestions: %v", err)
				return
			}
			q.issues = issues
		})
	}()
}

func (c *Client) ResourceIssues(ctx context.Context, pin aiPin) ([]issuesapi.Issue, error) {
	q := url.Values{"coverage": {"1"}}
	if pin.Group != "" {
		q.Set("group", pin.Group)
	}
	var out correlatedIssues
	err := c.do(ctx, http.MethodGet, "/issues/resource/"+url.PathEscape(pin.Kind)+"/"+url.PathEscape(orDefault(pin.Namespace, "_"))+"/"+url.PathEscape(pin.Name), q, &out)
	return out.Issues, err
}

func (q *aiComposer) suggestions() []aiSuggestion {
	all := suggestionsFromIssues(q.issues)
	if q.pin != nil {
		all = suggestionsForPin(q.issues, *q.pin)
	}
	asked := strings.TrimSpace(q.text)
	return slices.DeleteFunc(all, func(s aiSuggestion) bool { return strings.Contains(asked, s.question) })
}

// --- The resource picker ---

const (
	pickerDebounce = 150 * time.Millisecond
	pickerRetry    = 2 * time.Second
	pickerBudget   = 20 * time.Second
)

// ownedKinds are usually children of what a question is about, so they come
// after everything else.
var ownedKinds = []string{"Pod", "ReplicaSet", "ControllerRevision", "EndpointSlice", "Event"}

func (pk *aiPicker) current() bool {
	return len([]rune(strings.TrimSpace(pk.query))) >= 2 && pk.of == pk.query && pk.asked == pk.query
}

func (pk *aiPicker) hits() []SearchHit {
	if !pk.current() || pk.err != nil || pk.result == nil {
		return nil
	}
	out := slices.Clone(pk.result.Hits)
	rank := func(h SearchHit) int { return cond(slices.Contains(ownedKinds, h.Kind), 1, 0) }
	slices.SortStableFunc(out, func(a, b SearchHit) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

// search asks for what is typed once typing pauses, and asks again for a while
// when kinds were still loading.
func (pk *aiPicker) search(a *App, now time.Time) (again time.Duration) {
	if !pk.open || len([]rune(strings.TrimSpace(pk.query))) < 2 {
		return 0
	}
	if pk.asked != pk.query {
		if wait := pickerDebounce - now.Sub(pk.typed); wait > 0 {
			return wait
		}
		pk.asked, pk.since, pk.spent = pk.query, now, false
		pk.fetch(a)
		return 0
	}
	if pk.loading || pk.spent || pk.err != nil || !pk.result.loading() {
		return 0
	}
	if now.Sub(pk.since) > pickerBudget {
		pk.spent = true
		return 0
	}
	if wait := pk.again.Sub(now); wait > 0 {
		return wait
	}
	pk.fetch(a)
	return 0
}

func (pk *aiPicker) fetch(a *App) {
	pk.gen++
	gen, query := pk.gen, pk.query
	pk.loading, pk.err = true, nil
	go func() {
		res, err := a.client.SearchLimit(context.Background(), query, 8)
		a.post(func() {
			if gen != pk.gen {
				return
			}
			pk.loading, pk.of, pk.err = false, query, err
			if err == nil {
				pk.result, pk.again = &res, time.Now().Add(pickerRetry)
			}
		})
	}()
}

// --- Sign-in, capacity and the original issue ---

type aiSignin struct {
	Agent     string `json:"agent"`
	State     string `json:"state"`
	SigninCmd string `json:"signinCmd"`
}

func (c *Client) AISignin(ctx context.Context, agent, profile string, refresh bool) (aiSignin, error) {
	q := url.Values{"agent": {agent}, "profile": {profile}}
	if refresh {
		q.Set("refresh", "1")
	}
	var out aiSignin
	err := c.do(ctx, http.MethodGet, "/agents/signin", q, &out)
	return out, err
}

// checkSignin asks the agent's own status command. A failure reads as unknown:
// only a plain "signed out" is worth a warning.
func (a *App) checkSignin(cn *aiConsent, refresh bool) {
	if cn.checking {
		return
	}
	cn.checking = true
	cn.rechecked = cn.rechecked || refresh
	go func() {
		st, err := a.client.AISignin(context.Background(), cn.start.Agent, cn.start.Profile, refresh)
		a.post(func() {
			cn.checking = false
			if err != nil {
				log.Printf("[nativeui] Failed to check the agent's sign-in: %v", err)
				st = aiSignin{State: "unknown"}
			}
			cn.signin = &st
			if cn.waiting {
				cn.waiting = false
				// Signed out is new to the user: they decide again with it shown.
				if st.State != "signed-out" {
					a.approveConsent()
				}
			}
		})
	}()
}

const investigationsAtCapacity = "investigations_at_capacity"

// aiCapacity is a start refused because every slot is taken.
type aiCapacity struct {
	start   aiStart
	limit   int
	context string
	// stopping are the runs asked to stop; settled those whose request is over.
	stopping, settled map[string]bool
}

func (v *aiView) holdingSlots() []AIRun {
	var out []AIRun
	for _, r := range v.runs {
		if r.running() {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(x, y AIRun) int { return x.CreatedAt.Compare(y.CreatedAt) })
	return out
}

func (a *App) stopHolding(cp *aiCapacity, id string) {
	cp.stopping[id] = true
	delete(cp.settled, id)
	go func() {
		err := a.client.AIStop(context.Background(), id)
		if err != nil {
			log.Printf("[nativeui] Failed to stop investigation %s: %v", id, err)
		}
		runs, listErr := a.client.AIRuns(context.Background())
		a.post(func() {
			delete(cp.stopping, id)
			cp.settled[id] = true
			a.setAIRuns(runs, listErr)
		})
	}()
}

func (s aiStart) label() string {
	switch {
	case s.Name != "":
		return aiPin{s.Kind, s.Group, s.Namespace, s.Name}.String()
	case s.Question != "":
		return "“" + strings.Join(strings.Fields(s.Question), " ") + "”"
	}
	return "this investigation"
}

type aiOriginalIssue struct {
	Status    string             `json:"status"`
	Reason    string             `json:"reason"`
	CheckedAt time.Time          `json:"checkedAt"`
	Category  issuesapi.Category `json:"category"`
	Evidence  string             `json:"evidence"`
}

func (c *Client) AIOriginalIssue(ctx context.Context, id string) (aiOriginalIssue, error) {
	var out aiOriginalIssue
	err := c.do(ctx, http.MethodGet, "/diagnose/runs/"+url.PathEscape(id)+"/original-issue", nil, &out)
	return out, err
}

var originalIssueText = map[string]string{
	"detected":             "Radar currently detects this issue on the resource.",
	"detected_again":       "The latest detection has a newer onset.",
	"healthy_target":       "Radar no longer detects the original issue on this resource.",
	"unverified_origin":    "Radar could not verify which issue started this investigation.",
	"incomplete_read":      "Radar received a partial list of issues for this resource.",
	"unconfirmed_health":   "The issue was absent from the latest check. Resource health is still unconfirmed.",
	"recently_stable":      "Containers have been stable during the latest check. Check for recurrence.",
	"target_changed":       "Radar could not confirm that this is the same resource that opened the issue.",
	"different_occurrence": "Radar found a different occurrence of this issue.",
	"read_unavailable":     "Radar could not read the current resource state.",
}

// --- The history ---

func historyDay(t, now time.Time) string {
	switch days := daysBefore(t, now); {
	case days <= 0:
		return "Today"
	case days == 1:
		return "Yesterday"
	case days < 7:
		return "Previous 7 days"
	}
	return "Earlier"
}

func daysBefore(t, now time.Time) int {
	day := func(t time.Time) time.Time {
		t = t.Local()
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	return int(day(now).Sub(day(t)).Hours() / 24)
}

func historyTime(t, now time.Time) string {
	local := t.Local()
	clock := local.Format("3:04 PM")
	switch {
	case daysBefore(t, now) <= 1:
		return clock
	case local.Year() == now.Year():
		return local.Format("Jan 2") + " · " + clock
	}
	return local.Format("Jan 2, 2006") + " · " + clock
}

// --- The bundled example ---

const exampleRunID = "example"

func exampleRun() AIRun {
	no := false
	at := func(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }
	return AIRun{
		ID: exampleRunID, Kind: "Deployment", Group: "apps", Namespace: "guestbook", Name: "guestbook-ui",
		Context: "sample-cluster", Agent: "claude", Profile: "safeguarded", ManagedBy: "Argo CD", Status: "done",
		Preview:   "A direct edit set guestbook-ui to a nonexistent image tag; the new pod can't start and the rollout is stuck on the old pod.",
		CreatedAt: at("2026-10-08T10:45:35Z"), UpdatedAt: at("2026-10-08T10:46:41Z"), CanContinue: &no,
	}
}

func exampleEvents() []AIStreamEvent {
	var out []AIStreamEvent
	if err := json.Unmarshal(exampleInvestigation, &out); err != nil {
		log.Printf("[nativeui] The bundled example investigation is unreadable: %v", err)
	}
	return out
}

// exampleOffered holds until the user has investigations of their own.
func (v *aiView) exampleOffered() bool {
	return v.consent == nil && len(v.runs) == 0 && (v.runsLoaded || v.setupPending())
}

// setupPending is that investigations can run here but not yet: no agent, or
// one Radar could not start with.
func (v *aiView) setupPending() bool {
	return v.agentsLoaded && v.agents.Eligible && (!v.agents.Enabled || len(v.usableAgents()) == 0)
}

package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

// The messages behind a run's error and warning counts
// (packages/k8s-ui/src/components/resources/renderers/VeleroRunMessages.tsx).
// Reading them makes Velero create a DownloadRequest, so it waits for a click.

type vlObjMessage struct {
	Scope   string `json:"scope"`
	Message string `json:"message"`
}

type vlObjMessages struct {
	Warnings  []vlObjMessage `json:"warnings"`
	Errors    []vlObjMessage `json:"errors"`
	Truncated bool           `json:"truncated"`
}

const (
	vlObjMessagesReturned = 500 // the most Radar's server returns
	vlObjMessageRows      = 10
)

func (a *App) readVeleroMessages(d *detailState) {
	o := a.veleroObj(d)
	if o.messages.loading {
		return
	}
	plural, ns, name := veleroPlural(d.item), d.namespace, d.name
	load(a, &o.messages, func(ctx context.Context) (vlObjMessages, error) {
		var out vlObjMessages
		err := a.client.send(ctx, http.MethodPost, vlOpPath(plural, ns, name, "messages"), nil, nil, &out)
		return out, err
	})
}

func vlObjMessagesLabel(errors, warnings int) string {
	if total := errors + warnings; total > vlObjMessagesReturned {
		return fmt.Sprintf("Show the first %d of %d messages", vlObjMessagesReturned, total)
	}
	var parts []string
	if errors > 0 {
		parts = append(parts, plural(errors, "error", "errors"))
	}
	if warnings > 0 {
		parts = append(parts, plural(warnings, "warning", "warnings"))
	}
	return "Show " + strings.Join(parts, " and ")
}

// vlObjMessageRow is a message, or several that differ only in one object's
// name; variants is then what differs, one per message.
type vlObjMessageRow struct {
	bad      bool
	scope    string
	text     string
	variants []string
}

func (r vlObjMessageRow) named() bool {
	return len(r.variants) > 1 && slices.ContainsFunc(r.variants, func(v string) bool { return v != r.variants[0] })
}

// Only a word that names an object by explicit syntax folds: a bare word,
// quoted or not, may be a reason, and two reasons are two rows.
var vlObjIdentities = []*regexp.Regexp{
	regexp.MustCompile(`^\(?name=["']?[a-z0-9][a-z0-9_.-]*["']?[,;:)]*$`),
	regexp.MustCompile(`^["']?(?:[a-z0-9][a-z0-9_.-]*/)+[a-z0-9][a-z0-9_.-]*["']?[,;:)]*$`),
}

const (
	vlObjFoldTokens     = 400
	vlObjFoldBytes      = 4096
	vlObjFoldIdentities = 4
	vlObjFoldIndex      = 512 * 1024
)

func vlObjAffixes(values []string) (pre, suf int) {
	first := values[0]
	all := func(at func(string) (byte, bool)) bool {
		want, _ := at(first)
		for _, v := range values {
			if got, ok := at(v); !ok || got != want {
				return false
			}
		}
		return true
	}
	for all(func(v string) (byte, bool) {
		if pre >= len(v) {
			return 0, false
		}
		return v[pre], true
	}) {
		pre++
	}
	for all(func(v string) (byte, bool) {
		if suf >= len(v)-pre {
			return 0, false
		}
		return v[len(v)-1-suf], true
	}) {
		suf++
	}
	return pre, suf
}

type vlObjTemplate struct {
	at  int
	key string
}

// vlObjMessageFold groups a run's messages by scope, errors first. Velero
// records one error per item that failed, so a volume step that failed for
// forty claims is forty lines saying the same thing: those are one row. It
// reports how many characters it indexed.
func vlObjMessageFold(m vlObjMessages) (rows []vlObjMessageRow, indexed int) {
	type entry struct {
		vlObjMessage
		bad bool
	}
	var entries []entry
	for _, x := range m.Errors {
		entries = append(entries, entry{x, true})
	}
	for _, x := range m.Warnings {
		entries = append(entries, entry{x, false})
	}
	var scopes []string
	for _, e := range entries {
		if !slices.Contains(scopes, e.Scope) {
			scopes = append(scopes, e.Scope)
		}
	}
	for _, scope := range scopes {
		for _, bad := range []bool{true, false} {
			var here [][]string
			var keys [][]vlObjTemplate
			counts := map[string]int{}
			for _, e := range entries {
				if e.Scope != scope || e.bad != bad {
					continue
				}
				tokens := strings.Split(e.Message, " ")
				var own []vlObjTemplate
				if len(tokens) <= vlObjFoldTokens && len(e.Message) <= vlObjFoldBytes {
					found := 0
					for at, word := range tokens {
						if found == vlObjFoldIdentities || indexed+len(e.Message) > vlObjFoldIndex {
							break
						}
						if !slices.ContainsFunc(vlObjIdentities, func(re *regexp.Regexp) bool { return re.MatchString(word) }) {
							continue
						}
						found++
						key := fmt.Sprintf("%d\x00%s\x00%s", at, strings.Join(tokens[:at], " "), strings.Join(tokens[at+1:], " "))
						indexed += len(key)
						counts[key]++
						own = append(own, vlObjTemplate{at, key})
					}
				}
				here, keys = append(here, tokens), append(keys, own)
			}
			rows = append(rows, vlObjFoldScope(here, keys, counts, scope, bad)...)
		}
	}
	return rows, indexed
}

// vlObjFoldScope has each message join the template most messages share, or
// else its exact repeats.
func vlObjFoldScope(here [][]string, keys [][]vlObjTemplate, counts map[string]int, scope string, bad bool) []vlObjMessageRow {
	type group struct {
		tokens   []string
		at       int
		variants []string
	}
	groups := map[string]*group{}
	var order []string
	for i, tokens := range here {
		best, most := vlObjTemplate{at: -1}, 1
		for _, k := range keys[i] {
			if counts[k.key] > most {
				best, most = k, counts[k.key]
			}
		}
		key, variant := "x\x00"+strings.Join(tokens, " "), ""
		if best.at >= 0 {
			key, variant = "t\x00"+best.key, tokens[best.at]
		}
		g := groups[key]
		if g == nil {
			g = &group{tokens: tokens, at: best.at}
			groups[key], order = g, append(order, key)
		}
		g.variants = append(g.variants, variant)
	}
	var rows []vlObjMessageRow
	for _, key := range order {
		g := groups[key]
		r := vlObjMessageRow{bad: bad, scope: scope, text: strings.Join(g.tokens, " ")}
		if len(g.variants) > 1 {
			r.variants = g.variants
		}
		if g.at >= 0 && r.named() {
			pre, suf := vlObjAffixes(g.variants)
			word := g.tokens[g.at]
			tokens := slices.Clone(g.tokens)
			tokens[g.at] = word[:pre] + "…" + word[len(word)-suf:]
			r.text = strings.Join(tokens, " ")
			r.variants = make([]string, len(g.variants))
			for i, v := range g.variants {
				r.variants[i] = v[pre : len(v)-suf]
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func vlObjScopeTitle(scope string) string {
	switch scope {
	case "velero":
		return "Velero"
	case "cluster":
		return "Cluster-scoped resources"
	}
	return "Namespace " + scope
}

// vlObjMismatch says the file does not hold what the object counted: the two
// are written separately.
func vlObjMismatch(m vlObjMessages, total int) string {
	got := len(m.Errors) + len(m.Warnings)
	switch {
	case m.Truncated || got == total:
		return ""
	case got == 0:
		return fmt.Sprintf("Velero reported %s on this run, but the results file it returned holds none.", plural(total, "message", "messages"))
	}
	return fmt.Sprintf("Velero reported %d on this run and returned %d.", total, got)
}

// veleroRunMessages is the button that asks for a run's messages, and then
// the messages. where tells apart the places one page shows them in.
func (a *App) veleroRunMessages(c *ui.Context, p *palette, d *detailState, where string) {
	errors, warnings := int(n64(d.read.Resource, "status", "errors")), int(n64(d.read.Resource, "status", "warnings"))
	total := errors + warnings
	if total == 0 {
		return
	}
	o := a.veleroObj(d)
	m := &o.messages
	ui.Column(c).Gap(8).MarginTop(8).AlignItems(ui.Start).MinWidth(0).Children(func() {
		if !m.ok {
			if a.settingsButton(c.Key("ask"), cond(m.loading, "Asking Velero…", vlObjMessagesLabel(errors, warnings)), setBrand, m.loading) {
				a.readVeleroMessages(d)
			}
		}
		if m.err != nil && !m.loading {
			pgHASmall(c.Key("note"), infraLookupNote("the messages behind these counts", false, m.err), p.Text2).Selectable()
		}
		if !m.ok {
			return
		}
		if s := vlObjMismatch(m.data, total); s != "" {
			pgHASmall(c.Key("mismatch"), s, p.Text3)
		}
		rows, _ := vlObjMessageFold(m.data)
		shown := rows
		if !o.allMessages {
			shown = rows[:min(len(rows), vlObjMessageRows)]
		}
		scope := "\x00"
		for i, r := range shown {
			if r.scope != scope {
				scope = r.scope
				pgHASmall(c.Key("scope:"+scope), vlObjScopeTitle(scope)+" · "+vlObjTally(m.data, scope), p.Text3).FontWeight(500).FontSize(11)
			}
			a.veleroMessageRow(c.Key(i), p, d, fmt.Sprintf("vl-message/%s/%d", where, i), r)
		}
		if len(rows) > vlObjMessageRows && pgHALink(c.Key("all"), p, cond(o.allMessages, "Show fewer", fmt.Sprintf("Show all %d", len(rows)))) {
			o.allMessages = !o.allMessages
		}
		if m.data.Truncated {
			pgHASmall(c.Key("cut"), fmt.Sprintf("Only the first %d are shown.", len(m.data.Errors)+len(m.data.Warnings)), p.Text3)
		}
	})
}

func vlObjTally(m vlObjMessages, scope string) string {
	count := func(l []vlObjMessage) int {
		n := 0
		for _, x := range l {
			if x.Scope == scope {
				n++
			}
		}
		return n
	}
	var parts []string
	if n := count(m.Errors); n > 0 {
		parts = append(parts, plural(n, "error", "errors"))
	}
	if n := count(m.Warnings); n > 0 {
		parts = append(parts, plural(n, "warning", "warnings"))
	}
	return strings.Join(parts, ", ")
}

func (a *App) veleroMessageRow(c *ui.Context, p *palette, d *detailState, path string, r vlObjMessageRow) {
	ui.Row(c).Gap(8).AlignItems(ui.Start).AlignSelf(ui.Stretch).MinWidth(0).Label(cond(r.bad, "Error", "Warning")).Children(func() {
		ui.Icon(c, cond(r.bad, lucide.CircleX(), lucide.TriangleAlert())).FontSize(14).TextColor(cond(r.bad, p.Error, p.Warning)).Shrink(0).MarginTop(2)
		ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Start).Children(func() {
			pgHASmall(c.Key("text"), r.text, p.Text2).Selectable()
			n := len(r.variants)
			switch {
			case n < 2:
			case !r.named():
				small(c.Key("times"), fmt.Sprintf("× %d", n), p.Text3)
			default:
				if pgHALink(c.Key("times"), p, fmt.Sprintf("× %d", n)) {
					d.flip(path)
				}
				if d.open[path] {
					pgHACode(c.Key("names"), strings.Join(r.variants, ", "), p.Text3).Selectable()
				}
			}
		})
	})
}

// vlObjIssuePhases are the phases Velero's issues are raised for
// (internal/issues/source_velero.go).
var vlObjIssuePhases = []string{"Failed", "PartiallyFailed", "FinalizingPartiallyFailed", "WaitingForPluginOperationsPartiallyFailed"}

var vlObjIssueReasons = map[string]string{"BackupFailed": "Backup", "BackupPartiallyFailed": "Backup", "RestoreFailed": "Restore", "RestorePartiallyFailed": "Restore"}

// veleroMessagesInIssue is whether a run's messages go under its issue, as
// what is wrong, rather than in Status.
func veleroMessagesInIssue(d *detailState) bool {
	return d.facts != nil && len(d.facts.issues.data.Issues) > 0 && slices.Contains(vlObjIssuePhases, str(d.read.Resource, "status", "phase"))
}

// veleroIssueMessages is whether the open object's own issue shows its run's
// messages.
func (a *App) veleroIssueMessages(v *issuesView, is issuesapi.Issue) bool {
	d := a.detail
	return d != nil && d.facts != nil && d.facts.issues == v && isVeleroDetail(d.item) && vlObjIssueReasons[is.Reason] == d.item.Kind && veleroMessagesInIssue(d) &&
		n64(d.read.Resource, "status", "errors")+n64(d.read.Resource, "status", "warnings") > 0
}

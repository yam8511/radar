package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The agent's story: its prose, with Radar's results placed where it cites
// them. The marker grammar is small and shared with the server; the rules are
// those of web/src/components/diagnose/investigationStory.ts.

const maxStoryCards = 6

var (
	storyMarker  = regexp.MustCompile(`\[\[radar:evidence(?:=(\d+)|-ref=([A-Za-z0-9_]+))(?:\|(compact))?\]\]`)
	storyBlock   = regexp.MustCompile(`^\s{0,3}\[\[radar:evidence(?:=(\d+)|-ref=([A-Za-z0-9_]+))(?:\|(compact))?\]\]\s*$`)
	storyFence   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	storyUnfence = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})\\s*$")
	storyQuoted  = regexp.MustCompile(`^( {0,3}>| {4,}|\t)`)
	backticks    = regexp.MustCompile("`+")
	manyBlank    = regexp.MustCompile(`\n{3,}`)
)

func storyPlain(s string) string {
	return strings.TrimSpace(manyBlank.ReplaceAllString(storyMarker.ReplaceAllString(s, ""), "\n\n"))
}

type storyMention struct {
	item    int
	compact bool
	at, end int // where the marker stands in the prose
}

// storyPart is a paragraph, or a place for a card.
type storyPart struct {
	prose    string
	mentions []storyMention
	card     bool
	item     int
	compact  bool
}

func splitStory(report string, byRef func(string) int) []storyPart {
	var out []storyPart
	var prose []string
	var mentions []storyMention
	fence, run := "", 0
	size := 0
	flush := func() {
		run, size = 0, 0
		if text := strings.TrimRight(strings.Join(prose, "\n"), " \t\n"); text != "" {
			out = append(out, storyPart{prose: text, mentions: mentions})
		}
		prose, mentions = nil, nil
	}
	add := func(line string) { prose = append(prose, line); size += len(line) + 1 }
	read := func(m []string) (int, bool) {
		if m[1] != "" {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				n = -1
			}
			return n, m[3] != ""
		}
		return byRef(m[2]), m[3] != ""
	}
	// A code span opens with a run of backticks and closes with one as long.
	spans := func(s string) {
		for _, r := range backticks.FindAllString(s, -1) {
			if run == 0 {
				run = len(r)
			} else if run == len(r) {
				run = 0
			}
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(report, "\r\n", "\n"), "\n") {
		if fence != "" {
			add(line)
			if m := storyUnfence.FindStringSubmatch(line); m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) {
				fence = ""
			}
			continue
		}
		if m := storyFence.FindStringSubmatch(line); m != nil {
			fence, run = m[1], 0
			add(line)
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if storyQuoted.MatchString(line) {
			add(line)
			continue
		}
		if m := storyBlock.FindStringSubmatch(line); m != nil && run == 0 {
			flush()
			item, compact := read(m)
			out = append(out, storyPart{card: true, item: item, compact: compact})
			continue
		}
		at := 0
		for _, m := range storyMarker.FindAllStringSubmatchIndex(line, -1) {
			spans(line[at:m[0]])
			at = m[1]
			if run == 0 {
				item, compact := read(storyMarker.FindStringSubmatch(line[m[0]:m[1]]))
				mentions = append(mentions, storyMention{item, compact, size + m[0], size + m[1]})
			}
		}
		spans(line[at:])
		add(line)
	}
	flush()
	return out
}

const storyLink = "#radar-evidence-"

// placeStory gives each cited reading one card: where a marker stands alone,
// else under the paragraph that first mentions it. Other mentions are links.
func placeStory(parts []storyPart, items []evItem) (out []storyPart, placed map[*evObservation]bool) {
	placed = map[*evObservation]bool{}
	obs := func(i int) *evObservation {
		if i < 0 || i >= len(items) {
			return nil
		}
		return items[i].obs
	}
	alone := map[*evObservation]bool{}
	for _, p := range parts {
		if p.card {
			alone[obs(p.item)] = true
		}
	}
	for _, p := range parts {
		if p.card {
			o := obs(p.item)
			if o == nil || (!placed[o] && len(placed) < maxStoryCards) {
				out = append(out, p)
				if o != nil {
					placed[o] = true
				}
			}
			continue
		}
		var under []storyPart
		text := p.prose
		for _, m := range slices.Backward(p.mentions) {
			o := obs(m.item)
			before, after := text[:m.at], text[m.end:]
			first := !slices.ContainsFunc(p.mentions, func(x storyMention) bool { return x.at < m.at && obs(x.item) == o })
			switch {
			case o != nil && first && !alone[o] && !placed[o] && len(placed) < maxStoryCards:
				// The card says what it is; the sentence needs no marker.
				placed[o] = true
				under = append([]storyPart{{card: true, item: m.item, compact: m.compact}}, under...)
				if strings.HasSuffix(before, " ") && (after == "" || strings.ContainsAny(after[:1], " \n,.;:!?")) {
					before = strings.TrimRight(before, " ")
				}
				text = before + after
			case o != nil:
				title := strings.NewReplacer("[", "(", "]", ")").Replace(o.title)
				text = before + "[↗ " + title + "](" + storyLink + strconv.Itoa(m.item) + ")" + after
			default:
				text = before + "*(" + lostLabel(items, m.item) + ")*" + after
			}
		}
		out = append(out, storyPart{prose: text})
		out = append(out, under...)
	}
	return out, placed
}

var lostReasons = map[string]string{
	"invalid":  "The agent cited a result Radar cannot identify.",
	"unlinked": "Radar could not verify this citation against its record.",
	"unplaced": "Radar could not pin this citation to one result; see Captured results.",
}

func lostReason(items []evItem, i int) string {
	if i < 0 || i >= len(items) {
		return "invalid"
	}
	return items[i].lost
}

func lostLabel(items []evItem, i int) string {
	switch lostReason(items, i) {
	case "unlinked":
		return "unverified"
	case "unplaced":
		return "unclear citation"
	case "nocard":
		return "result in Activity"
	}
	return "unknown citation"
}

// --- Steps ---

var certaintyLabel = map[string]string{"established": "Established", "likely": "Likely", "suspected": "Suspected"}

var certaintyMeans = map[string]string{
	"established": "The agent says the evidence settles the cause.",
	"likely":      "The agent says the evidence points to this cause but does not settle it.",
	"suspected":   "The agent says this is a lead; the evidence does not confirm it yet.",
}

var stepKindLabel = map[string]string{"mitigate": "Mitigate", "verify": "Verify", "investigate": "Investigate"}

// stepHeadline is a step's first sentence as plain text.
func stepHeadline(text string) string {
	text = plainVerdict(strings.TrimSpace(strings.SplitN(strings.TrimSpace(text), "\n", 2)[0]))
	for i := 0; i+1 < len(text); i++ {
		if strings.ContainsRune(".!?", rune(text[i])) && text[i+1] == ' ' {
			return text[:i+1]
		}
	}
	return strings.TrimSuffix(text, ":")
}

var (
	fencedBlock = regexp.MustCompile("(?s)```[a-zA-Z]*\n(.*?)```")
	commandFlag = regexp.MustCompile(`^[a-z][\w.-]*( .*)? --?[a-z]`)
)

var commandBinaries = []string{"kubectl", "helm", "argocd", "flux", "kustomize", "docker", "crane", "istioctl", "curl", "aws", "gcloud", "az", "git", "psql", "velero", "cilium", "kubectx", "k9s", "openssl", "dig", "nslookup"}

// stepCommands are what a step tells one to run: its code blocks, and the
// inline spans that read as a command.
func stepCommands(text string) []string {
	var out []string
	for _, m := range fencedBlock.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	for _, p := range verdictParts(fencedBlock.ReplaceAllString(text, "")) {
		first, rest, _ := strings.Cut(p.text, " ")
		if p.code && ((slices.Contains(commandBinaries, first) && rest != "") || commandFlag.MatchString(p.text)) {
			out = append(out, p.text)
		}
	}
	return uniqueStrings(out)
}

var leadingIf = regexp.MustCompile(`(?i)^(only )?(if|when|once) `)

// onlyIf is a step's condition as the rest of "Only if …".
func onlyIf(s string) string {
	s = strings.TrimSuffix(leadingIf.ReplaceAllString(strings.TrimSpace(s), ""), ".")
	first, _, _ := strings.Cut(s, " ")
	if len(first) > 1 && first[1:] == strings.ToLower(first[1:]) && first[0] >= 'A' && first[0] <= 'Z' {
		s = strings.ToLower(s[:1]) + s[1:]
	}
	return s
}

// --- Copying the assessment ---

// assessmentText is the assessment for a channel or a ticket. Radar's own
// doubts travel with the agent's words, so it reads no surer than the screen.
func (r *aiRunView) assessmentText(d *AIDiagnosis, cluster string, items []evItem, placed []*evObservation, open, flags []string) string {
	var parts []string
	add := func(s string) { parts = append(parts, s) }
	bullets := func(title string, lines []string) string { return title + "\n- " + strings.Join(lines, "\n- ") }
	when := ""
	if !r.run.CreatedAt.IsZero() {
		when = r.run.CreatedAt.Local().Format("Jan 2, 2006, 3:04 PM")
	}
	add(joinParts(" · ", "**"+r.run.title()+"**", cluster, when, "via "+agentLabel(r.run.Agent)))
	if r.run.Question != "" && !r.run.questionOnly() {
		add("Asked: “" + strings.Join(strings.Fields(r.run.Question), " ") + "”")
	}
	sure := cond(d.Healthy, "Healthy", certaintyLabel[d.Certainty])
	if d.Summary != "" {
		add("**" + strings.TrimSpace(d.Summary) + "**" + cond(sure != "", " — "+sure+" (agent's word)", ""))
	}
	if len(flags) > 0 {
		add(bullets("Radar flagged:", flags) + "\nRead those cards before treating this as an all-clear.")
	}
	if len(open) > 0 {
		add(bullets("Still open:", open))
	}
	if d.RootCause != "" {
		add(storyPlain(d.RootCause))
	}
	var receipts []string
	for _, o := range placed {
		line := "**" + o.title + "**"
		gap := ""
		for _, it := range itemsOn(items, o) {
			line = joinParts(" · ", line, evRoleLabel[it.Role])
			gap = orDefault(gap, it.Gap)
		}
		for _, s := range o.excerpt() {
			line += "\n  > " + s
		}
		if gap != "" {
			line += "\n  Not shown: " + gap
		}
		receipts = append(receipts, line)
	}
	if len(receipts) > 0 {
		add(bullets("Evidence (Radar):", receipts))
	}
	if steps := d.steps(); len(steps) > 0 {
		s := steps[max(d.recommended(), 0)]
		line := "Next step: "
		if k := stepKindLabel[s.Kind]; k != "" {
			line += "[" + k + "] "
		}
		line += s.Text
		if s.Precondition != "" {
			line += " (only if " + onlyIf(s.Precondition) + ")"
		}
		if n := len(steps) - 1; n > 0 {
			line += fmt.Sprintf("\n%s in Radar.", plural(n, "more step", "more steps"))
		}
		add(line)
	}
	return strings.Join(parts, "\n\n")
}

// excerpt is the few lines of a card worth quoting.
func (o *evObservation) excerpt() []string {
	out := []string{}
	if o.summary != "" {
		out = append(out, o.summary)
	}
	for _, b := range o.blocks {
		if b.kind == "log" && o.group.kind == "logs" {
			out = append(out, b.lines[max(0, len(b.lines)-2):]...)
		}
	}
	return out
}

func elapsed(since, now time.Time) int { return int(now.Sub(since).Seconds()) }

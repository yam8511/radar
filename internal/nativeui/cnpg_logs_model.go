package nativeui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"github.com/skyhook-io/radar/internal/podlogs"
)

// ---- Levels

// pgLevel is how bad a log line is.
type pgLevel uint8

const (
	pgLevelError pgLevel = iota
	pgLevelWarn
	pgLevelInfo
	pgLevelDebug
	pgLevelOther
)

var pgLevels = []struct{ label, tag, noun string }{
	{"ERR", "ERR ", "error logs"}, {"WARN", "WARN", "warning logs"}, {"INFO", "INFO", "info logs"}, {"DBG", "DBG ", "debug logs"}, {"OTHER", "    ", "lines with no level"},
}

var pgLevelNames = map[string]pgLevel{}

func init() {
	for l, names := range map[pgLevel]string{
		pgLevelError: "error err eror fatal ftl panic pnc dpanic critical crit alert emerg emergency severe",
		pgLevelWarn:  "warn warning wrn",
		pgLevelInfo:  "info inf information notice log",
		pgLevelDebug: "debug dbg debg trace trc verbose fine finer finest debug1 debug2 debug3 debug4 debug5",
	} {
		for _, n := range strings.Fields(names) {
			pgLevelNames[n] = l
		}
	}
}

// pgLevelOf reads a level's name or number; false when there is none.
func pgLevelOf(raw string) (pgLevel, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return pgLevelOther, false
	}
	if n, err := strconv.Atoi(v); err == nil {
		switch {
		case n >= 50:
			return pgLevelError, true
		case n >= 40:
			return pgLevelWarn, true
		case n >= 30:
			return pgLevelInfo, true
		}
		return pgLevelDebug, true
	}
	if l, ok := pgLevelNames[v]; ok {
		return l, true
	}
	if strings.HasPrefix(v, "level(-") {
		return pgLevelDebug, true
	}
	return pgLevelOther, true
}

var (
	// A quoted value is matched whole, so a level= inside a message is not one.
	pgLogfmtPair  = regexp.MustCompile(`(?:^|\s)([a-zA-Z_][\w.]*)=("(?:[^"\\]|\\.)*"|\S*)`)
	pgKlog        = regexp.MustCompile(`^([IWEF])\d{4} \d{2}:\d{2}:\d{2}\.\d+\s`)
	pgHeaderLevel = regexp.MustCompile(`(?:^|[\s\[<|(])(TRACE|TRC|DEBUG|DBG|DEBG|VERBOSE|INFO|INF|LOG|NOTICE|WARN|WARNING|WRN|ERROR|ERR|FATAL|FTL|PANIC|PNC|DPANIC|CRITICAL|CRIT|SEVERE)(?:$|[\s\]>|:)])`)
	pgBracketed   = regexp.MustCompile(`(?i)[\[<](trace|debug|information|info|notice|warning|warn|error|critical|crit|alert|emerg|fatal)[\]>]`)
	pgException   = regexp.MustCompile(`^(?:(?:[\w$]+\.)*[A-Z][\w$]*(?:Error|Exception)(?: \[[\w-]+\])?(?::|\s*$)|Traceback \(most recent call last\):)`)
	pgKeywords    = []struct {
		level pgLevel
		words *regexp.Regexp
	}{
		{pgLevelError, regexp.MustCompile(`\b(?:error|fatal|panic|critical|crit|exception)\b`)},
		{pgLevelWarn, regexp.MustCompile(`\b(?:warn|warning)\b`)},
		{pgLevelDebug, regexp.MustCompile(`\bdebug\b`)},
		{pgLevelInfo, regexp.MustCompile(`\binfo\b`)},
	}
	// pgNotLevel follows a word that is a key's name, or a JSON key whose value
	// says nothing happened.
	pgNotLevel = regexp.MustCompile(`^(?:\s*=|"\s*:\s*(?:null|false|0|""|\[\]|\{\})\s*[,}])`)
	pgANSI     = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")
)

// pgDetectLevel is a line's severity from the most to the least authoritative
// source: a structured field, a header its logging library wrote, then words in
// the message.
func pgDetectLevel(e podlogs.Entry) pgLevel {
	if l, ok := pgLevelOf(e.Level); ok {
		return l
	}
	line := strings.TrimSpace(e.Content)
	if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil {
			for _, v := range []any{rec["level"], rec["lvl"], rec["severity"], rec["levelname"], rec["log.level"], dig(rec, "log", "level")} {
				switch v.(type) {
				case string, float64:
					if l, ok := pgLevelOf(fmt.Sprint(v)); ok {
						return l
					}
				}
			}
		}
	}
	if m := pgKlog.FindStringSubmatch(line); m != nil {
		return map[string]pgLevel{"I": pgLevelInfo, "W": pgLevelWarn}[m[1]]
	}
	head := line[:min(len(line), 100)]
	at, found := len(line)+1, pgLevelOther
	for _, re := range []*regexp.Regexp{pgHeaderLevel, pgBracketed} {
		if m := re.FindStringSubmatchIndex(head); m != nil && at > len(line) {
			if l, ok := pgLevelOf(head[m[2]:m[3]]); ok {
				at, found = m[0], l
			}
		}
	}
	if line != "" && line[0] != '{' {
		for _, m := range pgLogfmtPair.FindAllStringSubmatchIndex(line, -1) {
			if key := line[m[2]:m[3]]; m[0] > at || key != "level" && key != "lvl" && key != "severity" && key != "log.level" {
				continue
			}
			if l, ok := pgLevelOf(strings.Trim(line[m[4]:m[5]], "\"")); ok {
				return l
			}
		}
	}
	if at <= len(line) {
		return found
	}
	if pgException.MatchString(line) {
		return pgLevelError
	}
	lower := strings.ToLower(line)
	for _, k := range pgKeywords {
		for _, m := range k.words.FindAllStringIndex(lower, -1) {
			if !pgNotLevel.MatchString(lower[m[1]:]) {
				return k.level
			}
		}
	}
	return pgLevelOther
}

// ---- Lines

type pgLogLine struct {
	podlogs.Entry
	severity pgLevel
}

func pgLogLineOf(e podlogs.Entry) pgLogLine {
	// The editor would show a progress bar's carriage returns as line breaks the
	// container never wrote.
	e.Content = strings.ReplaceAll(pgANSI.ReplaceAllString(e.Content, ""), "\r", "")
	return pgLogLine{e, pgDetectLevel(e)}
}

const (
	pgLogCompact = iota
	pgLogExpanded
	pgLogRaw
)

var pgLogModes = []string{"Compact", "Expanded", "Raw"}

type pgLogStyle struct {
	mode                       int
	timestamps, pod, container bool
}

// pgLogIndent sets apart the lines a record goes on with.
const pgLogIndent = "        "

// render is a line as the viewer shows it: the time, a level tag of four
// characters, where it comes from and what it says. pgLogTokens reads it back
// to color it.
func (l *pgLogLine) render(b *strings.Builder, s pgLogStyle) {
	if s.timestamps {
		if at := parseTime(l.Timestamp); !at.IsZero() {
			b.WriteString(at.Local().Format("15:04:05") + " ")
		}
	}
	b.WriteString(pgLevels[l.severity].tag + " ")
	source := ""
	if s.pod {
		source = orDefault(l.SourceLabel, l.Pod)
	}
	if s.container {
		source = joinParts("/", source, l.Container)
	}
	if source != "" {
		b.WriteString("[" + source + "] ")
	}
	if l.Previous && !strings.Contains(l.SourceLabel, "previous") {
		b.WriteString("(previous run) ")
	}
	structured := l.Message != "" && s.mode != pgLogRaw
	if !structured {
		b.WriteString(l.Content)
		return
	}
	if l.Logger != "" {
		b.WriteString(l.Logger + ": ")
	}
	b.WriteString(strings.ReplaceAll(l.Message, "\n", "\n"+pgLogIndent))
	if s.mode != pgLogExpanded {
		return
	}
	var out bytes.Buffer
	if json.Indent(&out, []byte(strings.TrimSpace(l.Content)), pgLogIndent, "  ") == nil {
		b.WriteString("\n" + pgLogIndent + out.String())
	}
}

// pgLogTokens colors what render wrote.
type pgLogTokens struct{}

var pgLogHead = regexp.MustCompile(`^(\d\d:\d\d:\d\d )?(ERR |WARN|INFO|DBG |    ) (\[[^\]]*\] )?`)

func (pgLogTokens) Tokenize(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
	kinds := [...]editor.TokenKind{editor.TokenInvalid, editor.TokenNumber, editor.TokenText, editor.TokenComment, editor.TokenText}
	if strings.HasPrefix(line, pgLogIndent) {
		return append(tokens, editor.Token{End: len(line), Kind: editor.TokenComment}), state
	}
	m := pgLogHead.FindStringSubmatchIndex(line)
	if m == nil {
		return append(tokens, editor.Token{End: len(line), Kind: kinds[min(state, 4)]}), state
	}
	level := slices.IndexFunc(pgLevels, func(l struct{ label, tag, noun string }) bool { return l.tag == line[m[4]:m[5]] })
	if m[3] > 0 {
		tokens = append(tokens, editor.Token{End: m[3], Kind: editor.TokenComment})
	}
	tag := kinds[level]
	if level == int(pgLevelInfo) {
		tag = editor.TokenKeyword
	}
	tokens = append(tokens, editor.Token{End: m[5], Kind: tag})
	if m[6] >= 0 {
		tokens = append(tokens, editor.Token{End: m[7], Kind: editor.TokenType})
	}
	return append(tokens, editor.Token{End: len(line), Kind: kinds[level]}), uint64(level)
}

// ---- Pods and containers

func pgContainerInfo(pods []podlogs.PodInfo, pod, container string) *podlogs.ContainerInfo {
	for _, p := range pods {
		if p.Name != pod {
			continue
		}
		for i := range p.ContainerStatuses {
			if p.ContainerStatuses[i].Name == container {
				return &p.ContainerStatuses[i]
			}
		}
	}
	return nil
}

// pgMixesPods says each line should name its source: several Pods shown, lines
// of another Pod, or lines with a label that says more than a Pod's name.
func pgMixesPods(pods []podlogs.PodInfo, lines []*pgLogLine) bool {
	if len(pods) > 1 {
		return true
	}
	only := ""
	if len(pods) == 1 {
		only = pods[0].Name
	}
	for _, l := range lines {
		if l.SourceLabel != "" {
			return true
		}
		if only == "" {
			only = l.Pod
		} else if l.Pod != "" && l.Pod != only {
			return true
		}
	}
	return false
}

// pgMixesContainers says each line should name its container. A Pod that is
// merely initializing does not count, so routine startup does not toggle it.
func pgMixesContainers(pods []podlogs.PodInfo, lines []*pgLogLine) bool {
	apps := map[string]bool{}
	for _, p := range pods {
		for _, s := range p.ContainerStatuses {
			if !s.Init && !s.Sidecar {
				apps[s.Name] = true
			}
		}
	}
	if len(apps) > 1 {
		return true
	}
	first := ""
	for i, l := range lines {
		if s := pgContainerInfo(pods, l.Pod, l.Container); s != nil && (s.Init || s.Sidecar) {
			return true
		}
		if i == 0 {
			first = l.Container
		} else if l.Container != first {
			return true
		}
	}
	return false
}

// pgLogContainerNames are the containers of the Pods in the order first seen,
// and those that are an init container wherever they are reported.
func pgLogContainerNames(pods []podlogs.PodInfo) (names []string, inits map[string]bool) {
	inits = map[string]bool{}
	other := map[string]bool{}
	for _, p := range pods {
		for _, n := range p.Containers {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		for _, s := range p.ContainerStatuses {
			if s.Init && !s.Sidecar {
				inits[s.Name] = true
			} else {
				other[s.Name] = true
			}
		}
	}
	for n := range other {
		delete(inits, n)
	}
	return names, inits
}

// pgBlockingInit is the init container a Pod waits on: the first regular one
// that has not completed, once it has run. Before that, a native sidecar ahead
// of it that has not started is what holds it back.
func pgBlockingInit(statuses []podlogs.ContainerInfo) *podlogs.ContainerInfo {
	var ahead []*podlogs.ContainerInfo
	var step *podlogs.ContainerInfo
	for i := range statuses {
		s := &statuses[i]
		if !s.Init {
			continue
		}
		if !s.Sidecar && (s.State != "terminated" || s.Reason != "Completed") {
			step = s
			break
		}
		ahead = append(ahead, s)
	}
	if step != nil && (step.State != "waiting" || step.Reason != "" && step.Reason != "PodInitializing") {
		return step
	}
	for _, s := range ahead {
		if s.Sidecar && !s.Started {
			return s
		}
	}
	return step
}

func pgBlockerText(s *podlogs.ContainerInfo) string {
	if s.Sidecar {
		return "sidecar " + s.Name + " hasn't finished starting"
	}
	state := "hasn't finished"
	switch {
	case s.State == "running":
		state = "is still running"
	case s.State == "terminated":
		state = "exited" + cond(s.Reason != "", " ("+s.Reason+")", "")
	case s.Reason != "" && s.Reason != "PodInitializing":
		state = "is in " + s.Reason
	}
	return "init container " + s.Name + " " + state
}

// pgInitNotice explains why app containers have no output: they wait for an
// init container. show is that container, when every stuck Pod waits on the
// same one and none has shown its lines.
func pgInitNotice(pods []podlogs.PodInfo, container string, seen map[string]bool, label func(string) string) (text, show string) {
	type stuck struct{ pod, message, blocker string }
	var all []stuck
	for _, p := range pods {
		var waiting []string
		for _, s := range p.ContainerStatuses {
			if !s.Init && s.State == "waiting" && s.Reason == "PodInitializing" && (container == "" || s.Name == container) && !seen[p.Name+"/"+s.Name] {
				waiting = append(waiting, s.Name)
			}
		}
		if b := pgBlockingInit(p.ContainerStatuses); len(waiting) > 0 && b != nil {
			all = append(all, stuck{p.Name, strings.Join(waiting, ", ") + cond(len(waiting) == 1, " hasn't", " haven't") + " started: " + pgBlockerText(b) + ".", b.Name})
		}
	}
	if len(all) == 0 {
		return "", ""
	}
	same, one, shown := true, true, false
	for _, s := range all {
		same = same && s.message == all[0].message
		one = one && s.blocker == all[0].blocker
		shown = shown || seen[s.pod+"/"+all[0].blocker]
	}
	switch {
	case len(pods) == 1:
		text = all[0].message
	case len(all) == 1:
		text = "Pod " + label(all[0].pod) + ": " + all[0].message
	case same:
		text = fmt.Sprintf("%d of %d Pods: %s", len(all), len(pods), all[0].message)
	default:
		text = fmt.Sprintf("%d of %d Pods have app containers waiting on init containers.", len(all), len(pods))
	}
	if container == "" && one && !shown {
		show = all[0].blocker
	}
	return text, show
}

// ---- Ranges

var pgLogRanges = []struct {
	label       string
	lines, secs int
}{
	{"50 lines", 50, 0}, {"100 lines", 100, 0}, {"500 lines", 500, 0}, {"1,000 lines", 1000, 0},
	{"Last 1 min", 0, 60}, {"Last 5 min", 0, 300}, {"Last 15 min", 0, 900}, {"Last 30 min", 0, 1800}, {"Last 1 hour", 0, 3600},
}

const pgLogRangeDefault = 1

// pgInterval is a stretch of time picked on a History chart.
type pgInterval struct{ since, until time.Time }

func (i pgInterval) set() bool { return !i.since.IsZero() && i.until.After(i.since) }

func (i pgInterval) label() string {
	a, b := i.since.Local(), i.until.Local()
	return a.Format("Jan 2, 2006 15:04:05") + " – " + b.Format("15:04:05")
}

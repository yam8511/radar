package nativeui

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// appHistoryItem is ApplicationHistoryItem: one row of the application's
// timeline.
type appHistoryItem struct {
	id          string
	category    string // deployment, change or problem
	title       string
	at          time.Time
	detail      string
	status      string
	revision    string
	initiatedBy string
	count       int
	resource    *appResourceRef
	delivery    *appHistoryAnchor
	source      *appSourceRef
	code        []appCodeChange
}

const appRunningCodeChanged = "RunningCodeChanged"

var (
	appRootRuntimeKinds = appSet("Deployment DaemonSet StatefulSet Rollout Job CronJob Workflow CronWorkflow")
	appRelatedKinds     = appSet(`Service Ingress Gateway HTTPRoute GRPCRoute TCPRoute UDPRoute TLSRoute ConfigMap Secret SealedSecret
		HorizontalPodAutoscaler ScaledObject ScaledJob PersistentVolumeClaim PodDisruptionBudget NetworkPolicy ServiceAccount ServiceMonitor PodMonitor`)
	appBatchLifecycle  = appSet("started created completed complete successcriteriamet")
	appConfigDataKinds = appSet("ConfigMap Secret SealedSecret")
	appEphemeralKinds  = appSet("Job Workflow")
	appConfigDataPath  = regexp.MustCompile(`^(?:spec\.)?(?:data|stringData|binaryData|encryptedData)(\W|$)`)
	appImageEditPath   = regexp.MustCompile(`^spec\.template\.spec\.(?:initC|c)ontainers\b.*\bimage$`)
	appProblemTitles   = map[string]string{
		"failedscheduling":   "Can't be scheduled",
		"failedmount":        "Volume can't be mounted",
		"failedattachvolume": "Volume can't be attached",
		"failedpull":         "Image pull failed",
		"errimagepull":       "Image pull failed",
		"imagepullbackoff":   "Image pull back-off",
		"unhealthy":          "Health check failed",
	}
)

const (
	appSourceBurstWindow = 2 * time.Minute
	appImageEditLookback = time.Hour
)

func appSet(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// appKindLabel is getKindLabel: the kind split into words, keeping an
// acronym's plural ("PVCs") and a version ("V1") whole.
func appKindLabel(kind string) string {
	rs := []rune(kind)
	var b strings.Builder
	for i, r := range rs {
		if i > 0 && unicode.IsUpper(r) {
			prev := rs[i-1]
			switch {
			case unicode.IsLower(prev) || unicode.IsDigit(prev):
				b.WriteByte(' ')
			case unicode.IsUpper(prev) && i+1 < len(rs) && unicode.IsLower(rs[i+1]):
				next := rs[i+1]
				pluralAcronym := next == 's' && (i+2 >= len(rs) || !unicode.IsLower(rs[i+2]))
				version := next == 'v' && i+2 < len(rs) && unicode.IsDigit(rs[i+2])
				if !pluralAcronym && !version {
					b.WriteByte(' ')
				}
			}
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func appParseTime(s string) time.Time {
	if s == "" || strings.HasPrefix(s, "0001-01-01T00:00:00") {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func appGroupOf(apiVersion string) string {
	if g, _, ok := strings.Cut(apiVersion, "/"); ok {
		return g
	}
	return ""
}

// appCoalesceAnchors keeps one record per change: Argo CD reports its latest
// sync both in its history and in its operation state.
func appCoalesceAnchors(records []appHistoryAnchor) []appHistoryAnchor {
	var order []string
	byKey := map[string]appHistoryAnchor{}
	for _, x := range records {
		k := x.Type + "\x00" + x.Title + "\x00" + x.Timestamp + "\x00" + x.Revision
		ex, ok := byKey[k]
		if !ok {
			order = append(order, k)
			byKey[k] = x
			continue
		}
		ex.Status = cmp.Or(x.Status, ex.Status)
		ex.Source = cmp.Or(ex.Source, x.Source)
		ex.Message = cmp.Or(x.Message, ex.Message)
		ex.InitiatedBy = cmp.Or(x.InitiatedBy, ex.InitiatedBy)
		ex.StartedAt = cmp.Or(ex.StartedAt, x.StartedAt)
		byKey[k] = ex
	}
	out := make([]appHistoryAnchor, 0, len(order))
	for _, k := range order {
		out = append(out, byKey[k])
	}
	return out
}

// appDeliveryRecords is applicationDeliveryRecords: the identified releases
// and syncs of the delivery source, newest first.
func appDeliveryRecords(h *appHistory) []appHistoryAnchor {
	if h == nil || h.SourceRef == nil {
		return nil
	}
	var keep []appHistoryAnchor
	for _, x := range h.Anchors {
		if x.Type == h.SourceRef.Type && x.Revision != "" && !appParseTime(x.Timestamp).IsZero() {
			keep = append(keep, x)
		}
	}
	out := appCoalesceAnchors(keep)
	slices.SortStableFunc(out, func(x, y appHistoryAnchor) int {
		return appParseTime(y.Timestamp).Compare(appParseTime(x.Timestamp))
	})
	return out
}

func appEventTitle(e *TimelineEvent, problem bool) string {
	kind := appKindLabel(e.Kind)
	if problem {
		reason := strings.ToLower(e.Reason)
		if reason == "podscheduled" && strings.Contains(e.Message, "nodes are available") {
			return "Can't be scheduled"
		}
		if reason == "failedcreate" {
			switch {
			case e.Kind == "CronJob" || e.Kind == "CronWorkflow":
				return "Scheduled run could not be created"
			case appRootRuntimeKinds[e.Kind]:
				return "Pod could not be created"
			}
			return kind + " could not create a resource"
		}
		if appEphemeralKinds[e.Kind] {
			switch reason {
			case "backofflimitexceeded":
				return kind + " failed after repeated retries"
			case "deadlineexceeded":
				return kind + " exceeded its deadline"
			case "failed":
				return kind + " failed"
			}
		}
		if t, ok := appProblemTitles[reason]; ok {
			return t
		}
		return cmp.Or(e.Reason, kind+" needs attention")
	}
	switch {
	case e.EventType == "add":
		return kind + " created"
	case e.EventType == "delete":
		return kind + " deleted"
	case e.Reason == appRunningCodeChanged:
		for _, ch := range appCodeChangesOf(e) {
			if ch.rolledBack {
				return "Running code rolled back"
			}
		}
		return "Running code changed"
	case e.Reason != "" && e.Reason != "Update" && e.Reason != "Updated":
		return e.Reason
	}
	return kind + " updated"
}

func appEventDetail(e *TimelineEvent) string {
	msg := strings.TrimSpace(e.Message)
	sum := ""
	if e.Diff != nil {
		sum = strings.TrimSpace(e.Diff.Summary)
	}
	if msg != "" && sum != "" && msg != sum {
		return msg + " · " + sum
	}
	return cmp.Or(msg, sum)
}

func appHasDesiredStateChange(e *TimelineEvent) bool {
	if e.Diff == nil {
		return false
	}
	for _, f := range e.Diff.Fields {
		switch {
		case f.Path == "spec" || strings.HasPrefix(f.Path, "spec."):
			return true
		case e.Reason == appRunningCodeChanged && strings.HasPrefix(f.Path, "running."):
			return true
		case !appConfigDataKinds[e.Kind]:
		case f.Path == "immutable" || (e.Kind == "Secret" && f.Path == "type") || appConfigDataPath.MatchString(f.Path):
			return true
		}
	}
	return false
}

func appHasConfigDataChange(e *TimelineEvent) bool {
	if !appConfigDataKinds[e.Kind] || e.Diff == nil {
		return false
	}
	for _, f := range e.Diff.Fields {
		if f.Path == "immutable" || appConfigDataPath.MatchString(f.Path) {
			return true
		}
	}
	return false
}

func appHistoryEventItem(e *TimelineEvent) (appHistoryItem, bool) {
	if e.Timestamp.IsZero() || e.Timestamp.Year() <= 1 {
		return appHistoryItem{}, false
	}
	unhealthy := e.HealthState == "degraded" || e.HealthState == "unhealthy"
	leaf := e.Kind == "Pod" || e.Kind == "ReplicaSet"
	reason := strings.ToLower(e.Reason)
	normalBatch := appEphemeralKinds[e.Kind] && e.EventType != "Warning" && reason != "" && appBatchLifecycle[reason]
	problem := !normalBatch && (e.problematic() || (unhealthy && (!leaf || strings.TrimSpace(e.Message) != "")))
	if !problem && e.Source == "k8s_event" {
		return appHistoryItem{}, false
	}
	if leaf {
		if !problem {
			return appHistoryItem{}, false
		}
	} else if !problem && !appRootRuntimeKinds[e.Kind] && !appRelatedKinds[e.Kind] {
		return appHistoryItem{}, false
	}
	if !problem && e.EventType == "update" && !appHasDesiredStateChange(e) {
		return appHistoryItem{}, false
	}
	if !problem && (e.EventType == "add" || e.EventType == "delete") && appEphemeralKinds[e.Kind] && e.Owner != nil {
		return appHistoryItem{}, false
	}
	res := &appResourceRef{Kind: e.Kind, Namespace: e.Namespace, Name: e.Name, Group: appGroupOf(e.APIVersion)}
	if problem && e.Owner != nil {
		res = &appResourceRef{Kind: e.Owner.Kind, Namespace: e.Namespace, Name: e.Owner.Name}
	}
	it := appHistoryItem{
		id:       "event:" + e.ID,
		category: cond(problem, "problem", "change"),
		title:    appEventTitle(e, problem),
		at:       e.Timestamp,
		count:    int(e.Count),
		resource: res,
	}
	if !problem {
		it.code = appCodeChangesOf(e)
	}
	if len(it.code) == 0 {
		it.detail = appEventDetail(e)
	}
	return it, true
}

func appSourceMatchesEvent(s *appSourceRef, e *TimelineEvent) bool {
	return s != nil && strings.EqualFold(s.Kind, e.Kind) && s.Namespace == e.Namespace && s.Name == e.Name
}

// appHistoryItems is buildApplicationHistoryItems: the deliveries the source
// recorded, then the application's own changes and problems, newest first.
func appHistoryItems(h *appHistory, events []*TimelineEvent) []appHistoryItem {
	var anchors []appHistoryItem
	var src *appSourceRef
	var raw []appHistoryAnchor
	if h != nil {
		src = h.SourceRef
		for _, x := range h.Anchors {
			if !appParseTime(x.Timestamp).IsZero() {
				raw = append(raw, x)
			}
		}
	}
	for i, x := range appCoalesceAnchors(raw) {
		it := appHistoryItem{
			id:          fmt.Sprintf("source:%s:%s:%s", x.Type, x.Timestamp, cmp.Or(x.Revision, fmt.Sprint(i))),
			category:    cond(x.Type == "condition", "change", "deployment"),
			title:       x.Title,
			at:          appParseTime(x.Timestamp),
			detail:      cmp.Or(x.Source, x.Message),
			status:      x.Status,
			revision:    x.Revision,
			initiatedBy: x.InitiatedBy,
			source:      src,
		}
		if src != nil && x.Type == src.Type && x.Revision != "" {
			d := x
			it.delivery = &d
		}
		anchors = append(anchors, it)
	}
	var runtime []appHistoryItem
	var warnOrder []string
	warnings := map[string]*appHistoryItem{}
	for _, e := range events {
		it, ok := appHistoryEventItem(e)
		if !ok {
			continue
		}
		if it.category != "problem" {
			if appSourceMatchesEvent(src, e) {
				continue
			}
			if !appHasConfigDataChange(e) && e.Reason != appRunningCodeChanged && slices.ContainsFunc(anchors, func(x appHistoryItem) bool {
				d := it.at.Sub(x.at)
				return d <= appSourceBurstWindow && d >= -appSourceBurstWindow
			}) {
				continue
			}
			runtime = append(runtime, it)
			continue
		}
		k := it.title + "\x00" + it.resource.Kind + "\x00" + it.resource.Namespace + "\x00" + it.resource.Name + "\x00" + it.detail
		if ex := warnings[k]; ex != nil {
			ex.count = max(max(ex.count, 1), max(it.count, 1))
			if it.at.After(ex.at) {
				ex.at, ex.id = it.at, it.id
			}
			continue
		}
		cp := it
		warnings[k] = &cp
		warnOrder = append(warnOrder, k)
	}
	appLinkImageEdits(runtime, events)
	out := append(anchors, runtime...)
	for _, k := range warnOrder {
		out = append(out, *warnings[k])
	}
	slices.SortStableFunc(out, func(x, y appHistoryItem) int {
		return cmp.Or(y.at.Compare(x.at), strings.Compare(x.id, y.id))
	})
	return out
}

// appLinkImageEdits names, on a running-code row, the image edit it followed:
// the edit and the Pods starting to run the new image are two rows because a
// stuck rollout has the edit and no running change.
func appLinkImageEdits(items []appHistoryItem, events []*TimelineEvent) {
	shown := map[string]bool{}
	for _, it := range items {
		shown[it.id] = true
	}
	type edit struct {
		key string
		at  time.Time
	}
	var edits []edit
	code := map[string]*TimelineEvent{}
	for _, e := range events {
		if e.Reason == appRunningCodeChanged {
			code["event:"+e.ID] = e
			continue
		}
		if !shown["event:"+e.ID] || e.EventType != "update" || e.Diff == nil {
			continue
		}
		for _, f := range e.Diff.Fields {
			if appImageEditPath.MatchString(f.Path) {
				edits = append(edits, edit{e.Kind + "/" + e.Namespace + "/" + e.Name, e.Timestamp})
				break
			}
		}
	}
	if len(edits) == 0 {
		return
	}
	for i := range items {
		it := &items[i]
		e := code[it.id]
		if e == nil || slices.ContainsFunc(it.code, func(c appCodeChange) bool { return c.approximate }) {
			continue
		}
		key := e.Kind + "/" + e.Namespace + "/" + e.Name
		var best *edit
		for j := range edits {
			x := &edits[j]
			if x.key == key && !x.at.After(it.at) && it.at.Sub(x.at) <= appImageEditLookback && (best == nil || x.at.After(best.at)) {
				best = x
			}
		}
		if best == nil {
			continue
		}
		when := best.at.Local().Format("15:04")
		if it.detail != "" {
			it.detail += " · after the image edit at " + when
		} else {
			it.detail = "After the image edit at " + when
		}
	}
}

// appCodeSide is AppCodeSide: what one side of a code change ran.
type appCodeSide struct {
	digest, image, repository, revision, unknown string
	unverified, suspect                          string
}

// appCodeChange is one container's running-code change.
type appCodeChange struct {
	container   string
	from        []appCodeSide
	omitted     int
	to          appCodeSide
	rolledBack  bool
	approximate bool
}

func appStr(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func appSub(m map[string]any, key string) map[string]any {
	s, _ := m[key].(map[string]any)
	return s
}

func appInt(m map[string]any, key string) int {
	f, _ := m[key].(float64)
	return int(f)
}

func appCodeSides(v any) []map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return []map[string]any{x}
	case []any:
		var out []map[string]any
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func appToSide(raw map[string]any) appCodeSide {
	s := appCodeSide{digest: appStr(raw, "digest"), image: appStr(raw, "image"), unknown: appStr(raw, "unknown")}
	rev, repo := appSub(raw, "revision"), appSub(raw, "repository")
	if v := appStr(rev, "value"); v != "" && appStr(rev, "suspect") == "" {
		s.revision = strings.ToLower(v)
	}
	if v := appStr(repo, "value"); v != "" && appStr(repo, "suspect") == "" {
		s.repository = v
	}
	if s.revision == "" {
		if v, sus := appStr(rev, "value"), appStr(rev, "suspect"); v != "" && sus != "" {
			s.unverified, s.suspect = strings.ToLower(v), sus
		} else if v := appStr(appSub(raw, "revisionCandidate"), "value"); v != "" {
			s.unverified, s.suspect = strings.ToLower(v), "tag_only"
		}
	}
	return s
}

// appCodeChangesOf is codeChangesOfEvent: one change per running.<container>
// field of a RunningCodeChanged row.
func appCodeChangesOf(e *TimelineEvent) []appCodeChange {
	if e.Reason != appRunningCodeChanged || e.Diff == nil {
		return nil
	}
	var out []appCodeChange
	for _, f := range e.Diff.Fields {
		if !strings.HasPrefix(f.Path, "running.") {
			continue
		}
		to := appCodeSides(f.NewValue)
		if len(to) == 0 {
			continue
		}
		ch := appCodeChange{
			container:   strings.TrimPrefix(f.Path, "running."),
			to:          appToSide(to[0]),
			omitted:     max(0, appInt(to[0], "omittedOld")),
			rolledBack:  appStr(to[0], "transition") == "rolled_back",
			approximate: to[0]["approximateTime"] == true,
		}
		for _, s := range appCodeSides(f.OldValue) {
			ch.from = append(ch.from, appToSide(s))
			ch.omitted = max(ch.omitted, appInt(s, "omittedOld"))
		}
		out = append(out, ch)
	}
	return out
}

func appShortDigest(s appCodeSide) string {
	d := s.digest
	if i := strings.LastIndex(d, "@"); i >= 0 {
		d = d[i+1:]
	}
	d = strings.TrimPrefix(d, "sha256:")
	return d[:min(12, len(d))]
}

func appImageTag(image string) string {
	ref, _, _ := strings.Cut(image, "@")
	colon := strings.LastIndex(ref, ":")
	if colon > strings.LastIndex(ref, "/") {
		return ref[colon+1:]
	}
	return ""
}

// appCodeSideText is codeSideText: the words a side shows, whether they name
// a verified commit, and its tooltip.
func appCodeSideText(s appCodeSide) (text string, verified bool, tip string) {
	if s.revision != "" {
		return shortSHA(s.revision), true, s.revision
	}
	if s.unverified != "" {
		short := shortSHA(s.unverified)
		if s.suspect == "tag_only" {
			return "tag " + short, false, "Image tag " + s.unverified + ", not a verified commit"
		}
		return short + "?", false, s.unverified + ", not verified"
	}
	if tag := appImageTag(s.image); tag != "" {
		return tag, false, s.image
	}
	if d := appShortDigest(s); d != "" {
		return d, false, s.digest
	}
	if s.image != "" {
		parts := strings.Split(s.image, "/")
		return parts[len(parts)-1], false, s.image
	}
	return "image", false, ""
}

// appCodeChangeSpoken is the badge's accessible sentence.
func appCodeChangeSpoken(ch appCodeChange) string {
	to, _, _ := appCodeSideText(ch.to)
	more := max(0, len(ch.from)-1) + ch.omitted
	tail := cond(more > 0, fmt.Sprintf(" and %d more", more), "")
	if len(ch.from) == 0 {
		return cond(ch.rolledBack, "Code rolled back to "+to, "Code started at "+to)
	}
	from, _, _ := appCodeSideText(ch.from[0])
	return cond(ch.rolledBack, "Code rolled back from ", "Code changed from ") + from + tail + " to " + to
}

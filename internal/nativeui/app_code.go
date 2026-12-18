package nativeui

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The rules of packages/k8s-ui/src/utils/app-code.ts: which code each
// environment of an application runs, and whether two environments run the
// same code. "Same" is said only when the evidence proves it: running images
// with a digest and a verified revision, template containers only, workloads
// paired one to one, commits compared as full SHAs or as a prefix of at least
// 7 characters within one repository.

// appSrcFact is one piece of an image's source evidence.
type appSrcFact struct {
	Value   string `json:"value"`
	From    string `json:"from"`
	Suspect string `json:"suspect"`
}

// appSrcImage is one running image of GET /workloads/…/source.
type appSrcImage struct {
	Container       string `json:"container"`
	Kind            string `json:"kind"`
	Image           string `json:"image"`
	Digest          string `json:"digest"`
	Platform        string `json:"platform"`
	PlatformAssumed bool   `json:"platformAssumed"`
	RunningSince    string `json:"runningSince"`
	Source          struct {
		Repository        *appSrcFact `json:"repository"`
		Revision          *appSrcFact `json:"revision"`
		RevisionCandidate *appSrcFact `json:"revisionCandidate"`
	} `json:"source"`
	Provenance string `json:"provenance"`
	Unknown    *struct {
		Reason string `json:"reason"`
	} `json:"unknown"`
}

// appSrcDeployment is the GitOps manager that deploys the workload.
type appSrcDeployment struct {
	Tool    string `json:"tool"`
	Sources []struct {
		Revision string `json:"revision"`
	} `json:"sources"`
	SyncedAt string `json:"syncedAt"`
}

type appSrcResponse struct {
	Images             []appSrcImage     `json:"images"`
	Deployment         *appSrcDeployment `json:"deployment"`
	TemplateContainers []string          `json:"templateContainers"`
}

type appCodeRef struct{ kind, group, namespace, name string }

func (r appCodeRef) key() string {
	return strings.ToLower(r.group) + "/" + strings.ToLower(r.kind) + "/" + r.namespace + "/" + r.name
}

// appCodeRead is one workload's source read: "loading", "unreadable" or
// "ready".
type appCodeRead struct {
	ref    appCodeRef
	status string
	denied bool
	source *appSrcResponse
	stale  bool
}

type appCommit struct {
	repository, revision string
	since                string // the latest runningSince of its images; empty when any doesn't say
}

type appCodeContainer struct {
	container           string
	commits             []appCommit
	unresolved, pending bool
}

type appCodeDigests struct {
	container string
	digests   []string
}

type appCodeReason struct {
	container, reason string
	images            []string
}

type appCodeWorkload struct {
	ref               appCodeRef
	status            string // known, unknown, unreadable, loading
	containers        []appCodeContainer
	unknownContainers []appCodeDigests
	quietContainers   []appCodeDigests
	unknownReasons    []appCodeReason
	deployment        *appSrcDeployment
	stale             bool
}

type appCodeEnv struct {
	appKey, env   string
	status        string // known, partial, unknown, unreadable, loading
	denied        bool
	workloads     []appCodeWorkload
	commits       []appCommit
	deployment    *appSrcDeployment
	rolloutNote   string
	complete      bool
	stale         bool
	health        string
	ready         int
	desired       int
	workloadCount int // -1 when not given
}

type appCodeEnvInput struct {
	appKey, env   string
	reads         []appCodeRead
	complete      bool
	rolloutNote   string
	stale         bool
	health        string
	ready         int
	desired       int
	workloadCount int
}

type appWorkloadCmp struct {
	name          string
	viewed, other *appCodeWorkload
	verdict       string // same, differs, unknown
	compareURL    string
}

type appEnvCmp struct {
	env        *appCodeEnv
	verdict    string
	workloads  []appWorkloadCmp
	compareURL string
}

var appUnknownReasonLabels = map[string]string{
	"registry_auth_required": "needs registry access",
	"registry_blocked":       "registry address blocked",
	"rate_limited":           "registry rate-limited",
	"registry_unavailable":   "registry couldn't be reached",
	"provenance_unreadable":  "build info couldn't be read",
	"budget_exhausted":       "registry read timed out",
	"image_not_found":        "image not found in the registry",
	"no_source_metadata":     "image doesn't record its commit",
	"no_commit_recorded":     "image names a repository but no commit",
	"image_identity_unknown": "image not pulled yet",
	"platform_unknown":       "platform unknown",
	"may_be_inherited":       "commit label may come from the base image",
	"unpaired":               "repository and commit come from different sources",
	"dirty_checkout":         "built from a modified checkout",
	"no_build_timestamp":     "image has no build timestamp to verify its commit label",
	"tag_only":               "only a tag, unverified",
	"not_resolved":           "commit wasn't read when the change was recorded",
}

func appUnknownReasonLabel(reason string) string {
	if s, ok := appUnknownReasonLabels[reason]; ok {
		return s
	}
	return "couldn't be read"
}

func appUnknownReasonOf(row appSrcImage) string {
	switch {
	case row.Digest == "":
		return "image_identity_unknown"
	case row.Source.Revision != nil && row.Source.Revision.Suspect != "":
		return row.Source.Revision.Suspect
	case row.Unknown != nil && row.Unknown.Reason != "" && row.Unknown.Reason != "no_source_metadata":
		return row.Unknown.Reason
	case row.Source.RevisionCandidate != nil:
		return "tag_only"
	case row.Provenance == "unreadable":
		return "provenance_unreadable"
	case row.Unknown != nil && row.Unknown.Reason != "":
		return row.Unknown.Reason
	}
	return "no_commit_recorded"
}

func appWorkloadFullyKnown(w appCodeWorkload) bool {
	if w.status != "known" || len(w.unknownContainers) > 0 {
		return false
	}
	return !slices.ContainsFunc(w.containers, func(c appCodeContainer) bool { return c.unresolved || c.pending })
}

var (
	appFullSHA  = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	appShortSHA = regexp.MustCompile(`^(?:[0-9a-f]{7,40}|[0-9a-f]{64})$`)
	appCommitRe = regexp.MustCompile(`(?i)^(?:[0-9a-f]{7,40}|[0-9a-f]{64})$`)
	appSchemeRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
)

func appCounted(row appSrcImage, template map[string]bool) bool {
	if row.Kind == "init" || row.Kind == "ephemeral" {
		return false
	}
	return template == nil || template[row.Container]
}

func appRunningRow(row appSrcImage, template map[string]bool) (appCommit, bool) {
	if !appCounted(row, template) || row.Digest == "" {
		return appCommit{}, false
	}
	rev := row.Source.Revision
	if rev == nil || rev.Suspect != "" || rev.Value == "" {
		return appCommit{}, false
	}
	out := appCommit{revision: strings.ToLower(strings.TrimSpace(rev.Value)), since: row.RunningSince}
	if repo := row.Source.Repository; repo != nil && repo.Suspect == "" {
		out.repository = repo.Value
	}
	return out, true
}

// appLaterSince is laterSince: the later of two times, and none when either
// is missing or unreadable.
func appLaterSince(a, b string) string {
	if a == "" || b == "" {
		return ""
	}
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	if errA == nil && errB == nil && !ta.Before(tb) {
		return a
	}
	return b
}

func appTrimTrailingSlashes(s string) string { return strings.TrimRight(s, "/") }

func appStripDotGit(s string) string {
	if strings.HasSuffix(strings.ToLower(s), ".git") {
		return s[:len(s)-4]
	}
	return s
}

func appParseHTTPRepo(repo string) *url.URL {
	s := strings.TrimSpace(repo)
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil
	}
	return u
}

type appForge struct{ provider, host, owner, repo string }

func appParseForge(repo string) *appForge {
	u := appParseHTTPRepo(repo)
	if u == nil || u.Port() != "" {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if host != "github.com" && host != "gitlab.com" && host != "bitbucket.org" {
		return nil
	}
	parts := strings.Split(appTrimTrailingSlashes(strings.TrimLeft(u.EscapedPath(), "/")), "/")
	for _, s := range parts {
		if s == "" || s == "." || s == ".." {
			return nil
		}
	}
	last := appStripDotGit(parts[len(parts)-1])
	if last == "" || last == "." || last == ".." {
		return nil
	}
	if host == "github.com" || host == "bitbucket.org" {
		if len(parts) != 2 {
			return nil
		}
		return &appForge{cond(host == "github.com", "github", "bitbucket"), host, parts[0], last}
	}
	if len(parts) < 2 || slices.Contains(parts, "-") {
		return nil
	}
	return &appForge{"gitlab", host, strings.Join(parts[:len(parts)-1], "/"), last}
}

func appForgeRepoURL(repo string) string {
	f := appParseForge(repo)
	if f == nil {
		return ""
	}
	return "https://" + f.host + "/" + f.owner + "/" + f.repo
}

// appCommitURL is buildCommitBrowseUrl: GitHub, GitLab and Bitbucket only.
func appCommitURL(repo, revision string) string {
	f := appParseForge(repo)
	sha := strings.ToLower(strings.TrimSpace(revision))
	if f == nil || !appCommitRe.MatchString(sha) {
		return ""
	}
	base := "https://" + f.host + "/" + f.owner + "/" + f.repo
	switch f.provider {
	case "github":
		return base + "/commit/" + sha
	case "gitlab":
		return base + "/-/commit/" + sha
	}
	return base + "/commits/" + sha
}

// appRepoDisplayName is formatRepoDisplayName.
func appRepoDisplayName(repo string) string {
	if repo == "" {
		return ""
	}
	if f := appParseForge(repo); f != nil {
		return f.owner + "/" + f.repo
	}
	u := appParseHTTPRepo(repo)
	if u == nil {
		return strings.TrimSpace(repo)
	}
	path := appStripDotGit(appTrimTrailingSlashes(strings.TrimLeft(u.EscapedPath(), "/")))
	host := u.Hostname()
	if u.Port() != "" {
		host += ":" + u.Port()
	}
	if path == "" {
		return host
	}
	return host + "/" + path
}

// appShortCommit is shortCommitSha.
func appShortCommit(revision string) string {
	s := strings.TrimSpace(revision)
	if appCommitRe.MatchString(s) {
		return s[:7]
	}
	return s
}

// appRepoIdentity is a repository's identity for equality: the forge URL
// when known.
func appRepoIdentity(repo string) string {
	if repo == "" {
		return ""
	}
	if f := appForgeRepoURL(repo); f != "" {
		return strings.ToLower(f)
	}
	s := appSchemeRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(repo)), "")
	return strings.TrimSuffix(appTrimTrailingSlashes(s), ".git")
}

// appCompareCommits says "same" or "differs" only when the evidence proves it.
func appCompareCommits(a, b appCommit) string {
	ra, rb := a.revision, b.revision
	if appFullSHA.MatchString(ra) && appFullSHA.MatchString(rb) {
		return cond(ra == rb, "same", "differs")
	}
	repo := appRepoIdentity(a.repository)
	sameRepo := repo != "" && repo == appRepoIdentity(b.repository)
	if !appShortSHA.MatchString(ra) || !appShortSHA.MatchString(rb) {
		return cond(ra == rb && sameRepo, "same", "unknown")
	}
	if !strings.HasPrefix(ra, rb) && !strings.HasPrefix(rb, ra) {
		return "differs"
	}
	return cond(sameRepo, "same", "unknown")
}

func appSameCommit(a, b appCommit) bool { return appCompareCommits(a, b) == "same" }

func appAddDistinct(list []appCommit, c appCommit) []appCommit {
	i := slices.IndexFunc(list, func(x appCommit) bool {
		return appSameCommit(x, c) || (x.revision == c.revision && appRepoIdentity(x.repository) == appRepoIdentity(c.repository))
	})
	if i < 0 {
		return append(list, c)
	}
	prev := list[i]
	merged := prev
	if len(c.revision) > len(prev.revision) {
		merged = c
		if merged.repository == "" {
			merged.repository = prev.repository
		}
	}
	merged.since = appLaterSince(prev.since, c.since)
	list[i] = merged
	return list
}

func appSummarizeWorkload(read appCodeRead) appCodeWorkload {
	if read.status != "ready" || read.source == nil {
		return appCodeWorkload{ref: read.ref, status: cond(read.status == "ready", "unreadable", read.status)}
	}
	src := read.source
	var template map[string]bool
	if len(src.TemplateContainers) > 0 {
		template = map[string]bool{}
		for _, c := range src.TemplateContainers {
			template[c] = true
		}
	}
	byContainer := map[string][]appCommit{}
	var order []string
	digests := map[string]map[string]bool{}
	var digestOrder []string
	unresolved, pending, otherUnknown := map[string]bool{}, map[string]bool{}, map[string]bool{}
	reasons := map[string]string{}
	reasonImages := map[string]map[string]bool{}
	for _, row := range src.Images {
		if !appCounted(row, template) {
			continue
		}
		ds, ok := digests[row.Container]
		if !ok {
			ds = map[string]bool{}
			digests[row.Container] = ds
			digestOrder = append(digestOrder, row.Container)
		}
		// A multi-arch index digest names a different image per platform.
		if row.Digest != "" && row.Platform != "" && !row.PlatformAssumed {
			ds[row.Digest+"@"+row.Platform] = true
		}
		commit, ok := appRunningRow(row, template)
		if !ok {
			reason := appUnknownReasonOf(row)
			if reason != "no_source_metadata" {
				otherUnknown[row.Container] = true
			}
			if prev, ok := reasons[row.Container]; !ok || (prev == "no_source_metadata" && reason != "no_source_metadata") {
				reasons[row.Container] = reason
			}
			if reason == "registry_auth_required" {
				if reasonImages[row.Container] == nil {
					reasonImages[row.Container] = map[string]bool{}
				}
				reasonImages[row.Container][row.Image] = true
			}
			if row.Digest == "" {
				pending[row.Container] = true
			} else {
				unresolved[row.Container] = true
				if row.Platform == "" || row.PlatformAssumed {
					pending[row.Container] = true
				}
			}
			continue
		}
		if _, ok := byContainer[row.Container]; !ok {
			order = append(order, row.Container)
		}
		byContainer[row.Container] = appAddDistinct(byContainer[row.Container], commit)
	}
	var containers []appCodeContainer
	for _, name := range order {
		containers = append(containers, appCodeContainer{container: name, commits: byContainer[name], unresolved: unresolved[name], pending: pending[name]})
	}
	slices.SortFunc(containers, func(a, b appCodeContainer) int { return strings.Compare(a.container, b.container) })
	quiet := func(c string) bool {
		_, has := byContainer[c]
		return len(byContainer) > 0 && !has && !otherUnknown[c] && reasons[c] == "no_source_metadata"
	}
	sortedDigests := func(c string) []string {
		if pending[c] {
			return []string{}
		}
		out := []string{}
		for d := range digests[c] {
			out = append(out, d)
		}
		slices.Sort(out)
		return out
	}
	var unknown, quietC []appCodeDigests
	for _, c := range digestOrder {
		if _, has := byContainer[c]; has {
			continue
		}
		if quiet(c) {
			quietC = append(quietC, appCodeDigests{c, sortedDigests(c)})
		} else {
			unknown = append(unknown, appCodeDigests{c, sortedDigests(c)})
		}
	}
	byName := func(a, b appCodeDigests) int { return strings.Compare(a.container, b.container) }
	slices.SortFunc(unknown, byName)
	slices.SortFunc(quietC, byName)
	var rs []appCodeReason
	for c, reason := range reasons {
		if quiet(c) {
			continue
		}
		r := appCodeReason{container: c, reason: reason}
		if reason == "registry_auth_required" && reasonImages[c] != nil {
			for img := range reasonImages[c] {
				r.images = append(r.images, img)
			}
			slices.Sort(r.images)
		}
		rs = append(rs, r)
	}
	slices.SortFunc(rs, func(a, b appCodeReason) int { return strings.Compare(a.container, b.container) })
	return appCodeWorkload{ref: read.ref, status: cond(len(containers) > 0, "known", "unknown"), containers: containers,
		unknownContainers: unknown, quietContainers: quietC, unknownReasons: rs, deployment: src.Deployment, stale: read.stale}
}

func appSummarizeEnv(in appCodeEnvInput) appCodeEnv {
	ws := make([]appCodeWorkload, len(in.reads))
	for i, r := range in.reads {
		ws[i] = appSummarizeWorkload(r)
	}
	stale := in.stale || slices.ContainsFunc(ws, func(w appCodeWorkload) bool { return w.stale })
	var commits []appCommit
	for _, w := range ws {
		for _, c := range w.containers {
			for _, x := range c.commits {
				commits = appAddDistinct(commits, x)
			}
		}
	}
	status := "known"
	switch {
	case slices.ContainsFunc(ws, func(w appCodeWorkload) bool { return w.status == "loading" }):
		status = "loading"
	case len(ws) > 0 && !slices.ContainsFunc(ws, func(w appCodeWorkload) bool { return w.status != "unreadable" }):
		status = "unreadable"
	case len(commits) == 0:
		status = "unknown"
	case !in.complete || stale || slices.ContainsFunc(ws, func(w appCodeWorkload) bool { return !appWorkloadFullyKnown(w) }):
		status = "partial"
	}
	env := appCodeEnv{appKey: in.appKey, env: in.env, status: status, workloads: ws, commits: commits, rolloutNote: in.rolloutNote,
		complete: in.complete && !stale, stale: stale, health: in.health, ready: in.ready, desired: in.desired, workloadCount: in.workloadCount}
	for _, w := range ws {
		if w.deployment != nil {
			env.deployment = w.deployment
			break
		}
	}
	env.denied = status == "unreadable" && !slices.ContainsFunc(in.reads, func(r appCodeRead) bool { return r.status == "unreadable" && !r.denied })
	return env
}

// appNameEnvTokens is NAME_ENV_TOKENS: broader than what the server
// discovers, since a miss only leaves a workload unpaired.
var appNameEnvTokens = map[string]bool{"dev": true, "development": true, "staging": true, "stage": true, "stg": true, "prod": true,
	"production": true, "prd": true, "qa": true, "uat": true, "preprod": true, "preview": true, "canary": true}

// appStripEnvAffix is stripEnvAffix: "billing-staging" → "billing",
// "qa-koala-backend" → "koala-backend".
func appStripEnvAffix(name string, extra map[string]bool) string {
	isEnv := func(t string) bool { return appNameEnvTokens[t] || extra[t] }
	if i := strings.LastIndex(name, "-"); i > 0 && isEnv(strings.ToLower(name[i+1:])) {
		return name[:i]
	}
	if j := strings.Index(name, "-"); j > 0 && isEnv(strings.ToLower(name[:j])) {
		return name[j+1:]
	}
	return name
}

func appSameKind(a, b appCodeRef) bool { return a.kind == b.kind && a.group == b.group }

// appPairWorkloads pairs one to one: exact kind and name first, then the
// env-affix-stripped stem.
func appPairWorkloads(viewed, other []appCodeWorkload, tokens map[string]bool) [][2]*appCodeWorkload {
	var pairs [][2]*appCodeWorkload
	used := map[int]bool{}
	var pending []int
	for i := range viewed {
		v := &viewed[i]
		var exact []int
		for j := range other {
			if !used[j] && appSameKind(other[j].ref, v.ref) && other[j].ref.name == v.ref.name {
				exact = append(exact, j)
			}
		}
		twins := 0
		for _, x := range viewed {
			if appSameKind(x.ref, v.ref) && x.ref.name == v.ref.name {
				twins++
			}
		}
		if len(exact) == 1 && twins == 1 {
			used[exact[0]] = true
			pairs = append(pairs, [2]*appCodeWorkload{v, &other[exact[0]]})
		} else {
			pending = append(pending, i)
		}
	}
	for _, i := range pending {
		v := &viewed[i]
		stem := appStripEnvAffix(v.ref.name, tokens)
		var cands []int
		for j := range other {
			if !used[j] && appSameKind(other[j].ref, v.ref) && appStripEnvAffix(other[j].ref.name, tokens) == stem {
				cands = append(cands, j)
			}
		}
		rivals := 0
		for _, k := range pending {
			if k != i && appSameKind(viewed[k].ref, v.ref) && appStripEnvAffix(viewed[k].ref.name, tokens) == stem {
				rivals++
			}
		}
		if len(cands) == 1 && rivals == 0 {
			used[cands[0]] = true
			pairs = append(pairs, [2]*appCodeWorkload{v, &other[cands[0]]})
		} else {
			pairs = append(pairs, [2]*appCodeWorkload{v, nil})
		}
	}
	for j := range other {
		if !used[j] {
			pairs = append(pairs, [2]*appCodeWorkload{nil, &other[j]})
		}
	}
	return pairs
}

func appCompareContainerSets(a, b appCodeContainer) string {
	matchAll := func(xs, ys []appCommit) bool {
		for _, x := range xs {
			if !slices.ContainsFunc(ys, func(y appCommit) bool { return appSameCommit(x, y) }) {
				return false
			}
		}
		return true
	}
	if matchAll(a.commits, b.commits) && matchAll(b.commits, a.commits) {
		return cond(a.unresolved || b.unresolved || a.pending || b.pending, "unknown", "same")
	}
	if a.unresolved || b.unresolved {
		return "unknown"
	}
	anyUnknown := false
	for _, x := range a.commits {
		for _, y := range b.commits {
			if appCompareCommits(x, y) == "unknown" {
				anyUnknown = true
			}
		}
	}
	if len(a.commits) == 1 && len(b.commits) == 1 {
		return appCompareCommits(a.commits[0], b.commits[0])
	}
	return cond(anyUnknown, "unknown", "differs")
}

// appCommitCompareURL compares two commits' trees directly, so a rollback to
// an older commit still shows what changed.
func appCommitCompareURL(repo, from, to string) string {
	if !appFullSHA.MatchString(from) || !appFullSHA.MatchString(to) || len(from) != len(to) || from == to {
		return ""
	}
	u := appCommitURL(repo, to)
	switch {
	case strings.HasPrefix(u, "https://github.com/"):
		return strings.Replace(u, "/commit/"+to, "/compare/"+from+".."+to, 1)
	case strings.HasPrefix(u, "https://gitlab.com/"):
		return strings.Replace(u, "/-/commit/"+to, "/-/compare/"+from+"..."+to+"?straight=true", 1)
	}
	return ""
}

func appFindDigests(w *appCodeWorkload, container string) *appCodeDigests {
	for _, list := range [][]appCodeDigests{w.unknownContainers, w.quietContainers} {
		for i := range list {
			if list[i].container == container {
				return &list[i]
			}
		}
	}
	return nil
}

func appSameDigests(a, b *appCodeDigests) bool {
	return a != nil && b != nil && len(a.digests) > 0 && slices.Equal(a.digests, b.digests)
}

func appCompareWorkloads(viewed, other *appCodeWorkload) appWorkloadCmp {
	name := ""
	if viewed != nil {
		name = viewed.ref.name
	} else if other != nil {
		name = other.ref.name
	}
	out := appWorkloadCmp{name: name, viewed: viewed, other: other, verdict: "unknown"}
	if viewed == nil || other == nil || viewed.status != "known" || other.status != "known" || viewed.stale || other.stale {
		return out
	}
	verdict := "same"
	var differing [][2]appCodeContainer
	var names []string
	add := func(c string) {
		if !slices.Contains(names, c) {
			names = append(names, c)
		}
	}
	for _, w := range []*appCodeWorkload{viewed, other} {
		for _, c := range w.containers {
			add(c.container)
		}
	}
	for _, w := range []*appCodeWorkload{viewed, other} {
		for _, c := range w.unknownContainers {
			add(c.container)
		}
		for _, c := range w.quietContainers {
			add(c.container)
		}
	}
	find := func(w *appCodeWorkload, name string) *appCodeContainer {
		for i := range w.containers {
			if w.containers[i].container == name {
				return &w.containers[i]
			}
		}
		return nil
	}
	for _, name := range names {
		a, b := find(viewed, name), find(other, name)
		if a == nil || b == nil {
			// Neither side naming a commit but running the same images is
			// still the same code.
			if !appSameDigests(appFindDigests(viewed, name), appFindDigests(other, name)) && verdict == "same" {
				verdict = "unknown"
			}
			continue
		}
		switch appCompareContainerSets(*a, *b) {
		case "differs":
			verdict = "differs"
			differing = append(differing, [2]appCodeContainer{*a, *b})
		case "unknown":
			if verdict == "same" {
				verdict = "unknown"
			}
		}
	}
	out.verdict = verdict
	// One link only when one container differs; it would hide the others.
	if len(differing) == 1 {
		a, b := differing[0][0], differing[0][1]
		if len(a.commits) == 1 && len(b.commits) == 1 && appRepoIdentity(a.commits[0].repository) == appRepoIdentity(b.commits[0].repository) {
			out.compareURL = appCommitCompareURL(b.commits[0].repository, b.commits[0].revision, a.commits[0].revision)
		}
	}
	return out
}

// appCompareEnvironments compares every other environment with the viewed
// one.
func appCompareEnvironments(envs []appCodeEnv, viewedKey string, tokens map[string]bool) []appEnvCmp {
	vi := slices.IndexFunc(envs, func(e appCodeEnv) bool { return e.appKey == viewedKey })
	if vi < 0 {
		return nil
	}
	viewed := &envs[vi]
	var out []appEnvCmp
	for i := range envs {
		env := &envs[i]
		if env.appKey == viewedKey {
			continue
		}
		if viewed.status == "loading" || env.status == "loading" {
			out = append(out, appEnvCmp{env: env, verdict: "unknown"})
			continue
		}
		var ws []appWorkloadCmp
		for _, pair := range appPairWorkloads(viewed.workloads, env.workloads, tokens) {
			ws = append(ws, appCompareWorkloads(pair[0], pair[1]))
		}
		if viewed.status == "unreadable" || env.status == "unreadable" {
			out = append(out, appEnvCmp{env: env, verdict: "unknown", workloads: ws})
			continue
		}
		if viewed.stale || env.stale {
			for k := range ws {
				ws[k].verdict, ws[k].compareURL = "unknown", ""
			}
			out = append(out, appEnvCmp{env: env, verdict: "unknown", workloads: ws})
			continue
		}
		verdict := "unknown"
		var differing []appWorkloadCmp
		for _, w := range ws {
			if w.verdict == "differs" {
				differing = append(differing, w)
			}
		}
		allSame := len(ws) > 0 && !slices.ContainsFunc(ws, func(w appWorkloadCmp) bool { return w.verdict != "same" })
		switch {
		case len(differing) > 0:
			verdict = "differs"
		case viewed.complete && env.complete && allSame:
			verdict = "same"
		}
		c := appEnvCmp{env: env, verdict: verdict, workloads: ws}
		if len(differing) == 1 {
			c.compareURL = differing[0].compareURL
		}
		out = append(out, c)
	}
	return out
}

// appTagIsCommit: the image tag is the commit it was built from.
func appTagIsCommit(tag string, commits []appCommit) bool {
	t := strings.ToLower(strings.TrimSpace(tag))
	return appShortSHA.MatchString(t) && slices.ContainsFunc(commits, func(c appCommit) bool { return strings.HasPrefix(c.revision, t) })
}

func appTagsAreCommits(tags []string, env *appCodeEnv) bool {
	if env == nil || len(env.commits) == 0 || len(tags) == 0 {
		return false
	}
	return !slices.ContainsFunc(tags, func(t string) bool { return !appTagIsCommit(t, env.commits) })
}

// appShowTagsAsVersion: not when every tag is a verified commit, and not yet
// while the code loads and every tag looks like a SHA.
func appShowTagsAsVersion(tags []string, env *appCodeEnv) bool {
	if len(tags) == 0 {
		return false
	}
	if env != nil && env.status == "loading" && !slices.ContainsFunc(tags, func(t string) bool {
		return !appShortSHA.MatchString(strings.ToLower(strings.TrimSpace(t)))
	}) {
		return false
	}
	return !appTagsAreCommits(tags, env)
}

// appEnvCommitLabel is envCommitLabel: one commit, a count, or nothing.
func appEnvCommitLabel(env *appCodeEnv) string {
	switch {
	case env != nil && env.status == "unreadable":
		return "—"
	case env == nil || len(env.commits) == 0:
		return ""
	case len(env.commits) == 1:
		return appShortCommit(env.commits[0].revision)
	}
	return plural(len(env.commits), "commit", "commits")
}

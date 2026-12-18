package nativeui

import (
	"encoding/json"

	"slices"
	"strings"
	"testing"
)

// Ports packages/k8s-ui/src/utils/app-code.test.ts.

var (
	acShaA = strings.Repeat("a", 40)
	acShaB = strings.Repeat("b", 40)
)

const acRepo = "https://github.com/acme/api"

// acRow is the web test's row(): a container image with a digest drawn from
// its revision and, with a revision, an OCI-label repository.
func acRow(t *testing.T, over map[string]any) appSrcImage {
	t.Helper()
	rev, _ := over["revision"].(string)
	repo, hasRepo := over["repo"]
	m := map[string]any{"container": "app", "kind": "container", "image": "ghcr.io/acme/api:1", "pods": 1, "provenance": "read",
		"digest": "sha256:" + (orDefault(rev, "x") + strings.Repeat("0", 64))[:64], "source": map[string]any{}}
	if rev != "" {
		src := map[string]any{"revision": map[string]any{"value": rev, "from": "oci-label", "suspect": over["suspect"]}}
		if !hasRepo {
			repo = acRepo
		}
		if r, _ := repo.(string); r != "" {
			src["repository"] = map[string]any{"value": r, "from": "oci-label"}
		}
		m["source"] = src
	}
	for k, v := range over {
		switch k {
		case "revision", "repo", "suspect":
		default:
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out appSrcImage
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func acReady(name string, images []appSrcImage, template ...string) appCodeRead {
	return appCodeRead{ref: appCodeRef{kind: "Deployment", group: "apps", namespace: "ns", name: name}, status: "ready",
		source: &appSrcResponse{Images: images, TemplateContainers: template}}
}

func acEnv(key, env string, reads []appCodeRead, mod ...func(*appCodeEnvInput)) appCodeEnv {
	in := appCodeEnvInput{appKey: key, env: env, reads: reads, complete: true, workloadCount: -1}
	for _, m := range mod {
		m(&in)
	}
	return appSummarizeEnv(in)
}

func acVerdict(envs []appCodeEnv, viewed string) string {
	cmps := appCompareEnvironments(envs, viewed, nil)
	if len(cmps) == 0 {
		return "none"
	}
	return cmps[0].verdict
}

func TestAppCompareCommits(t *testing.T) {
	sha256A, sha256B := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct {
		a, b appCommit
		want string
	}{
		{appCommit{revision: acShaA}, appCommit{revision: acShaA}, "same"},
		{appCommit{revision: acShaA}, appCommit{revision: acShaB}, "differs"},
		{appCommit{revision: sha256A}, appCommit{revision: sha256A}, "same"},
		{appCommit{revision: sha256A}, appCommit{revision: sha256B}, "differs"},
		{appCommit{revision: acShaA[:7], repository: acRepo}, appCommit{revision: acShaA, repository: acRepo + ".git"}, "same"},
		{appCommit{revision: acShaA[:7]}, appCommit{revision: acShaA}, "unknown"},
		{appCommit{revision: "aaaaaaa"}, appCommit{revision: "bbbbbbb"}, "differs"},
		{appCommit{revision: sha256A[:7], repository: acRepo}, appCommit{revision: sha256A, repository: acRepo}, "same"},
		{appCommit{revision: sha256A[:7]}, appCommit{revision: sha256A}, "unknown"},
	} {
		if got := appCompareCommits(tc.a, tc.b); got != tc.want {
			t.Errorf("%+v vs %+v: %s, want %s", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAppCodeSha256(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	staging := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{acRow(t, map[string]any{"revision": a})})})
	prod := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{acRow(t, map[string]any{"revision": b})})})
	cmps := appCompareEnvironments([]appCodeEnv{staging, prod}, "s", nil)
	if cmps[0].verdict != "differs" || cmps[0].compareURL != acRepo+"/compare/"+b+".."+a {
		t.Errorf("%+v", cmps[0])
	}
	if !appTagIsCommit(a, []appCommit{{revision: a, repository: acRepo}}) {
		t.Error("a SHA-256 tag is its commit")
	}
	staging.status = "loading"
	if appShowTagsAsVersion([]string{a}, &staging) {
		t.Error("wait for the code")
	}
}

func TestAppSummarizeEnv(t *testing.T) {
	t.Run("ignores injected sidecars, rows without a digest, and suspect revisions", func(t *testing.T) {
		e := acEnv("prod", "prod", []appCodeRead{acReady("api", []appSrcImage{
			acRow(t, map[string]any{"revision": acShaA}),
			acRow(t, map[string]any{"container": "istio-proxy", "revision": acShaB, "repo": "https://github.com/istio/proxy"}),
			acRow(t, map[string]any{"revision": acShaB, "digest": nil}),
			acRow(t, map[string]any{"container": "worker", "revision": acShaB, "suspect": "may_be_inherited"}),
		}, "app", "worker")})
		if len(e.commits) != 1 || e.commits[0].revision != acShaA || e.commits[0].repository != acRepo {
			t.Errorf("commits %+v", e.commits)
		}
		var unknown []string
		for _, c := range e.workloads[0].unknownContainers {
			unknown = append(unknown, c.container)
		}
		if !slices.Equal(unknown, []string{"worker"}) || e.status != "partial" || appEnvCommitLabel(&e) != "aaaaaaa" {
			t.Errorf("unknown %q status %s label %q", unknown, e.status, appEnvCommitLabel(&e))
		}
	})
	t.Run("counts regular containers and native sidecars, never init containers, without a template", func(t *testing.T) {
		e := acEnv("prod", "prod", []appCodeRead{acReady("api", []appSrcImage{
			acRow(t, map[string]any{"revision": acShaA}),
			acRow(t, map[string]any{"container": "proxy", "kind": "sidecar", "revision": acShaB}),
			acRow(t, map[string]any{"container": "migrate", "kind": "init", "revision": strings.Repeat("c", 40)}),
		})})
		var revs []string
		for _, c := range e.commits {
			revs = append(revs, c.revision)
		}
		if !slices.Equal(revs, []string{acShaA, acShaB}) {
			t.Errorf("%q", revs)
		}
	})
	t.Run("reports tag-only images as unknown, never as a commit", func(t *testing.T) {
		e := acEnv("prod", "prod", []appCodeRead{acReady("api", []appSrcImage{acRow(t, map[string]any{"source": map[string]any{"revisionCandidate": map[string]any{"value": acShaA, "from": "image-tag"}}})})})
		if e.status != "unknown" || appEnvCommitLabel(&e) != "" {
			t.Errorf("%s %q", e.status, appEnvCommitLabel(&e))
		}
	})
	t.Run("no build timestamp across different digests", func(t *testing.T) {
		img := func(d string) appSrcImage {
			return acRow(t, map[string]any{"digest": "sha256:" + strings.Repeat(d, 64), "platform": "linux/amd64", "revision": acShaA, "suspect": "no_build_timestamp"})
		}
		staging := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{img("1")})})
		prod := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{img("2")})})
		if v := acVerdict([]appCodeEnv{staging, prod}, "s"); v != "unknown" {
			t.Errorf("verdict %s", v)
		}
		if r := staging.workloads[0].unknownReasons; len(r) != 1 || r[0].container != "app" || r[0].reason != "no_build_timestamp" {
			t.Errorf("reasons %+v", r)
		}
		if l := appUnknownReasonLabel("no_build_timestamp"); l != "image has no build timestamp to verify its commit label" {
			t.Error(l)
		}
	})
	t.Run("shows a count while a rollout runs two commits", func(t *testing.T) {
		e := acEnv("prod", "prod", []appCodeRead{acReady("api", []appSrcImage{acRow(t, map[string]any{"revision": acShaA}), acRow(t, map[string]any{"revision": acShaB})})})
		if l := appEnvCommitLabel(&e); l != "2 commits" {
			t.Error(l)
		}
	})
	t.Run("says the viewer was refused only when every failed read was a denial", func(t *testing.T) {
		ref := appCodeRef{kind: "Deployment", namespace: "prod", name: "api"}
		if !acEnv("d", "prod", []appCodeRead{{ref: ref, status: "unreadable", denied: true}}).denied {
			t.Error("denied")
		}
		if acEnv("e", "prod", []appCodeRead{{ref: ref, status: "unreadable"}}).denied {
			t.Error("not denied")
		}
	})
}

func TestAppCompareEnvironments(t *testing.T) {
	r := func(over map[string]any) appSrcImage { return acRow(t, over) }
	rev := func(s string) map[string]any { return map[string]any{"revision": s} }
	t.Run("differs with a compare link from the other environment to the viewed one", func(t *testing.T) {
		staging := acEnv("s", "staging", []appCodeRead{acReady("api-staging", []appSrcImage{r(rev(acShaA))})})
		prod := acEnv("p", "prod", []appCodeRead{acReady("api-prod", []appSrcImage{r(rev(acShaB))})})
		cmps := appCompareEnvironments([]appCodeEnv{staging, prod}, "s", map[string]bool{"staging": true, "prod": true})
		if cmps[0].verdict != "differs" || cmps[0].compareURL != acRepo+"/compare/"+acShaB+".."+acShaA {
			t.Errorf("%+v", cmps[0])
		}
	})
	t.Run("same only when every paired workload matches", func(t *testing.T) {
		a := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})})
		b := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})})
		if v := acVerdict([]appCodeEnv{a, b}, "s"); v != "same" {
			t.Error(v)
		}
	})
	t.Run("never same with an unpaired workload, an unreadable side or an incomplete environment", func(t *testing.T) {
		a := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))}), acReady("worker", []appSrcImage{r(map[string]any{"container": "w", "revision": acShaB})})})
		b := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})})
		denied := acEnv("d", "prod", []appCodeRead{{ref: appCodeRef{kind: "Deployment", namespace: "prod", name: "api"}, status: "unreadable"}})
		partial := acEnv("p2", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})}, func(in *appCodeEnvInput) { in.complete = false })
		for name, got := range map[string]string{"unpaired": acVerdict([]appCodeEnv{a, b}, "s"), "unreadable": acVerdict([]appCodeEnv{b, denied}, "p"), "incomplete": acVerdict([]appCodeEnv{b, partial}, "p")} {
			if got != "unknown" {
				t.Errorf("%s: %s", name, got)
			}
		}
		if l := appEnvCommitLabel(&denied); l != "—" {
			t.Errorf("unreadable label %q", l)
		}
	})
	t.Run("keeps a no-metadata sidecar out of reason lines, and checks its digest", func(t *testing.T) {
		proxy := func(digest, reason string) appSrcImage {
			return r(map[string]any{"container": "proxy", "digest": digest, "platform": "linux/amd64", "unknown": map[string]any{"reason": reason}})
		}
		mk := func(key, digest, reason string) appCodeEnv {
			return acEnv(key, key, []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA)), proxy(digest, reason)}, "app", "proxy")})
		}
		a, b, c := mk("s", "sha256:1", "no_source_metadata"), mk("p", "sha256:1", "no_source_metadata"), mk("q", "sha256:2", "no_source_metadata")
		if acVerdict([]appCodeEnv{a, b}, "s") != "same" || acVerdict([]appCodeEnv{a, c}, "s") != "unknown" {
			t.Error("sidecar digests decide")
		}
		if a.status != "known" || len(a.workloads[0].unknownReasons) != 0 || len(c.workloads[0].unknownReasons) != 0 {
			t.Errorf("status %s reasons %+v", a.status, a.workloads[0].unknownReasons)
		}
		if acVerdict([]appCodeEnv{mk("s", "sha256:1", "registry_auth_required"), mk("p", "sha256:1", "registry_auth_required")}, "s") != "same" ||
			acVerdict([]appCodeEnv{mk("s", "sha256:1", "registry_auth_required"), mk("q", "sha256:2", "registry_auth_required")}, "s") != "unknown" {
			t.Error("locked sidecars")
		}
	})
	t.Run("multi-workload app names differing workloads", func(t *testing.T) {
		w := func(s string) appSrcImage { return r(map[string]any{"container": "w", "revision": s}) }
		viewed := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))}), acReady("worker", []appSrcImage{w(acShaA)})})
		prod := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))}), acReady("worker", []appSrcImage{w(acShaB)})})
		qa := acEnv("q", "qa", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))}), acReady("worker", []appSrcImage{w(acShaA)})})
		cmps := appCompareEnvironments([]appCodeEnv{viewed, prod, qa}, "s", nil)
		var got []string
		for _, c := range cmps {
			got = append(got, c.env.env+"="+c.verdict)
		}
		if !slices.Equal(got, []string{"prod=differs", "qa=same"}) {
			t.Errorf("%q", got)
		}
		for _, x := range cmps[0].workloads {
			if x.name == "worker" && x.verdict != "differs" {
				t.Errorf("worker %s", x.verdict)
			}
		}
	})
	t.Run("evidence gaps", func(t *testing.T) {
		hidden := r(map[string]any{"digest": "sha256:other"})
		a := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA)), hidden})})
		b := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})})
		if a.status != "partial" || acVerdict([]appCodeEnv{a, b}, "s") != "unknown" {
			t.Error("a hidden commit blocks Same")
		}
		dup := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))}), acReady("api", []appSrcImage{r(rev(acShaB))})})
		pb := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaB))})})
		if acVerdict([]appCodeEnv{dup, pb}, "s") != "unknown" {
			t.Error("duplicate names stay unpaired")
		}
		pending := r(map[string]any{"revision": acShaB, "digest": nil})
		pa := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA)), pending})})
		other := acEnv("q", "qa", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaB))})})
		if acVerdict([]appCodeEnv{pa, b}, "s") != "unknown" || acVerdict([]appCodeEnv{pa, other}, "s") != "differs" {
			t.Error("an image without a digest blocks Same but not a proven difference")
		}
	})
	t.Run("no single compare link when two containers differ", func(t *testing.T) {
		two := func(key, s string) appCodeEnv {
			return acEnv(key, key, []appCodeRead{acReady("api", []appSrcImage{r(rev(s)), r(map[string]any{"container": "worker", "revision": s})}, "app", "worker")})
		}
		cmps := appCompareEnvironments([]appCodeEnv{two("s", acShaA), two("p", acShaB)}, "s", nil)
		if cmps[0].verdict != "differs" || cmps[0].compareURL != "" {
			t.Errorf("%+v", cmps[0])
		}
	})
	t.Run("a stale refresh blocks both Same and Differs", func(t *testing.T) {
		stale := func(in *appCodeEnvInput) { in.stale = true }
		a := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})}, stale)
		b := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})})
		if acVerdict([]appCodeEnv{a, b}, "s") != "unknown" {
			t.Error("same")
		}
		c := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA))})})
		d := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaB))})}, stale)
		cmps := appCompareEnvironments([]appCodeEnv{c, d}, "s", nil)
		if cmps[0].verdict != "unknown" || cmps[0].compareURL != "" || cmps[0].workloads[0].verdict != "unknown" || !d.stale {
			t.Errorf("%+v", cmps[0])
		}
	})
	t.Run("never matches commit-less images whose platform is unknown", func(t *testing.T) {
		img := r(map[string]any{"container": "proxy", "digest": "sha256:index", "platformAssumed": true, "unknown": map[string]any{"reason": "registry_auth_required"}})
		a := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA)), img}, "app", "proxy")})
		b := acEnv("p", "prod", []appCodeRead{acReady("api", []appSrcImage{r(rev(acShaA)), img}, "app", "proxy")})
		if acVerdict([]appCodeEnv{a, b}, "s") != "unknown" {
			t.Error("platform unknown")
		}
	})
}

func TestAppTagsAsVersion(t *testing.T) {
	commits := []appCommit{{revision: acShaA, repository: acRepo}}
	for tag, want := range map[string]bool{"aaaaaaa": true, acShaA: true, "v1.2.3": false, "bbbbbbb": false} {
		if appTagIsCommit(tag, commits) != want {
			t.Errorf("tagIsCommit(%s)", tag)
		}
	}
	e := acEnv("s", "staging", []appCodeRead{acReady("api", []appSrcImage{acRow(t, map[string]any{"revision": acShaA})})})
	if !appTagsAreCommits([]string{"aaaaaaa"}, &e) || appTagsAreCommits([]string{"aaaaaaa", "v2"}, &e) || appTagsAreCommits(nil, &e) {
		t.Error("tagsAreCommits")
	}
	loading := acEnv("a", "prod", []appCodeRead{{ref: appCodeRef{kind: "Deployment", namespace: "p", name: "api"}, status: "loading"}})
	for _, tc := range []struct {
		tags []string
		env  *appCodeEnv
		want bool
	}{{[]string{"3bddd44"}, &loading, false}, {[]string{"v1.2.0", "3bddd44"}, &loading, true}, {[]string{"3bddd44"}, nil, true}, {nil, &loading, false}} {
		if got := appShowTagsAsVersion(tc.tags, tc.env); got != tc.want {
			t.Errorf("showTagsAsVersion(%q) = %v", tc.tags, got)
		}
	}
}

func TestAppRunningSince(t *testing.T) {
	row := func(container, since string) appSrcImage {
		m := map[string]any{"container": container, "image": "r/api:1", "digest": "sha256:" + container, "platform": "linux/amd64", "revision": acShaA, "repo": ""}
		if since != "" {
			m["runningSince"] = since
		}
		return acRow(t, m)
	}
	env := func(rows ...appSrcImage) appCodeEnv {
		return acEnv("a", "prod", []appCodeRead{acReady("api", rows)})
	}
	if s := env(row("a", "2026-11-20T10:00:00Z"), row("b", "2026-11-21T10:00:00Z")).commits[0].since; s != "2026-11-21T10:00:00Z" {
		t.Errorf("since %q", s)
	}
	if s := env(row("a", "2026-11-20T10:00:00Z"), row("b", "")).commits[0].since; s != "" {
		t.Errorf("one image does not say: %q", s)
	}
}

func TestAppShortRevision(t *testing.T) {
	for in, want := range map[string]string{"main@sha1:" + acShaA: "aaaaaaa", acShaA: "aaaaaaa", " v1.2 ": "v1.2", "1.4.0": "1.4.0"} {
		if got := appShortRevision(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := appDeployedBy(&appCodeEnv{deployment: &appSrcDeployment{Tool: "argocd", Sources: []struct {
		Revision string `json:"revision"`
	}{{Revision: strings.Repeat("c", 40)}}}}); got != "Argo CD synced config ccccccc" {
		t.Error(got)
	}

}

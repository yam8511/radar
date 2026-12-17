package nativeui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/readreason"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

const csiStoreGroup = "secrets-store.csi.x-k8s.io"

var csiStoreKinds = map[string]kindView{
	csiStoreGroup + "/secretproviderclasses": {
		// The class has no state: the driver records mounts on objects of its own.
		status:   func(map[string]any) (string, Tone) { return "", ToneNeutral },
		sections: csiStoreSections,
		live:     (*App).csiStoreLive,
	},
}

func csiStoreSections(obj map[string]any, _ time.Time) []Section {
	s := Section{Title: "Secret Provider Class", Fields: []Field{kv("Provider", firstNonEmpty(str(obj, "spec", "provider"), "Not specified"))},
		Note: "Provider-specific parameters are not summarized here. Synced Secrets are created by the driver only while a Pod mounts this class."}
	g := &Grid{Columns: []string{"Synced Secret", "Type", "Keys"}, Links: map[[2]int]Ref{}}
	for _, x := range list(obj, "spec", "secretObjects") {
		name := str(x, "secretName")
		if name == "" {
			continue
		}
		var keys []string
		for _, e := range list(x, "data") {
			if k := str(e, "key"); k != "" {
				keys = append(keys, k)
			}
		}
		g.Links[[2]int{len(g.Rows), 0}] = Ref{Kind: "Secret", Namespace: str(obj, "metadata", "namespace"), Name: name}
		g.Rows = append(g.Rows, []string{name, firstNonEmpty(str(x, "type"), "-"), firstNonEmpty(strings.Join(keys, ", "), "-")})
	}
	if len(g.Rows) == 0 {
		s.Fields = append(s.Fields, kv("Synced Secrets", "None (mounted as files only)"))
	} else {
		s.Grid = g
	}
	return []Section{s}
}

// csiRead is one list of the namespace, and whether what it lacks is known not
// to exist.
type csiRead struct {
	items []map[string]any
	// unknown is why there is no list: loading, forbidden or unavailable.
	unknown  string
	complete bool
}

func csiReadOf(l *loaded[ResourceList]) csiRead {
	if l.err != nil {
		var ae *APIError
		switch {
		case !errors.As(l.err, &ae):
		case ae.Status == http.StatusForbidden:
			return csiRead{unknown: "forbidden"}
		case ae.Code == string(readreason.KindSyncPending):
			return csiRead{unknown: "loading"}
		}
		return csiRead{unknown: "unavailable"}
	}
	if !l.ok {
		return csiRead{unknown: "loading"}
	}
	cov := l.data.Coverage
	if cov.Status == resourceapi.CoveragePartial && len(l.data.Items) == 0 {
		for _, g := range cov.Gaps {
			switch g.Code {
			case readreason.UserForbidden:
				return csiRead{unknown: "forbidden"}
			case readreason.KindSyncPending:
				return csiRead{unknown: "loading"}
			}
		}
	}
	// A server that says nothing about its coverage proves no absence either.
	return csiRead{items: l.data.Items, complete: cov.Status == resourceapi.CoverageComplete}
}

func csiUnknownText(why, what string) string {
	switch why {
	case "loading":
		return "Loading…"
	case "forbidden":
		return "No permission to read " + what
	case "incomplete":
		return "Could not read all of this namespace’s " + what
	}
	return strings.ToUpper(what[:1]) + what[1:] + " unavailable"
}

type csiVolume struct{ name, class string }

func csiVolumes(pod map[string]any) []csiVolume {
	var out []csiVolume
	for _, v := range list(pod, "spec", "volumes") {
		if str(v, "csi", "driver") == "secrets-store.csi.k8s.io" && str(v, "name") != "" {
			out = append(out, csiVolume{str(v, "name"), str(v, "csi", "volumeAttributes", "secretProviderClass")})
		}
	}
	return out
}

// csiStatuses are what the driver wrote for this Pod and the class. The owner's
// UID tells them from those of an earlier Pod with the same name.
func csiStatuses(pod map[string]any, class string, statuses []map[string]any) []map[string]any {
	uid, name := str(pod, "metadata", "uid"), str(pod, "metadata", "name")
	var out []map[string]any
	for _, s := range statuses {
		if class == "" || str(s, "status", "secretProviderClassName") != class {
			continue
		}
		mine := str(s, "status", "podName") == name
		if uid != "" {
			mine = slices.ContainsFunc(list(s, "metadata", "ownerReferences"), func(o map[string]any) bool { return str(o, "kind") == "Pod" && str(o, "uid") == uid })
		}
		if mine {
			out = append(out, s)
		}
	}
	return out
}

// csiOnVolume looks for the volume in the status's target path, which a
// Windows node writes with backslashes.
func csiOnVolume(status map[string]any, volume string) bool {
	return strings.Contains(strings.ReplaceAll(str(status, "status", "targetPath"), `\`, "/"), "/kubernetes.io~csi/"+volume+"/")
}

func csiAwaitsMount(pod map[string]any) bool {
	switch str(pod, "status", "phase") {
	case "Pending":
		return true
	case "":
		// Containers do not start before their volumes are mounted.
		return !slices.ContainsFunc(append(list(pod, "status", "initContainerStatuses"), list(pod, "status", "containerStatuses")...),
			func(s map[string]any) bool {
				return dig(s, "state", "running") != nil || dig(s, "state", "terminated") != nil
			})
	}
	return false
}

// csiMount is whether a Pod's volume is mounted. The driver writes a status
// only after a mount that worked, so none is not a failure by itself, and it
// keeps one for each Pod and class, which names the volume mounted last.
func csiMount(pod map[string]any, v csiVolume, read csiRead) (string, Tone) {
	if read.unknown != "" {
		return csiUnknownText(read.unknown, "mount state"), ToneNeutral
	}
	mine := csiStatuses(pod, v.class, read.items)
	for _, s := range mine {
		if str(s, "status", "targetPath") == "" || csiOnVolume(s, v.name) {
			if on, _ := dig(s, "status", "mounted").(bool); on {
				return "Mounted", ToneHealthy
			}
			return "Reported not mounted", ToneDegraded
		}
	}
	for _, other := range csiVolumes(pod) {
		if other.name != v.name && other.class == v.class && slices.ContainsFunc(mine, func(s map[string]any) bool { return csiOnVolume(s, other.name) }) {
			return "Status shared", ToneNeutral
		}
	}
	switch {
	case !read.complete:
		return csiUnknownText("incomplete", "mount state"), ToneNeutral
	case csiAwaitsMount(pod):
		return "Not mounted yet", ToneDegraded
	}
	return "Mount not recorded", ToneNeutral
}

type csiUse struct {
	pod, volume, mount string
	tone               Tone
}

// csiUsage lists the Pods that mount a class, found from their own volumes: a
// Pod whose mount failed has no status of the driver's.
func csiUsage(obj map[string]any, pods, statuses csiRead) Section {
	if pods.unknown != "" {
		return Section{Title: "Pods", Note: csiUnknownText(pods.unknown, "Pods")}
	}
	ns, class := str(obj, "metadata", "namespace"), str(obj, "metadata", "name")
	var uses []csiUse
	for _, pod := range pods.items {
		if str(pod, "metadata", "namespace") != ns || class == "" {
			continue
		}
		for _, v := range csiVolumes(pod) {
			if v.class == class {
				text, tone := csiMount(pod, v, statuses)
				uses = append(uses, csiUse{str(pod, "metadata", "name"), v.name, text, tone})
			}
		}
	}
	slices.SortFunc(uses, func(a, b csiUse) int { return cmp.Or(cmp.Compare(a.pod, b.pod), cmp.Compare(a.volume, b.volume)) })
	s := Section{Title: fmt.Sprintf("Pods (%d%s)", len(uses), cond(pods.complete, "", "+")),
		Note: "Found from the Pods’ own volumes. A Pod whose mount failed has no driver status; open it to see the mount error."}
	if len(uses) == 0 {
		s.Lines = []string{cond(pods.complete, "No Pod in this namespace mounts this class.", "No Pod mounting this class was found in the Pods Radar could read.")}
		return s
	}
	s.Grid = &Grid{Columns: []string{"Pod", "Volume", "Mount"}, ToneCol: 2, Links: map[[2]int]Ref{}}
	for i, u := range uses {
		s.Grid.Rows = append(s.Grid.Rows, []string{u.pod, u.volume, u.mount})
		s.Grid.Tones = append(s.Grid.Tones, u.tone)
		s.Grid.Links[[2]int{i, 0}] = Ref{Kind: "Pod", Namespace: ns, Name: u.pod}
	}
	return s
}

type csiLive struct {
	gen            int
	pods, statuses loaded[ResourceList]
}

func (a *App) csiStoreLive(c *ui.Context, p *palette, d *detailState) {
	v, ok := d.live.(*csiLive)
	if !ok {
		v = &csiLive{gen: -1}
		d.live = v
	}
	if v.gen != d.gen {
		v.gen = d.gen
		ns := []string{d.namespace}
		load(a, &v.pods, func(ctx context.Context) (ResourceList, error) { return a.client.ListResources(ctx, "pods", "", ns) })
		load(a, &v.statuses, func(ctx context.Context) (ResourceList, error) {
			return a.client.ListResources(ctx, "secretproviderclasspodstatuses", csiStoreGroup, ns)
		})
	}
	a.policyFolded(c, p, d, csiUsage(d.read.Resource, csiReadOf(&v.pods), csiReadOf(&v.statuses)), 50, "Pods")
}

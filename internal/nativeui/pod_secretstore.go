package nativeui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/skyhook-io/radar/pkg/readreason"
)

// detailOwn is the state one overview section keeps for the open object.
func detailOwn[T any](d *detailState, name string) (v *T, fresh bool) {
	if d.own == nil {
		d.own = map[string]any{}
	}
	if v, ok := d.own[name].(*T); ok {
		return v, false
	}
	v = new(T)
	d.own[name] = v
	return v, true
}

// csiPodVolume is a Secrets Store CSI volume with the containers mounting it.
type csiPodVolume struct {
	name, class string
	mounts      []string // "container: path"
}

func csiPodVolumes(pod map[string]any) []csiPodVolume {
	var containers []map[string]any
	for _, f := range []string{"initContainers", "containers", "ephemeralContainers"} {
		containers = append(containers, list(pod, "spec", f)...)
	}
	var out []csiPodVolume
	for _, v := range csiVolumes(pod) {
		pv := csiPodVolume{name: v.name, class: v.class}
		for _, ct := range containers {
			for _, m := range list(ct, "volumeMounts") {
				if str(m, "name") == v.name && str(m, "mountPath") != "" {
					pv.mounts = append(pv.mounts, str(ct, "name")+": "+str(m, "mountPath"))
				}
			}
		}
		out = append(out, pv)
	}
	return out
}

// csiEvent is a Kubernetes event as Radar's timeline serves it.
type csiEvent struct {
	Reason    string    `json:"reason"`
	Message   string    `json:"message"`
	EventType string    `json:"eventType"`
	Timestamp time.Time `json:"timestamp"`
	Count     int       `json:"count"`
	UID       string    `json:"uid"`
}

func (c *Client) csiPodEvents(ctx context.Context, namespace, name string) ([]csiEvent, error) {
	var out []csiEvent
	err := c.do(ctx, http.MethodGet, "/changes", url.Values{"namespace": {namespace}, "kind": {"Pod"}, "name": {name}, "group": {""},
		"include_managed": {"true"}, "since": {time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)}, "sources": {"k8s_event"}, "limit": {"500"}}, &out)
	return out, err
}

// csiMountFailure is the kubelet's latest FailedMount for the volume. Events
// are read by Pod name: one of an earlier Pod with that name is told apart by
// its UID, or by time when the event has none.
func csiMountFailure(pod map[string]any, volume string, events []csiEvent) (csiEvent, bool) {
	needle := `volume "` + volume + `"`
	uid := str(pod, "metadata", "uid")
	created, createdErr := time.Parse(time.RFC3339, str(pod, "metadata", "creationTimestamp"))
	var best csiEvent
	found := false
	for _, e := range events {
		if e.Reason != "FailedMount" || e.EventType != "Warning" || !strings.Contains(e.Message, needle) {
			continue
		}
		if uid != "" && e.UID != "" {
			if e.UID != uid {
				continue
			}
		} else if createdErr == nil && !e.Timestamp.IsZero() && e.Timestamp.Before(created) {
			continue
		}
		if !found || e.Timestamp.After(best.Timestamp) {
			best, found = e, true
		}
	}
	return best, found
}

type csiObject struct{ id, version string }

// csiPodMount is one volume's mount, as the web's getSecretsStoreMountState
// reads it.
type csiPodMount struct {
	state   string // mounted, reported-unmounted, failed, not-mounted-yet, not-recorded, status-shared, unknown
	objects []csiObject
	message string
	count   int
	shared  string
	reason  string
	node    string // the node the driver recorded the mount on
}

const csiNodeLabel = "internal.secrets-store.csi.k8s.io/node-name"

// csiUnavailable is why a read of the driver's kinds failed, as the web's
// toSecretsStoreRead words it.
func csiUnavailable(err error) string {
	var ae *APIError
	if errors.As(err, &ae) && ae.Code == string(readreason.KindUnknown) {
		return "The Secrets Store CSI driver’s API is not served in this cluster."
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// events is nil when they could not be read.
func csiPodMountOf(pod map[string]any, v csiPodVolume, statuses csiRead, events []csiEvent) csiPodMount {
	var mine []map[string]any
	if statuses.unknown == "" {
		mine = csiStatuses(pod, v.class, statuses.items)
	}
	for _, s := range mine {
		if str(s, "status", "targetPath") != "" && !csiOnVolume(s, v.name) {
			continue
		}
		if on, _ := dig(s, "status", "mounted").(bool); !on {
			return csiPodMount{state: "reported-unmounted"}
		}
		m := csiPodMount{state: "mounted", node: str(s, "metadata", "labels", csiNodeLabel)}
		for _, o := range list(s, "status", "objects") {
			if id, ok := o["id"].(string); ok {
				version, _ := o["version"].(string)
				m.objects = append(m.objects, csiObject{id, version})
			}
		}
		return m
	}
	// A failure the kubelet reported stands even when the statuses were not read.
	if f, ok := csiMountFailure(pod, v.name, events); ok && csiAwaitsMount(pod) {
		return csiPodMount{state: "failed", message: f.Message, count: f.Count}
	}
	if statuses.unknown != "" {
		return csiPodMount{state: "unknown", reason: statuses.unknown}
	}
	for _, other := range csiVolumes(pod) {
		if other.name != v.name && other.class == v.class && slices.ContainsFunc(mine, func(s map[string]any) bool { return csiOnVolume(s, other.name) }) {
			return csiPodMount{state: "status-shared", shared: other.name}
		}
	}
	switch {
	case !statuses.complete:
		return csiPodMount{state: "unknown", reason: "incomplete"}
	case csiAwaitsMount(pod):
		return csiPodMount{state: "not-mounted-yet"}
	}
	return csiPodMount{state: "not-recorded"}
}

func csiPodMountLabel(m csiPodMount) (string, Tone, string) {
	switch m.state {
	case "mounted":
		return "Mounted", ToneHealthy, "success"
	case "reported-unmounted":
		return "Reported not mounted", ToneDegraded, "warning"
	case "failed":
		return "Mount failed", ToneUnhealthy, "error"
	case "not-mounted-yet":
		return "Not mounted yet", ToneDegraded, "warning"
	case "not-recorded":
		return "Mount not recorded", ToneNeutral, ""
	case "status-shared":
		return "Status shared", ToneNeutral, ""
	}
	return csiUnknownText(m.reason, "mount state"), ToneNeutral, ""
}

// csiClassLookup is the class a volume names: found with what it syncs,
// missing, or unknown and why.
type csiClassLookup struct {
	state, reason, provider string
	synced                  []map[string]any
}

func csiLookupClass(class string, classes csiRead) csiClassLookup {
	if class == "" {
		return csiClassLookup{state: "missing"}
	}
	if classes.unknown != "" {
		return csiClassLookup{state: "unknown", reason: classes.unknown}
	}
	for _, x := range classes.items {
		api, hasAPI := x["apiVersion"].(string)
		if str(x, "metadata", "name") == class && (!hasAPI || strings.HasPrefix(api, csiStoreGroup+"/")) {
			var synced []map[string]any
			for _, s := range list(x, "spec", "secretObjects") {
				if str(s, "secretName") != "" {
					synced = append(synced, s)
				}
			}
			return csiClassLookup{state: "found", provider: str(x, "spec", "provider"), synced: synced}
		}
	}
	if classes.complete {
		return csiClassLookup{state: "missing"}
	}
	return csiClassLookup{state: "unknown", reason: "incomplete"}
}

// csiShortVersion keeps a hash or provider version to a readable length.
func csiShortVersion(v string) string {
	if len([]rune(v)) > 16 {
		return string([]rune(v)[:12]) + "…"
	}
	return v
}

type podCSI struct {
	due               map[string]time.Time
	classes, statuses loaded[ResourceList]
	events            loaded[[]csiEvent]
}

const csiEventsEvery = 15 * time.Second

// podSecretStore is the Pod's Secrets Store CSI volumes: the class each names,
// whether the driver recorded the mount, and the object versions it reports.
// Never secret values or provider parameters.
func (a *App) podSecretStore(c *ui.Context, d *detailState) {
	pod := d.read.Resource
	if d.item.Kind != "Pod" || d.item.Group != "" || d.namespace == "" {
		return
	}
	volumes := csiPodVolumes(pod)
	if len(volumes) == 0 {
		return
	}
	v, fresh := detailOwn[podCSI](d, "secrets-store")
	if fresh {
		v.due = map[string]time.Time{}
	}
	ns, name := d.namespace, d.name
	if !a.switching() {
		pollRead(a, v.due, "classes", &v.classes, coreEvery, func(ctx context.Context) (ResourceList, error) {
			return a.client.ListResources(ctx, "secretproviderclasses", csiStoreGroup, []string{ns})
		}, nil)
		pollRead(a, v.due, "statuses", &v.statuses, coreEvery, func(ctx context.Context) (ResourceList, error) {
			return a.client.ListResources(ctx, "secretproviderclasspodstatuses", csiStoreGroup, []string{ns})
		}, nil)
		pollRead(a, v.due, "events", &v.events, csiEventsEvery, func(ctx context.Context) ([]csiEvent, error) {
			return a.client.csiPodEvents(ctx, ns, name)
		}, nil)
		c.After(csiEventsEvery)
	}
	classes, statuses := csiReadOf(&v.classes), csiReadOf(&v.statuses)
	var events []csiEvent
	if v.events.err == nil {
		events = v.events.data
	}
	p := a.pal()
	ui.Column(c).Gap(8).MinWidth(0).Children(func() {
		ui.Text(c, fmt.Sprintf("Secrets Store CSI (%d)", len(volumes))).Bold().TextColor(p.Text2).FontSize(13)
		for _, vol := range volumes {
			ui.Column(c.Key(vol.name)).Gap(6).Padding(10, 12).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(func() {
				a.csiVolumeCard(c, p, pod, ns, vol, csiLookupClass(vol.class, classes), csiPodMountMessage(csiPodMountOf(pod, vol, statuses, events), v.statuses.err))
			})
		}
	})
}

func (a *App) csiVolumeCard(c *ui.Context, p *palette, pod map[string]any, ns string, vol csiPodVolume, lookup csiClassLookup, mount csiPodMount) {
	row := func(key, label string, value func()) {
		ui.Row(c.Key(key)).Gap(12).AlignItems(ui.Start).MinWidth(0).Children(func() {
			ui.Text(c, label).Width(140).Shrink(0).FontSize(12).TextColor(p.Text3).Wrap()
			ui.Column(c).Gap(2).Grow(1).Basis(0).MinWidth(0).Children(value)
		})
	}
	text := func(s string, color ui.Color) {
		ui.Text(c, s).FontSize(12).TextColor(color).Wrap().MinWidth(0).Selectable()
	}
	row("volume", "Volume", func() { text(vol.name, p.Text) })
	if len(vol.mounts) > 0 {
		row("mounted", "Mounted at", func() { text(strings.Join(vol.mounts, ", "), p.Text) })
	}
	row("class", "Secret Provider Class", func() {
		if vol.class == "" {
			text("Volume names no SecretProviderClass", toneInk(p, ToneUnhealthy))
			return
		}
		ui.Row(c).Gap(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
			if lookup.state == "missing" {
				text(vol.class, p.Text)
				text("· not found in this namespace", toneInk(p, ToneUnhealthy))
				return
			}
			a.csiLink(c, p, vol.class, Ref{Kind: "SecretProviderClass", Group: csiStoreGroup, Namespace: ns, Name: vol.class})
			if lookup.state == "unknown" && lookup.reason != "loading" {
				text("· "+csiUnknownText(lookup.reason, "SecretProviderClasses"), p.Text3)
			}
		})
	})
	if lookup.state == "found" && lookup.provider != "" {
		row("provider", "Provider", func() { text(lookup.provider, p.Text) })
	}
	if lookup.state == "found" && len(lookup.synced) > 0 {
		row("synced", "Synced Secrets", func() {
			for i, s := range lookup.synced {
				name := str(s, "secretName")
				ui.Row(c.Key(i)).Gap(4).Wrap().AlignItems(ui.Center).MinWidth(0).Children(func() {
					a.csiLink(c, p, name, Ref{Kind: "Secret", Namespace: ns, Name: name})
					var keys []string
					for _, e := range list(s, "data") {
						if k := str(e, "key"); k != "" {
							keys = append(keys, k)
						}
					}
					if t := str(s, "type"); t != "" {
						text("· "+t, p.Text3)
					}
					if len(keys) > 0 {
						text("· keys: "+strings.Join(keys, ", "), p.Text3)
					}
				})
			}
		})
	}
	label, _, sev := csiPodMountLabel(mount)
	row("mount", "Mount", func() {
		ui.Row(c).Children(func() {
			b := severityBadge(c, label, sev)
			if mount.state == "unknown" && mount.message != "" {
				b.Tooltip(mount.message)
			}
		})
	})
	if mount.state == "mounted" && len(mount.objects) > 0 {
		row("objects", "Objects", func() {
			for i, o := range mount.objects {
				ui.Row(c.Key(i)).Gap(4).Wrap().MinWidth(0).Children(func() {
					text(o.id, p.Text)
					if o.version != "" {
						ui.Text(c, "· "+csiShortVersion(o.version)).FontSize(12).TextColor(p.Text3).Tooltip(o.version)
					}
				})
			}
		})
	}
	switch mount.state {
	case "failed":
		text(mount.message+cond(mount.count > 1, fmt.Sprintf(" (×%d)", mount.count), ""), toneInk(p, ToneUnhealthy))
	case "not-recorded":
		text("The driver writes a status only after a successful mount, and none exists for this volume. It may have been deleted, or the volume was mounted by a driver version that does not record one.", p.Text3)
	case "status-shared":
		text("The driver keeps one status per Pod and class, and it names volume "+mount.shared+", which uses the same class. See that volume for the mounted objects.", p.Text3)
	}
}

// overviewOwn draws the overview sections that read data of their own, each
// ahead of the section it belongs before, or at the end (before == "") when
// that section is not there. drawn holds what this frame drew already.
func (a *App) overviewOwn(c *ui.Context, d *detailState, before string, drawn map[string]bool) {
	for _, o := range []struct {
		name, anchor string
		draw         func(*ui.Context, *detailState)
	}{
		{"node-gpu", "Node & Platform", a.nodeGPUSection},
		{"secrets-store", "Metadata", a.podSecretStore},
	} {
		if !drawn[o.name] && (before == "" || before == o.anchor) {
			drawn[o.name] = true
			o.draw(c.Key(o.name), d)
		}
	}
}

// csiLink is a link as wide as its text, so what follows it on the line stays
// beside it.
func (a *App) csiLink(c *ui.Context, p *palette, label string, r Ref) {
	l := ui.Text(c, label).FontSize(12).Wrap().MinWidth(0).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Focusable().Label("Open " + r.Kind + " " + r.Name).TextColor(p.AccentText)
	if l.Hovered() {
		l.Underline()
	}
	if l.Clicked() {
		a.followRef(r)
	}
}

// csiPodMountMessage carries why the statuses could not be read onto a mount
// that is unknown for that reason.
func csiPodMountMessage(m csiPodMount, statusesErr error) csiPodMount {
	if m.state == "unknown" && m.reason == "unavailable" {
		m.message = csiUnavailable(statusesErr)
	}
	return m
}

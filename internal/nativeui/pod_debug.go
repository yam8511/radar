package nativeui

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
)

// Adding a debug container to a running Pod, and opening a terminal in it.

// podDebugAccess is what the cluster said about adding one: allowed, unknown
// (only Kubernetes can tell, when asked), denied, unavailable, check_failed.
type podDebugAccess struct {
	State string `json:"state"`
	Image string `json:"image"`
}

type podDebugStarted struct {
	ContainerName string `json:"containerName"`
	Image         string `json:"image"`
	Status        string `json:"status"`
}

func (c *Client) PodDebugAccess(ctx context.Context, ns, pod string) (podDebugAccess, error) {
	var out podDebugAccess
	err := c.do(ctx, http.MethodGet, objectPath("/pods", ns, pod)+"/debug-access", nil, &out)
	return out, err
}

func (c *Client) StartPodDebug(ctx context.Context, ns, pod, uid, target, image string) (podDebugStarted, error) {
	body := map[string]any{"uid": uid, "targetContainer": target}
	if image != "" {
		body["image"] = image
	}
	var out podDebugStarted
	err := c.sendTimeout(ctx, 90*time.Second, http.MethodPost, objectPath("/pods", ns, pod)+"/debug", nil, body, &out)
	return out, err
}

type debugDialog struct {
	pod             map[string]any
	namespace, name string
	uid             string
	targets         []string
	target, image   string
	imageDefault    string
	access          *podDebugAccess
	loadErr         error
	busy            bool
	err             error
}

// debuggable is whether a Pod can take a debug container at all.
func debuggable(pod map[string]any) bool {
	selector, _ := dig(pod, "spec", "nodeSelector").(map[string]any)
	return podRunning(pod) && str(pod, "metadata", "deletionTimestamp") == "" &&
		str(pod, "spec", "os", "name") != "windows" && selector["kubernetes.io/os"] != "windows"
}

func (a *App) openPodDebug(pod map[string]any, target string) {
	d := &debugDialog{pod: pod, namespace: str(pod, "metadata", "namespace"), name: str(pod, "metadata", "name"),
		uid: str(pod, "metadata", "uid"), targets: containerNames(pod, "containers"), target: target}
	if d.target == "" {
		d.target = defaultContainer(pod)
	}
	a.debug = d
	a.checkDebugAccess(d)
}

func (a *App) checkDebugAccess(d *debugDialog) {
	d.access, d.loadErr = nil, nil
	go func() {
		got, err := a.client.PodDebugAccess(context.Background(), d.namespace, d.name)
		a.post(func() {
			if err != nil {
				d.loadErr = err
				return
			}
			if d.image == d.imageDefault {
				d.image = got.Image
			}
			d.access, d.imageDefault = &got, got.Image
		})
	}()
}

// debugFromShell offers a debug container for a terminal whose image has no
// shell. The Pod is read again: the terminal keeps only its name and UID.
func (a *App) debugFromShell(t *dockTab) {
	go func() {
		read, err := a.client.GetResource(context.Background(), "pods", "", t.namespace, t.pod)
		a.post(func() {
			switch {
			case err != nil:
				a.toast = "Could not read the Pod: " + err.Error()
			case str(read.Resource, "metadata", "uid") != t.uid:
				a.toast = "The original Pod was replaced. Open the current Pod to debug it."
			case !debuggable(read.Resource):
				a.toast = "A debug container needs a running Linux Pod."
			default:
				a.openPodDebug(read.Resource, t.container)
			}
		})
	}()
}

var podItem = KindItem{Resource: "pods", Kind: "Pod", Label: "Pods"}

func (a *App) startDebug(d *debugDialog) {
	if d.busy {
		return
	}
	d.busy, d.err = true, nil
	image := strings.TrimSpace(d.image)
	if image == d.imageDefault {
		image = ""
	}
	go func() {
		got, err := a.client.StartPodDebug(context.Background(), d.namespace, d.name, d.uid, d.target, image)
		a.post(func() {
			d.busy = false
			if err != nil {
				log.Printf("[nativeui] Failed to start a debug container in %s/%s: %v", d.namespace, d.name, err)
				d.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			if a.debug == d {
				a.debug = nil
			}
			a.openPodTerminal(d.pod, got.ContainerName)
			if got.Status == "pending" {
				a.notice = "The debug container " + got.ContainerName + " is still starting. Reconnect its terminal once it runs."
			}
			a.reloadIfOpen(podItem, d.namespace, d.name)
		})
	}()
}

func (d *debugDialog) ready() bool {
	return !d.busy && d.access != nil && (d.access.State == "allowed" || d.access.State == "unknown") &&
		strings.TrimSpace(firstNonEmpty(d.image, d.imageDefault)) != ""
}

func (a *App) debugView(c *ui.Context) {
	d := a.debug
	if d == nil {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("debug-dialog"), p, "Debug Pod", 520, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Debug Pod", d.namespace+"/"+d.name, close)
		ui.Column(c).Padding(16, 20).Gap(12).Children(func() {
			ui.Text(c, "Start an ephemeral container and open a terminal in it. Its entry stays on the Pod until the Pod is deleted.").FontSize(13).TextColor(p.Text2).Wrap()
			if a.debugBlocked(c, p, d) {
				return
			}
			opts := make([]field.SelectOption, len(d.targets))
			for i, n := range d.targets {
				opts[i] = field.SelectOption{Value: n, Label: n}
			}
			factLabel(c, p, "Target container")
			field.Select(c.Key("target"), &d.target, field.SelectProps{Options: opts}).Label("Target container").Disabled(d.busy)
			factLabel(c, p, "Debug image")
			field.Input(c.Key("image"), &d.image, field.InputProps{Placeholder: d.imageDefault}).Label("Debug image").Disabled(d.busy).FillWidth()
			if d.err != nil {
				feedback.Alert(c, "No debug container was confirmed", feedback.AlertProps{Type: feedback.Error, Description: d.err.Error(), Selectable: true})
			}
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, d.busy) {
				close()
			}
			if a.settingsButton(c.Key("start"), cond(d.busy, "Starting…", "Start debug container"), setBrand, !d.ready()) {
				a.startDebug(d)
			}
		})
	})
	if !open && !d.busy && a.debug == d {
		a.debug = nil
	}
}

// debugBlocked says why there is no form to fill in yet, or at all.
func (a *App) debugBlocked(c *ui.Context, p *palette, d *debugDialog) bool {
	again := func(label string) {
		ui.Row(c).Children(func() {
			if a.settingsButton(c.Key("again"), label, setSecondary, false) {
				a.checkDebugAccess(d)
			}
		})
	}
	warn := func(title, text string) {
		feedback.Alert(c, title, feedback.AlertProps{Type: feedback.Warning, Description: text})
	}
	if d.access == nil {
		if d.loadErr == nil {
			small(c, "Checking whether you can add a debug container…", p.Text3)
			return true
		}
		feedback.Alert(c, "Couldn’t check access", feedback.AlertProps{Type: feedback.Error, Description: d.loadErr.Error(), Selectable: true})
		again("Retry")
		return true
	}
	switch d.access.State {
	case "denied":
		warn("You can't add debug containers to this Pod", "It takes the Kubernetes permission update pods/ephemeralcontainers in the namespace "+d.namespace+".")
		return true
	case "unavailable":
		warn("Debug containers aren't available for this Pod", "")
		return true
	case "check_failed":
		warn("Radar couldn't check whether you can add debug containers", "")
		again("Check again")
		return true
	case "unknown":
		setHint(c, p, "Kubernetes will decide whether to allow update pods/ephemeralcontainers when you confirm.")
	}
	return false
}

// forwardAction is the Port Forward menu of a Pod or a Service.
func (a *App) forwardAction(c *ui.Context, d *detailState) {
	const all = "all"
	pv := d.ports
	var items []overlay.MenuItem
	note := func(s string) { items = append(items, overlay.MenuItem{Key: "note", Label: s, Disabled: true}) }
	switch {
	case pv == nil || !pv.loaded:
		note("Loading…")
	case pv.err != nil:
		note("Could not read the ports")
	case len(pv.ports) == 0:
		note("No declared ports")
	default:
		for i, port := range pv.ports {
			_, on := a.forwardFor(d, port.Port)
			items = append(items, overlay.MenuItem{Key: fmt.Sprint("port", i), Label: portLabel(port), Icon: lucide.Plug(),
				Extra: cond(on, "forwarding", ""), Disabled: on || pv.busy[port.Port]})
		}
	}
	items = append(items, overlay.MenuItem{Key: all, Label: "All forwarding options", Icon: lucide.ArrowRight()})
	was := a.forwardMenu
	chosen := overlay.DropdownMenu(c, &a.forwardMenu, overlay.DropdownMenuProps{Items: items}, func(b ui.Element) {
		a.styleDockAction(c, b, lucide.Plug(), "Port Forward", false, true)
	})
	if a.forwardMenu && !was {
		a.loadPorts()
	}
	if chosen == all {
		a.setTab(tabPorts)
		return
	}
	for i := range len(items) - 1 {
		if pv != nil && i < len(pv.ports) && chosen == fmt.Sprint("port", i) {
			a.startForward(pv.ports[i].Port)
		}
	}
}

// portLabel reads "8080/TCP · http".
func portLabel(p AvailablePort) string {
	s := fmt.Sprintf("%d/%s", p.Port, firstNonEmpty(p.Protocol, "TCP"))
	if p.Name != "" {
		s += " · " + p.Name
	}
	return s
}

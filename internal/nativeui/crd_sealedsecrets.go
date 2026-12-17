package nativeui

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var sealedSecretKinds = map[string]kindView{
	"bitnami.com/sealedsecrets": {status: sealedStatus, cells: sealedCells, sections: sealedSections, live: (*App).sealedSecretLive},
}

func sealedStatus(obj map[string]any) (string, Tone) {
	switch condition(obj, "Synced") {
	case "True":
		return "Synced", ToneHealthy
	case "False":
		return "Not Synced", ToneUnhealthy
	}
	return "Unknown", ToneNeutral
}

// sealedKeys are the names only: the values are encrypted, and stay out.
func sealedKeys(obj map[string]any) []string {
	m, _ := dig(obj, "spec", "encryptedData").(map[string]any)
	return slices.Sorted(maps.Keys(m))
}

func sealedType(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "template", "type"), "Opaque")
}

func sealedCells(obj map[string]any, r *Row, _ time.Time) {
	text, tone := sealedStatus(obj)
	r.cells[colStatus] = badgeCell(text, tone)
	r.cells["keys"] = numCell(int64(len(sealedKeys(obj))))
	r.cells["type"] = plainCell(sealedType(obj))
}

func sealedScope(obj map[string]any) string {
	ann := strMap(obj, "metadata", "annotations")
	for _, s := range []string{"cluster-wide", "namespace-wide"} {
		if ann["sealedsecrets.bitnami.com/"+s] == "true" {
			return s
		}
	}
	return "strict"
}

func sealedSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	text, tone := sealedStatus(obj)
	if tone == ToneUnhealthy {
		c := conditionOf(obj, "Synced")
		out = append(out, issueAlert(tone, "Secret is not synced", cond(str(c, "reason") != "", str(c, "reason")+": ", "")+
			firstNonEmpty(str(c, "message"), "The sealed secret failed to unseal and sync to a Secret.")))
	}
	out = append(out, factSection("Status", toned("Synced", text, cond(tone == ToneNeutral, ToneDegraded, tone)),
		refFact("Target Secret", "Secret", "", str(obj, "metadata", "namespace"), firstNonEmpty(str(obj, "spec", "template", "metadata", "name"), str(obj, "metadata", "name"))),
		kv("Secret Type", sealedType(obj)), kv("Scope", sealedScope(obj)), kv("Observed Gen", val(obj, "status", "observedGeneration"))))
	keys := sealedKeys(obj)
	out = append(out, Section{Title: fmt.Sprintf("Encrypted Keys (%d)", len(keys)), Tags: keys, Note: cond(len(keys) == 0, "No encrypted keys", "")})
	labels, anns := pairs(strMap(obj, "spec", "template", "metadata", "labels")), pairs(strMap(obj, "spec", "template", "metadata", "annotations"))
	if len(labels) > 0 || len(anns) > 0 {
		out = append(out, Section{Title: "Template Metadata", Tags: labels, Lines: anns})
	}
	return out
}

// --- The controller and its keys ---

type sealedKey struct {
	Name      string `json:"name"`
	NotBefore string `json:"notBefore"`
	NotAfter  string `json:"notAfter"`
	Active    bool   `json:"active"`
	NotUsed   bool   `json:"notUsed"`
}

// sealedController is GET /api/sealedsecrets/controller. It never carries key
// material.
type sealedController struct {
	Controller *struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Ready     bool   `json:"ready"`
	} `json:"controller"`
	ControllerState   string      `json:"controllerState"`
	AmbiguousReason   string      `json:"ambiguousReason"`
	AtKubesealDefault bool        `json:"atKubesealDefault"`
	Keys              []sealedKey `json:"keys"`
	KeysState         string      `json:"keysState"`
	KeyOrder          string      `json:"keyOrder"`
	Counts            *struct {
		Total     int  `json:"total"`
		Synced    int  `json:"synced"`
		NotSynced int  `json:"notSynced"`
		Partial   bool `json:"partial"`
	} `json:"counts"`
}

func (s sealedController) loading() bool {
	return s.ControllerState == "loading" || s.KeysState == "loading"
}

type sealedLive struct {
	gen  int
	read loaded[sealedController]
}

const sealedRetry = 3 * time.Second

func (a *App) loadSealedController(d *detailState, v *sealedLive) {
	q := url.Values{"sealedSecretNamespace": {d.namespace}}
	load(a, &v.read, func(ctx context.Context) (sealedController, error) {
		var out sealedController
		err := a.client.do(ctx, http.MethodGet, "/sealedsecrets/controller", q, &out)
		if err == nil && out.loading() {
			// Radar is still reading the Secrets: the keys then appear on their own.
			time.AfterFunc(sealedRetry, func() {
				a.post(func() {
					if a.detail == d && d.live == v && v.read.data.loading() && !v.read.loading {
						a.loadSealedController(d, v)
					}
				})
			})
		}
		return out, err
	})
}

func (a *App) sealedSecretLive(c *ui.Context, _ *palette, d *detailState) {
	v, ok := d.live.(*sealedLive)
	if !ok {
		v = &sealedLive{gen: -1}
		d.live = v
	}
	if v.gen != d.gen {
		v.gen = d.gen
		a.loadSealedController(d, v)
	}
	// An older Radar answers 404: it does not serve this.
	if statusCode(v.read.err) == http.StatusNotFound || !v.read.ok && v.read.err == nil {
		return
	}
	var data *sealedController
	if v.read.ok {
		data = &v.read.data
	}
	a.overviewSection(c.Key("controller"), d, sealedControllerSection(d.read.Resource, data))
}

func sealedDay(s string) string {
	if len(s) < 10 {
		return firstNonEmpty(s, "-")
	}
	return s[:10]
}

func sealedControllerText(ctl *sealedController) string {
	switch ctl.ControllerState {
	case "denied":
		return "No access to the controller's Deployment"
	case "notCollected":
		return "Radar does not collect Deployments where the controller may run"
	case "loading":
		return "Deployments are still loading"
	case "failed":
		return "Radar could not load Deployments"
	case "notWatched":
		return "No sealed-secrets controller serves this namespace"
	case "ambiguous":
		if ctl.AmbiguousReason == "unknownScope" {
			return "Radar can't read which namespaces one of the sealed-secrets controllers serves, so it can't tell which one unseals this namespace"
		}
		return "More than one sealed-secrets controller serves this namespace, so Radar can't tell which one unseals it. A cluster admin can check the controllers' namespace settings"
	}
	return "No sealed-secrets controller found"
}

// sealedControllerSection is what serves the object's namespace; nil means the
// question was not answered.
func sealedControllerSection(obj map[string]any, ctl *sealedController) Section {
	s := Section{Title: "Controller and sealing keys"}
	s.Lines, s.Code = sealedReseal(obj, ctl)
	if ctl == nil {
		s.Note = "Controller status could not be loaded."
		return s
	}
	ref := ctl.Controller
	where := " in the controller's namespace"
	if ref != nil && ref.Namespace != "" {
		where = " in " + ref.Namespace
	}
	if ctl.ControllerState == "ok" && ref != nil {
		s.Fields = append(s.Fields, refFact("Controller", "Deployment", "apps", ref.Namespace, ref.Name),
			toned("State", cond(ref.Ready, "Ready", "Not ready"), cond(ref.Ready, ToneHealthy, ToneUnhealthy)))
	} else {
		s.Fields = append(s.Fields, kv("Controller", sealedControllerText(ctl)))
	}
	if n := ctl.Counts; n != nil {
		text := fmt.Sprintf("%d synced · %d not synced", n.Synced, n.NotSynced)
		if rest := n.Total - n.Synced - n.NotSynced; rest > 0 {
			text += fmt.Sprintf(" · %d without a Synced condition", rest)
		}
		s.Fields = append(s.Fields, kv("SealedSecrets", text+cond(n.Partial, " in namespaces you can list", "")))
	}
	switch ctl.KeysState {
	case "ok":
		if len(ctl.Keys) == 0 {
			s.Note = "No sealing keys found" + where + "."
			return s
		}
		s.Grid = &Grid{Columns: []string{"Sealing key", "Valid from", "Valid until", "Use"}, Badges: map[[2]int]Tone{}}
		for i, k := range ctl.Keys {
			use := cond(k.NotUsed, "Not used", "")
			if k.Active {
				use = "Seals new secrets"
				s.Grid.Badges[[2]int{i, 3}] = ToneHealthy
			}
			s.Grid.Rows = append(s.Grid.Rows, []string{k.Name, sealedDay(k.NotBefore), sealedDay(k.NotAfter), use})
		}
		if ctl.KeyOrder == "unknown" {
			s.Note = "Radar can't read how the controller orders its keys, so it doesn't mark which one seals new secrets."
		}
	case "denied":
		s.Note = "No access to Secrets" + where + ", so the sealing keys are not shown."
	case "loading":
		s.Note = "Sealing keys are still loading."
	case "failed":
		s.Note = "Radar could not load Secrets" + where + ", so the sealing keys are not shown."
	case "notCollected":
		s.Note = "Radar does not collect Secrets" + where + ", so the sealing keys are not shown."
	}
	return s
}

// sealedReseal says how to seal an object again when that can be what is wrong.
// A command is given only where it reaches the controller that serves the
// namespace: sealing for another one fails without a word.
func sealedReseal(obj map[string]any, ctl *sealedController) (lines []string, command string) {
	if condition(obj, "Synced") != "False" ||
		strings.Contains(str(conditionOf(obj, "Synced"), "message"), "already exists and is not managed by SealedSecret") {
		return nil, ""
	}
	if ctl != nil {
		switch ref := ctl.Controller; {
		case ctl.ControllerState == "ok" && ref != nil:
			command = fmt.Sprintf("kubeseal --controller-namespace %s --controller-name %s --fetch-cert", ref.Namespace, ref.Name)
		case ctl.ControllerState == "denied" && ctl.AtKubesealDefault:
			command = "kubeseal --fetch-cert"
		}
	}
	if command == "" {
		return []string{"If it was sealed for another cluster or with a key the controller no longer holds, re-seal it with the current certificate of the sealed-secrets controller that serves this namespace."}, ""
	}
	return []string{"If it was sealed for another cluster or with a key this controller no longer holds, re-seal it: the command below prints the controller's current certificate."}, command
}

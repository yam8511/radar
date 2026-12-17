package nativeui

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	crossPkgGroup = "pkg.crossplane.io"
	crossAPIGroup = "apiextensions.crossplane.io"
)

var crossplaneKinds = map[string]kindView{
	"pkg.crossplane.io/providers":                              {status: crossPackageStatus, cells: crossProviderCells, sections: crossPackageSections("Provider")},
	"pkg.crossplane.io/functions":                              {status: crossPackageStatus, sections: crossPackageSections("Function")},
	"pkg.crossplane.io/configurations":                         {status: crossPackageStatus, sections: crossPackageSections("Configuration")},
	"apiextensions.crossplane.io/compositeresourcedefinitions": {cells: xrdCells, sections: xrdSections},
	"apiextensions.crossplane.io/compositions":                 {cells: compositionCells, sections: compositionSections},
	"apiextensions.crossplane.io/compositionrevisions":         {sections: compositionRevisionSections},
}

func init() { shapeViews = append(shapeViews, crossplaneShape) }

// crossplaneShape recognizes what every Crossplane provider serves under
// plurals of its own.
func crossplaneShape(obj map[string]any) (kindView, bool) {
	switch {
	case crossIsManaged(obj):
		return kindView{status: crossStatus, cells: crossStatusCells, sections: crossManagedSections, ownConditions: true}, true
	case crossIsComposite(obj):
		return kindView{status: crossStatus, cells: crossStatusCells, sections: crossCompositeSections, ownConditions: true, live: crossComposedLive}, true
	case str(obj, "kind") == "ProviderConfig" || str(obj, "kind") == "ClusterProviderConfig" && dig(obj, "spec", "credentials") != nil:
		return kindView{status: crossConfigStatus, cells: crossConfigCells, sections: crossConfigSections, ownConditions: true}, true
	case crossPause(obj) == crossPaused:
		return kindView{status: crossStatus, cells: crossStatusCells, ownConditions: true, sections: func(obj map[string]any, _ time.Time) []Section {
			return infraShown(append(append([]Section{crossPauseNotice(obj)}, genericSections(crossUnpaused(obj))...), crossConditions(obj))...)
		}}, true
	}
	return kindView{}, false
}

func crossIsManaged(obj map[string]any) bool {
	return dig(obj, "spec", "providerConfigRef") != nil || dig(obj, "spec", "crossplane", "providerConfigRef") != nil
}

// crossIsClaim is whether a v1 claim stands for a composite of its own.
func crossIsClaim(obj map[string]any) bool {
	return !crossIsManaged(obj) && dig(obj, "spec", "resourceRef") != nil && dig(obj, "spec", "compositionRef") != nil
}

func crossIsComposite(obj map[string]any) bool {
	if crossIsManaged(obj) {
		return false
	}
	_, v1 := dig(obj, "spec", "resourceRefs").([]any)
	_, v2 := dig(obj, "spec", "crossplane", "resourceRefs").([]any)
	return v1 || v2 || crossIsClaim(obj)
}

// crossSpec is a field Crossplane v2 keeps under spec.crossplane and v1
// right under spec.
func crossSpec(obj map[string]any, path ...string) any {
	if v := dig(obj, append([]string{"spec", "crossplane"}, path...)...); v != nil {
		return v
	}
	return dig(obj, append([]string{"spec"}, path...)...)
}

// --- Pausing ---

const (
	crossPauseAsked = "requested"
	crossPaused     = "acknowledged"
)

func crossPauseAnnotated(obj map[string]any) bool {
	return strMap(obj, "metadata", "annotations")["crossplane.io/paused"] == "true"
}

// crossExpectedPause is whether a condition only says what the pause
// annotation asked for.
func crossExpectedPause(obj, c map[string]any) bool {
	return crossPauseAnnotated(obj) && str(c, "type") == "Synced" && str(c, "status") == "False" && str(c, "reason") == "ReconcilePaused"
}

func crossPause(obj map[string]any) string {
	if !crossPauseAnnotated(obj) {
		return ""
	}
	for _, c := range list(obj, "status", "conditions") {
		if crossExpectedPause(obj, c) {
			return crossPaused
		}
	}
	return crossPauseAsked
}

// crossUnpaused is the object without the condition its pause explains.
func crossUnpaused(obj map[string]any) map[string]any {
	if crossPause(obj) != crossPaused {
		return obj
	}
	var kept []any
	for _, c := range list(obj, "status", "conditions") {
		if !crossExpectedPause(obj, c) {
			kept = append(kept, c)
		}
	}
	out := maps.Clone(obj)
	status, _ := obj["status"].(map[string]any)
	status = maps.Clone(status)
	status["conditions"] = kept
	out["status"] = status
	return out
}

func crossPauseText(state string) string {
	switch state {
	case crossPaused:
		return "This resource's controller last reported reconciliation paused. Changes are deferred while paused. Readiness and errors are last reported."
	case crossPauseAsked:
		return "The pause annotation is set for this resource; the recorded conditions do not confirm the pause. Changes may be deferred while paused. Readiness and errors are last reported."
	}
	return ""
}

func crossPauseNotice(obj map[string]any) Section {
	state := crossPause(obj)
	if state == "" {
		return Section{}
	}
	if str(obj, "metadata", "deletionTimestamp") != "" {
		return alertSection(ToneDegraded, "Deletion has been requested. Paused reconciliation may defer this resource’s controller cleanup.", crossPauseText(state))
	}
	return alertSection(ToneNeutral, cond(state == crossPaused, "Reconciliation paused", "Pause requested"), crossPauseText(state))
}

func crossConditions(obj map[string]any) Section {
	return infraConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		return ToneNeutral, crossExpectedPause(obj, c)
	})
}

// --- Status ---

// crossElse is what a kind outside Crossplane's own shapes reports besides
// its pause, when that is a problem.
func crossElse(obj map[string]any) (listCell, bool) {
	if crossIsManaged(obj) || crossIsComposite(obj) || crossPause(obj) != crossPaused {
		return listCell{}, false
	}
	s := genericStatus(crossUnpaused(obj))
	return s, s.badge && s.tone >= ToneDegraded
}

func crossStatus(obj map[string]any) (string, Tone) {
	if str(obj, "metadata", "deletionTimestamp") != "" {
		return "Terminating", ToneDegraded
	}
	if s, ok := crossElse(obj); ok {
		return s.text, s.tone
	}
	ready, synced := conditionOf(obj, "Ready"), conditionOf(obj, "Synced")
	switch {
	case ready == nil && synced == nil:
		return "Pending", ToneNeutral
	case crossUnsynced(obj):
		return cond(str(synced, "reason") == "ReconcilePaused", "ReconcilePaused", "Out of sync"), ToneDegraded
	case str(ready, "status") == "False":
		return firstNonEmpty(str(ready, "reason"), "Not ready"), ToneUnhealthy
	case crossPause(obj) == crossPaused:
		return cond(str(ready, "status") == "True", "Ready (reported)", "Readiness unknown"), ToneNeutral
	case str(ready, "status") == "True" && str(synced, "status") == "True":
		return "Ready", ToneHealthy
	case str(ready, "status") == "Unknown" || str(synced, "status") == "Unknown":
		return "Provisioning", ToneDegraded
	}
	return "Unknown", ToneNeutral
}

func crossUnsynced(obj map[string]any) bool {
	synced := conditionOf(obj, "Synced")
	return str(synced, "status") == "False" && !crossExpectedPause(obj, synced)
}

// crossReason is what stands behind a status that is not good.
func crossReason(obj map[string]any) string {
	if s, ok := crossElse(obj); ok {
		return s.tip
	}
	ready, synced := conditionOf(obj, "Ready"), conditionOf(obj, "Synced")
	if crossExpectedPause(obj, synced) {
		synced = nil
	}
	for _, key := range []string{"message", "reason"} {
		for _, c := range []map[string]any{synced, ready} {
			if c != nil && str(c, "status") != "True" && str(c, key) != "" {
				return str(c, key)
			}
		}
	}
	return ""
}

func crossStatusCells(obj map[string]any, r *Row, _ time.Time) {
	cell := badgeCell(crossStatus(obj)).tipped(crossReason(obj))
	if state := crossPause(obj); state != "" {
		cell = cell.withSub(cond(state == crossPaused, "Paused", "Pause requested"))
		cell.tip = firstNonEmpty(cell.tip, crossPauseText(state))
	}
	r.cells[colStatus] = cell
}

func crossProblem(obj map[string]any) Section {
	title, tone := crossStatus(obj)
	reason := crossReason(obj)
	if reason == "" || tone != ToneUnhealthy && !crossUnsynced(obj) || str(obj, "metadata", "deletionTimestamp") != "" {
		return Section{}
	}
	return issueAlert(tone, title, reason)
}

// --- Managed Resources ---

func crossManagedSections(obj map[string]any, _ time.Time) []Section {
	group := infraGroupOf(str(obj, "apiVersion"))
	ns := str(obj, "metadata", "namespace")
	policies := Field{Label: "Management Policies"}
	if raw, _ := crossSpec(obj, "managementPolicies").([]any); len(raw) > 0 {
		policies.Value = plainValue(raw)
	}
	composed := Section{}
	if owner := crossController(obj); owner != nil {
		kind := str(owner, "kind")
		composed = factSection("Composed By", refFact(kind, kind, infraGroupOf(str(owner, "apiVersion")), ns, str(owner, "name")),
			kv("API Version", str(owner, "apiVersion")))
	}
	provider := Section{}
	if ref, _ := crossSpec(obj, "providerConfigRef").(map[string]any); str(ref, "name") != "" {
		kind := str(ref, "kind")
		cfgGroup := firstNonEmpty(infraGroupOf(str(ref, "apiVersion")), crossProviderGroup(group))
		provider = factSection("Provider",
			refFact("ProviderConfig", firstNonEmpty(kind, "ProviderConfig"), cfgGroup, cond(kind == "ClusterProviderConfig", "", ns), str(ref, "name")), kv("Kind", kind))
	}
	return infraShown(crossPauseNotice(obj), crossProblem(obj),
		factSection("Managed Resource", kv("Kind", infraDash(obj, "kind")), kv("API Group", orDefault(group, "-")),
			kv("External Name", strMap(obj, "metadata", "annotations")["crossplane.io/external-name"]), policies,
			kv("Deletion Policy", jsonText(crossSpec(obj, "deletionPolicy")))),
		composed, provider,
		crossNested("Spec — forProvider", "forProvider", dig(obj, "spec", "forProvider")),
		crossNested("Status — atProvider", "atProvider", dig(obj, "status", "atProvider")),
		crossConditions(obj))
}

// crossProviderGroup is where a provider family keeps its ProviderConfig:
// s3.aws.upbound.io resources use the one of aws.upbound.io.
func crossProviderGroup(group string) string {
	for _, base := range []string{".upbound.io", ".crossplane.io"} {
		head, ok := strings.CutSuffix(group, base)
		if !ok {
			continue
		}
		head = strings.TrimSuffix(head, ".m")
		name := head[strings.LastIndex(head, ".")+1:]
		return name + cond(strings.HasSuffix(group, ".m"+base), ".m", "") + base
	}
	return group
}

func crossNested(title, name string, v any) Section {
	if v == nil {
		return Section{}
	}
	return Section{Title: title, Nested: []Nested{{Name: name, Value: v}}}
}

// crossController is the composite an object belongs to: its controller, or
// its first owner.
func crossController(obj map[string]any) map[string]any {
	owners := list(obj, "metadata", "ownerReferences")
	for _, o := range owners {
		if dig(o, "controller") == true {
			return o
		}
	}
	if len(owners) > 0 && str(owners[0], "kind") != "" && str(owners[0], "name") != "" {
		return owners[0]
	}
	return nil
}

// --- Composites and claims ---

func crossCompositeSections(obj map[string]any, _ time.Time) []Section {
	at := func(path ...string) string { return jsonText(crossSpec(obj, path...)) }
	bound := Field{Label: "Bound Composite"}
	if crossIsClaim(obj) {
		ref, _ := dig(obj, "spec", "resourceRef").(map[string]any)
		bound = refFact("Bound Composite", str(ref, "kind"), infraGroupOf(str(ref, "apiVersion")), str(ref, "namespace"), str(ref, "name"))
	}
	return infraShown(crossPauseNotice(obj), crossProblem(obj),
		factSection(cond(crossIsClaim(obj), "Claim", "Composite Resource"),
			refFact("Composition", "Composition", crossAPIGroup, "", at("compositionRef", "name")),
			refFact("Composition Revision", "CompositionRevision", crossAPIGroup, "", at("compositionRevisionRef", "name")),
			kv("Update Policy", at("compositionUpdatePolicy")), bound),
		crossConditions(obj))
}

// crossComposedRefs are what a composite was composed into. In a namespaced
// one the references leave the namespace out, and it is their own.
func crossComposedRefs(obj map[string]any) []Ref {
	raw, _ := crossSpec(obj, "resourceRefs").([]any)
	var out []Ref
	for _, v := range raw {
		m, _ := v.(map[string]any)
		if str(m, "kind") == "" || str(m, "name") == "" {
			continue
		}
		out = append(out, Ref{Kind: str(m, "kind"), Group: infraGroupOf(str(m, "apiVersion")), Name: str(m, "name"),
			Namespace: firstNonEmpty(str(m, "namespace"), str(obj, "metadata", "namespace"))})
	}
	return out
}

type crossComposedRow struct {
	ref    Ref
	status string
	tone   Tone
	tip    string
	pause  string
}

type crossComposed struct {
	rows []crossComposedRow
	// note is why the bound composite of a claim could not be read.
	note string
}

// crossComposedLive lists the composed resources with the status of each,
// which only they know. A claim names just its composite, and the composite
// the resources.
func crossComposedLive(a *App, c *ui.Context, _ *palette, d *detailState) {
	obj := d.read.Resource
	// The catalog belongs to the UI thread, so the read gets its own copy.
	catalog := a.catalog
	st := infraRead(a, d, func(ctx context.Context) (crossComposed, error) { return a.readComposed(ctx, catalog, obj), nil })
	refs := crossComposedRefs(obj)
	if st.ok {
		refs = nil
		for _, r := range st.data.rows {
			refs = append(refs, r.ref)
		}
	}
	s := Section{Title: "Composed Resources"}
	switch {
	case len(refs) > 0:
		s.Title += fmt.Sprintf(" (%d)", len(refs))
	case !st.ok && crossIsClaim(obj):
		s.Note = "Loading composed resources from the bound composite…"
	case st.data.note != "":
		s.Note = st.data.note
	default:
		s.Note = "No composed resources yet — the composition has not produced any managed resources."
	}
	own := str(obj, "metadata", "namespace")
	g := &Grid{Columns: []string{"Kind", "Name", "Status", "Detail"}, ToneCol: -1, Links: map[[2]int]Ref{}, Badges: map[[2]int]Tone{}}
	for i, ref := range refs {
		row := crossComposedRow{ref: ref, status: "…"}
		if st.ok {
			row = st.data.rows[i]
		}
		name := ref.Name
		if ref.Namespace != "" && ref.Namespace != own {
			name += " (" + ref.Namespace + ")"
		}
		detail := row.tip
		if row.pause != "" {
			detail = strings.TrimSpace(cond(row.pause == crossPaused, "Paused. ", "Pause requested. ") + detail)
		}
		g.Rows = append(g.Rows, []string{ref.Kind, name, row.status, detail})
		g.Links[[2]int{i, 1}] = ref
		g.Badges[[2]int{i, 2}] = row.tone
	}
	s.Grid = g
	a.overviewSection(c, d, s)
}

func (a *App) readComposed(ctx context.Context, catalog Catalog, obj map[string]any) crossComposed {
	var out crossComposed
	if crossIsClaim(obj) {
		ref, _ := dig(obj, "spec", "resourceRef").(map[string]any)
		bound := Ref{Kind: str(ref, "kind"), Group: infraGroupOf(str(ref, "apiVersion")), Namespace: str(ref, "namespace"), Name: str(ref, "name")}
		if bound.Kind == "" || bound.Name == "" {
			return out
		}
		xr, _, err := a.readByRef(ctx, catalog, bound)
		switch {
		case statusCode(err) == http.StatusNotFound:
			out.note = "The bound composite (" + bound.Name + ") referenced by this claim was not found — it may not have been created yet, or you may not have permission to read it."
		case err != nil:
			out.note = "Couldn't read the bound composite (" + bound.Name + "): " + err.Error()
		}
		if err != nil {
			return out
		}
		obj = xr
	}
	refs := crossComposedRefs(obj)
	out.rows = make([]crossComposedRow, len(refs))
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, ref := range refs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			out.rows[i] = a.readComposedRow(ctx, catalog, ref)
		})
	}
	wg.Wait()
	return out
}

func (a *App) readComposedRow(ctx context.Context, catalog Catalog, ref Ref) crossComposedRow {
	row := crossComposedRow{ref: ref}
	obj, item, err := a.readByRef(ctx, catalog, ref)
	switch {
	case statusCode(err) == http.StatusNotFound:
		row.status = "missing"
		return row
	case err != nil:
		// Any other failure leaves the status open; it does not say the
		// resource is absent.
		row.status, row.tone, row.tip = "error", ToneUnhealthy, err.Error()
		return row
	}
	row.status, row.tone = statusFor(item, obj)
	row.status = orDefault(row.status, "-")
	if state := crossPause(obj); state == crossPaused || state != "" && (crossIsManaged(obj) || crossIsComposite(obj)) {
		row.pause = state
	}
	return row
}

func (a *App) readByRef(ctx context.Context, catalog Catalog, ref Ref) (map[string]any, KindItem, error) {
	item, ok := catalog.ForRef(ref.Kind, ref.Group)
	if !ok {
		return nil, item, fmt.Errorf("the cluster does not serve %s in %s", ref.Kind, ref.Group)
	}
	ns := cond(item.Cluster, "", ref.Namespace)
	r, err := a.client.GetResource(ctx, item.Resource, item.Group, ns, ref.Name)
	return r.Resource, item, err
}

// --- ProviderConfigs ---

func crossConfigStatus(obj map[string]any) (string, Tone) {
	users := n64(obj, "status", "users")
	ready := conditionOf(obj, "Ready")
	switch {
	case str(obj, "metadata", "deletionTimestamp") != "":
		return "Terminating", ToneDegraded
	case str(ready, "status") == "False":
		return firstNonEmpty(str(ready, "reason"), "Not ready"), ToneUnhealthy
	case users > 0:
		return fmt.Sprintf("%d in use", users), ToneHealthy
	}
	return "Idle", ToneNeutral
}

func crossConfigCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(crossConfigStatus(obj)).tipped(crossReason(obj))
}

func crossConfigSections(obj map[string]any, _ time.Time) []Section {
	source := infraDash(obj, "spec", "credentials", "source")
	status, tone := crossConfigStatus(obj)
	none, secret := Section{}, Section{}
	if source == "None" {
		none = alertSection(ToneNeutral, "No credentials configured",
			"This ProviderConfig has credentials.source set to None — only useful for providers that auto-discover credentials (e.g. in-cluster K8s, IRSA).")
	}
	users := Field{Label: "In Use By"}
	if n, ok := num(obj, "status", "users"); ok {
		users.Value = plural(int(n), "resource", "resources")
	}
	if ref, _ := dig(obj, "spec", "credentials", "secretRef").(map[string]any); ref != nil {
		secret = factSection("Credentials Secret",
			refFact("Secret", "Secret", "", firstNonEmpty(str(ref, "namespace"), str(obj, "metadata", "namespace")), str(ref, "name")),
			kv("Namespace", str(ref, "namespace")), infraMono("Key", str(ref, "key")))
	}
	return infraShown(none,
		factSection("ProviderConfig", kv("API Group", orDefault(infraGroupOf(str(obj, "apiVersion")), "-")), kv("Credentials Source", source), users,
			toned("Status", status, tone)),
		secret, crossNested("Spec", "spec", obj["spec"]), crossConditions(obj))
}

// --- Packages ---

func crossPackageStatus(obj map[string]any) (string, Tone) {
	installed, healthy := conditionOf(obj, "Installed"), conditionOf(obj, "Healthy")
	switch {
	case str(obj, "metadata", "deletionTimestamp") != "":
		return "Terminating", ToneDegraded
	case str(installed, "status") == "False":
		return firstNonEmpty(str(installed, "reason"), "Install failed"), ToneUnhealthy
	case str(healthy, "status") == "False":
		return firstNonEmpty(str(healthy, "reason"), "Unhealthy"), ToneDegraded
	case str(installed, "status") == "True" && str(healthy, "status") == "True":
		return "Healthy", ToneHealthy
	case str(installed, "status") == "True":
		return "Installed", ToneDegraded
	}
	return "Pending", ToneNeutral
}

func crossProviderCells(obj map[string]any, r *Row, _ time.Time) {
	tip := ""
	for _, typ := range []string{"Installed", "Healthy"} {
		if c := conditionOf(obj, typ); tip == "" && c != nil && str(c, "status") != "True" {
			tip = firstNonEmpty(str(c, "message"), str(c, "reason"))
		}
	}
	r.cells[colStatus] = badgeCell(crossPackageStatus(obj)).tipped(tip)
	pkg, rev := str(obj, "spec", "package"), str(obj, "status", "currentRevision")
	r.cells["package"] = plainCell(pkg).tipped(pkg).inMono()
	r.cells["revision"] = plainCell(rev).tipped(rev).inMono()
}

func crossPackageSections(kind string) func(map[string]any, time.Time) []Section {
	return func(obj map[string]any, _ time.Time) []Section {
		installed, healthy := conditionOf(obj, "Installed"), conditionOf(obj, "Healthy")
		alert := Section{}
		switch {
		case str(installed, "status") == "False":
			alert = alertSection(ToneUnhealthy, kind+" install failed", firstNonEmpty(str(installed, "message"), str(installed, "reason"), "Package failed to install."))
		case str(installed, "status") == "True" && str(healthy, "status") == "False":
			alert = alertSection(ToneDegraded, kind+" unhealthy",
				firstNonEmpty(str(healthy, "message"), str(healthy, "reason"), kind+" package is installed but its controller is not healthy."))
		}
		status, tone := crossPackageStatus(obj)
		skip := Field{Label: "Skip Dependency Resolution"}
		if v, ok := dig(obj, "spec", "skipDependencyResolution").(bool); ok {
			skip.Value = yesNo(v)
		}
		deps := Section{}
		for _, dep := range list(obj, "spec", "dependsOn") {
			card := Card{Badge: "Unknown", Title: "-"}
			for _, t := range []string{"configuration", "function", "provider"} {
				if name := str(dep, t); name != "" {
					card.Badge, card.Title = capital(t), name
				}
			}
			if v := str(dep, "version"); v != "" {
				card.Sub = "version: " + v
			}
			deps.Cards = append(deps.Cards, card)
		}
		deps.Title = fmt.Sprintf("Dependencies (%d)", len(deps.Cards))
		var installs [][]string
		refs := list(obj, "status", "objectRefs")
		for _, ref := range refs {
			installs = append(installs, []string{firstNonEmpty(str(ref, "kind"), "Unknown"), str(ref, "name"), str(ref, "apiVersion")})
		}
		grid := infraGrid(fmt.Sprintf("Installed Resources (%d)", len(refs)), []string{"Kind", "Name", "API Version"}, installs)
		return []Section{alert,
			factSection(kind, infraMono("Package", infraDash(obj, "spec", "package")), kv("Pull Policy", str(obj, "spec", "packagePullPolicy")),
				kv("Revision Activation", str(obj, "spec", "revisionActivationPolicy")), kv("Revision History Limit", val(obj, "spec", "revisionHistoryLimit")),
				skip, toned("Status", status, tone)),
			factSection("Revision", infraMono("Current Revision", str(obj, "status", "currentRevision")), infraMono("Current Identifier", str(obj, "status", "currentIdentifier"))),
			factSection("Runtime Config", refFact("Name", "DeploymentRuntimeConfig", crossPkgGroup, "", str(obj, "spec", "runtimeConfigRef", "name"))),
			deps, grid}
	}
}

// --- Composite Resource Definitions ---

func xrdCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["kind"] = plainCell(str(obj, "spec", "names", "kind")).inMono()
	r.cells["claim"] = plainCell(str(obj, "spec", "claimNames", "kind")).inMono()
}

func xrdSections(obj map[string]any, _ time.Time) []Section {
	established, offered := conditionOf(obj, "Established"), conditionOf(obj, "Offered")
	claim := dig(obj, "spec", "claimNames") != nil
	broken, unoffered := Section{}, Section{}
	if str(established, "status") == "False" {
		broken = alertSection(ToneUnhealthy, "XRD Not Established",
			firstNonEmpty(str(established, "message"), str(established, "reason"), "The XRD has not produced a CRD. Check schema validity."))
	}
	if str(offered, "status") == "False" && claim {
		unoffered = alertSection(ToneDegraded, "Claim Not Offered",
			firstNonEmpty(str(offered, "message"), str(offered, "reason"), "Claim CRD has not been produced from the claimNames spec."))
	}
	names := func(label, key, of string) Field { return infraMono(label, str(obj, "spec", of, key)) }
	scope := Field{Label: "Scope"}
	if s := str(obj, "spec", "scope"); s != "" {
		scope = toned("Scope", s, ToneNeutral)
	}
	versions := Section{}
	for _, v := range list(obj, "spec", "versions") {
		card := Card{Title: str(v, "name")}
		for _, flag := range []string{"served", "referenceable", "deprecated"} {
			if dig(v, flag) == true {
				card.Tags = append(card.Tags, flag)
			}
		}
		if dig(v, "deprecated") == true {
			card.Badge, card.Tone = "deprecated", ToneDegraded
			card.Tags = card.Tags[:len(card.Tags)-1]
		}
		if w := str(v, "deprecationWarning"); w != "" {
			card.Lines = []string{w}
		}
		versions.Cards = append(versions.Cards, card)
	}
	versions.Title = fmt.Sprintf("Versions (%d)", len(versions.Cards))
	composition := Section{}
	byDefault, enforced := str(obj, "spec", "defaultCompositionRef", "name"), str(obj, "spec", "enforcedCompositionRef", "name")
	if byDefault != "" || enforced != "" {
		composition = factSection("Composition", refFact("Default", "Composition", crossAPIGroup, "", byDefault),
			refFact("Enforced", "Composition", crossAPIGroup, "", enforced), kv("Default Delete Policy", str(obj, "spec", "defaultCompositeDeletePolicy")))
	}
	keys := texts(obj, "spec", "connectionSecretKeys")
	return []Section{broken, unoffered,
		factSection("Generated CR", names("Kind", "kind", "names"), names("Plural", "plural", "names"), names("Singular", "singular", "names"),
			names("List Kind", "listKind", "names"), infraMono("Group", str(obj, "spec", "group")), scope),
		factSection("Claim (v1)", names("Kind", "kind", "claimNames"), names("Plural", "plural", "claimNames"), names("Singular", "singular", "claimNames")),
		versions, composition, infraTags(fmt.Sprintf("Connection Secret Keys (%d)", len(keys)), keys)}
}

// --- Compositions ---

func compositionMode(obj map[string]any) string {
	return firstNonEmpty(str(obj, "spec", "mode"), "Resources")
}

func compositionCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells["composite"] = plainCell(str(obj, "spec", "compositeTypeRef", "kind")).inMono()
	r.cells["mode"] = plainCell(compositionMode(obj))
	steps := len(list(obj, "spec", "pipeline"))
	r.cells["functions"] = cond(steps > 0, numCell(int64(steps)), plainCell(""))
}

func compositionRevisionSections(obj map[string]any, now time.Time) []Section {
	source := factSection("Source Composition",
		refFact("Composition", "Composition", crossAPIGroup, "", strMap(obj, "metadata", "labels")["crossplane.io/composition-name"]))
	if len(source.Fields) > 0 {
		source.Fields = append(source.Fields, nonEmpty(compositionRevision(obj))...)
	}
	return append([]Section{source}, compositionSections(obj, now)...)
}

func compositionRevision(obj map[string]any) Field {
	rev := val(obj, "spec", "revision")
	return kv("Revision", cond(rev != "", "#"+rev, ""))
}

func compositionSections(obj map[string]any, _ time.Time) []Section {
	mode := compositionMode(obj)
	steps, templates := list(obj, "spec", "pipeline"), list(obj, "spec", "resources")
	alert, body := Section{}, Section{}
	switch {
	case mode == "Pipeline" && len(steps) == 0:
		alert = alertSection(ToneDegraded, "Empty pipeline",
			"This Composition runs in Pipeline mode but has no functions configured. It will produce no composed resources.")
	case mode != "Pipeline" && len(templates) == 0:
		alert = alertSection(ToneDegraded, "No composed resources", "This Composition has no resource templates and is not in Pipeline mode.")
	case mode == "Pipeline":
		body.Title = "Pipeline (" + plural(len(steps), "step", "steps") + ")"
		for i, step := range steps {
			card := Card{Title: fmt.Sprintf("#%d %s", i+1, firstNonEmpty(str(step, "step"), "(unnamed step)")), Fields: nonEmpty(
				refFact("Function", "Function", crossPkgGroup, "", str(step, "functionRef", "name")),
				infraMono("Input Kind", str(step, "input", "kind")), infraMono("Input API", str(step, "input", "apiVersion")))}
			body.Cards = append(body.Cards, card)
			if input := step["input"]; input != nil {
				body.Nested = append(body.Nested, Nested{Name: fmt.Sprintf("#%d input", i+1), Value: input})
			}
		}
	default:
		body.Title = fmt.Sprintf("Resources (%d)", len(templates))
		for i, t := range templates {
			card := Card{Title: firstNonEmpty(str(t, "name"), fmt.Sprintf("resource-%d", i)), Badge: firstNonEmpty(str(t, "base", "kind"), "Unknown"), Sub: str(t, "base", "apiVersion")}
			if n := len(list(t, "patches")); n > 0 {
				card.Lines = []string{plural(n, "patch", "patches")}
			}
			body.Cards = append(body.Cards, card)
		}
	}
	apiVersion, kind := str(obj, "spec", "compositeTypeRef", "apiVersion"), str(obj, "spec", "compositeTypeRef", "kind")
	definition := Field{Label: "Backed by XRD"}
	if kind != "" {
		// The definition is named after the plural, which only it knows; the
		// English one is what nearly all of them use.
		definition = refFact("Backed by XRD", "CompositeResourceDefinition", crossAPIGroup, "", crossPluralOf(kind)+"."+infraGroupOf(apiVersion))
	}
	return []Section{alert,
		factSection("Composition", compositionRevision(obj), toned("Mode", mode, ToneNeutral), infraMono("Composite Kind", kind), infraMono("API Version", apiVersion),
			kv("Connection Secret Namespace", str(obj, "spec", "writeConnectionSecretsToNamespace")), definition),
		body,
		factSection("Connection Store", kv("StoreConfig", str(obj, "spec", "publishConnectionDetailsWithStoreConfigRef", "name")))}
}

func crossPluralOf(kind string) string {
	k := strings.ToLower(kind)
	switch {
	case strings.HasSuffix(k, "s"), strings.HasSuffix(k, "x"), strings.HasSuffix(k, "ch"), strings.HasSuffix(k, "sh"), strings.HasSuffix(k, "z"):
		return k + "es"
	case len(k) > 1 && strings.HasSuffix(k, "y") && !strings.Contains("aeiou", k[len(k)-2:len(k)-1]):
		return k[:len(k)-1] + "ies"
	}
	return k + "s"
}

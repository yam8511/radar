package nativeui

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// The web's RestrictedState (packages/k8s-ui/src/components/ui/RestrictedState.tsx):
// what a kind's list says in place of its rows when the answer is access,
// not an empty cluster. It never claims why a check failed; it states the
// fact and hands over something to forward to a cluster admin.

const (
	restrictRBAC          = "rbac_denied"
	restrictUnavailable   = "unavailable"
	restrictSecretsPolicy = "secrets-disabled-by-policy"
	restrictSecretsManual = "secrets-manual-no-access"
)

// accessHelp is the state of the access screen: which kind's grant request
// is unfolded, and when it was copied.
type accessHelp struct {
	open     string
	copiedOf string
	copiedAt time.Time
}

// The same Copied span as the web's RestrictedState, which is longer than
// its quick copy buttons'.
const accessCopiedFor = 2 * time.Second

var rbacResourceName = regexp.MustCompile(`^[a-z0-9.-]+$`)

// rbacRequest is the ClusterRole and ClusterRoleBinding granting read access
// to one kind. RBAC wants the lowercase plural: anything else (a Kind a CRD
// link carries before discovery names its plural) becomes a placeholder the
// admin fills in, as a grant of the wrong name grants nothing.
func rbacRequest(group, resource string) string {
	if !rbacResourceName.MatchString(resource) {
		resource = "<resource>"
	}
	role := "radar-read-" + resource
	if resource == "<resource>" {
		role = "radar-read-access"
	}
	return strings.Join([]string{
		"apiVersion: rbac.authorization.k8s.io/v1",
		"kind: ClusterRole",
		"metadata:",
		"  name: " + role,
		"rules:",
		`  - apiGroups: ["` + group + `"]`,
		`    resources: ["` + resource + `"]`,
		`    verbs: ["get", "list", "watch"]`,
		"---",
		"apiVersion: rbac.authorization.k8s.io/v1",
		"kind: ClusterRoleBinding",
		"metadata:",
		"  name: " + role,
		"roleRef:",
		"  apiGroup: rbac.authorization.k8s.io",
		"  kind: ClusterRole",
		"  name: " + role,
		"subjects:",
		"  - kind: Group        # or User / ServiceAccount",
		"    name: <your-identity>",
		"    apiGroup: rbac.authorization.k8s.io",
	}, "\n")
}

// userTokenRequired is a 403 that asks for the person's own sign-in rather
// than reporting their RBAC.
func userTokenRequired(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusForbidden || len(ae.Body) == 0 {
		return false
	}
	var body struct {
		Reason string `json:"reason"`
	}
	return json.Unmarshal(ae.Body, &body) == nil && body.Reason == "user_token_required"
}

// listAccess is the inputs of the web's choice between the rows, the access
// screen and the other empty states.
type listAccess struct {
	coreSecret bool
	collection string // capabilities' secretCollection
	liveRead   bool   // Radar reads Secrets live as the caller when it does not collect them
	status     int    // the list read's HTTP status, 0 for none
	tokenAsk   bool   // the 403 asks for the person's own sign-in
	code       string // the list read's error code
	failed     bool   // the list read failed
	answered   bool   // the list read answered with a list, even an empty one
	hasRows    bool
	forbidden  bool   // the counts list the kind as one the caller may not see
	reason     string // the counts' reason for it
	notTaken   bool   // the answer's coverage says Radar does not collect the kind
}

// restriction is ResourcesView's: whether the access screen stands in for
// the rows, and its reason.
func (l listAccess) restriction() (string, bool) {
	offByPolicy := l.coreSecret && l.collection == "disabled-by-policy"
	policyNotice := offByPolicy && (!l.liveRead || l.code == "radar_kind_not_collected") || l.coreSecret && l.notTaken
	if policyNotice && !l.hasRows {
		return restrictSecretsPolicy, true
	}
	readLive := offByPolicy && l.liveRead && !l.failed && l.answered
	// The counts come from the cache, which holds no Secrets Radar reads
	// live: their entry is not the caller's answer.
	countedLive := l.coreSecret && l.liveRead && l.collection == "disabled-by-policy"
	forbidden := l.status == http.StatusForbidden && !l.tokenAsk ||
		!l.hasRows && !l.failed && !readLive && l.forbidden && !countedLive
	if !forbidden {
		return "", false
	}
	switch {
	case offByPolicy && l.liveRead:
		return restrictRBAC, true
	case l.coreSecret && l.collection == "manual" && l.reason == restrictUnavailable:
		return restrictSecretsManual, true
	}
	return l.reason, true
}

func (a *App) listRestriction(item KindItem) (string, bool) {
	key := countKey(item.Kind, item.Group)
	in := listAccess{
		coreSecret: item.Kind == "Secret" && item.Group == "",
		status:     statusCode(a.listErr),
		tokenAsk:   userTokenRequired(a.listErr),
		code:       errorCode(a.listErr),
		failed:     a.listErr != nil,
		answered:   a.list.Items != nil,
		hasRows:    len(a.list.Items) > 0,
		forbidden:  a.shell.countsForbidden[key],
		reason:     a.shell.countsReasons[key],
		notTaken:   a.secretsOff(),
	}
	if caps := a.capsFor(""); caps != nil {
		in.collection, in.liveRead = caps.SecretCollection, caps.Features.SecretLiveRead
	}
	return in.restriction()
}

// restrictedState draws the access screen for a kind, filling the room and
// scrolling once the grant request is unfolded in a short window.
func (a *App) restrictedState(c *ui.Context, p *palette, item KindItem, reason string) {
	box := ui.Scroll(c.Key("access")).Grow(1).Basis(0).MinHeight(0)
	room := box.LayoutBounds()
	box.Children(func() {
		ui.Column(c).MinHeight(room.H).Justify(ui.Center).AlignItems(ui.Center).Padding(24).Children(func() {
			ui.Icon(c, lucide.Shield()).FontSize(32).TextColor(p.Warning).MarginBottom(8)
			text := func(title, body string) {
				ui.Text(c, title).FontSize(14).FontWeight(500).TextColor(p.Text2).Wrap().MaxWidth(448).TextAlign(ui.Center)
				ui.Text(c, body).FontSize(13).LineHeight(1.45).TextColor(p.Text3).Wrap().MaxWidth(448).TextAlign(ui.Center).MarginTop(4).Selectable()
			}
			kind := item.Kind
			switch reason {
			case restrictSecretsPolicy:
				text("Secrets aren't collected on this cluster", "A cluster admin turned off Radar's access to Secrets (rbac.secretAccess: none).")
			case restrictSecretsManual:
				text("Radar has no access to Secrets here", "A cluster admin chooses the namespaces Radar may read Secrets in (rbac.secretAccess: manual), and it can't read them in any. To show them, grant Radar's ServiceAccount get, list and watch on Secrets in those namespaces. Radar picks the change up within 5 minutes.")
			case restrictUnavailable:
				text(kind+" isn't available here", "Radar can't read "+kind+" resources in this cluster — the type may not be installed, or read access isn't granted to Radar's ServiceAccount (some kinds, like RBAC objects and Secrets, are off unless enabled in the Radar chart). Granting your own identity access won't surface it.")
			default:
				text("You don't have access to "+kind, "Your Kubernetes RBAC doesn't allow listing "+kind+" resources in this cluster. This isn't an empty cluster — Radar is hiding what your identity can't read.")
				a.accessRequest(c, p, item, room.W-48)
			}
		})
	})
}

// accessRequest is "How to get access" and the grant it unfolds.
func (a *App) accessRequest(c *ui.Context, p *palette, item KindItem, width float32) {
	h := &a.lst.access
	open := h.open == item.ID()
	ui.Column(c.Key("request")).MarginTop(12).Width(cond(width > 0, min(448, width), 448)).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("how")).Label("How to get access").Row().Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
		fg := cond(b.Hovered(), p.Text, p.Text2)
		b.Children(func() {
			ui.Icon(c, cond(open, lucide.ChevronDown(), lucide.ChevronRight())).FontSize(16).TextColor(fg)
			ui.Text(c, "How to get access").FontSize(13).TextColor(fg)
		})
		if b.Clicked() {
			h.open = cond(open, "", item.ID())
		}
		if !open {
			return
		}
		snippet := rbacRequest(item.Group, item.Resource)
		ui.Column(c.Key("grant")).MarginTop(8).AlignSelf(ui.Stretch).MinWidth(0).Children(func() {
			ui.Text(c, "Apply this, or send it to whoever administers your cluster, to grant your identity read access.").
				FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0).MarginBottom(8)
			ui.Column(c).Radius(6).Border(1, p.Border).Background(p.Well).Clip().MinWidth(0).Children(func() {
				ui.Row(c).Padding(6, 12).AlignItems(ui.Center).Background(p.Elevated).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
					ui.Text(c, "ClusterRole + ClusterRoleBinding").FontSize(12).TextColor(p.Text3).Grow(1).MinWidth(0).SingleLine()
					copied := h.copiedOf == item.ID() && copiedLeft(c, h.copiedAt, accessCopiedFor)
					cb := ui.ButtonBase(c.Key("copy")).Label(cond(copied, "Copied", "Copy")).Row().Gap(4).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0)
					cfg := cond(cb.Hovered(), p.Text, p.Text2)
					cb.Children(func() {
						ui.Icon(c, cond(copied, lucide.Check(), lucide.Copy())).FontSize(14).TextColor(cfg)
						ui.Text(c, cond(copied, "Copied", "Copy")).FontSize(12).TextColor(cfg)
					})
					if cb.Clicked() {
						c.WriteClipboard(snippet)
						h.copiedOf, h.copiedAt = item.ID(), c.Now()
					}
				})
				ui.Scroll(c.Key("snippet")).MaxHeight(288).Children(func() {
					ui.Text(c, snippet).Font(fontMono).FontSize(12).LineHeight(1.5).TextColor(p.Text2).Padding(12).Wrap().MinWidth(0).Selectable()
				})
			})
		})
	})
}

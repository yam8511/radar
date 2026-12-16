package nativeui

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	substrateapi "github.com/skyhook-io/radar/internal/substrate"
)

const (
	substrateIdentityShared = "shared"
	substrateIdentityToken  = "tokenFile"

	substrateSharedFallback = "system:serviceaccount:ate-system:ate-client"
)

// substrateForm edits how Radar reads Substrate's API on the current cluster.
// view is what the draft started from: its target and revision travel with a
// save, so one for another cluster, or over a newer save, is refused.
type substrateForm struct {
	view                                 substrateConnection
	identity                             string
	token, atespaces, endpoint, ca, name string

	advanced, tokenHelp bool
	busy                bool
	msg, err            string
}

func newSubstrateForm(v substrateConnection) *substrateForm {
	f := &substrateForm{}
	f.adopt(v)
	f.advanced = f.endpoint != "" || f.ca != "" || f.name != ""
	return f
}

func (f *substrateForm) adopt(v substrateConnection) {
	f.view = v
	s := f.savedSettings()
	f.identity, f.token, f.atespaces = s.Identity, s.TokenFile, strings.Join(s.Atespaces, ", ")
	f.endpoint, f.ca, f.name = s.Endpoint, s.CAFile, s.ServerName
}

func (f *substrateForm) savedSettings() substrateapi.Settings {
	if f.view.Saved && f.view.Settings != nil {
		return *f.view.Settings
	}
	return substrateapi.Settings{Identity: substrateIdentityToken}
}

// settings are what the draft saves.
func (f *substrateForm) settings() substrateapi.Settings {
	s := substrateapi.Settings{Identity: f.identity, Endpoint: strings.TrimSpace(f.endpoint), CAFile: strings.TrimSpace(f.ca), ServerName: strings.TrimSpace(f.name)}
	if f.identity == substrateIdentityToken {
		s.TokenFile = strings.TrimSpace(f.token)
	}
	for _, a := range strings.Split(f.atespaces, ",") {
		if a = strings.TrimSpace(a); a != "" {
			s.Atespaces = append(s.Atespaces, a)
		}
	}
	return s
}

func (f *substrateForm) dirty() bool {
	if f.view.TargetChanged {
		return false
	}
	a, b := f.settings(), f.savedSettings()
	return a.Identity != b.Identity || a.TokenFile != b.TokenFile || a.Endpoint != b.Endpoint || a.CAFile != b.CAFile ||
		a.ServerName != b.ServerName || !slices.Equal(a.Atespaces, b.Atespaces)
}

func (f *substrateForm) missingToken() bool {
	return f.identity == substrateIdentityToken && strings.TrimSpace(f.token) == ""
}

func (f *substrateForm) discard() {
	f.adopt(f.view)
	f.msg, f.err = "", ""
}

// substrateShown is whether the section can matter here: Substrate is
// installed, a connection is still saved, or the form holds a draft.
func (d *settingsDialog) substrateShown(a *App) bool {
	if d.caps.ok && !d.caps.data.SubstrateLocalConnection {
		return false
	}
	return a.substrateInstalled() || (d.subConn.ok && d.subConn.data.Saved) || (d.sub != nil && d.sub.dirty())
}

// syncSubstrate keeps an unedited form on the newest saved connection.
func (d *settingsDialog) syncSubstrate() {
	if !d.subConn.ok || d.subConn.data.View != "local" {
		return
	}
	latest := d.subConn.data
	switch {
	case d.sub == nil:
		d.sub = newSubstrateForm(latest)
	case !d.sub.busy && !d.sub.dirty() && (latest.Revision != d.sub.view.Revision || latest.Target != d.sub.view.Target):
		d.sub.adopt(latest)
	}
}

func substrateSaveError(err error) string {
	switch errorCode(err) {
	case substrateapi.CodeTargetChanged:
		return "Not saved: the cluster changed since you opened this. Review it again for the cluster Radar points at now."
	case substrateapi.CodeConflict:
		return "Not saved: the connection was changed elsewhere (another Radar, or the Desktop app) since you opened it. Discard to load it, then edit again."
	}
	return "Not saved: " + strings.TrimSuffix(err.Error(), ".") + ". Nothing changed."
}

// putSubstrate saves u, and asks first when the server says a saved
// credential would go to a new address.
func (a *App) putSubstrate(d *settingsDialog, f *substrateForm, u substrateUpdate, done string) {
	if f.busy {
		return
	}
	u.Target, u.Revision = f.view.Target, f.view.Revision
	f.busy, f.msg, f.err = true, "", ""
	go func() {
		next, err := a.client.PutSubstrateConnection(context.Background(), u)
		a.post(func() {
			f.busy = false
			switch {
			case err == nil:
				// An answer to a read that started before the save is older.
				d.subConn.gen++
				d.subConn.loading, d.subConn.data, d.subConn.ok, d.subConn.err = false, next, true, nil
				f.adopt(next)
				f.msg = done
				load(a, &d.subStatus, a.client.SubstrateStatus)
				if a.page == pageSubstrate {
					a.loadPage()
				}
			case errorCode(err) == substrateapi.CodeConfirmDestination && !u.ConfirmDestination:
				q := &settingsConfirm{open: true, title: "Send the saved credential to a new address?", label: "Send and save",
					message: strings.TrimSpace(err.Error() + " Radar will present the same identity to this API server. Continue only if you trust it.")}
				q.run = func() {
					q.open = false
					u.ConfirmDestination = true
					a.putSubstrate(d, f, u, done)
				}
				d.confirm = q
			default:
				log.Printf("[nativeui] Failed to save the Substrate connection: %v", err)
				f.err = substrateSaveError(err)
				if errorCode(err) == substrateapi.CodeConflict {
					load(a, &d.subConn, a.client.SubstrateConnection)
				}
			}
		})
	}()
}

func (a *App) saveSubstrate(d *settingsDialog, f *substrateForm) {
	if f.missingToken() || !f.dirty() {
		return
	}
	a.putSubstrate(d, f, substrateUpdate{Settings: f.settings()}, "Saved. Connection checked; Substrate may still limit what this identity can read.")
}

func (a *App) disconnectSubstrate(d *settingsDialog, f *substrateForm) {
	q := &settingsConfirm{open: true, danger: true, title: "Disconnect from Substrate’s API?", label: "Disconnect",
		message: "Radar stops reading actors, templates and workers on this cluster, and forgets the saved settings. It doesn’t revoke the token."}
	q.run = func() {
		q.open = false
		a.putSubstrate(d, f, substrateUpdate{Settings: substrateapi.Settings{Identity: "none"}}, "Disconnected. Radar no longer reads Substrate’s API on this cluster.")
	}
	d.confirm = q
}

// substrateReading is what an API tier means and what to do about it, as the
// settings form says it.
type substrateReading struct {
	title, detail, next, command string
	bad                          bool
}

var substrateReadings = map[string]substrateReading{
	substrateapi.CodeNotConfigured: {title: "Not connected"},
	substrateapi.CodeTargetChanged: {title: "Saved for another cluster",
		detail: "The connection was saved while this context pointed at another cluster, so Radar does not use it here.",
		next:   "Review it below, then save it for this cluster."},
	substrateapi.CodeMintDenied: {title: "Couldn’t create the shared identity’s token", bad: true,
		detail:  "Radar needs Kubernetes credentials that can create a token for ate-system/ate-client.",
		next:    "Check your Kubernetes credentials. If Kubernetes denied the token request, ask a cluster admin for create on serviceaccounts/token for ate-client in ate-system.",
		command: "kubectl auth can-i create serviceaccounts/ate-client --subresource=token -n ate-system"},
	substrateapi.CodeUserTokenRequired: {title: "Sign-in token required", bad: true},
	substrateapi.CodeNotInstalled: {title: "API server not found",
		next: "Check that Substrate’s API server runs as Service ate-system/api, or set its endpoint under Advanced."},
	substrateapi.CodeTLS: {title: "TLS check failed", bad: true,
		next: "Check the CA file and server name under Advanced, or that the cluster’s trust bundle for Substrate exists."},
	substrateapi.CodeUnreachable: {title: "API server unreachable", bad: true,
		next: "Check that the API server’s Pods are running, then retry; with a custom endpoint, check it is reachable from this machine."},
	substrateapi.CodeUnauthenticated: {title: "Substrate rejected the identity", bad: true,
		next: "Check that the token is current, or choose another identity."},
	substrateapi.CodeDenied: {title: "Substrate denied the read", bad: true,
		next: "Ask a Substrate owner to grant this identity the viewer role, or choose another identity."},
	substrateapi.CodeSettingsFile: {title: "Radar couldn’t read its saved connection", bad: true,
		next: "Check that ~/.radar/substrate.json is readable, then choose the identity again."},
	substrateapi.CodeInvalidSettings: {title: "The connection settings are invalid", bad: true,
		next: "Check the token file and CA file paths, then save again."},
	substrateapi.CodeContextChanged: {title: "The connection changed during the read",
		next: "Retry: Radar reads again through the new connection."},
	substrateapi.CodeFailed: {title: "Reading Substrate failed", bad: true,
		next: "Retry; if it keeps failing, read the API server’s log."},
}

func readSubstrateTier(t substrateapi.APITier) substrateReading {
	switch t.State {
	case "connected":
		return substrateReading{title: "Connected"}
	case "connecting":
		return substrateReading{title: "Connecting", detail: "The connection is saved; Radar is reading Substrate’s API for the first time."}
	}
	r, ok := substrateReadings[orDefault(t.Code, cond(t.State == "notConfigured", substrateapi.CodeNotConfigured, ""))]
	if !ok {
		r.title = cond(t.State == "notConfigured", "Not connected", "Not read")
	}
	r.detail = orDefault(t.Reason, orDefault(r.detail, "Radar has not read Substrate’s API."))
	return r
}

// substrateServiceLine says how Radar reaches the API server, and whether
// it found it: nil when it cannot tell.
func substrateServiceLine(st substrateStatus, endpoint string) (string, *bool) {
	svc := st.APIService
	name := svc.Namespace + "/" + svc.Name
	yes := true
	switch {
	case endpoint != "":
		return fmt.Sprintf("Radar dials %s, set under Advanced, instead of port-forwarding to Service %s.", endpoint, name), &yes
	case svc.Found == nil:
		return fmt.Sprintf("Radar reaches Service %s, port %d, by port-forward. You can’t read Services in %s, so Radar can’t check it is there.", name, svc.Port, svc.Namespace), nil
	case *svc.Found:
		return fmt.Sprintf("Radar found Service %s, port %d, and reaches it by port-forward, as kubectl ate does.", name, svc.Port), svc.Found
	}
	return fmt.Sprintf("There is no Service %s. If Substrate’s API server runs elsewhere, set its address under Advanced.", name), svc.Found
}

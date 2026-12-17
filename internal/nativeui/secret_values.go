package nativeui

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// What a Secret holds, hidden until the user asks for it key by key
// (SecretRenderer), and the certificates found in it.

// SecretCertificates is the certificateInfo of a Secret's read.
type SecretCertificates struct {
	Certificates   []CertificateFacts            `json:"certificates"`
	AdditionalKeys map[string][]CertificateFacts `json:"additionalKeys"`
}

type CertificateFacts struct {
	Subject       string   `json:"subject"`
	Organizations []string `json:"organizations"`
	SANs          []string `json:"sans"`
	Issuer        string   `json:"issuer"`
	SelfSigned    bool     `json:"selfSigned"`
	KeyType       string   `json:"keyType"`
	SerialNumber  string   `json:"serialNumber"`
	NotBefore     string   `json:"notBefore"`
	NotAfter      string   `json:"notAfter"`
}

type secretView struct {
	shown   map[string]bool
	editing string
	text    string
	confirm bool
	busy    bool
	err     string
}

func isSecret(item KindItem) bool { return item.Kind == "Secret" && item.Group == "" }

// UpdateObject replaces an object with yaml, refused when the object is no
// longer at version.
func (c *Client) UpdateObject(ctx context.Context, item KindItem, namespace, name, yaml, version string) error {
	q := url.Values{}
	if version != "" {
		q.Set("resourceVersion", version)
	}
	return c.send(ctx, http.MethodPut, objectPath("/resources", item.Resource, namespace, name), q, rawBody{data: []byte(yaml), contentType: "text/plain"}, nil)
}

// secretText is a value as text; ok is false for binary data.
func secretText(encoded string) (string, bool) {
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

func (a *App) saveSecretValue(d *detailState) {
	v := d.secret
	if v.busy || v.editing == "" {
		return
	}
	obj := maps.Clone(d.read.Resource)
	data, _ := obj["data"].(map[string]any)
	data = maps.Clone(data)
	if data == nil {
		data = map[string]any{}
	}
	data[v.editing] = base64.StdEncoding.EncodeToString([]byte(v.text))
	obj["data"] = data
	text, err := EditableYAML(obj, d.item)
	if err != nil {
		v.err, v.confirm = err.Error(), false
		return
	}
	key, version := v.editing, str(d.read.Resource, "metadata", "resourceVersion")
	v.busy, v.err = true, ""
	go func() {
		err := a.client.UpdateObject(context.Background(), d.item, d.namespace, d.name, text, version)
		a.post(func() {
			v.busy, v.confirm = false, false
			if err != nil {
				log.Printf("[nativeui] Failed to update Secret %s/%s: %v", d.namespace, d.name, err)
				v.err = secretSaveError(err)
				if IsContextChanged(err) {
					a.refreshCluster()
				} else if a.detail == d {
					a.loadDetail()
				}
				return
			}
			v.editing, v.text = "", ""
			a.notice = "Updated " + key + " of Secret " + d.namespace + "/" + d.name
			a.reloadIfOpen(d.item, d.namespace, d.name)
		})
	}()
}

func secretSaveError(err error) string {
	switch {
	case IsContextChanged(err):
	case errorStatus(err) == http.StatusNotFound:
		return "This Secret no longer exists in the cluster."
	case errorStatus(err) == http.StatusConflict:
		return "This Secret changed after it loaded. Once the view reloads it, save again to apply your value to the latest version."
	}
	return err.Error()
}

func (a *App) secretSection(c *ui.Context, d *detailState) {
	if !isSecret(d.item) {
		return
	}
	p := a.pal()
	if d.secret == nil {
		d.secret = &secretView{shown: map[string]bool{}}
	}
	v := d.secret
	a.secretCertificates(c.Key("certs"), p, d.read.CertificateInfo, time.Now())
	data, _ := d.read.Resource["data"].(map[string]any)
	immutable, _ := d.read.Resource["immutable"].(bool)
	ui.Column(c.Key("secret-data")).Gap(8).Children(func() {
		factsHeading(c, p, lucide.KeyRound(), fmt.Sprintf("Data (%d)", len(data)))
		if len(data) == 0 {
			small(c, "No data", p.Text3)
			return
		}
		feedback.Alert(c, "Secret values are sensitive. Reveal carefully — anyone who can see your screen will see the plaintext.", feedback.AlertProps{Type: feedback.Warning})
		for _, key := range slices.Sorted(maps.Keys(data)) {
			encoded, _ := data[key].(string)
			text, isText := secretText(encoded)
			a.secretRow(c.Key("key:"+key), p, d, key, text, isText, immutable)
		}
	})
	a.secretConfirm(c, p, d, v)
}

func (a *App) secretRow(c *ui.Context, p *palette, d *detailState, key, text string, isText, immutable bool) {
	v := d.secret
	editing := v.editing == key
	ui.Column(c).Padding(8, 12).Gap(8).Radius(8).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, key).FontSize(13).TextColor(p.Text).SingleLine().TruncateMiddle().Grow(1).Basis(0).MinWidth(0)
			if editing {
				return
			}
			if v.shown[key] && isText && !immutable && a.iconButton(c.Key("edit"), lucide.Pencil(), "Edit value of "+key, p.Text3) {
				v.editing, v.text, v.err = key, text, ""
			}
			if isText {
				setCopy(c.Key("copy"), text, "Copy value")
			}
			if a.secondaryButton(c.Key("reveal"), cond(v.shown[key], "Hide", "Reveal")) {
				v.shown[key] = !v.shown[key]
			}
		})
		switch {
		case editing:
			field.TextArea(c.Key("value"), &v.text, field.TextAreaProps{MinRows: 3, MaxRows: 14}).Label("Value of " + key).Disabled(v.busy).FillWidth()
			if v.err != "" {
				feedback.Alert(c, "Not saved", feedback.AlertProps{Type: feedback.Error, Description: v.err, Selectable: true})
			}
			ui.Row(c).Gap(8).Children(func() {
				if a.settingsButton(c.Key("save"), cond(v.busy, "Saving...", "Save"), setBrand, v.busy) {
					v.confirm = true
				}
				if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, v.busy) {
					v.editing, v.text, v.err = "", "", ""
				}
			})
		case v.shown[key]:
			ui.Scroll(c.Key("shown")).MaxHeight(160).Radius(6).Background(p.Base).Children(func() {
				ui.Text(c, cond(isText, text, "[binary data]")).Font(fontMono).FontSize(12).TextColor(p.Text2).Padding(8).Wrap().Selectable()
			})
		}
	})
}

func (a *App) secretConfirm(c *ui.Context, p *palette, d *detailState, v *secretView) {
	if !v.confirm {
		return
	}
	open := overlayDialog(c.Key("secret-confirm"), p, "Update Secret", 440, func(_ ui.Element, close func()) {
		dialogHead(c, p, "Update Secret", "", close)
		ui.Column(c).Padding(16, 20).Gap(8).Children(func() {
			ui.Text(c, fmt.Sprintf("Update key %q in secret %q?", v.editing, d.name)).FontSize(14).TextColor(p.Text).Wrap()
			ui.Text(c, "This will modify the secret value in the cluster immediately.").FontSize(13).TextColor(p.Text2).Wrap()
		})
		dialogFoot(c, p, func() {
			ui.Box(c).Grow(1)
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, v.busy) {
				close()
			}
			if a.settingsButton(c.Key("update"), cond(v.busy, "Updating…", "Update"), setBrand, v.busy) {
				a.saveSecretValue(d)
			}
		})
	})
	if !open && !v.busy {
		v.confirm = false
	}
}

// certLeft is how long a certificate is still good for; ok is false when
// its end can't be read.
func (f CertificateFacts) left(now time.Time) (time.Duration, bool) {
	end, err := time.Parse(time.RFC3339, f.NotAfter)
	if err != nil {
		return 0, false
	}
	return end.Sub(now), true
}

const certDay = 24 * time.Hour

func certTone(left time.Duration) Tone {
	switch {
	case left <= 7*certDay:
		return ToneUnhealthy
	case left <= 30*certDay:
		return ToneDegraded
	}
	return ToneNeutral
}

func (a *App) secretCertificates(c *ui.Context, p *palette, info *SecretCertificates, now time.Time) {
	if info == nil {
		return
	}
	type chain struct {
		key   string
		certs []CertificateFacts
	}
	var chains []chain
	if len(info.Certificates) > 0 {
		chains = append(chains, chain{"tls.crt", info.Certificates})
	}
	for _, k := range slices.Sorted(maps.Keys(info.AdditionalKeys)) {
		chains = append(chains, chain{k, info.AdditionalKeys[k]})
	}
	ui.Column(c).Gap(12).Children(func() {
		if len(info.Certificates) > 0 {
			leaf := info.Certificates[0]
			if left, ok := leaf.left(now); ok && left <= 30*certDay {
				title, word := "Certificate expires in "+shortDuration(left), "Expires "
				if left <= 0 {
					title, word = "Certificate has expired", "Expired "
				}
				feedback.Alert(c, title, feedback.AlertProps{Type: cond(left <= 7*certDay, feedback.Error, feedback.Warning), Description: word + certDate(leaf.NotAfter) + " · tls.crt"})
			}
		}
		for _, ch := range chains {
			for i, cert := range ch.certs {
				title := "Certificate · " + ch.key
				if len(ch.certs) > 1 {
					title += fmt.Sprintf(" (%d/%d)", i+1, len(ch.certs))
				}
				a.certificateCard(c.Key(fmt.Sprint(ch.key, "/", i)), p, title, cert, now)
			}
		}
	})
}

func certDate(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return cmp.Or(s, "-")
	}
	return t.Local().Format("Jan 2, 2006, 15:04")
}

func (a *App) certificateCard(c *ui.Context, p *palette, title string, f CertificateFacts, now time.Time) {
	appPanel(c, p, title, func() {
		row := func(label, value string) {
			if value == "" {
				return
			}
			ui.Row(c.Key(label)).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Box(c).Width(120).Shrink(0).Children(func() { factLabel(c, p, label) })
				ui.Text(c, value).FontSize(12).TextColor(p.Text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
			})
		}
		row("Subject (CN)", f.Subject)
		row("Organization", strings.Join(f.Organizations, ", "))
		row("SANs", strings.Join(f.SANs, ", "))
		row("Issuer", f.Issuer+cond(f.SelfSigned, " (self-signed)", ""))
		row("Key Type", f.KeyType)
		row("Serial", f.SerialNumber)
		row("Not Before", certDate(f.NotBefore))
		ui.Row(c.Key("expires")).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(120).Shrink(0).Children(func() { factLabel(c, p, "Expires") })
			ui.Text(c, certDate(f.NotAfter)).FontSize(12).TextColor(p.Text).Selectable()
			if left, ok := f.left(now); ok {
				text := "(" + shortDuration(max(left, -left)) + cond(left <= 0, " ago)", " remaining)")
				color := p.Text2
				if t := certTone(left); t != ToneNeutral {
					color = toneInk(p, t)
				}
				small(c, cond(left <= 0, "(expired "+strings.TrimPrefix(text, "("), text), color)
			}
		})
	})
}

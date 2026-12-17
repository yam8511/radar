package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

const contourGroup = "projectcontour.io"

var contourKinds = map[string]kindView{
	contourGroup + "/httpproxies": {status: contourStatus, cells: contourCells, sections: contourSections},
}

func contourStatus(obj map[string]any) (string, Tone) {
	switch strings.ToLower(str(obj, "status", "currentStatus")) {
	case "valid":
		return "Valid", ToneHealthy
	case "invalid":
		return "Invalid", ToneUnhealthy
	case "orphaned":
		return "Orphaned", ToneDegraded
	}
	return "", ToneNeutral
}

func contourCells(obj map[string]any, r *Row, _ time.Time) {
	count := func(key string) listCell {
		if n := netLen(obj, "spec", key); n > 0 {
			return numCell(int64(n))
		}
		return plainCell("")
	}
	fqdn := str(obj, "spec", "virtualhost", "fqdn")
	text, tone := contourStatus(obj)
	r.cells["fqdn"] = plainCell(fqdn).tipped(fqdn)
	r.cells["routes"], r.cells["includes"] = count("routes"), count("includes")
	r.cells["tls"] = plainCell("")
	if netMap(obj, "spec", "virtualhost", "tls") != nil {
		r.cells["tls"] = listCell{tls: true, tip: "TLS Enabled", filter: "Yes"}
	}
	r.cells[colStatus] = cond(text == "", plainCell(""), badgeCell(text, tone).tipped(str(obj, "status", "description")))
}

// contourSecret links to a Secret named alone or as namespace/name. Anything
// else is shown as written.
func contourSecret(label, raw, ns string) Field {
	at, name, qualified := strings.Cut(raw, "/")
	if !qualified {
		at, name = ns, raw
	}
	at = firstNonEmpty(at, ns)
	if len(validation.IsDNS1123Label(at)) > 0 || len(validation.IsDNS1123Subdomain(name)) > 0 {
		return kv(label, raw)
	}
	f := refFact(label, "Secret", "", at, name)
	f.Value = raw
	return f
}

func contourServices(from map[string]any, ns string) []Field {
	var out []Field
	for _, s := range list(from, "services") {
		f := refFact("Services", "Service", "", firstNonEmpty(str(s, "namespace"), ns), str(s, "name"))
		f.Value = netJoin(":", f.Value, val(s, "port"))
		if w := val(s, "weight"); w != "" {
			f.Value += " (" + w + "%)"
		}
		out = append(out, f)
	}
	return out
}

func contourConditions(conds []map[string]any) string {
	var out []string
	for _, c := range conds {
		h := netMap(c, "header")
		switch {
		case str(c, "prefix") != "":
			out = append(out, "prefix: "+str(c, "prefix"))
		case h != nil:
			tests := str(h, "contains") != "" || str(h, "exact") != "" || h["present"] == true
			out = append(out, "header: "+netJoin(" ", str(h, "name"), cond(tests, "match", "")))
		default:
			if b, err := json.Marshal(c); err == nil {
				out = append(out, string(b))
			}
		}
	}
	return strings.Join(out, ", ")
}

func contourSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	ns := netNS(obj)
	routes, includes := list(obj, "spec", "routes"), list(obj, "spec", "includes")
	tcp, tls := netMap(obj, "spec", "tcpproxy"), netMap(obj, "spec", "virtualhost", "tls")
	status, _ := contourStatus(obj)
	why := str(obj, "status", "description")
	switch status {
	case "Invalid":
		out = append(out, alertSection(ToneUnhealthy, "Invalid HTTPProxy", firstNonEmpty(why, "This HTTPProxy has an invalid configuration.")))
	case "Orphaned":
		out = append(out, alertSection(ToneDegraded, "Orphaned HTTPProxy", firstNonEmpty(why, "This HTTPProxy is orphaned — it is not part of any valid delegation chain.")))
	}
	services := netLen(tcp, "services")
	var cards, inc []Card
	for _, r := range routes {
		services += netLen(r, "services")
		cards = append(cards, Card{Title: firstNonEmpty(contourConditions(list(r, "conditions")), "(no conditions)"), Fields: contourServices(r, ns)})
	}
	for _, i := range includes {
		at := firstNonEmpty(str(i, "namespace"), ns)
		card := Card{Title: cond(at != ns, at+"/", "") + str(i, "name"), Ref: &Ref{Kind: "HTTPProxy", Group: contourGroup, Namespace: at, Name: str(i, "name")}}
		if c := contourConditions(list(i, "conditions")); c != "" {
			card.Sub = "(" + c + ")"
		}
		inc = append(inc, card)
	}
	out = append(out, Section{Title: "HTTPProxy", Fields: []Field{
		kv("FQDN", firstNonEmpty(str(obj, "spec", "virtualhost", "fqdn"), "-")), kv("TLS", cond(tls != nil, "Enabled", "None")),
		kv("Status", firstNonEmpty(status, "-")), kv("Routes", fmt.Sprint(len(routes))), kv("Services", fmt.Sprint(services))}},
		netCards(fmt.Sprintf("Routes (%d)", len(routes)), cards, "No routes configured"),
		Section{Title: fmt.Sprintf("Includes (%d)", len(includes)), Cards: inc},
		Section{Title: "TCP Proxy", Fields: contourServices(tcp, ns)})
	if tls != nil {
		var fields []Field
		for _, s := range [][2]string{{"Secret", str(tls, "secretName")}, {"Client CA Secret", str(tls, "clientValidation", "caSecret")},
			{"Client CRL Secret", str(tls, "clientValidation", "crlSecret")}} {
			if s[1] != "" {
				fields = append(fields, contourSecret(s[0], s[1], ns))
			}
		}
		through := tls["passthrough"]
		fields = append(fields, kv("Min Protocol", str(tls, "minimumProtocolVersion")), kv("Passthrough", cond(through == nil, "", netYesNo(through))),
			kv("Mode", cond(str(tls, "secretName") == "" && through != true, "TLS termination (no explicit secret)", "")))
		out = append(out, factSection("TLS", fields...))
	}
	return out
}

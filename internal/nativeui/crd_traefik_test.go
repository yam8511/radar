package nativeui

import (
	"strings"
	"testing"
	"time"
)

func TestTraefikKinds(t *testing.T) {
	runNetCases(t, []netCase{
		{name: "routes", key: "traefik.io/ingressroutes", obj: "{\"spec\":{\"routes\":[{\"match\":\"Host(`a.example`) || Host(`b.example`)\",\"services\":[{\"name\":\"web\",\"port\":80}]},{\"match\":\"Host(`a.example`)\",\"services\":[{\"kind\":\"TraefikService\",\"name\":\"w\"}]}]}}",
			shows: []string{"a.example", "web"}},
		{name: "credentials stay hidden", key: "traefik.io/middlewares", obj: `{"spec":{"plugin":{"x":{"apiKey":"s3cret","password":"s3cret","level":"info"}}}}`,
			shows: []string{"info"}, hides: []string{"s3cret"}},
		{name: "the old group", key: "traefik.containo.us/middlewares", obj: `{"metadata":{"name":"m"},"spec":{"stripPrefix":{"prefixes":["/a"]}}}`, shows: []string{"/a"}},
	})
}

func TestTraefikRules(t *testing.T) {
	obj := netObj(t, "{\"spec\":{\"routes\":[{\"match\":\"Host(`a.example`) || Host(`b.example`)\",\"services\":[{\"name\":\"web\",\"port\":80}]},{\"match\":\"HostSNI(`*`)\",\"services\":[{\"kind\":\"TraefikService\",\"name\":\"w\"}]}]}}")
	if got := strings.Join(traefikHosts(obj), ","); got != "a.example,b.example" {
		t.Errorf("hosts = %s", got)
	}
	if got := traefikRouteSummary(obj); got != "web:80; +1 more" {
		t.Errorf("summary = %s", got)
	}
	at := func(d time.Duration) *time.Time { v := netNow.Add(d); return &v }
	for _, c := range []struct {
		fact traefikTLSFact
		want string
		tone Tone
	}{
		{traefikTLSFact{Mode: "none"}, "No TLS declared on this route; its entry point may still add it", ToneNeutral},
		{traefikTLSFact{Mode: "secret", Secret: "s", Certificate: "read", NotAfter: at(-time.Hour)}, "Secret s: certificate expired today", ToneUnhealthy},
		{traefikTLSFact{Mode: "secret", Secret: "s", Certificate: "read", NotAfter: at(240 * time.Hour)}, "Secret s: certificate expires in 10d", ToneDegraded},
		{traefikTLSFact{Mode: "secret", Secret: "s", Certificate: "denied"}, "Secret s: no access to Secrets in this namespace", ToneNeutral},
	} {
		if got, tone := traefikTLSLine(c.fact, netNow); got != c.want || tone != c.tone {
			t.Errorf("%q %v, want %q %v", got, tone, c.want, c.tone)
		}
	}
}

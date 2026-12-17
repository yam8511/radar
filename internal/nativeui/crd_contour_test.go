package nativeui

import "testing"

func TestContourHTTPProxy(t *testing.T) {
	runNetCases(t, []netCase{
		{name: "orphaned", key: "projectcontour.io/httpproxies", status: "Orphaned", tone: ToneDegraded,
			obj: `{"status":{"currentStatus":"orphaned"}}`, cells: map[string]string{"routes": "-", "fqdn": "-"}, shows: []string{"! Orphaned HTTPProxy", "No routes configured"}},
		{name: "a root", key: "projectcontour.io/httpproxies", status: "Invalid", tone: ToneUnhealthy,
			obj: `{"metadata":{"name":"p","namespace":"shop"},"spec":{"virtualhost":{"fqdn":"a.example","tls":{"secretName":"certs/web","clientValidation":{"caSecret":"a/b/c"}}},
				"routes":[{"conditions":[{"prefix":"/api"},{"header":{"name":"x-env","exact":"dev"}}],"services":[{"name":"web","port":80,"weight":90}]}],
				"includes":[{"name":"child","namespace":"team"}]},"status":{"currentStatus":"invalid","description":"bad"}}`,
			cells: map[string]string{"fqdn": "a.example", "routes": "1", "includes": "1"},
			shows: []string{"! Invalid HTTPProxy: bad", "prefix: /api, header: x-env match", "web:80 (90%) -> Service. shop/web", "- team/child", "Secret=certs/web -> Secret. certs/web", "Client CA Secret=a/b/c\n"}},
	})
}

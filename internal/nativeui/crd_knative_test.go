package nativeui

import "testing"

func TestKnativeKinds(t *testing.T) {
	conds := func(s string) string { return `"status":{"conditions":[` + s + `]}` }
	const ready = `{"type":"Ready","status":"True"}`
	runNetCases(t, []netCase{
		{name: "failed", key: knativeServing + "/services", status: "RevisionFailed", tone: ToneUnhealthy,
			obj: `{` + conds(`{"type":"Ready","status":"False","reason":"RevisionFailed","message":"image not found"}`) + `}`, shows: []string{"! Service Not Ready: image not found"}},
		{name: "reconciling", key: knativeServing + "/routes", status: "Reconciling", tone: ToneDegraded, obj: `{` + conds(`{"type":"Ready","status":"Unknown"}`) + `}`, hides: []string{"!"}},
		{name: "scaled to zero", key: knativeServing + "/revisions", status: "Scaled to Zero", tone: ToneHealthy, obj: `{` + conds(ready+`,{"type":"Active","status":"False","reason":"NoTraffic"}`) + `}`},
		{name: "stopped otherwise", key: knativeServing + "/revisions", status: "TimedOut", tone: ToneDegraded, obj: `{` + conds(ready+`,{"type":"Active","status":"False","reason":"TimedOut"}`) + `}`},
		{name: "traffic", key: knativeServing + "/services", obj: `{"metadata":{"name":"s","namespace":"shop"},"status":{"traffic":[{"percent":90,"revisionName":"s-1"},{"percent":10,"latestRevision":true,"tag":"new"}]}}`,
			cells: map[string]string{"traffic": "90% → s-1, 10% → (latest)"}, shows: []string{"Traffic (2 targets)", "- @latest [10%] tag: new"}},
		{name: "unlimited", key: knativeServing + "/revisions", obj: `{"metadata":{"labels":{"serving.knative.dev/routingState":"reserve"}},"spec":{"containerConcurrency":0,"containers":[{"image":"web:1"}]}}`,
			cells: map[string]string{"concurrency": "Unlimited", "routing": "Reserve", "image": "web:1"}},
		{name: "references", key: knativeEventing + "/triggers", obj: `{"metadata":{"name":"t","namespace":"shop"},"spec":{"subscriber":{"ref":{"apiVersion":"serving.knative.dev/v1","kind":"Service","name":"s"}},"filter":{"attributes":{"type":"x"}}}}`,
			cells: map[string]string{"broker": "-", "subscriber": "Service/s", "filter": "type=x"},
			shows: []string{"Broker=default -> Broker.eventing.knative.dev shop/default", "-> Service.serving.knative.dev shop/s"}},
		{name: "a reference without an API", key: knativeMessaging + "/subscriptions", obj: `{"spec":{"channel":{"kind":"Channel","name":"c"},"subscriber":{"uri":"http://x"}}}`,
			shows: []string{"Channel=c\n", "Subscriber=http://x"}},
		{name: "an ingress", key: knativeNetworking + "/ingresses", obj: `{"metadata":{"annotations":{"networking.knative.dev/ingress.class":"kourier.ingress.networking.knative.dev"}},"spec":{"rules":[{"hosts":["a","b"],"visibility":"ExternalIP","http":{"paths":[{"splits":[{"serviceName":"s","servicePort":80,"percent":100}]}]}},{"hosts":["a"]}]}}`,
			cells: map[string]string{"ingressClass": "kourier", "hosts": "a, b", "visibility": "ExternalIP"}, shows: []string{"/=s:80 (100%)"}},
		{name: "proxying", key: knativeNetworking + "/serverlessservices", obj: `{"spec":{"mode":"Proxy"}}`, cells: map[string]string{"mode": "Proxy"}},
		{name: "expired", key: knativeNetworking + "/certificates", obj: `{"status":{"notAfter":"2026-11-28T00:00:00Z"}}`, cells: map[string]string{"expires": "Expired 3d ago"}},
	})
}

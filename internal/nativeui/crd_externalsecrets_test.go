package nativeui

import (
	"testing"
	"time"
)

func esoReadyIs(status, reason string) map[string]any {
	return map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": status, "reason": reason, "message": "why"}}}
}

func TestExternalSecretStatuses(t *testing.T) {
	for _, x := range []struct {
		kind   string
		status map[string]any
		want   string
		tone   Tone
	}{
		{"externalsecrets", esoReadyIs("True", "SecretSynced"), "Synced", ToneHealthy},
		{"externalsecrets", esoReadyIs("False", "SecretSyncedError"), "SecretSyncedError", ToneUnhealthy},
		{"externalsecrets", esoReadyIs("False", ""), "Not Synced", ToneUnhealthy},
		{"externalsecrets", nil, "Unknown", ToneNeutral},
		{"secretstores", esoReadyIs("True", "Valid"), "Ready", ToneHealthy},
		{"clusterexternalsecrets", map[string]any{"failedNamespaces": []any{map[string]any{"namespace": "a"}}}, "Partial Failure", ToneUnhealthy},
		{"clusterexternalsecrets", map[string]any{"conditions": []any{map[string]any{"type": "PartiallyReady", "status": "True"}}}, "Partial", ToneDegraded},
	} {
		text, tone := esoKinds[esoGroup+"/"+x.kind].status(map[string]any{"status": x.status})
		if text != x.want || tone != x.tone {
			t.Errorf("%s %v = %q %v, want %q %v", x.kind, x.status, text, tone, x.want, x.tone)
		}
	}
}

func TestSecretStoreProviders(t *testing.T) {
	for want, provider := range map[string]map[string]any{
		"AWS Parameter Store":       {"aws": map[string]any{"service": "ParameterStore"}},
		"AWS":                       {"aws": map[string]any{"service": "Odd"}},
		"HashiCorp Vault":           {"vault": map[string]any{}},
		"brandnew":                  {"brandnew": map[string]any{}, "retrySettings": map[string]any{}},
		"Unknown":                   {},
		"Bitwarden Secrets Manager": {"bitwardensecretsmanager": map[string]any{}},
	} {
		if got := esoProvider(map[string]any{"spec": map[string]any{"provider": provider}}); got != want {
			t.Errorf("%v = %q, want %q", provider, got, want)
		}
	}
	facts := esoProviderFacts(map[string]any{"spec": map[string]any{"provider": map[string]any{"vault": map[string]any{
		"server": "https://vault", "auth": map[string]any{"tokenSecretRef": map[string]any{"name": "t"}}}}}})
	if len(facts) != 2 || facts[0].Value != "https://vault" || facts[1].Value != "Token" {
		t.Errorf("vault facts = %+v", facts)
	}
}

func TestExternalSecretOverview(t *testing.T) {
	obj := map[string]any{"metadata": map[string]any{"name": "db", "namespace": "shop"},
		"spec": map[string]any{"secretStoreRef": map[string]any{"name": "main", "kind": "ClusterSecretStore"},
			"data": []any{map[string]any{"secretKey": "password", "remoteRef": map[string]any{"key": "prod/db", "property": "pw", "version": "3"}}},
			"dataFrom": []any{map[string]any{"find": map[string]any{"name": map[string]any{"regexp": "^db"}}},
				map[string]any{"find": map[string]any{"tags": map[string]any{"a": "b"}}}, map[string]any{"extract": map[string]any{"key": "all"}}}},
		"status": esoReadyIs("False", "SecretSyncedError")}
	by := map[string]Section{}
	for _, s := range esoSecretSections(obj, time.Now()) {
		by[s.Title] = s
	}
	if f := by["Store Reference"].Fields[0]; f.Ref == nil || f.Ref.Namespace != "" || f.Ref.Kind != "ClusterSecretStore" {
		t.Errorf("store link = %+v", f)
	}
	if g := by["Secret Mappings (1)"].Grid; g == nil || g.Rows[0][2] != "pw  v3" {
		t.Errorf("mappings = %+v", g)
	}
	cards := by["Data Sources (3)"].Cards
	if len(cards) != 3 || cards[0].Title != "by name" || cards[1].Title != "by tags" || cards[2].Title != "all" {
		t.Errorf("sources = %+v", cards)
	}
}

package nativeui

import "testing"

func csiPod(name, phase string, volumes ...string) map[string]any {
	var vs []any
	for _, v := range volumes {
		vs = append(vs, map[string]any{"name": v, "csi": map[string]any{"driver": "secrets-store.csi.k8s.io",
			"volumeAttributes": map[string]any{"secretProviderClass": "vault"}}})
	}
	return map[string]any{"metadata": map[string]any{"name": name, "namespace": "shop", "uid": "uid-" + name},
		"spec": map[string]any{"volumes": vs}, "status": map[string]any{"phase": phase}}
}

func csiStatusOf(uid, target string, mounted bool) map[string]any {
	return map[string]any{"metadata": map[string]any{"ownerReferences": []any{map[string]any{"kind": "Pod", "uid": uid}}},
		"status": map[string]any{"podName": "web", "secretProviderClassName": "vault", "mounted": mounted, "targetPath": target}}
}

func TestSecretsStoreMounts(t *testing.T) {
	on := func(v string) string { return `C:\var\lib\kubelet\pods\x\volumes\kubernetes.io~csi\` + v + `\mount` }
	read := func(items ...map[string]any) csiRead { return csiRead{items: items, complete: true} }
	for _, x := range []struct {
		name     string
		pod      map[string]any
		statuses csiRead
		want     string
		tone     Tone
	}{
		{"mounted", csiPod("web", "Running", "a"), read(csiStatusOf("uid-web", on("a"), true)), "Mounted", ToneHealthy},
		{"reported not mounted", csiPod("web", "Running", "a"), read(csiStatusOf("uid-web", "", false)), "Reported not mounted", ToneDegraded},
		{"an earlier Pod of the name", csiPod("web", "Running", "a"), read(csiStatusOf("uid-old", on("a"), true)), "Mount not recorded", ToneNeutral},
		{"the other volume's status", csiPod("web", "Running", "a", "b"), read(csiStatusOf("uid-web", on("b"), true)), "Status shared", ToneNeutral},
		{"waiting", csiPod("web", "Pending", "a"), read(), "Not mounted yet", ToneDegraded},
		{"part of the list", csiPod("web", "Pending", "a"), csiRead{}, "Could not read all of this namespace’s mount state", ToneNeutral},
		{"denied", csiPod("web", "Running", "a"), csiRead{unknown: "forbidden"}, "No permission to read mount state", ToneNeutral},
	} {
		if text, tone := csiMount(x.pod, csiVolume{"a", "vault"}, x.statuses); text != x.want || tone != x.tone {
			t.Errorf("%s = %q %v, want %q %v", x.name, text, tone, x.want, x.tone)
		}
	}
	class := map[string]any{"metadata": map[string]any{"name": "vault", "namespace": "shop"}}
	s := csiUsage(class, read(csiPod("web", "Running", "b", "a"), csiPod("api", "Running", "a"), csiPod("none", "Running")), read())
	if s.Title != "Pods (3)" || s.Grid.Rows[0][0] != "api" || s.Grid.Rows[1][1] != "a" {
		t.Errorf("usage = %q %v", s.Title, s.Grid.Rows)
	}
	if s := csiUsage(class, csiRead{}, read()); s.Title != "Pods (0+)" || s.Lines[0] != "No Pod mounting this class was found in the Pods Radar could read." {
		t.Errorf("partial = %+v", s)
	}
}

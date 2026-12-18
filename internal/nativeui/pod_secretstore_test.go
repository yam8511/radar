package nativeui

import (
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

const csiPodUID = "00000000-0000-0000-0000-00000000a001"

func podCSIPod(t *testing.T, uid, phase string, running bool, class string) map[string]any {
	state := `{"running":{}}`
	if !running {
		state = `{"waiting":{"reason":"ContainerCreating"}}`
	}
	attrs := `{}`
	if class != "" {
		attrs = `{"secretProviderClass":"` + class + `"}`
	}
	return coreObj(t, `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"webapp","namespace":"default","uid":"`+uid+`"},
		"spec":{"containers":[{"name":"app","volumeMounts":[{"name":"secrets-store","mountPath":"/mnt/secrets-store"}]}],
		"volumes":[{"name":"kube-api-access","projected":{"sources":[]}},{"name":"secrets-store","csi":{"driver":"secrets-store.csi.k8s.io","volumeAttributes":`+attrs+`}}]},
		"status":{"phase":"`+phase+`","containerStatuses":[{"name":"app","state":`+state+`}]}}`)
}

func csiMountedStatus(t *testing.T, targetPath string) map[string]any {
	return coreObj(t, `{"apiVersion":"secrets-store.csi.x-k8s.io/v1","kind":"SecretProviderClassPodStatus",
		"metadata":{"name":"webapp-default-vault-database","namespace":"default","ownerReferences":[{"kind":"Pod","name":"webapp","uid":"`+csiPodUID+`"}]},
		"status":{"mounted":true,"objects":[{"id":"db-password","version":"v-hash-1"}],"podName":"webapp","secretProviderClassName":"vault-database",
		"targetPath":"`+targetPath+`"}}`)
}

var csiTarget = "/var/lib/kubelet/pods/" + csiPodUID + "/volumes/kubernetes.io~csi/secrets-store/mount"

func csiOK(items ...map[string]any) csiRead { return csiRead{items: items, complete: true} }

func csiFailed(uid string) csiEvent {
	return csiEvent{Reason: "FailedMount", EventType: "Warning", Count: 60, UID: uid, Timestamp: time.Date(2026, 10, 28, 14, 4, 50, 0, time.UTC),
		Message: `MountVolume.SetUp failed for volume "secrets-store" : rpc error: failed to login`}
}

func TestCSIPodMountState(t *testing.T) {
	running := podCSIPod(t, csiPodUID, "Running", true, "vault-database")
	waiting := podCSIPod(t, csiPodUID, "Pending", false, "vault-database")
	vol := csiPodVolumes(running)[0]
	two := podCSIPod(t, csiPodUID, "Running", true, "vault-database")
	spec := two["spec"].(map[string]any)
	spec["volumes"] = append(spec["volumes"].([]any), map[string]any{"name": "secrets-store-2",
		"csi": map[string]any{"driver": "secrets-store.csi.k8s.io", "volumeAttributes": map[string]any{"secretProviderClass": "vault-database"}}})
	vols := csiPodVolumes(two)
	lastOnSecond := csiMountedStatus(t, strings.Replace(csiTarget, "/secrets-store/", "/secrets-store-2/", 1))
	created := podCSIPod(t, csiPodUID, "Pending", false, "vault-database")
	created["metadata"].(map[string]any)["creationTimestamp"] = "2026-10-28T15:00:00Z"
	for _, c := range []struct {
		name     string
		pod      map[string]any
		vol      csiPodVolume
		statuses csiRead
		events   []csiEvent
		want     string
	}{
		{"mounted from the Pod-owned status", running, vol, csiOK(csiMountedStatus(t, csiTarget)), nil, "mounted"},
		{"an earlier Pod's status", podCSIPod(t, "other", "Running", true, "vault-database"), vol, csiOK(csiMountedStatus(t, csiTarget)), nil, "not-recorded"},
		{"kubelet failure while waiting", waiting, vol, csiOK(), []csiEvent{csiFailed("")}, "failed"},
		{"failure with statuses denied", waiting, vol, csiRead{unknown: "forbidden"}, []csiEvent{csiFailed("")}, "failed"},
		{"no status yet", waiting, vol, csiOK(), nil, "not-mounted-yet"},
		{"forbidden", running, vol, csiRead{unknown: "forbidden"}, nil, "unknown:forbidden"},
		{"loading", running, vol, csiRead{unknown: "loading"}, nil, "unknown:loading"},
		{"partial read", running, vol, csiRead{}, nil, "unknown:incomplete"},
		{"partial read while pending", waiting, vol, csiRead{}, nil, "unknown:incomplete"},
		{"the sibling's status", two, vols[0], csiOK(lastOnSecond), nil, "status-shared:secrets-store-2"},
		{"the sibling itself", two, vols[1], csiOK(lastOnSecond), nil, "mounted"},
		{"a Windows target path", running, vol, csiOK(csiMountedStatus(t, `c:\\var\\lib\\kubelet\\pods\\`+csiPodUID+`\\volumes\\kubernetes.io~csi\\secrets-store\\mount`)), nil, "mounted"},
		{"an earlier Pod's event by UID", created, vol, csiOK(), []csiEvent{csiFailed("old-pod-uid")}, "not-mounted-yet"},
		{"an earlier Pod's event by time", created, vol, csiOK(), []csiEvent{csiFailed("")}, "not-mounted-yet"},
		{"this Pod's event by UID", created, vol, csiOK(), []csiEvent{csiFailed(csiPodUID)}, "failed"},
		{"an old failure once running", running, vol, csiOK(csiMountedStatus(t, csiTarget)), []csiEvent{csiFailed("")}, "mounted"},
	} {
		m := csiPodMountOf(c.pod, c.vol, c.statuses, c.events)
		got := m.state + cond(m.reason != "", ":"+m.reason, "") + cond(m.shared != "", ":"+m.shared, "")
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestCSIMountFailurePicksTheVolumeAndTheLatest(t *testing.T) {
	pod := podCSIPod(t, csiPodUID, "Pending", false, "vault-database")
	other := csiFailed("")
	other.Message = strings.Replace(other.Message, `"secrets-store"`, `"secrets-store-2"`, 1)
	normal := csiFailed("")
	normal.EventType = "Normal"
	if _, ok := csiMountFailure(pod, "secrets-store", []csiEvent{other, normal}); ok {
		t.Error("matched another volume or a Normal event")
	}
	older := csiFailed("")
	older.Timestamp, older.Message = older.Timestamp.Add(-time.Hour), "old"
	if e, _ := csiMountFailure(pod, "secrets-store", []csiEvent{older, csiFailed("")}); e.Message == "old" {
		t.Error("did not return the latest")
	}
}

func TestCSILookupClass(t *testing.T) {
	spc := coreObj(t, `{"apiVersion":"secrets-store.csi.x-k8s.io/v1","metadata":{"name":"vault-database"},"spec":{"provider":"vault","parameters":{"roleName":"x"},
		"secretObjects":[{"secretName":"db-creds-synced","type":"Opaque","data":[{"key":"password","objectName":"db-password"}]}]}}`)
	foreign := coreObj(t, `{"apiVersion":"secrets-store.example.com/v1","metadata":{"name":"vault-database"}}`)
	for _, c := range []struct {
		class string
		read  csiRead
		want  string
	}{
		{"does-not-exist", csiOK(spc), "missing"},
		{"does-not-exist", csiRead{items: []map[string]any{spc}}, "unknown:incomplete"},
		{"vault-database", csiRead{unknown: "forbidden"}, "unknown:forbidden"},
		{"vault-database", csiRead{unknown: "loading"}, "unknown:loading"},
		{"vault-database", csiOK(foreign), "missing"},
		{"vault-database", csiOK(spc), "found"},
		{"", csiOK(spc), "missing"},
	} {
		l := csiLookupClass(c.class, c.read)
		if got := l.state + cond(l.reason != "", ":"+l.reason, ""); got != c.want {
			t.Errorf("%q: %s, want %s", c.class, got, c.want)
		}
	}
}

func csiList(items ...map[string]any) map[string]any {
	return map[string]any{"items": items, "coverage": map[string]any{"status": string(resourceapi.CoverageComplete),
		"scope": map[string]any{"type": "namespaces", "namespaces": map[string]any{"count": 1, "names": []string{"default"}}}, "gaps": []any{}}}
}

func csiOpenPod(h *harness, pod map[string]any, statuses []map[string]any, events []map[string]any) {
	h.route("/api/resources/pods/default/webapp", map[string]any{"resource": pod})
	h.route("/api/resources/secretproviderclasses", csiList(coreObj(h.t, `{"apiVersion":"secrets-store.csi.x-k8s.io/v1","kind":"SecretProviderClass","metadata":{"name":"vault-database","namespace":"default"},
		"spec":{"provider":"vault","parameters":{"vaultAddress":"http://vault.vault:8200"},"secretObjects":[{"secretName":"db-creds-synced","type":"Opaque","data":[{"key":"password","objectName":"db-password"}]}]}}`)))
	h.route("/api/resources/secretproviderclasspodstatuses", csiList(statuses...))
	h.route("/api/changes", events)
	h.app.openDetail(KindItem{Kind: "Pod", Resource: "pods"}, "default", "webapp")
	h.settle()
	h.tt.Frame()
	h.settle()
	h.tt.Frame()
}

func TestPodShowsItsSecretsStoreMounts(t *testing.T) {
	h := newHarness(t)
	status := csiMountedStatus(t, csiTarget)
	status["status"].(map[string]any)["objects"] = []any{map[string]any{"id": "db-password", "version": "qxQU7TaN3RP7gILOMFYEn_46Cza7kCkhPxkrQuLXXB0="}}
	csiOpenPod(h, podCSIPod(t, csiPodUID, "Running", true, "vault-database"), []map[string]any{status}, nil)
	h.wantTexts("mounted", "Secrets Store CSI (1)", "secrets-store", "app: /mnt/secrets-store", "vault-database", "vault",
		"db-creds-synced", "· Opaque", "· keys: password", "Mounted", "db-password", "· qxQU7TaN3RP7…")
	h.wantNoTexts("mounted", "http://vault.vault:8200")
}

func TestPodShowsAMissingClassAndTheMountFailure(t *testing.T) {
	h := newHarness(t)
	csiOpenPod(h, podCSIPod(t, csiPodUID, "Pending", false, "does-not-exist"), nil, []map[string]any{{"reason": "FailedMount", "eventType": "Warning", "count": 3,
		"timestamp": "2026-10-28T14:04:50Z", "message": `MountVolume.SetUp failed for volume "secrets-store" : SecretProviderClass "does-not-exist" not found`}})
	h.wantTexts("failed", "does-not-exist", "· not found in this namespace", "Mount failed",
		`MountVolume.SetUp failed for volume "secrets-store" : SecretProviderClass "does-not-exist" not found (×3)`)
}

func TestPodWithoutSecretsStoreVolumesReadsNothing(t *testing.T) {
	h := newHarness(t)
	h.route("/api/resources/pods/default/web-1", map[string]any{"resource": dockPod()})
	h.app.openDetail(KindItem{Kind: "Pod", Resource: "pods"}, "default", "web-1")
	h.settle()
	h.tt.Frame()
	h.settle()
	h.wantNoTexts("plain", "Secrets Store CSI")
	if n := h.api.hits("/api/resources/secretproviderclasses"); n != 0 {
		t.Errorf("read the classes %d times", n)
	}
}

func TestCSIMountNodeAndUnavailableMessage(t *testing.T) {
	running := podCSIPod(t, csiPodUID, "Running", true, "vault-database")
	vol := csiPodVolumes(running)[0]
	status := csiMountedStatus(t, csiTarget)
	status["metadata"].(map[string]any)["labels"] = map[string]any{csiNodeLabel: "worker-2"}
	if m := csiPodMountOf(running, vol, csiOK(status), nil); m.state != "mounted" || m.node != "worker-2" {
		t.Errorf("mounted %+v", m)
	}
	unknown := csiPodMountOf(running, vol, csiRead{unknown: "unavailable"}, nil)
	served := csiPodMountMessage(unknown, &APIError{Status: 404, Code: "kind_unknown", Message: "no such kind"})
	if served.message != "The Secrets Store CSI driver’s API is not served in this cluster." {
		t.Errorf("kind_unknown: %q", served.message)
	}
	if m := csiPodMountMessage(unknown, &APIError{Status: 500, Message: "etcd timeout"}); m.message != "etcd timeout" {
		t.Errorf("other error: %q", m.message)
	}
	forbidden := csiPodMountOf(running, vol, csiRead{unknown: "forbidden"}, nil)
	if m := csiPodMountMessage(forbidden, &APIError{Status: 403, Message: "denied"}); m.message != "" {
		t.Errorf("a denial carries no message: %q", m.message)
	}
}

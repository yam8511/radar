package nativeui

import (
	"slices"
	"strings"
	"testing"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

func pgTestSetting(name, value, context string, pending bool) cnpgsvc.CNPGParameterSetting {
	return cnpgsvc.CNPGParameterSetting{Name: name, Value: &value, Source: "configuration file", Context: context, PendingRestart: pending}
}

func pgTestSettings(pod, state string, settings ...cnpgsvc.CNPGParameterSetting) cnpgsvc.CNPGInstanceSettings {
	return cnpgsvc.CNPGInstanceSettings{Pod: pod, CNPGRuntimeSource: cnpgsvc.CNPGRuntimeSource{State: state}, Settings: settings}
}

func TestPgParamsView(t *testing.T) {
	declared := []cnpgsvc.CNPGParameterValue{{Name: "shared_buffers", Value: "256MB"}, {Name: "work_mem", Value: "8MB"}, {Name: "my.custom", Value: "x"}}
	resp := func(i ...cnpgsvc.CNPGInstanceSettings) cnpgsvc.CNPGParametersResponse {
		return cnpgsvc.CNPGParametersResponse{Declared: declared, Instances: i, CNPGRuntimeSource: cnpgsvc.CNPGRuntimeSource{State: "ok"}}
	}
	v := pgParamsViewOf(resp(
		pgTestSettings("pg-1", "ok", pgTestSetting("shared_buffers", "256MB", "postmaster", false), pgTestSetting("work_mem", "8MB", "sighup", false)),
		pgTestSettings("pg-2", "ok", pgTestSetting("shared_buffers", "128MB", "postmaster", true), pgTestSetting("work_mem", "8MB", "sighup", false)),
		pgTestSettings("pg-3", "unreachable")), declared, pgParamsScope{})
	if want := "3 declared · read on pg-1, pg-2 · not read on pg-3 · restart pending on pg-2 · 1 differ between instances"; v.summary.Text != want || v.summary.Tone != ToneDegraded {
		t.Errorf("summary %+v, want %q", v.summary, want)
	}
	if r := v.rows[0]; !r.differs || !slices.Equal(r.pendingRestart, []string{"pg-2"}) || r.takesEffect != "restart" {
		t.Errorf("shared_buffers %+v", r)
	}
	if r := v.rows[2]; !slices.Equal(r.unreported, []string{"pg-1", "pg-2"}) {
		t.Errorf("a parameter nobody reports %+v", r)
	}

	one := resp(pgTestSettings("orders-1", "ok", pgTestSetting("work_mem", "8MB", "sighup", false)))
	if s := pgParamsViewOf(one, declared, pgParamsScope{declared: 2, expected: []string{"orders-1", "orders-2"}}).summary; s.Text != "3 declared · read on orders-1 · orders-2 not running · 2 instances declared" || !s.Unknown {
		t.Errorf("a missing instance %+v", s)
	}
	if s := pgParamsViewOf(resp(), declared, pgParamsScope{}).summary; s.Text != "3 declared · no instance Pod to read" || !s.Unknown {
		t.Errorf("no Pod %+v", s)
	}
	later := append(slices.Clone(declared[:1]), cnpgsvc.CNPGParameterValue{Name: "new_parameter", Value: "on"})
	sampled := resp(pgTestSettings("pg-1", "ok", pgTestSetting("shared_buffers", "256MB", "postmaster", false)))
	sampled.Declared = declared[:1]
	if s := pgParamsViewOf(sampled, later, pgParamsScope{}).summary; s.Text != "2 declared · 1 sampled · 1 not sampled · read on pg-1" {
		t.Errorf("a parameter declared after the read %+v", s)
	}
}

func TestPgAvailabilityNeedsEvidence(t *testing.T) {
	ok := integration.ReadSource{State: "ok"}
	for _, tc := range []struct {
		name, role, want string
		ha               *cnpgsvc.CNPGClusterHAResponse
	}{
		{"nothing read", "rw", pgNotChecked, nil},
		{"endpoints refused", "rw", pgNotChecked, &cnpgsvc.CNPGClusterHAResponse{RWEndpoints: cnpgsvc.CNPGHAEndpoints{ReadSource: integration.ReadSource{State: "denied"}}}},
		{"no endpoint", "rw", "Unavailable: no ready endpoint", &cnpgsvc.CNPGClusterHAResponse{RWEndpoints: cnpgsvc.CNPGHAEndpoints{ReadSource: ok}}},
		{"only a primary", "ro", "Unavailable: no ready standby", &cnpgsvc.CNPGClusterHAResponse{Pods: ok, Instances: []cnpgsvc.CNPGHAInstance{{Role: "primary", Ready: true}}}},
		{"a role unknown", "ro", pgNotChecked, &cnpgsvc.CNPGClusterHAResponse{Pods: ok, Instances: []cnpgsvc.CNPGHAInstance{{Role: "unknown", Ready: true}}}},
		{"any instance", "r", "Ready instance observed", &cnpgsvc.CNPGClusterHAResponse{Pods: ok, Instances: []cnpgsvc.CNPGHAInstance{{Role: "primary", Ready: true}}}},
		{"a pooler", "pooler", pgNotChecked, &cnpgsvc.CNPGClusterHAResponse{Pods: ok}},
	} {
		if got := pgAvailability(pgEndpoint{role: tc.role}, tc.ha, ""); got.value != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got.value, tc.want)
		}
	}
}

func TestPgConnectCommands(t *testing.T) {
	info := pgConnectInfoOf(pgTabsCluster(), nil)
	if info.database.value != "shop" || info.owner.value != "shop" || len(info.endpoints) < 3 {
		t.Fatalf("connect info %+v", info)
	}
	rw := info.endpoints[0]
	if uri := pgConnectionURI(rw, info); !strings.Contains(uri, "pg-healthy-rw.pg") || !strings.Contains(uri, "/shop") {
		t.Errorf("uri %q", uri)
	}
	if cmd := pgPasswordCommand("pg-healthy-app", "pg", "it's"); !strings.Contains(cmd, `'it'\''s'`) || !strings.Contains(cmd, "pg-healthy-app") {
		t.Errorf("the context is not quoted: %s", cmd)
	}
}

func pgConfigHarness(t *testing.T, change func(*harness)) *harness {
	return pgTabsHarness(t, tabSpec, func(h *harness) {
		declared := []cnpgsvc.CNPGParameterValue{{Name: "jit", Value: "off"}, {Name: "shared_buffers", Value: "256MB"}, {Name: "work_mem", Value: "8MB"}}
		h.route(pgTabsPath+"parameters", cnpgsvc.CNPGParametersResponse{SampledAt: pgTabsTime(0), Permission: cnpgsvc.CNPGExecPermission{Exec: "allowed"}, Declared: declared, CNPGRuntimeSource: cnpgsvc.CNPGRuntimeSource{State: "ok"},
			Instances: []cnpgsvc.CNPGInstanceSettings{
				pgTestSettings("pg-healthy-1", "ok", pgTestSetting("jit", "off", "user", false), pgTestSetting("shared_buffers", "256MB", "postmaster", false), pgTestSetting("work_mem", "8MB", "user", false)),
				pgTestSettings("pg-healthy-2", "ok", pgTestSetting("jit", "off", "user", false), pgTestSetting("shared_buffers", "128MB", "postmaster", true), pgTestSetting("work_mem", "8MB", "user", false))}})
		if change != nil {
			change(h)
		}
	})
}

func TestCNPGConfigurationTab(t *testing.T) {
	h := pgConfigHarness(t, nil)
	text := h.allText()
	for _, want := range []string{"shared_buffers", "restart pending on pg-healthy-2", "pg-healthy-rw", "spec.bootstrap.initdb.database"} {
		if !strings.Contains(text, want) {
			t.Errorf("configuration missing %q; texts %q", want, h.tt.Texts())
		}
	}
}

func TestCNPGConfigurationReachabilityOpensTheServicesTab(t *testing.T) {
	h := pgConfigHarness(t, func(h *harness) {
		h.route("/api/resources/services/pg/pg-healthy-rw", map[string]any{"resource": map[string]any{"apiVersion": "v1", "kind": "Service",
			"metadata": map[string]any{"name": "pg-healthy-rw", "namespace": "pg"}, "spec": map[string]any{"type": "ClusterIP", "ports": []any{map[string]any{"port": float64(5432)}}}}})
	})
	h.click("Services pg-healthy-rw, pg-healthy-ro, pg-healthy-r · poolers none · database shop")
	h.settle()
	if !h.tt.HasText("Reachability →") {
		t.Fatalf("no link; texts %q", h.tt.Texts())
	}
	h.click("Reachability →")
	h.settle()
	h.settle()
	if d := h.app.detail; d.item.Kind != "Service" || d.name != "pg-healthy-rw" || d.tab != tabReach {
		t.Errorf("opened %s %s on %q", d.item.Kind, d.name, d.tab)
	}
}

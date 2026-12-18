package nativeui

import (
	"errors"
	"net/http"
	"testing"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

func pgMenuItem(items []pgOpItem, key string) (pgOpItem, bool) {
	for _, it := range items {
		if it.key == key {
			return it, true
		}
	}
	return pgOpItem{}, false
}

func TestCNPGClusterMenuSaysWhatEachDoesAndWhyNot(t *testing.T) {
	caps := pgOpsCaps()
	caps.Actions.Fence = integration.ActionCapability{Permission: "denied"}
	caps.Actions.Restore = pgOpsYes
	items := pgOpClusterMenu(&caps, "", "", false)
	if _, ok := pgMenuItem(items, "backup"); ok {
		t.Error("a page keeps Back up now out of the menu")
	}
	cases := []struct{ key, label, text string }{
		{"restart", "Restart instances…", ""},
		{"fence", "Fence instances…", "Your account may not do this (permission denied)"},
		{"hibernate", "Hibernate…", ""},
		{"psql", "Open SQL shell (psql)", ""},
		{"setMaintenance", "Allow node maintenance…", ""},
		{"report", "Download diagnostic report…", ""},
	}
	for _, c := range cases {
		it, ok := pgMenuItem(items, c.key)
		if !ok || it.label != c.label || it.reason != c.text || it.desc == "" {
			t.Errorf("%s: %+v", c.key, it)
		}
	}

	caps.Facts.Hibernated, caps.Facts.Maintenance.InProgress, caps.Facts.CurrentPrimary = true, true, ""
	items = pgOpClusterMenu(&caps, "", "Nothing to restore from yet: no backup destination and no completed Backup.", true)
	for key, want := range map[string]string{
		"backup":           "",
		"rehydrate":        "",
		"unsetMaintenance": "",
		"psql":             "No primary instance is reported",
		"restore":          "Nothing to restore from yet: no backup destination and no completed Backup.",
	} {
		if it, ok := pgMenuItem(items, key); !ok || it.reason != want {
			t.Errorf("%s: %+v", key, it)
		}
	}

	items = pgOpClusterMenu(nil, pgOpUnavailable(false, errors.New("Gateway timeout")), "", false)
	if it, _ := pgMenuItem(items, "restart"); it.reason != "Actions unavailable: what you may do could not be checked (Gateway timeout)" {
		t.Errorf("unread capabilities: %+v", it)
	}
	if it, _ := pgMenuItem(items, "report"); it.reason != "" {
		t.Errorf("the report needs no capability: %+v", it)
	}
	if got := pgOpUnavailable(false, nil); got != "Checking what you may do…" {
		t.Errorf("loading: %q", got)
	}
}

func TestCNPGInstanceLinksNameTheirBlocker(t *testing.T) {
	caps := pgOpsCaps()
	links := func(pod string) map[string]pgOpItem {
		out := map[string]pgOpItem{}
		for _, it := range pgOpInstanceLinks(&caps, pod) {
			out[it.key] = it
		}
		return out
	}
	primary := links("pg-healthy-1")
	if _, ok := primary["switchover"]; ok {
		t.Error("the primary offers Promote")
	}
	if _, ok := primary["destroy"]; ok {
		t.Error("the primary offers Destroy")
	}
	if links("nope") != nil && len(links("nope")) != 0 {
		t.Error("an unknown instance has operations")
	}

	delete(caps.InstanceActions, "pg-healthy-2")
	if got := links("pg-healthy-2")["psql"].reason; got != "Not available for this instance" {
		t.Errorf("psql without an instance verdict: %q", got)
	}
	caps.Facts.FencedInstances.All = true
	got := links("pg-healthy-3")
	if got["unfence"].reason != "The whole cluster is fenced; lift it from the cluster menu" {
		t.Errorf("lift: %+v", got["unfence"])
	}
	if _, ok := got["fence"]; ok {
		t.Error("a fenced instance offers Fence")
	}
	caps.Facts.FencedInstances.All = false
	if got := links("pg-healthy-3")["destroy"]; got.reason != "" {
		t.Errorf("unfenced, Destroy opens to explain the fence: %+v", got)
	}
}

func TestCNPGClusterHeaderMenuOpensTheOperation(t *testing.T) {
	h := pgOpsPage(t)
	h.until("the header", func() bool { return h.tt.HasText("Switchover") })
	h.click("More cluster actions")
	h.wantTexts("the menu", "Restart every instance, one at a time", "Stop PostgreSQL on chosen instances; Pods and data stay",
		"Nothing to restore from yet: no backup destination and no completed Backup.")
	h.click("Reload configuration…")
	if dl := h.app.cnpgOps.dl; dl == nil || dl.verb != "reload" {
		t.Fatalf("opened %+v", dl)
	}
}

func TestCNPGClusterHeaderWhenCapabilitiesFail(t *testing.T) {
	h := pgOpsHarness(t)
	h.route(pgOpsCluster+"/capabilities", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"Gateway timeout"}`, http.StatusGatewayTimeout)
	})
	h.app.openDetail(h.app.cnpgKindItem("Cluster"), "pg", "pg-healthy")
	h.settle()
	h.app.openFull(tabOverview)
	h.settle()
	h.until("the failure", func() bool { return h.app.detail != nil && h.app.detail.pg().caps.err != nil })
	h.click("More cluster actions")
	h.wantTexts("the menu", "Check again")
}

func TestCNPGScheduleHeaderNamesTheRunBlocker(t *testing.T) {
	h := pgOpsHarness(t)
	h.route(pgOpsSchedule+"/capabilities", cnpgsvc.CNPGScheduleCapabilitiesResponse{UID: "sb-uid", Context: "kind-demo",
		Facts: cnpgsvc.CNPGScheduleFacts{Generation: 2, Cluster: "pg-healthy", ClusterUID: "pg-healthy-uid", Schedule: "0 0 0 * * *"},
		Actions: cnpgsvc.CNPGScheduleActions{Suspend: pgOpsYes, Resume: pgOpsYes, SetSchedule: pgOpsYes,
			Run: integration.ActionCapability{Reason: "Configure a backup destination on pg-healthy first", ReasonCode: "backup_destination"}}})
	h.app.openDetail(h.app.cnpgKindItem("ScheduledBackup"), "pg", "nightly")
	h.settle()
	h.app.openFull(tabOverview)
	h.settle()
	h.until("the blocker", func() bool { return h.tt.HasText("Configure a backup destination on pg-healthy first") })
	h.wantTexts("the header", "Cluster pg-healthy Backups →", "Match nightly to the Barman plugin…", "Suspend", "Edit schedule")
}

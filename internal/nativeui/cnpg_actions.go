package nativeui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// CloudNativePG's own operations, through Radar's action routes: each one
// re-reads the object and refuses (409) when anything the confirmation showed
// has changed since, and never retries a disruptive write by itself.

func cnpgPath(plural, namespace, name string) string {
	return "/cnpg/" + plural + "/" + url.PathEscape(namespace) + "/" + url.PathEscape(name)
}

func (c *Client) CNPGClusterCapabilities(ctx context.Context, namespace, name string) (cnpgsvc.CNPGClusterCapabilitiesResponse, error) {
	var out cnpgsvc.CNPGClusterCapabilitiesResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/capabilities", nil, &out)
	return out, err
}

func (c *Client) CNPGScheduleCapabilities(ctx context.Context, namespace, name string) (cnpgsvc.CNPGScheduleCapabilitiesResponse, error) {
	var out cnpgsvc.CNPGScheduleCapabilitiesResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("scheduledbackups", namespace, name)+"/capabilities", nil, &out)
	return out, err
}

func (c *Client) CNPGPoolerCapabilities(ctx context.Context, namespace, name string) (cnpgsvc.CNPGPoolerCapabilitiesResponse, error) {
	var out cnpgsvc.CNPGPoolerCapabilitiesResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("poolers", namespace, name)+"/capabilities", nil, &out)
	return out, err
}

// CNPGDestroyPlan is what destroying an instance would delete.
func (c *Client) CNPGDestroyPlan(ctx context.Context, namespace, name, pod string) (cnpgsvc.CNPGDestroyPlan, error) {
	var out cnpgsvc.CNPGDestroyPlan
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/instances/"+url.PathEscape(pod)+"/destroy-plan", nil, &out)
	return out, err
}

// CNPGAction posts one reviewed action: the facts the dialog showed are
// echoed whole, and the server compares the ones the action binds.
func (c *Client) CNPGAction(ctx context.Context, plural, namespace, name, action, reviewedContext, uid string, facts, params any) (cnpgsvc.CNPGActionResult, error) {
	body := integration.ActionRequest{ReviewedContext: reviewedContext, UID: uid}
	var err error
	if body.Facts, err = json.Marshal(facts); err != nil {
		return cnpgsvc.CNPGActionResult{}, err
	}
	if params != nil {
		if body.Params, err = json.Marshal(params); err != nil {
			return cnpgsvc.CNPGActionResult{}, err
		}
	}
	var out cnpgsvc.CNPGActionResult
	err = c.send(ctx, http.MethodPost, cnpgPath(plural, namespace, name)+"/actions/"+action, nil, body, &out)
	return out, err
}

// cnpgActions are the operations in the object's menu. Choosing one calls
// openCNPGAction with the verb after "cnpg-"; one the server would refuse
// opens too and says why.
func cnpgActions(d *detailState) []actionItem {
	if d.item.Group != cnpgGroup {
		return nil
	}
	obj := d.read.Resource
	switch d.item.Kind {
	case "Cluster":
		out := []actionItem{
			{Verb: "cnpg-backup", Label: "Back up now…"},
			{Verb: "cnpg-switchover", Label: "Switch primary (switchover)…"},
			{Verb: "cnpg-restart", Label: "Restart instances…"},
			{Verb: "cnpg-reload", Label: "Reload configuration…"},
			{Verb: "cnpg-fence", Label: "Fence instances…"},
			{Verb: "cnpg-unfence", Label: "Lift fencing…"},
		}
		if str(obj, "metadata", "annotations", "cnpg.io/hibernation") == "on" {
			out = append(out, actionItem{Verb: "cnpg-rehydrate", Label: "Resume from hibernation…"})
		} else {
			out = append(out, actionItem{Verb: "cnpg-hibernate", Label: "Hibernate…", Danger: true})
		}
		if on, _ := dig(obj, "spec", "nodeMaintenanceWindow", "inProgress").(bool); on {
			out = append(out, actionItem{Verb: "cnpg-unsetMaintenance", Label: "End node maintenance…"})
		} else {
			out = append(out, actionItem{Verb: "cnpg-setMaintenance", Label: "Allow node maintenance…"})
		}
		return append(out,
			actionItem{Verb: "cnpg-psql", Label: "Open SQL shell (psql)"},
			actionItem{Verb: "cnpg-connect", Label: "Connect…"},
			actionItem{Verb: "cnpg-restore", Label: "Restore to a new cluster…"},
			actionItem{Verb: "cnpg-report", Label: "Download diagnostic report…"})
	case "ScheduledBackup":
		out := []actionItem{{Verb: "cnpg-run", Label: "Run now…"}}
		if suspended, _ := dig(obj, "spec", "suspend").(bool); suspended {
			out = append(out, actionItem{Verb: "cnpg-resume", Label: "Resume schedule…"})
		} else {
			out = append(out, actionItem{Verb: "cnpg-suspend", Label: "Suspend schedule…"})
		}
		return append(out, actionItem{Verb: "cnpg-setSchedule", Label: "Edit schedule…"})
	case "Pooler":
		if paused, _ := dig(obj, "spec", "pgbouncer", "paused").(bool); paused {
			return []actionItem{{Verb: "cnpg-resume", Label: "Resume…"}}
		}
		return []actionItem{{Verb: "cnpg-pause", Label: "Pause…"}}
	}
	return nil
}

// usableMethods are the backup methods a Back up now can take: a plugin that
// reports no backup capability cannot.
func usableMethods(cl *cnpgsvc.CNPGClusterCapabilitiesResponse) []cnpgsvc.CNPGBackupMethodFact {
	if cl == nil {
		return nil
	}
	var out []cnpgsvc.CNPGBackupMethodFact
	for _, m := range cl.Facts.BackupMethods {
		if m.Capability != "none" {
			out = append(out, m)
		}
	}
	return out
}

func firstUsableMethod(cl *cnpgsvc.CNPGClusterCapabilitiesResponse) int {
	for i, m := range usableMethods(cl) {
		if !m.Deprecated {
			return i
		}
	}
	return 0
}

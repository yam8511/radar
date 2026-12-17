package nativeui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/integration"
)

// What the operation dialogs choose and say about backup methods and standbys
// (web/src/components/cnpg/actions/actionModel.ts and lsn.ts).

// pgOpBackupName is the name kubectl-cnpg gives a backup.
func pgOpBackupName(cluster string, now time.Time) string {
	return cluster + "-" + now.UTC().Format("20060102150405")
}

func pgOpMethodKey(m cnpgsvc.CNPGBackupMethodFact) string { return m.Method + ":" + m.PluginName }

func pgOpMethodLabel(m cnpgsvc.CNPGBackupMethodFact) string {
	switch m.Method {
	case "plugin":
		return strings.TrimSpace("Plugin " + m.PluginName + cond(m.Capability == "unknown", " (backup support not reported)", ""))
	case "volumeSnapshot":
		return "Volume snapshot"
	}
	return "Barman object store (in-tree, deprecated)"
}

// pgOpLSN is a PostgreSQL LSN as a byte position; ok is false when it does not
// parse, which must not read as zero backlog.
func pgOpLSN(s string) (float64, bool) {
	hi, lo, found := strings.Cut(strings.TrimSpace(s), "/")
	if !found || len(hi) > 8 || len(lo) > 8 {
		return 0, false
	}
	h, err1 := strconv.ParseUint(hi, 16, 32)
	l, err2 := strconv.ParseUint(lo, 16, 32)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return float64(h<<32 + l), true
}

func pgOpLSNDistance(ahead, behind string) *float64 {
	a, ok1 := pgOpLSN(ahead)
	b, ok2 := pgOpLSN(behind)
	if !ok1 || !ok2 {
		return nil
	}
	d := math.Max(0, a-b)
	return &d
}

// pgOpStandby is one choice of the switchover.
type pgOpStandby struct {
	pod, podUID string
	ineligible  string
	lag         *float64
	// backlog is the WAL the primary wrote that this standby has not replayed.
	backlog         *float64
	state, sync     string
	concerns        []string
	notReceiving    bool
	metInReplicates bool
}

func pgOpStandbys(caps *cnpgsvc.CNPGClusterCapabilitiesResponse, rt *cnpgsvc.CNPGClusterRuntimeResponse) []pgOpStandby {
	var primary *cnpgsvc.CNPGInstanceStatus
	byPod := map[string]*cnpgsvc.CNPGInstanceStatus{}
	if rt != nil {
		for i := range rt.Instances {
			st := &rt.Instances[i].Status
			if st.CNPGInstanceStatusFacts == nil {
				continue
			}
			byPod[rt.Instances[i].Pod] = st
			if rt.Instances[i].Role == "primary" {
				primary = st
			}
		}
	}
	var out []pgOpStandby
	for _, i := range caps.Facts.Instances {
		if i.Pod == caps.Facts.CurrentPrimary {
			continue
		}
		s := pgOpStandby{pod: i.Pod, podUID: i.PodUID}
		per, ok := caps.InstanceActions[i.Pod]
		switch {
		case i.Fenced:
			s.ineligible = "fenced"
		case !i.PodExists:
			s.ineligible = "Pod missing"
		case !i.Ready:
			s.ineligible = "not ready"
		case ok && !per.SwitchoverTarget.Allowed:
			s.ineligible = orDefault(per.SwitchoverTarget.Reason, "not eligible")
		}
		own := byPod[i.Pod]
		if primary != nil {
			for _, r := range primary.Replication {
				if r.ApplicationName == i.Pod {
					s.metInReplicates, s.state, s.sync, s.lag = true, r.State, r.SyncState, r.ReplayLag
					s.backlog = pgOpLSNDistance(primary.CurrentLsn, r.ReplayLsn)
				}
			}
			// A standby with no row can still be measured by the position it
			// reports, if both are on one timeline.
			if !s.metInReplicates && own != nil && primary.Timeline != nil && own.Timeline != nil && *primary.Timeline == *own.Timeline {
				s.backlog = pgOpLSNDistance(primary.CurrentLsn, own.ReplayLsn)
			}
			if own != nil {
				if primary.State == "ok" && primary.Replication != nil && !s.metInReplicates {
					s.notReceiving = true
					s.concerns = append(s.concerns, "not connected to the primary")
				}
				if own.ReplayPaused || own.RoleDetail == "replayPaused" {
					s.concerns = append(s.concerns, "replay paused")
				}
				// A standby reports the timeline of its last checkpoint, so one that
				// streams from the primary is on the primary's whatever it says.
				if s.state != "streaming" && own.Timeline != nil && primary.Timeline != nil && *own.Timeline != *primary.Timeline {
					s.concerns = append(s.concerns, fmt.Sprintf("timeline %d, primary on %d", *own.Timeline, *primary.Timeline))
				}
			}
		}
		out = append(out, s)
	}
	return out
}

// pgOpDefaultStandby is the standby a switchover starts on: synchronous ones
// first, then the least WAL to replay, then the least delay. One that is not
// eligible or that the live read shows trouble with is left to the user.
func pgOpDefaultStandby(all []pgOpStandby) string {
	best := slices.DeleteFunc(slices.Clone(all), func(s pgOpStandby) bool { return s.ineligible != "" || len(s.concerns) > 0 })
	if len(best) == 0 {
		return ""
	}
	rank := func(s pgOpStandby) int { return cond(s.sync == "sync" || s.sync == "quorum", 0, 1) }
	val := func(f *float64) float64 {
		if f == nil {
			return math.Inf(1)
		}
		return *f
	}
	slices.SortStableFunc(best, func(a, b pgOpStandby) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		for _, pair := range [][2]float64{{val(a.backlog), val(b.backlog)}, {val(a.lag), val(b.lag)}} {
			if pair[0] < pair[1] {
				return -1
			} else if pair[0] > pair[1] {
				return 1
			}
		}
		return 0
	})
	return best[0].pod
}

// describe is what the dialog says beside a standby.
func (s pgOpStandby) describe(reading bool) string {
	if s.ineligible != "" {
		return s.ineligible
	}
	if len(s.concerns) > 0 {
		return strings.Join(s.concerns, " · ")
	}
	var parts []string
	for _, x := range []string{s.state, s.sync} {
		if x != "" {
			parts = append(parts, x)
		}
	}
	if s.backlog == nil && s.lag == nil {
		return strings.Join(append(parts, cond(reading, "lag loading…", "lag unknown")), " · ")
	}
	if s.backlog != nil {
		parts = append(parts, "backlog "+cnpgBytes(*s.backlog))
	}
	if s.lag != nil {
		parts = append(parts, "replay delay "+cnpgLag(*s.lag))
	}
	return strings.Join(parts, " · ")
}

// behind is the note under a chosen standby that still has WAL to replay.
func (s pgOpStandby) behind() string {
	if s.backlog == nil || *s.backlog <= 0 {
		return ""
	}
	if s.state == "" {
		return s.pod + " has " + cnpgBytes(*s.backlog) + " of WAL still to replay and isn't connected to the primary to receive it."
	}
	return s.pod + " has " + cnpgBytes(*s.backlog) + " of WAL still to replay; the switchover may take longer while it catches up."
}

func (s pgOpStandby) warning(rt *loaded[cnpgsvc.CNPGClusterRuntimeResponse]) string {
	if len(s.concerns) > 0 {
		return s.pod + ": " + strings.Join(s.concerns, " · ") + ". " +
			cond(s.notReceiving, "It is not receiving WAL from the current primary, so writes since then reach it only if it replays them from the WAL archive, and ", "") +
			"Radar cannot measure how far behind it is. Check its logs, or pick a streaming standby."
	}
	if s.lag != nil || s.backlog != nil {
		return ""
	}
	if rt.ok && rt.data.Permission.Proxy != "denied" {
		return "How far behind this standby is was not reported."
	}
	return "How far behind this standby is is unknown: live instance data is not readable."
}

func pgOpSourceText(s integration.ReadSource, what string) string {
	switch s.State {
	case "ok":
		return ""
	case "denied":
		if g := grantText(s.Grant); g != "" {
			return "No access to " + what + " (needs " + g + ")"
		}
		return "No access to " + what
	case "notInstalled":
		return orDefault(s.Reason, what+": not available in this CloudNativePG version")
	case "notFound":
		return orDefault(s.Reason, "No "+what)
	case "unavailable":
		return orDefault(s.Reason, what+": unavailable")
	}
	if s.Reason != "" {
		return what + " could not be read: " + s.Reason
	}
	return what + " could not be read"
}

func pgOpQuorumText(q cnpgsvc.CNPGHAQuorum) string {
	if !q.Enabled {
		if q.Number == nil && q.Method == "" {
			return "Off (asynchronous replication)"
		}
		n := ""
		if q.Number != nil {
			n = fmt.Sprint(*q.Number)
		}
		return strings.Join(strings.Fields("Synchronous "+q.Method+" "+n), " ") + " · quorum failover off"
	}
	switch {
	case q.Object.State != "ok":
		return "Quorum failover on · " + pgOpSourceText(q.Object, "FailoverQuorum")
	case q.N == nil || q.W == nil:
		return "Quorum failover on · no synchronous configuration recorded: a failover would wait"
	}
	base := fmt.Sprintf("W %d of N %d potentially synchronous", *q.W, *q.N)
	if q.R == nil || q.Holds == nil {
		return base + " · promotable replicas unknown"
	}
	return fmt.Sprintf("%s · R %d promotable · R + W %s N", base, *q.R, cond(*q.Holds, ">", "≤"))
}

func pgOpPDBText(b cnpgsvc.CNPGHAPDBs) string {
	if b.State != "ok" {
		return pgOpSourceText(b.ReadSource, "PodDisruptionBudgets")
	}
	if len(b.Items) == 0 {
		return cond(b.Enabled, "None found although spec.enablePDB is on", "Disabled (spec.enablePDB: false): node drains are not held back")
	}
	var parts []string
	for _, x := range b.Items {
		who := x.Name
		switch x.Role {
		case "primary":
			who = "primary"
		case "replicas":
			who = "standbys"
		}
		parts = append(parts, fmt.Sprintf("%s: %s allowed (%d/%d healthy)", who, plural(int(x.DisruptionsAllowed), "disruption", "disruptions"), x.CurrentHealthy, x.ExpectedPods))
	}
	return strings.Join(parts, " · ")
}

// pgOpOperatorNote says whether anything will act on the write. warn is set
// when the operator was seen not to.
func pgOpOperatorNote(v cnpgsvc.CNPGOperatorVerdict) (text string, warn bool) {
	switch {
	case v.State == "notReconciling":
		why := make([]string, 0, len(v.Reasons))
		for _, r := range v.Reasons {
			why = append(why, capSentence(r))
		}
		return strings.Join(strings.Fields("The CloudNativePG operator is not reconciling this cluster. "+strings.Join(why, " ")+
			" The API server may accept this change, but nothing acts on it until an operator instance leads again."), " "), true
	case v.State == "unknown" && v.Unknown != "":
		return "Radar couldn't confirm the operator is running (" + v.Unknown + ").", false
	}
	return "", false
}

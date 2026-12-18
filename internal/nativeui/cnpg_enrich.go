package nativeui

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/auth"
	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"github.com/skyhook-io/radar/internal/prometheus"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// What joins the fleet after it is built from the cached objects: disk use and
// replication lag from Prometheus, and what a cluster's instance managers
// report about its standbys and slots.

const (
	cnpgDiskWarning  = 0.8
	cnpgDiskCritical = 0.9
	cnpgDiskSource   = "kubelet volume stats via Prometheus"

	cnpgNoPrometheus   = "Prometheus not connected"
	cnpgLagUnmeasured  = "Pod readiness does not show whether a replica is streaming"
	cnpgSlotWarning    = 1 << 30
	cnpgLagWarning     = 30
	cnpgLagCritical    = 300
	cnpgReasonStandby  = "CNPGStandbyNotReceiving"
	cnpgReasonSlot     = "CNPGInactiveSlot"
	cnpgReasonLag      = "CNPGSustainedLag"
	cnpgByPrometheus   = "Prometheus"
	cnpgByPodName      = "Prometheus, matched by Pod name"
	cnpgByClaimName    = "kubelet, matched by claim name"
	cnpgByInstanceMgr  = "the instance manager"
	cnpgLiveGapSource  = "The primary’s pg_stat_replication and each standby’s /pg/status, read through the instance manager"
	cnpgLiveSlotSource = "The primary’s /pg/status replication slots (active) and the exporter’s retained WAL"
)

// rank orders readings from calm to bad. Unknown ranks above healthy: a
// combined reading never looks calmer than a part that could not be read.
func (f fact) rank() int {
	switch {
	case f.Tone == ToneUnhealthy, f.Tone == ToneAlert:
		return 4
	case f.Tone == ToneDegraded:
		return 3
	case f.Unknown:
		return 2
	case f.Tone == ToneHealthy:
		return 0
	}
	return 1
}

// worstOf gives f the worse of its own tone and that of the others.
func (f fact) worstOf(others ...fact) fact {
	for _, o := range others {
		if o.rank() > f.rank() {
			f.Tone, f.Unknown = o.Tone, o.Unknown
		}
	}
	return f
}

// grantText is a permission as the web UI words it, "" for none.
func grantText(g *auth.Grant) string {
	if g == nil {
		return ""
	}
	res := g.Resource
	if g.Namespace != "" {
		if g.Subresource != "" {
			res += "/" + g.Subresource
		}
		if g.Group != "" {
			res += " (" + g.Group + ")"
		}
		return g.Verb + " " + res + " in namespace " + g.Namespace
	}
	if g.Group != "" {
		res += "." + g.Group
	}
	if g.Subresource != "" {
		res += "/" + g.Subresource
	}
	return g.Verb + " " + res + " cluster-wide"
}

func needsGrant(g *auth.Grant, reason string) string {
	if t := grantText(g); t != "" {
		return "Needs " + t
	}
	return reason
}

// cnpgBytes are binary units as every CloudNativePG view prints them.
func cnpgBytes(n float64) string {
	u := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for n >= 1024 && i < len(u)-1 {
		n /= 1024
		i++
	}
	if n >= 10 || i == 0 {
		return fmt.Sprintf("%.0f %s", n, u[i])
	}
	return fmt.Sprintf("%.1f %s", n, u[i])
}

// cnpgLag rounds down, so a lower bound stays one.
func cnpgLag(s float64) string {
	switch {
	case s <= 0:
		return "0 s"
	case s < 1:
		return fmt.Sprintf("%.0f ms", math.Floor(s*1000))
	case s < 10:
		return fmt.Sprintf("%.1f s", math.Floor(s*10)/10)
	case s < 100:
		return fmt.Sprintf("%.0f s", math.Floor(s))
	}
	minutes := int(s / 60)
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d h", minutes/60)
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}

func cnpgLagTone(s float64) Tone {
	switch {
	case s >= 30:
		return ToneUnhealthy
	case s >= 5:
		return ToneDegraded
	}
	return ToneHealthy
}

// cnpgReplicationTone: a missing standby is degraded, and the lag of those
// that stream can make it worse; a missing one never hides a severe lag.
func cnpgReplicationTone(streaming, expected int, maxLag *float64) Tone {
	f := fact{Tone: cond(streaming < expected, ToneDegraded, ToneHealthy)}
	if maxLag != nil {
		f = f.worstOf(fact{Tone: cnpgLagTone(*maxLag)})
	}
	return f.Tone
}

func cnpgDiskTone(ratio float64) Tone {
	switch {
	case ratio >= cnpgDiskCritical:
		return ToneUnhealthy
	case ratio >= cnpgDiskWarning:
		return ToneDegraded
	}
	return ToneHealthy
}

func cnpgVolumeRole(role, tablespace string) string {
	switch role {
	case "PG_DATA":
		return "data volume"
	case "PG_WAL":
		return "WAL volume"
	case "PG_TABLESPACE":
		return cond(tablespace != "", "tablespace "+tablespace+" volume", "tablespace volume")
	}
	return "volume"
}

func unverified(i *prometheus.SeriesIsolation) bool { return i != nil && i.Mode == "unverified" }

// isolationCaveat: a finding stated as this cluster's must say when its
// series were matched by name alone.
func isolationCaveat(i *prometheus.SeriesIsolation) string {
	if unverified(i) {
		return " " + i.Note + "."
	}
	return ""
}

func cnpgDiskFact(r *cnpgsvc.CNPGClusterDisk) fact {
	if r == nil {
		return fact{Text: "Not read", Unknown: true}
	}
	if m := r.Max; m != nil && (r.State == "ok" || r.State == "partial") {
		partial := ""
		if r.State == "partial" {
			partial = fmt.Sprintf(" · %d of %d volumes measured", r.Measured, r.Claims)
		}
		return fact{Text: fmt.Sprintf("%.0f%% used", math.Round(m.Ratio*100)), Tone: cnpgDiskTone(m.Ratio),
			Source: fmt.Sprintf("Fullest: %s of %s, %s of %s · %s%s.%s", cnpgVolumeRole(m.Role, m.Tablespace), m.Instance,
				cnpgBytes(float64(m.UsedBytes)), cnpgBytes(float64(m.CapacityBytes)), cnpgDiskSource, partial, isolationCaveat(r.Isolation))}
	}
	switch r.State {
	case "denied":
		return fact{Text: "No access", Unknown: true, Source: needsGrant(r.Grant, r.Reason)}
	case "noPrometheus":
		return fact{Text: "No usage metrics", Unknown: true, Source: cnpgNoPrometheus, Detail: r.Reason}
	case "noSeries", "ok", "partial":
		return fact{Text: "No usage metrics", Unknown: true, Source: orDefault(r.Reason, "Used space needs Prometheus with kubelet volume stats")}
	case "notRead":
		return fact{Text: "Not measured", Unknown: true, Source: r.Reason}
	}
	return fact{Text: "Unavailable", Unknown: true, Source: r.Reason}
}

func (r *cnpgFleetRow) subject() veleroRef {
	return veleroRef{Kind: "Cluster", Group: cnpgGroup, Namespace: r.Namespace, Name: r.Name}
}

func (r *cnpgFleetRow) key() string { return r.Namespace + "/" + r.Name }

// withProblems adds problems, replacing any with the same id, and drops those
// a newer, complete read has disproven.
func (r *cnpgFleetRow) withProblems(added []cnpgProblem, drop func(cnpgProblem) bool) {
	if len(added) == 0 && drop == nil {
		return
	}
	out := slices.Clone(added)
	for _, p := range r.Problems {
		if drop != nil && drop(p) || slices.ContainsFunc(added, func(q cnpgProblem) bool { return q.ID == p.ID }) {
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return cnpgProblemBefore(out[i], out[j]) })
	r.Problems = out
	r.Attention, r.Categories = false, map[string]bool{}
	for _, p := range out {
		if p.Severity != cnpgPosture {
			r.Attention = true
			r.Categories[p.Category] = true
		}
	}
}

// joinDisk gives every row its disk fact; a volume past the warning threshold
// is a problem. Only a measurement raises one.
func (f *cnpgFleet) joinDisk(readings []cnpgsvc.CNPGClusterDisk) {
	for i := range f.Rows {
		r := &f.Rows[i]
		var reading *cnpgsvc.CNPGClusterDisk
		for j := range readings {
			if readings[j].Namespace == r.Namespace && readings[j].Name == r.Name {
				reading = &readings[j]
			}
		}
		disk := cnpgDiskFact(reading)
		r.Disk = &disk
		if reading == nil || reading.Max == nil || reading.Max.Ratio < cnpgDiskWarning || reading.State != "ok" && reading.State != "partial" {
			continue
		}
		m := reading.Max
		p := cnpgProblem{ID: "disk:" + r.key(), Severity: cond(m.Ratio >= cnpgDiskCritical, cnpgCritical, cnpgWarning), Category: "availability",
			Title:   fmt.Sprintf("The %s of %s is %.0f%% full", cnpgVolumeRole(m.Role, m.Tablespace), m.Instance, math.Round(m.Ratio*100)),
			Detail:  fmt.Sprintf("%s of %s used, from %s.%s", cnpgBytes(float64(m.UsedBytes)), cnpgBytes(float64(m.CapacityBytes)), cnpgDiskSource, isolationCaveat(reading.Isolation)),
			Subject: r.subject(), Source: cnpgFromMeasurement}
		if unverified(reading.Isolation) {
			p.MeasuredBy, p.Unverified = cnpgByClaimName, true
		}
		r.withProblems([]cnpgProblem{p}, nil)
	}
	f.settle()
}

func cnpgStandbyProblem(r *cnpgFleetRow, g cnpgStandbyGap) cnpgProblem {
	ev := strings.Join(g.Evidence, "; ")
	if ev != "" {
		ev = strings.ToUpper(ev[:1]) + ev[1:]
	}
	return cnpgProblem{ID: "standby:" + r.key() + ":" + g.Pod, Reason: cnpgReasonStandby, Severity: cond(g.NoneReceiving, cnpgCritical, cnpgWarning), Category: "availability",
		Title: g.Pod + " is not receiving WAL from the primary", Short: g.Pod + " not receiving WAL",
		Detail:  ev + ". While it does not stream, the primary keeps WAL for its slot, and it falls behind unless it replays WAL from the archive; a replay lag of 0 does not mean it is caught up, only that nothing new reached it.",
		Subject: veleroRef{Kind: "Pod", Namespace: r.Namespace, Name: g.Pod}, Source: cnpgFromMeasurement, MeasuredBy: g.MeasuredBy, SourceDetail: g.SourceDetail, Unverified: g.Unverified}
}

// cnpgStandbyGap is a standby that receives nothing from the primary. Its
// replay lag reads 0, because nothing new arrives to replay.
type cnpgStandbyGap struct {
	Pod           string
	Evidence      []string
	MeasuredBy    string
	SourceDetail  string
	NoneReceiving bool
	Unverified    bool
}

type cnpgSlotRetention struct {
	Slot, Pod, Standby       string
	Bytes                    float64
	MeasuredBy, SourceDetail string
	Unverified               bool
}

func cnpgSlotProblem(r *cnpgFleetRow, s cnpgSlotRetention) cnpgProblem {
	forWhom, until := "", "its consumer"
	if s.Standby != "" {
		forWhom, until = " for "+s.Standby, s.Standby
	}
	return cnpgProblem{ID: "slot:" + r.key() + ":" + s.Slot, Reason: cnpgReasonSlot, Slot: s.Slot, Severity: cnpgWarning, Category: "availability",
		Title:   fmt.Sprintf("Inactive slot %s holds %s of WAL on %s%s", s.Slot, cnpgBytes(s.Bytes), s.Pod, forWhom),
		Short:   cnpgBytes(s.Bytes) + " of WAL held" + orDefault(forWhom, " by "+s.Slot),
		Detail:  "PostgreSQL keeps every WAL file the slot still needs until " + until + " catches up or the slot is dropped, so this grows while the slot stays inactive. Storage shows it beside the volume's other WAL.",
		Subject: r.subject(), Source: cnpgFromMeasurement, MeasuredBy: s.MeasuredBy, SourceDetail: s.SourceDetail, Instance: s.Standby, Unverified: s.Unverified}
}

// cnpgHASlot is the slot CloudNativePG keeps for an instance.
func cnpgHASlot(cluster *unstructured.Unstructured, instance string) string {
	return orDefault(str(cluster.Object, "spec", "replicationSlots", "highAvailability", "slotPrefix"), "_cnpg_") + strings.ReplaceAll(instance, "-", "_")
}

func cnpgSlotInstance(cluster *unstructured.Unstructured, slot string, instances []string) string {
	for _, i := range instances {
		if cnpgHASlot(cluster, i) == slot {
			return i
		}
	}
	return ""
}

func (r *cnpgFleetRow) currentPrimary() string {
	return str(r.Cluster.Object, "status", "currentPrimary")
}

func (f *cnpgFleet) joinMetrics(m cnpgsvc.CNPGFleetMetricsResponse) {
	for i := range f.Rows {
		r := &f.Rows[i]
		var reading cnpgsvc.CNPGClusterFleetMetrics
		for _, x := range m.Clusters {
			if x.Namespace == r.Namespace && x.Name == r.Name {
				reading = x
			}
		}
		r.Growth = cnpgGrowthFact(reading.Growth, m)
		if r.Replication.Source == cnpgLagUnmeasured {
			r.Replication = measuredReplication(r, reading.Lag, m)
		}
		if m.Source == "prometheus" {
			var added []cnpgProblem
			added = append(added, sustainedLag(r, reading.Lag, m)...)
			added = append(added, fleetStandbys(r, reading.Lag, m)...)
			added = append(added, fleetSlots(r, reading.Slots)...)
			r.withProblems(added, nil)
		}
	}
	f.settle()
}

func cnpgGrowthFact(g cnpgsvc.CNPGFleetGrowth, m cnpgsvc.CNPGFleetMetricsResponse) *fact {
	if m.Source == "none" || g.State != "ok" || g.BytesPerHour == nil {
		return nil
	}
	day := *g.BytesPerHour * 24
	text := "flat over 6 h"
	if math.Abs(day) >= 1024 {
		text = cond(day > 0, "+", "−") + cnpgBytes(math.Abs(day)) + "/day"
	}
	of := ""
	if g.Instance != "" {
		of = " of " + g.Instance
	}
	return &fact{Text: text, Source: "Fastest-growing: " + orDefault(g.Claim, "a volume") + of + " · " + orDefault(m.GrowthSource, cnpgByPrometheus) + "." + isolationCaveat(g.Isolation)}
}

// expectedStandbys is how many instances should be following; every instance
// of a replica cluster is in recovery, its designated primary included.
func (r *cnpgFleetRow) expectedStandbys() (int, bool) {
	if r.Desired == nil {
		return 0, false
	}
	if r.Replica {
		return int(*r.Desired), true
	}
	return max(0, int(*r.Desired)-1), true
}

func measuredReplication(r *cnpgFleetRow, lag cnpgsvc.CNPGFleetLag, m cnpgsvc.CNPGFleetMetricsResponse) fact {
	prefix := strings.TrimSuffix(r.Replication.Text, " · lag unknown")
	unknown := func(source, detail string) fact {
		return fact{Text: prefix + " · lag unknown", Unknown: true, Source: source, Detail: detail}
	}
	if m.Source == "none" {
		return unknown(cnpgNoPrometheus, m.Reason)
	}
	from := orDefault(m.LagSource, cnpgByPrometheus)
	switch lag.State {
	case "ok":
		down := slices.DeleteFunc(slices.Clone(lag.ReceiverDown), func(pod string) bool { return r.Replica && pod == r.currentPrimary() })
		if len(down) > 0 {
			who := fmt.Sprintf("%d standbys", len(down))
			if len(down) == 1 {
				who = down[0]
			}
			tone := ToneDegraded
			if lag.Receiving != nil && *lag.Receiving == 0 && lag.Standbys != nil && *lag.Standbys == len(down) {
				tone = ToneUnhealthy
			}
			return fact{Text: prefix + " · " + who + " not receiving WAL", Tone: tone,
				Source: "WAL receiver down on " + strings.Join(down, ", ") + " (cnpg_pg_replication_is_wal_receiver_up = 0) · " + from + "." + isolationCaveat(lag.Isolation)}
		}
		if lag.Seconds == nil {
			break
		}
		want, known := r.expectedStandbys()
		partial := known && lag.LagStandbys != nil && *lag.LagStandbys < want
		text := prefix + " · lag " + cnpgLag(*lag.Seconds)
		if partial {
			text += fmt.Sprintf(" (%d of %d %s reporting)", *lag.LagStandbys, want, cond(r.Replica, "instances", "standbys"))
		}
		source := "Largest standby replay lag, " + orDefault(lag.Pod, "a standby") + " · " + from + "."
		if lag.ReceiverUnknown {
			text += " · streaming unverified"
			source += " The exporter reported no WAL receiver state, and a standby that receives nothing also reads 0."
		}
		if r.Replica {
			text += " · upstream feed not assessed"
			source += " The designated primary replays WAL from an external cluster; Radar does not assess that feed."
		}
		out := fact{Text: text, Tone: cnpgLagTone(*lag.Seconds), Source: source + isolationCaveat(lag.Isolation)}
		if lag.ReceiverUnknown || (partial || r.Replica) && out.Tone == ToneHealthy {
			out.Tone, out.Unknown = ToneNeutral, true
		}
		return out
	case "noStandby":
		return unknown("No standby reports lag: "+orDefault(lag.Reason, "no instance reports being a standby")+" · "+from, "")
	case "denied":
		return unknown(needsGrant(lag.Grant, lag.Reason), "")
	}
	return unknown(orDefault(lag.Reason, "Replication lag needs Prometheus scraping the CNPG exporter"), "")
}

func sustainedLag(r *cnpgFleetRow, lag cnpgsvc.CNPGFleetLag, m cnpgsvc.CNPGFleetMetricsResponse) []cnpgProblem {
	if lag.State != "ok" || lag.SustainedSeconds == nil || *lag.SustainedSeconds < cnpgLagWarning {
		return nil
	}
	floor, pod := cnpgLag(*lag.SustainedSeconds), orDefault(lag.SustainedPod, "A standby")
	short, words := windowText(lag.SustainedWindow)
	p := cnpgProblem{ID: "lag:" + r.key(), Reason: cnpgReasonLag, Severity: cond(*lag.SustainedSeconds >= cnpgLagCritical, cnpgCritical, cnpgWarning), Category: "availability",
		Title:   fmt.Sprintf("%s ≥ %s behind in every sample for %s", pod, floor, short),
		Short:   fmt.Sprintf("%s: all samples ≥ %s behind (%s)", pod, floor, short),
		Detail:  "Lowest replay lag in the samples Prometheus recorded over the last " + words + ". If Prometheus missed some scrapes, those moments aren't included. If it was still that far behind, a failover to it would lose or wait on that much WAL." + isolationCaveat(lag.Isolation),
		Subject: r.subject(), Source: cnpgFromMeasurement, MeasuredBy: cnpgByPrometheus, SourceDetail: orDefault(m.LagSource, cnpgByPrometheus)}
	if unverified(lag.Isolation) {
		p.MeasuredBy, p.Unverified = cnpgByPodName, true
	}
	return []cnpgProblem{p}
}

func fleetStandbys(r *cnpgFleetRow, lag cnpgsvc.CNPGFleetLag, m cnpgsvc.CNPGFleetMetricsResponse) []cnpgProblem {
	if lag.State != "ok" || r.Hibernated {
		return nil
	}
	_, words := windowText(lag.ReceiverDownWindow)
	// "None receives" only when every expected standby reported its receiver
	// and every one was down; one that did not report leaves it open.
	none := false
	if r.Desired != nil && *r.Desired > 1 && lag.Receiving != nil && lag.Standbys != nil {
		want := int(*r.Desired) - 1
		none = *lag.Receiving == 0 && *lag.Standbys == want && len(lag.ReceiverDownSustained) == want
	}
	var out []cnpgProblem
	for _, pod := range lag.ReceiverDownSustained {
		// A replica cluster's designated primary may be fed from the WAL
		// archive with no receiver at all.
		if r.Replica && pod == r.currentPrimary() {
			continue
		}
		out = append(out, cnpgStandbyProblem(r, cnpgStandbyGap{Pod: pod,
			Evidence:     []string{"its WAL receiver was down in every sample Prometheus recorded over the last " + words},
			MeasuredBy:   cond(unverified(lag.Isolation), cnpgByPodName, cnpgByPrometheus),
			SourceDetail: "cnpg_pg_replication_is_wal_receiver_up = 0 while cnpg_pg_replication_in_recovery = 1 · " + orDefault(m.LagSource, cnpgByPrometheus),
			Unverified:   unverified(lag.Isolation), NoneReceiving: none}))
	}
	return out
}

func fleetSlots(r *cnpgFleetRow, s cnpgsvc.CNPGFleetSlots) []cnpgProblem {
	if s.State != "ok" {
		return nil
	}
	var pods []string
	for _, p := range r.Pods {
		pods = append(pods, p.Name)
	}
	var out []cnpgProblem
	for _, x := range s.Inactive {
		// CloudNativePG copies HA slots to the standbys, where nothing streams
		// from them: only the primary's copy means a consumer stopped.
		if x.Role != "primary" || x.Bytes == nil || *x.Bytes < cnpgSlotWarning {
			continue
		}
		out = append(out, cnpgSlotProblem(r, cnpgSlotRetention{Slot: x.Slot, Pod: x.Pod, Bytes: *x.Bytes, Standby: cnpgSlotInstance(r.Cluster, x.Slot, pods),
			MeasuredBy:   cond(unverified(s.Isolation), cnpgByPodName, cnpgByPrometheus),
			SourceDetail: "cnpg_pg_replication_slots_pg_wal_lsn_diff where cnpg_pg_replication_slots_active = 0 (physical slots)", Unverified: unverified(s.Isolation)}))
	}
	return out
}

var goWindow = regexp.MustCompile(`^(?:(\d+)h)?(?:(\d+)m)?(?:0s)?$`)

// windowText is "10m0s" as "10 min" for a title and "10 minutes" in a sentence.
func windowText(d string) (short, words string) {
	if d == "" {
		return "minutes", "several minutes"
	}
	m := goWindow.FindStringSubmatch(d)
	if m == nil {
		return d, d
	}
	h, _ := strconv.Atoi(m[1])
	mins, _ := strconv.Atoi(m[2])
	mins += h * 60
	if mins >= 60 && mins%60 == 0 {
		return fmt.Sprintf("%d h", mins/60), plural(mins/60, "hour", "hours")
	}
	return fmt.Sprintf("%d min", mins), plural(mins, "minute", "minutes")
}

// ---- The instance managers

func cnpgPrimaryOf(rt *cnpgsvc.CNPGClusterRuntimeResponse) *cnpgsvc.CNPGInstanceRuntime {
	if rt == nil {
		return nil
	}
	for i := range rt.Instances {
		if rt.Instances[i].Role == "primary" {
			return &rt.Instances[i]
		}
	}
	return nil
}

// answered says the instance manager gave facts, complete or not.
func answered(i *cnpgsvc.CNPGInstanceRuntime) bool {
	return i != nil && i.Status.CNPGInstanceStatusFacts != nil && (i.Status.State == "ok" || i.Status.State == "partial")
}

func cnpgFenced(cluster *unstructured.Unstructured) (all bool, pods []string) {
	raw := cluster.GetAnnotations()["cnpg.io/fencedInstances"]
	if raw == "" || json.Unmarshal([]byte(raw), &pods) != nil {
		return false, nil
	}
	return slices.Contains(pods, "*"), pods
}

// cnpgLiveGaps are the standbys with no row in the primary's
// pg_stat_replication although they answered themselves. A fenced standby is
// stopped on purpose and one running pg_rewind is rejoining: neither is a gap.
func cnpgLiveGaps(r *cnpgFleetRow, rt *cnpgsvc.CNPGClusterRuntimeResponse) []cnpgStandbyGap {
	primary := cnpgPrimaryOf(rt)
	if !answered(primary) || primary.Status.State != "ok" || primary.Status.Replication == nil || r.Hibernated {
		return nil
	}
	all, fenced := cnpgFenced(r.Cluster)
	if all {
		return nil
	}
	reps := primary.Status.Replication
	standbys := 0
	var out []cnpgStandbyGap
	for i := range rt.Instances {
		in := &rt.Instances[i]
		if in.Role == "primary" {
			continue
		}
		standbys++
		if connectedTo(reps, in.Pod) || slices.Contains(fenced, in.Pod) || !answered(in) || in.Status.RoleDetail == "pgRewind" {
			continue
		}
		ev := []string{"it has no row in the primary’s pg_stat_replication"}
		if !in.Status.IsWalReceiverActive || in.Status.RoleDetail == "fileBased" {
			ev = append(ev, "it reports no active WAL receiver")
		}
		if in.Status.ReplayPaused || in.Status.RoleDetail == "replayPaused" {
			ev = append(ev, "its WAL replay is paused")
		}
		if t, pt := in.Status.Timeline, primary.Status.Timeline; t != nil && pt != nil && *t != *pt {
			ev = append(ev, fmt.Sprintf("it is on timeline %d while the primary is on %d", *t, *pt))
		}
		out = append(out, cnpgStandbyGap{Pod: in.Pod, Evidence: ev, MeasuredBy: cnpgByInstanceMgr, SourceDetail: cnpgLiveGapSource})
	}
	expected := standbys
	if r.Desired != nil {
		expected = max(0, int(*r.Desired)-1)
	}
	for i := range out {
		out[i].NoneReceiving = expected > 0 && len(reps) == 0
	}
	return out
}

func connectedTo(reps []cnpgsvc.CNPGReplicationStatus, pod string) bool {
	return slices.ContainsFunc(reps, func(x cnpgsvc.CNPGReplicationStatus) bool { return x.ApplicationName == pod })
}

func streamingAndLag(reps []cnpgsvc.CNPGReplicationStatus) (streaming int, worst *float64) {
	for _, x := range reps {
		if x.State == "streaming" {
			streaming++
		}
		if x.ReplayLag != nil && (worst == nil || *x.ReplayLag > *worst) {
			worst = x.ReplayLag
		}
	}
	return streaming, worst
}

// withLive is the row with what the instance managers report. A complete live
// read replaces the fleet's answer for what it covers, clearing a problem it
// disproves: a standby now connected, a slot no longer inactive.
func (r cnpgFleetRow) withLive(rt *cnpgsvc.CNPGClusterRuntimeResponse) cnpgFleetRow {
	r.liveStandbys(rt)
	r.liveSlots(rt)
	return r
}

func (r *cnpgFleetRow) liveStandbys(rt *cnpgsvc.CNPGClusterRuntimeResponse) {
	primary := cnpgPrimaryOf(rt)
	if !answered(primary) || primary.Status.State != "ok" || primary.Status.Replication == nil || r.Hibernated || r.Desired != nil && *r.Desired == 1 {
		return
	}
	reps := primary.Status.Replication
	streaming, worst := streamingAndLag(reps)
	lag := func(all bool) string {
		if worst == nil {
			return ""
		}
		return " · max replay delay " + cnpgLag(*worst) + cond(all, "", " (connected standbys only)")
	}
	gaps := cnpgLiveGaps(r, rt)
	var raised []cnpgProblem
	var missing []string
	for _, g := range gaps {
		raised = append(raised, cnpgStandbyProblem(r, g))
		missing = append(missing, g.Pod)
	}
	f := fact{Source: "From the primary’s pg_stat_replication via the instance manager", At: parseTime(primary.Status.CapturedAt)}
	if r.Desired == nil {
		f.Text, f.Unknown = fmt.Sprintf("%d streaming%s", streaming, lag(false)), true
		f.Source += "; spec.instances is not reported, so the expected standbys are unknown"
	} else {
		want := max(0, int(*r.Desired)-1)
		f.Text = fmt.Sprintf("%d/%d streaming", streaming, want)
		if streaming < want {
			f.Text = fmt.Sprintf("%d of %d expected standbys streaming", streaming, want)
		}
		if len(missing) > 0 {
			f.Text += " · " + strings.Join(missing, ", ") + " not connected"
		}
		f.Text += lag(len(reps) >= want)
		f.Tone = cnpgReplicationTone(streaming, want, worst)
	}
	r.Replication = f
	r.withProblems(raised, func(p cnpgProblem) bool { return p.Reason == cnpgReasonStandby && connectedTo(reps, p.Subject.Name) })
}

// liveSlots clears a fleet warning only on evidence against it: the slot
// active, measured below the threshold, or absent from a complete list.
func (r *cnpgFleetRow) liveSlots(rt *cnpgsvc.CNPGClusterRuntimeResponse) {
	primary := cnpgPrimaryOf(rt)
	if !answered(primary) || primary.Status.Slots == nil {
		return
	}
	slots := primary.Status.Slots
	var pods []string
	for _, i := range rt.Instances {
		pods = append(pods, i.Pod)
	}
	var raised []cnpgProblem
	for _, s := range slots {
		if !s.Active && s.Type == "physical" && s.RetainedBytes != nil && *s.RetainedBytes >= cnpgSlotWarning {
			raised = append(raised, cnpgSlotProblem(r, cnpgSlotRetention{Slot: s.Name, Pod: primary.Pod, Bytes: *s.RetainedBytes,
				Standby: cnpgSlotInstance(r.Cluster, s.Name, pods), MeasuredBy: cnpgByInstanceMgr, SourceDetail: cnpgLiveSlotSource}))
		}
	}
	r.withProblems(raised, func(p cnpgProblem) bool {
		if p.Reason != cnpgReasonSlot || p.Slot == "" {
			return false
		}
		i := slices.IndexFunc(slots, func(s cnpgsvc.CNPGSlotStatus) bool { return s.Name == p.Slot })
		if i < 0 {
			return primary.Status.State == "ok"
		}
		return slots[i].Active || slots[i].RetainedBytes != nil && *slots[i].RetainedBytes < cnpgSlotWarning
	})
}

// cnpgDiskFailed states a failed disk read per cluster: left out, it would
// read as still loading.
func cnpgDiskFailed(f *cnpgFleet, err error) []cnpgsvc.CNPGClusterDisk {
	var out []cnpgsvc.CNPGClusterDisk
	for _, r := range f.Rows {
		out = append(out, cnpgsvc.CNPGClusterDisk{Namespace: r.Namespace, Name: r.Name, State: "error", Reason: "Disk usage could not be read: " + err.Error()})
	}
	return out
}

// settle orders the rows again and counts them.
func (f *cnpgFleet) settle() {
	sort.SliceStable(f.Rows, func(i, j int) bool { return cnpgMoreUrgent(f.Rows[i], f.Rows[j]) })
	f.Attention, f.Posture, f.Counts = 0, map[string]int{}, map[string]int{}
	for _, r := range f.Rows {
		if r.Attention {
			f.Attention++
		}
		for cat := range r.Categories {
			f.Counts[cat]++
		}
		for _, pc := range cnpgPostureChecks {
			if r.Checks[pc.Check] {
				f.Posture[pc.Filter]++
			}
		}
	}
}

// cnpgNewFleet builds the fleet from every read there is.
func cnpgNewFleet(w cnpgWorkspace, disk *loaded[cnpgsvc.CNPGFleetDiskResponse], metrics *loaded[cnpgsvc.CNPGFleetMetricsResponse], now time.Time) cnpgFleet {
	f := buildCNPGFleet(w, now)
	if disk.ok {
		f.joinDisk(disk.data.Clusters)
	} else if disk.err != nil {
		f.joinDisk(cnpgDiskFailed(&f, disk.err))
	}
	if metrics.ok {
		f.joinMetrics(metrics.data)
	}
	return f
}

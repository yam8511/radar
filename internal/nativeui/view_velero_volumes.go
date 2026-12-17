package nativeui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	velerosvc "github.com/skyhook-io/radar/internal/velero"
)

// A run's volumes: what Velero recorded with the run, and the operation
// objects the cluster still has (web/src/components/velero/VeleroRunVolumes.tsx).
// The record is a DownloadRequest, so it is read when the tab opens or on the
// user's refresh; the operations are cluster reads and follow a run in flight.

type vlObjVolumeInfo struct {
	SnapshotHandle            string `json:"snapshotHandle"`
	Size                      *int64 `json:"size"`
	IncrementalSize           *int64 `json:"incrementalSize"`
	Driver                    string `json:"driver"`
	VSCName                   string `json:"vscName"`
	OperationID               string `json:"operationID"`
	ReadyToUse                *bool  `json:"readyToUse"`
	VolumeGroupSnapshotHandle string `json:"volumeGroupSnapshotHandle"`
	DataMover                 string `json:"dataMover"`
	UploaderType              string `json:"uploaderType"`
	RetainedSnapshot          string `json:"retainedSnapshot"`
	VolumeType                string `json:"volumeType"`
	VolumeAZ                  string `json:"volumeAZ"`
	IOPS                      string `json:"iops"`
	VolumeName                string `json:"volumeName"`
	PodName                   string `json:"podName"`
	PodNamespace              string `json:"podNamespace"`
	NodeName                  string `json:"nodeName"`
	Phase                     string `json:"phase"`
}

type vlObjVolume struct {
	PVCName               string           `json:"pvcName"`
	PVCNamespace          string           `json:"pvcNamespace"`
	PVName                string           `json:"pvName"`
	Method                string           `json:"method"`
	SnapshotDataMoved     bool             `json:"snapshotDataMoved"`
	PreserveLocalSnapshot *bool            `json:"preserveLocalSnapshot"`
	Result                string           `json:"result"`
	Skipped               bool             `json:"skipped"`
	SkippedReason         string           `json:"skippedReason"`
	CSI                   *vlObjVolumeInfo `json:"csiSnapshotInfo"`
	Movement              *vlObjVolumeInfo `json:"snapshotDataMovementInfo"`
	Native                *vlObjVolumeInfo `json:"nativeSnapshotInfo"`
	Pod                   *vlObjVolumeInfo `json:"podVolumeInfo"`
}

type vlObjVolumes struct {
	Volumes        []vlObjVolume `json:"volumes"`
	Total          int           `json:"total"`
	Truncated      bool          `json:"truncated"`
	FinishedAtRead bool          `json:"finishedAtRead"`

	readAt time.Time
}

type vlObjVolumesView struct {
	record loaded[vlObjVolumes]
	live   loaded[velerosvc.VolumeOperationsResponse]
	all    map[string]bool // operation phases showing every row
}

const vlObjLiveInterval = 10 * time.Second

func (a *App) readVeleroVolumes(d *detailState) {
	v := &a.veleroObj(d).volumes
	path := vlOpPath(veleroPlural(d.item), d.namespace, d.name, "volumes")
	load(a, &v.record, func(ctx context.Context) (vlObjVolumes, error) {
		var out vlObjVolumes
		err := a.client.send(ctx, http.MethodPost, path, nil, nil, &out)
		out.readAt = time.Now()
		return out, err
	})
}

// pollVeleroVolumes reads a run's volume operations while their tab is open.
// Velero leaves finished operation objects in place, so only an unfinished
// one, a run still going or a kind still loading needs another read.
func (a *App) pollVeleroVolumes(c *ui.Context, d *detailState, o *vlObject) {
	if d.tab != tabVeleroVolumes || !d.full {
		return
	}
	v := &o.volumes
	if (v.live.ok || v.live.err != nil) && !vlObjUnsettled(v.live.data) && !o.due["volumes"].IsZero() {
		return
	}
	path := vlOpPath(veleroPlural(d.item), d.namespace, d.name, "volume-operations")
	pollRead(a, o.due, "volumes", &v.live, vlObjLiveInterval, func(ctx context.Context) (velerosvc.VolumeOperationsResponse, error) {
		var out velerosvc.VolumeOperationsResponse
		err := a.client.do(ctx, http.MethodGet, path, nil, &out)
		return out, err
	}, nil)
	c.After(homeStep)
}

func vlObjRunDone(phase string) bool {
	return slices.Contains([]string{"Completed", "Failed", "PartiallyFailed", "FailedValidation", "Deleting"}, phase)
}

func vlObjUnsettled(r velerosvc.VolumeOperationsResponse) bool {
	if r.ObservedAt.IsZero() {
		return false
	}
	for _, op := range r.Operations {
		if op.Phase != "Completed" && op.Phase != "Failed" && op.Phase != "Canceled" {
			return true
		}
	}
	for _, cov := range r.Coverage {
		if cov.State == "syncing" {
			return true
		}
	}
	return !vlObjRunDone(r.RunPhase)
}

func vlObjMethod(v vlObjVolume, restore bool) string {
	switch v.Method {
	case "NativeSnapshot":
		return "Native snapshot"
	case "CSISnapshot":
		if v.SnapshotDataMoved {
			return "CSI snapshot · Copy " + cond(restore, "from", "to") + " the bucket (data mover)"
		}
		return "CSI snapshot"
	case "PodVolumeBackup":
		return "File-system backup"
	case "PodVolumeRestore":
		return "File-system restore"
	}
	return orDefault(v.Method, cond(v.Skipped, "None (skipped)", "Not recorded"))
}

// vlObjInfoLines are the details recorded for a volume; what was not recorded
// is left out.
func vlObjInfoLines(i *vlObjVolumeInfo) []string {
	var out []string
	add := func(label, value string) {
		if value != "" {
			out = append(out, label+": "+value)
		}
	}
	add("Snapshot", i.SnapshotHandle)
	add("Driver", i.Driver)
	add("Snapshot content", i.VSCName)
	add("Operation", i.OperationID)
	add("Data mover", i.DataMover)
	add("Uploader", i.UploaderType)
	add("Source snapshot", i.RetainedSnapshot)
	add("Volume group snapshot", i.VolumeGroupSnapshotHandle)
	add("Volume type", i.VolumeType)
	add("Zone", i.VolumeAZ)
	add("IOPS", i.IOPS)
	add("Phase", i.Phase)
	if i.PodName != "" {
		add("Pod", vlObjQualified(i.PodNamespace, i.PodName))
	}
	add("Volume", i.VolumeName)
	add("Node", i.NodeName)
	if i.ReadyToUse != nil {
		add("Snapshot ready", yesNo(*i.ReadyToUse))
	}
	// Velero writes 0 for a size it did not learn.
	if i.Size != nil && *i.Size != 0 {
		add("Size", vlObjSize(*i.Size))
	}
	if i.IncrementalSize != nil {
		add("Incremental size", vlObjSize(*i.IncrementalSize))
	}
	return out
}

func vlObjQualified(ns, name string) string { return cond(ns != "", ns+"/", "") + name }

var (
	vlObjOpPhases = []string{"Failed", "Canceling", "Canceled", "InProgress", "Prepared", "Accepted", "New", "Completed"}
	vlObjOpNames  = map[string]string{"podVolumeBackups": "Pod volume backups", "podVolumeRestores": "Pod volume restores", "dataUploads": "Data uploads", "dataDownloads": "Data downloads"}
	vlObjOpStates = map[string]string{
		"partial": "Only part of this kind could be read.", "denied": "Access denied.", "notInstalled": "Not available now; this kind is not served by the cluster.",
		"syncing": "Still loading; try refreshing.", "uncached": "Not collected by Radar in this namespace.", "error": "Could not read this kind; try refreshing.",
	}
)

type vlObjOpGroup struct {
	phase string
	rows  []velerosvc.VolumeOperation
}

func vlObjOpGroups(ops []velerosvc.VolumeOperation) []vlObjOpGroup {
	var out []vlObjOpGroup
	for _, op := range ops {
		phase := orDefault(op.Phase, "Not recorded")
		i := slices.IndexFunc(out, func(g vlObjOpGroup) bool { return g.phase == phase })
		if i < 0 {
			i, out = len(out), append(out, vlObjOpGroup{phase: phase})
		}
		out[i].rows = append(out[i].rows, op)
	}
	rank := func(phase string) int {
		if i := slices.Index(vlObjOpPhases, phase); i >= 0 {
			return i
		}
		return len(vlObjOpPhases)
	}
	slices.SortStableFunc(out, func(a, b vlObjOpGroup) int {
		return cmp.Or(cmp.Compare(rank(a.phase), rank(b.phase)), strings.Compare(a.phase, b.phase))
	})
	return out
}

// vlObjRecordNotes says whether the record can still change. The server says
// whether the run had finished when it read the record, so one read while the
// run was finalizing stays provisional however soon the run completes; the
// operations, which can be older, only choose the wording.
func vlObjRecordNotes(v *vlObjVolumesView) string {
	inFlight := v.live.ok && !vlObjRunDone(v.live.data.RunPhase)
	final := v.record.ok && v.record.data.FinishedAtRead
	switch {
	case inFlight && !final:
		return "This run is still in progress. Velero may write or update its volume record later. The volume record does not update with live operations. If this run has finished since you opened or refreshed this tab, refresh the record for final results."
	case v.record.ok && !final:
		return cond(v.live.ok, "The volume record was read before this run finished, and Velero may have updated it since.",
			"The volume record was read while this run was in progress, and Velero may update it.") + " Refresh the record for final results."
	}
	return ""
}

// vlObjOpNotes is what the operations' coverage, and their absence, do and do
// not say.
func vlObjOpNotes(v *vlObjVolumesView) (coverage []string, none string) {
	if !v.live.ok {
		return nil, ""
	}
	cov := v.live.data.Coverage
	keys := make([]string, 0, len(cov))
	for k := range cov {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if cov[k].State != "full" {
			coverage = append(coverage, orDefault(vlObjOpNames[k], k)+": "+orDefault(vlObjOpStates[cov[k].State], "Coverage unknown")+" No conclusion about this run’s volume method can be drawn from missing operations.")
		}
	}
	complete := len(cov) > 0 && len(coverage) == 0
	if len(v.live.data.Operations) > 0 || complete && v.record.ok && v.record.data.Total == 0 {
		return coverage, ""
	}
	switch {
	case !complete:
		none = "No readable volume operations found. Unavailable kinds do not mean this run used none."
	case !vlObjRunDone(v.live.data.RunPhase):
		none = "No volume operation objects found yet for this run."
	default:
		none = "No current volume operation objects found. They may have been removed; use the recorded volumes above for this run’s history."
	}
	return coverage, none
}

func (a *App) veleroVolumesTab(f *vlObjFlow, d *detailState, o *vlObject) {
	p, v, restore := f.p, &o.volumes, d.item.Kind == "Restore"
	data := v.record.data
	f.add("record", func(c *ui.Context) {
		vlObjTabHeading(c, a, p, "Recorded volumes", "Refresh record", v.record.loading, func() { a.readVeleroVolumes(d) })
	})
	f.text("about", cond(restore, "How each volume was to be restored. Velero writes this record before plugin operations finish; it does not record a restore result.",
		"How Velero protected each volume, as recorded with this backup. A reported success does not verify that it can be restored."))
	if n := vlObjRecordNotes(v); n != "" {
		f.notice("provisional", n)
	}
	if v.record.ok {
		f.note("read-at", "Record read: "+localTime(data.readAt))
	}
	a.vlObjArtifactError(f, "record-error", v.record.err, v.record.ok, func() { a.readVeleroVolumes(d) })
	switch {
	case !v.record.ok && v.record.err == nil:
		f.text("record-loading", "Loading volume record…")
	case v.record.ok && data.Total == 0:
		f.text("record-none", "Velero recorded no volumes for this run.")
	case v.record.ok:
		if data.Truncated {
			f.notice("record-cut", fmt.Sprintf("Showing the first 5,000 of %d recorded volumes.", data.Total))
		}
		f.table(vlObjRecordTable(p, data, restore))
	}

	again := func() {
		delete(o.due, "volumes")
	}
	f.add("live", func(c *ui.Context) {
		vlObjTabHeading(c, a, p, "Current volume operations", "Refresh operations", v.live.loading, again)
	})
	a.vlObjArtifactError(f, "live-error", v.live.err, v.live.ok, again)
	if !v.live.ok && v.live.err == nil {
		f.text("live-loading", "Loading volume operations…")
	}
	coverage, none := vlObjOpNotes(v)
	for i, n := range coverage {
		f.notice(fmt.Sprint("coverage", i), n)
	}
	if none != "" {
		f.notice("live-none", none)
	}
	for _, g := range vlObjOpGroups(v.live.data.Operations) {
		a.vlObjOpTable(f, v, g)
	}
}

func vlObjRecordTable(p *palette, data vlObjVolumes, restore bool) vlObjTable {
	rows := data.Volumes
	cols := []pgScreenCol{{title: "Volume", share: 1}, {title: "Method", share: 0.9}}
	if !restore {
		cols = append(cols, pgScreenCol{title: "Result", width: 150})
	}
	return vlObjTable{key: "volumes", title: plural(data.Total, "recorded volume", "recorded volumes"), cols: append(cols, pgScreenCol{title: "Recorded details", share: 1.4}), rows: len(rows),
		empty:  "Velero recorded no volumes in this file.",
		rowKey: func(i int) string { return fmt.Sprint(i) },
		cells: func(c *ui.Context, i int) []func() {
			r := rows[i]
			cells := []func(){func() { vlObjVolumeCell(c, p, r) }, func() {
				pgScreenText(c, vlObjMethod(r, restore), p.Text)
				if r.Method == "CSISnapshot" && r.PreserveLocalSnapshot != nil {
					pgScreenSub(c.Key("local"), p, "Local snapshot retained: "+yesNo(*r.PreserveLocalSnapshot)).TextColor(p.Text2)
				}
			}}
			if !restore {
				cells = append(cells, func() {
					switch {
					case r.Skipped:
						webBadge(c, "Skipped", ToneNeutral)
						pgScreenText(c.Key("why"), orDefault(r.SkippedReason, "Reason not recorded"), p.Text)
					case r.Result == "":
						pgScreenText(c, "Not recorded", p.Text)
					case r.Result == "failed":
						webBadge(c, "Failed", ToneUnhealthy)
					case r.Result == "succeeded":
						webBadge(c, "Succeeded", ToneHealthy)
					default:
						webBadge(c, r.Result, ToneNeutral)
					}
				})
			}
			return append(cells, func() {
				none := true
				for _, x := range []struct {
					label string
					info  *vlObjVolumeInfo
				}{{"Native snapshot", r.Native}, {"CSI snapshot", r.CSI}, {"Data mover", r.Movement}, {"File-system copy", r.Pod}} {
					if x.info == nil {
						continue
					}
					none = false
					ui.Column(c.Key(x.label)).Gap(2).MinWidth(0).PaddingBottom(4).Children(func() {
						small(c, x.label, p.Text2).FontWeight(500)
						if lines := vlObjInfoLines(x.info); len(lines) > 0 {
							pgHASmall(c.Key("lines"), strings.Join(lines, "\n"), p.Text2).Selectable()
						}
					})
				}
				if none {
					pgScreenText(c, "Not recorded", p.Text)
				}
			})
		},
	}
}

func vlObjVolumeCell(c *ui.Context, p *palette, r vlObjVolume) {
	if r.PVCName != "" {
		pgScreenText(c.Key("pvc"), "PVC "+vlObjQualified(r.PVCNamespace, r.PVCName), p.Text).Selectable()
	}
	if r.PVName != "" {
		pgScreenSub(c.Key("pv"), p, "PV "+r.PVName).TextColor(p.Text2)
	}
	if r.PVCName != "" || r.PVName != "" {
		return
	}
	text := "Not recorded"
	if r.Pod != nil && r.Pod.PodName != "" {
		text = vlObjQualified(r.Pod.PodNamespace, r.Pod.PodName) + " · " + orDefault(r.Pod.VolumeName, "Volume not recorded")
	}
	pgScreenText(c, text, p.Text)
}

const vlObjOpsShown = 10

func (a *App) vlObjOpTable(f *vlObjFlow, v *vlObjVolumesView, g vlObjOpGroup) {
	p := f.p
	f.add("phase:"+g.phase, func(c *ui.Context) {
		ui.Row(c).Gap(6).AlignItems(ui.Center).PaddingTop(4).Children(func() {
			webBadge(c, g.phase, cond(g.phase == "Failed", ToneUnhealthy, cond(g.phase == "Completed", ToneHealthy, ToneNeutral)))
			ui.Text(c.Key("n"), fmt.Sprintf("· %d", len(g.rows))).FontSize(14).FontWeight(600).TextColor(p.Text)
		})
	})
	rows := g.rows
	if !v.all[g.phase] {
		rows = rows[:min(len(rows), vlObjOpsShown)]
	}
	f.table(vlObjTable{key: "ops:" + g.phase, rows: len(rows), empty: "No operations.",
		cols:   []pgScreenCol{{title: "Operation", share: 1}, {title: "Volume", share: 1}, {title: "Progress", width: 170}, {title: "Node", share: 0.8}, {title: "Status", share: 1}},
		rowKey: func(i int) string { return rows[i].Kind + "/" + rows[i].Name },
		cells: func(c *ui.Context, i int) []func() {
			r := rows[i]
			return []func(){
				func() {
					webBadge(c, r.Kind, ToneNeutral)
					pgHACode(c.Key("name"), r.Name, p.Text).Selectable()
				},
				func() {
					text := "Not recorded"
					if r.PVC != "" {
						text = "PVC " + vlObjQualified(r.PVCNamespace, r.PVC)
					} else if r.Pod != "" {
						text = vlObjQualified(r.PodNamespace, r.Pod) + " · " + orDefault(r.Volume, "Volume not recorded")
					}
					pgScreenText(c, text, p.Text)
				},
				func() {
					pgScreenText(c, vlObjBytes(r.BytesDone)+" / "+vlObjBytes(r.BytesTotal), p.Text)
					if r.BytesDone != nil && r.BytesTotal != nil && *r.BytesTotal > 0 {
						share := min(100, 100*float32(*r.BytesDone)/float32(*r.BytesTotal))
						ui.Row(c.Key("bar")).Height(6).Radius(3).Background(p.Elevated).AlignSelf(ui.Stretch).Label(r.Name + " bytes").Children(func() {
							ui.Box(c).WidthPercent(share).Height(6).Radius(3).Background(p.Accent)
						})
					}
				},
				func() {
					pgScreenText(c, orDefault(r.Node, "Not recorded"), p.Text)
					if r.LongRunning {
						agent := map[string]string{"running": "Node-agent pod phase: Running on this node", "notRunning": "No Running node-agent pod found on this node"}[r.NodeAgent]
						pgScreenSub(c.Key("long"), p, "Over 10 min · "+orDefault(agent, "Node-agent status unknown")).TextColor(p.Text2)
					}
				},
				func() {
					if r.Message != "" {
						pgScreenText(c.Key("message"), r.Message, p.Text).Selectable()
					}
					pgScreenText(c.Key("started"), "Started: "+vlObjStamp(r.Started), p.Text)
					pgScreenText(c.Key("finished"), "Finished: "+vlObjStamp(r.Completed), p.Text)
				},
			}
		},
	})
	if len(g.rows) > vlObjOpsShown {
		f.add("more:"+g.phase, func(c *ui.Context) {
			ui.Row(c).Children(func() {
				if a.settingsButton(c, cond(v.all[g.phase], "Show first 10", fmt.Sprintf("Show all %d", len(g.rows))), setSecondary, false) {
					if v.all == nil {
						v.all = map[string]bool{}
					}
					v.all[g.phase] = !v.all[g.phase]
				}
			})
		})
	}
}

func vlObjBytes(n *int64) string {
	if n == nil {
		return "Unknown"
	}
	return vlObjSize(*n)
}

// vlObjSize names its units as the web UI's volume record does.
func vlObjSize(n int64) string { return strings.ReplaceAll(formatBytes(float64(n)), "iB", "B") }

func vlObjStamp(iso string) string {
	if iso == "" {
		return "Not recorded"
	}
	return vlObjLocal(iso)
}

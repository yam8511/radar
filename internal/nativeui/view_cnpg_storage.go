package nativeui

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
)

type cnpgStorageState struct {
	read loaded[cnpgsvc.CNPGClusterStorageResponse]
}

func (c *Client) CNPGClusterStorage(ctx context.Context, namespace, name string) (cnpgsvc.CNPGClusterStorageResponse, error) {
	var out cnpgsvc.CNPGClusterStorageResponse
	err := c.do(ctx, http.MethodGet, cnpgPath("clusters", namespace, name)+"/storage", nil, &out)
	return out, err
}

func pgConfNotice(c *ui.Context, p *palette, body func()) {
	ui.Column(c).Padding(10, 14).Gap(4).Radius(8).Border(1, p.Border).Background(p.Elevated).MinWidth(0).Children(body)
}

func pgConfLoading(c *ui.Context, p *palette, label string) {
	ui.Column(c).Height(160).Center().Gap(10).Children(func() {
		feedback.Spin(c, feedback.SpinProps{}, nil)
		ui.Text(c, label).FontSize(14).TextColor(p.Text3)
	})
}

// pgStoreView is what one drawing of the tab works from.
type pgStoreView struct {
	data                 cnpgsvc.CNPGClusterStorageResponse
	cluster              *unstructured.Unstructured
	volumes              []cnpgsvc.CNPGStorageVolume
	instances            []string
	usageSaid, classSaid bool // the page's notice already states the cause
	noArchive            bool
	notStarted           bool
	restore              string // available, none or unknown
}

func (a *App) cnpgStorageTab(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	st := &o.storage
	pollRead(a, o.due, "storage", &st.read, 30*time.Second, func(ctx context.Context) (cnpgsvc.CNPGClusterStorageResponse, error) {
		return a.client.CNPGClusterStorage(ctx, d.namespace, d.name)
	}, nil)
	cnpgScroll(c, func() {
		ui.Row(c.Key("head")).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Volumes and WAL").FontSize(14).FontWeight(600).TextColor(p.Text).Grow(1)
			if pgConfLink(c, p, "Storage history →") {
				a.openCNPGHistory(d, "storage")
			}
		})
		ui.Column(c.Key("verdict")).MinWidth(0).Children(func() { a.cnpgVerdict(c, p, d, cnpgStoring) })
		if o.row != nil {
			a.pgSlotRelief(c.Key("slots"), p, o.row)
		}
		if !st.read.ok {
			if st.read.err != nil {
				pgConfNotice(c.Key("failed"), p, func() { setSmall(c, p, "Storage could not be loaded: "+st.read.err.Error()) })
				return
			}
			pgConfLoading(c.Key("loading"), p, "Reading volumes…")
			return
		}
		pgConfStale(c.Key("stale"), p, st.read.err, cond(o.runtime.ok, o.runtime.err, nil), cond(o.caps.ok, o.caps.err, nil))
		a.pgStorage(c, p, d, st.read.data)
	})
}

// pgSlotRelief is what to do about WAL an inactive slot holds: the standby it
// is kept for, whether that standby receives anything, and the two ways the
// WAL is freed.
func (a *App) pgSlotRelief(c *ui.Context, p *palette, r *cnpgFleetRow) {
	var slots []cnpgProblem
	var gaps []string
	for _, x := range r.Problems {
		switch x.Reason {
		case cnpgReasonSlot:
			slots = append(slots, x)
		case cnpgReasonStandby:
			gaps = append(gaps, orDefault(x.Instance, x.Subject.Name))
		}
	}
	if len(slots) == 0 {
		return
	}
	pgConfPanel(c, p, func() {
		for _, x := range slots {
			s := x.Instance
			ui.Column(c.Key(x.ID)).Gap(4).MinWidth(0).Children(func() {
				ui.Text(c, x.Title).FontSize(13).TextColor(toneInk(p, ToneDegraded)).Wrap().MinWidth(0).Selectable()
				line := func(t string) {
					ui.Text(c, t).FontSize(13).TextColor(p.Text2).Wrap().MinWidth(0).Selectable()
				}
				keeps := "The primary keeps that WAL until " + orDefault(s, "the slot’s consumer") + " catches up or the slot is dropped."
				if s != "" && slices.Contains(gaps, s) {
					keeps += " " + s + " is not streaming from the primary, and the slot advances only while it does — even if " + s + " replays WAL from the archive meanwhile."
				}
				line(keeps)
				if s != "" {
					line("To free it, get " + s + " streaming again — restart it, after checking its logs for why it stopped — or destroy it so CloudNativePG recreates it from a fresh copy of the primary; the operator drops the HA slot of an instance that no longer exists.")
				}
				ui.Row(c).Children(func() {
					if pgConfLink(c, p, cond(s != "", s+" on ", "")+"Replication →") {
						a.setTab(tabPGReplication)
					}
				})
			})
		}
	})
}

func (a *App) pgStorage(c *ui.Context, p *palette, d *detailState, data cnpgsvc.CNPGClusterStorageResponse) {
	o := d.pg()
	rt := o.rt()
	v := pgStoreView{data: data, cluster: pgCluster(d.read.Resource), restore: a.pgRestoreState(d)}
	v.noArchive = o.row != nil && o.row.WAL.Text == cnpgNoWALDestination
	v.usageSaid = data.Usage.State != "ok" && data.Usage.State != "notRead"
	waiting := true
	for _, i := range data.Instances {
		v.instances = append(v.instances, i.Name)
		v.volumes = append(v.volumes, i.Volumes...)
		for _, vol := range i.Volumes {
			waiting = waiting && vol.ClusterState == "initializing" && vol.Phase == "Pending" && vol.Capacity == ""
		}
	}
	v.notStarted = str(d.read.Resource, "status", "currentPrimary") == "" && rt != nil && len(rt.Instances) == 0 && len(v.volumes) > 0 && waiting

	var notes []string
	say := func(s string) {
		if s != "" {
			notes = append(notes, s)
		}
	}
	say(pgCoverageLine("Volumes", data.Volumes, "need"))
	if data.Usage.State != "notRead" {
		say(pgCoverageLine("Used space", data.Usage, "needs"))
	}
	say(pgCoverageLine("WAL", data.WAL, "needs"))
	if unverified(data.Usage.Isolation) {
		say("Used space: " + data.Usage.Isolation.Note + ".")
	}
	if gap := pgSharedExpansionGap(v.volumes); gap != "" {
		v.classSaid = true
		say("Volume expansion unknown: " + gap)
	}

	for _, f := range data.Findings {
		overviewAlert(c.Key("finding/"+f.Claim), p, &Alert{Tone: cond(f.Severity == "critical", ToneUnhealthy, ToneDegraded), Title: f.Message,
			Text: "Claim " + f.Claim + "; measured from " + cnpgDiskSource + ". Check volume expansion below, or find what is growing (WAL held for the archive or by a slot is shown per instance)."})
	}
	if len(notes) > 0 {
		pgConfNotice(c.Key("notes"), p, func() {
			for _, n := range notes {
				setSmall(c, p, n)
			}
			if tried := pgDiscoveryCandidates(data.Usage); tried != "" {
				a.unfold(c.Key("candidates"), p, d, "storage/candidates", "Discovery candidates", func() { setSmall(c, p, tried) })
			}
		})
	}
	if len(data.Excluded) > 0 {
		pgConfNotice(c.Key("excluded"), p, func() {
			var each []string
			for _, e := range data.Excluded {
				each = append(each, e.Claim+" ("+e.Reason+")")
			}
			setSmall(c, p, "Not counted as this cluster's volumes: "+strings.Join(each, " "))
		})
	}

	ui.Row(c.Key("instances")).Wrap().Gap(16).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
		for _, i := range data.Instances {
			gone := rt != nil && !slices.ContainsFunc(rt.Instances, func(x cnpgsvc.CNPGInstanceRuntime) bool { return x.Pod == i.Name })
			a.pgStoreInstance(c.Key(i.Name), p, d, &v, i, gone)
		}
		if len(data.Instances) > 1 && len(data.Instances)%2 == 1 {
			ui.Box(c.Key("filler")).Grow(1).Basis(460)
		}
	})
	a.pgStoreSizes(c.Key("sizes"), p, d, &v)
	a.pgStoreDatabases(c.Key("databases"), p, d)
}

// pgStoreInstance is one instance's volumes and what holds its WAL. Cards sit
// two to a row where there is room for both.
func (a *App) pgStoreInstance(c *ui.Context, p *palette, d *detailState, v *pgStoreView, i cnpgsvc.CNPGStorageInstance, gone bool) {
	ui.Column(c).Grow(1).Basis(460).MinWidth(0).Radius(12).Border(1, p.Border).Background(p.Surface).Children(func() {
		ui.Row(c).Padding(10, 16).Gap(8).AlignItems(ui.Center).MinWidth(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			cnpgDot(c, p, pgInstanceDisk(i.Volumes, i.WAL))
			ui.Text(c, i.Name).Font(fontMono).FontSize(13).FontWeight(600).TextColor(p.Text).SingleLine().MinWidth(0)
			webBadge(c, pgStoreRole(i, gone), ToneNeutral)
		})
		ui.Column(c).Padding(12, 16).Gap(12).MinWidth(0).Children(func() {
			for _, vol := range i.Volumes {
				pgStoreVolume(c.Key(vol.Claim), p, v, vol, i.WAL)
			}
			if len(i.Volumes) == 0 {
				pgConfNote(c.Key("none"), p, "No claims read for this instance.")
			}
			pgConfHeading(c.Key("wal-head"), p, "What is holding WAL", "")
			ui.Column(c.Key("wal")).MinWidth(0).Gap(8).Children(func() {
				switch {
				case i.WAL != nil:
					a.pgStoreWAL(c, p, d, v, i)
				case gone:
					setHint(c, p, "WAL cannot be measured until the instance starts")
				case v.data.WAL.State == "ok":
					setHint(c, p, "No running instance to read")
				default:
					why := orDefault(v.data.WAL.Reason, v.data.WAL.State)
					if v.data.WAL.State == "denied" {
						why = "No access: needs " + grantText(v.data.WAL.Grant)
					}
					ui.Text(c, "Unknown").FontSize(12).TextColor(p.Text3).Tooltip(why)
				}
			})
		})
	})
}

// pgStoreBar is a volume's fill; what was not measured is hatched, so it
// cannot be mistaken for empty.
func pgStoreBar(c *ui.Context, p *palette, ratio float64, color ui.Color, measured bool) {
	ui.Row(c).Height(6).Radius(3).ClipX().ClipY().Background(cond(measured, p.Hover, ui.Transparent)).Draw(func(pt *ui.Painter, r ui.Rect) {
		if measured {
			return
		}
		for x := r.X - r.H; x < r.X+r.W; x += 6 {
			pt.StrokePath(new(ui.Path).MoveTo(x, r.Y+r.H).LineTo(x+r.H, r.Y), 1.5, p.BorderLight)
		}
	}).Children(func() {
		if ratio > 0 {
			ui.Box(c).Height(6).Radius(3).WidthPercent(float32(min(100, ratio*100))).Background(color)
		}
	})
}

func pgStoreVolume(c *ui.Context, p *palette, v *pgStoreView, vol cnpgsvc.CNPGStorageVolume, wal *cnpgsvc.CNPGStorageWAL) {
	ui.Column(c).Padding(12).Gap(8).Radius(8).Border(1, p.Border).Background(p.Well).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Text(c, pgStoreRoleTitle(vol.Role, vol.Tablespace)).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine().Shrink(0)
			mono(c, vol.Claim, p.Text2).Grow(1).Basis(0).MinWidth(0).TruncateMiddle().Tooltip(vol.Claim)
			size := "capacity " + orDefault(vol.Capacity, "not reported")
			if vol.Phase == "Pending" && vol.Capacity == "" {
				size = "No capacity provisioned yet"
			}
			if vol.Requested != "" && vol.Requested != vol.Capacity {
				size += " · requested " + vol.Requested
			}
			mono(c, size, p.Text2).Shrink(0)
		})
		ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			if tone, ok := map[string]Tone{"resizing": ToneNeutral, "initializing": ToneNeutral, "dangling": ToneDegraded, "unusable": ToneUnhealthy}[vol.ClusterState]; ok {
				webBadge(c, "Operator: "+vol.ClusterState, tone).Tooltip("Named in the Cluster's status." + vol.ClusterState + "PVC")
			}
			if vol.Phase != "" {
				webBadge(c, "Claim: "+vol.Phase, cond(vol.Phase == "Bound", ToneNeutral, ToneDegraded))
			}
		})
		why := orDefault(pgStoreUnmeasured[vol.Usage.State], vol.Usage.State)
		bytes, ratio, bounded := pgWALFloor(vol, wal)
		switch {
		case pgStoreMeasured(vol.Usage):
			tone := cnpgDiskTone(*vol.Usage.Ratio)
			pgStoreBar(c, p, *vol.Usage.Ratio, toneInk(p, tone), true)
			text, shared := pgStoreUsageText(vol)
			ui.Row(c).Gap(12).Justify(ui.SpaceBetween).Children(func() {
				small(c, text, cond(tone == ToneHealthy, p.Text2, toneInk(p, tone)))
				small(c, "kubelet", p.Text3).Tooltip("Filesystem use as kubelet reports it (" + cnpgDiskSource + ")")
			})
			if shared != "" {
				setHint(c, p, shared)
			}
		case bounded:
			f := pgFloorFact(ratio)
			ink := p.Text2
			if !f.Unknown {
				ink = toneInk(p, f.Tone)
			}
			text, fill := "≥ "+cnpgBytes(bytes)+" used by WAL alone", 0.0
			if ratio != nil {
				fill = *ratio
				text += cond(fill >= 1, ", more than the "+vol.Capacity+" the claim reports", fmt.Sprintf(" · ≥ %.0f%% of %s", fill*100, vol.Capacity))
			}
			pgStoreBar(c, p, fill, ink, false)
			pgConfRichRow(c, func() {
				ui.Text(c, text).FontSize(12).TextColor(ink).Wrap().MinWidth(0)
				small(c, "· the rest unknown", p.Text3).Tooltip(why)
			})
		default:
			pgStoreBar(c, p, 0, p.Text3, false)
			if v.usageSaid {
				small(c, "Used space unknown", p.Text3).Tooltip(why)
			} else {
				setHint(c, p, "Used space unknown: "+why)
			}
		}
		pgStoreClass(c, p, vol.StorageClass, v.classSaid)
		pgStoreResize(c, p, vol)
	})
}

func pgStoreClass(c *ui.Context, p *palette, sc cnpgsvc.CNPGStorageClassFact, said bool) {
	if sc.Name == "" {
		setHint(c, p, "class not named on the claim")
		return
	}
	pgConfRichRow(c, func() {
		small(c, "class", p.Text2)
		mono(c, sc.Name, p.Text2)
		switch {
		case sc.AllowVolumeExpansion == nil && said:
			small(c, "· expansion unknown", p.Text3).Tooltip(sc.Reason)
		case sc.AllowVolumeExpansion == nil:
			ui.Text(c, "· expansion unknown ("+sc.Reason+")").FontSize(12).TextColor(p.Text3).Wrap().MinWidth(0)
		case *sc.AllowVolumeExpansion:
			small(c, "· allows expansion", p.Text2)
		default:
			small(c, "· does not allow expansion", toneInk(p, ToneDegraded))
		}
	})
}

func pgStoreResize(c *ui.Context, p *palette, vol cnpgsvc.CNPGStorageVolume) {
	r := vol.Resize
	if !r.Pending && len(r.Conditions) == 0 && r.AllocatedStatus == "" {
		return
	}
	parts := []string{"Resize"}
	if r.Pending {
		parts = append(parts, "requested "+vol.Requested+" is larger than the capacity the claim reports")
	}
	for _, x := range r.Conditions {
		t := x.Type
		if x.Message != "" {
			t += ": " + x.Message
		}
		if at := parseTime(x.Since); !at.IsZero() {
			t += " (" + ago(at) + ")"
		}
		parts = append(parts, t)
	}
	if r.AllocatedStatus != "" {
		parts = append(parts, r.AllocatedStatus)
	}
	setSmall(c, p, strings.Join(parts, " · "))
}

// pgWALCell is one of the measures of what holds WAL.
type pgWALCell struct {
	label, value, source string
	missing              string
	detail               []string
	tone                 Tone
	more                 func()
}

func pgSourceGap(s cnpgsvc.CNPGRuntimeSource) string {
	return firstNonEmpty(s.Error, s.Reason, s.State, "not read")
}

func (a *App) pgStoreWAL(c *ui.Context, p *palette, d *detailState, v *pgStoreView, i cnpgsvc.CNPGStorageInstance) {
	wal := i.WAL
	statusRead := pgReadable(wal.Status.State)
	if !v.noArchive && !statusRead && !pgReadable(wal.Metrics.State) {
		setHint(c, p, "WAL facts unavailable: "+firstNonEmpty(wal.Status.Error, wal.Metrics.Error, wal.Status.State))
		return
	}
	disk := pgWALCell{label: "WAL on disk", value: "—", source: "Exporter cnpg_collector_pg_wal"}
	if wal.SizeBytes != nil {
		disk.value = cnpgBytes(*wal.SizeBytes)
	}
	if wal.Segments != nil {
		disk.detail = []string{fmt.Sprintf("%.0f segments", *wal.Segments)}
	}
	if wal.Metrics.State != "ok" {
		disk.missing = pgSourceGap(wal.Metrics)
	}

	files := "—"
	if wal.ReadyToArchive != nil {
		files = plural(*wal.ReadyToArchive, "file", "files")
	}
	archive := pgWALCell{label: "Waiting to archive", value: files, source: "Instance manager readyWalFiles"}
	last := parseTime(wal.LastArchivedAt)
	switch {
	case v.noArchive:
		archive.value = cnpgNoWALDestination
		archive.more = func() {
			a.unfold(c, p, d, "archiver/"+i.Name, "Instance manager record", func() {
				switch {
				case !statusRead:
					setHint(c, p, "Archiving record not read: "+pgSourceGap(wal.Status)+".")
				case last.IsZero():
					setHint(c, p, "Last archived time not reported by the instance manager.")
				default:
					setHint(c, p, "Last archived "+ago(last)+", as recorded by the instance manager.")
				}
				if statusRead && wal.ReadyToArchive != nil {
					setHint(c, p, files+" waiting, as recorded by the instance manager.")
				}
			})
		}
	case wal.ArchivingFailed:
		archive.tone = ToneUnhealthy
		t := "archiving failing"
		if wal.LastFailedWal != "" {
			t += " at " + wal.LastFailedWal
		}
		if at := parseTime(wal.LastFailedAt); !at.IsZero() {
			t += ", " + ago(at)
		}
		archive.detail = []string{t}
	case i.Role != "primary":
		archive.detail = []string{"a standby; the primary archives"}
	case !last.IsZero():
		archive.detail = []string{"last archived " + ago(last) + cond(wal.ReadyToArchive == nil, " · backlog not reported", "")}
	}
	if archive.tone == ToneNeutral && !v.noArchive && wal.ReadyToArchive != nil && *wal.ReadyToArchive > 0 {
		archive.tone = ToneDegraded
	}
	if !v.noArchive && wal.Status.State != "ok" {
		archive.missing = pgSourceGap(wal.Status)
	}
	held := pgWALCell{label: "Held by replication slots", value: pgSlotRetention(wal), detail: pgSlotDetail(wal, v.cluster, v.instances),
		source: "Instance manager slot inventory · exporter retained WAL"}

	ui.Row(c).Wrap().Gap(10).AlignItems(ui.Stretch).MinWidth(0).Children(func() {
		for _, x := range []pgWALCell{disk, archive, held} {
			ui.Column(c.Key(x.label)).Grow(1).Basis(120).MinWidth(0).Padding(8, 10).Gap(3).Radius(8).Background(p.Well).Border(1, p.Border.Alpha(0.6)).Children(func() {
				ui.Text(c, x.label).FontSize(12).TextColor(p.Text3).Wrap().Tooltip(x.source)
				ui.Text(c, cond(x.missing != "", "—", x.value)).Font(fontMono).FontSize(13).TextColor(cond(x.tone == ToneNeutral, p.Text, toneInk(p, x.tone))).Wrap().MinWidth(0).Selectable()
				if x.missing != "" {
					setHint(c, p, "unavailable: "+x.missing)
					return
				}
				for _, t := range x.detail {
					setHint(c, p, t)
				}
				if x.more != nil {
					x.more()
				}
			})
		}
	})
	note := "These overlap (a slot can hold the same segments that wait for the archive), so they are not added up."
	if v.noArchive {
		note = "Slot retention is part of WAL on disk, so these measurements are not added up."
	}
	setHint(c, p, note+cond(wal.Volume != "", " WAL lives on "+wal.Volume+".", ""))
}

// pgResizeGate is why a declared size cannot be edited now; "" when it can.
func (o *cnpgObject) pgResizeGate() string {
	if !o.caps.ok {
		if o.caps.err != nil {
			return "Permissions could not be checked: " + o.caps.err.Error()
		}
		return "Checking permissions…"
	}
	patch, op := o.caps.data.Actions.Reload, o.caps.data.Operator
	switch {
	case patch.Permission == "denied":
		return "Editing size needs " + orDefault(grantText(patch.Grant), "patch clusters") + "."
	case patch.Permission == "unknown":
		return "Patch permission could not be checked."
	case o.caps.data.Facts.Terminating:
		return "The Cluster is being deleted."
	case op.WebhookRejects != nil && *op.WebhookRejects:
		return "The API server would reject it: " + op.WebhookReason
	}
	return ""
}

func (a *App) pgStoreSizes(c *ui.Context, p *palette, d *detailState, v *pgStoreView) {
	o := d.pg()
	gate := o.pgResizeGate()
	cnpgCard(c, p, "Declared volume sizes", nil, func() {
		if gate != "" {
			pgConfRichRow(c.Key("gate"), func() {
				ui.Text(c, gate).FontSize(12).TextColor(p.Text2).Wrap().MinWidth(0)
				if pgConfLink(c, p, "Retry") {
					delete(o.due, "caps")
				}
			})
		}
		for _, t := range v.data.Expansion.Targets {
			e := pgExpansionOf(pgTargetVolumes(t, v.volumes), v.restore, v.notStarted)
			ui.Row(c.Key(t.Field)).Gap(16).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Column(c).Gap(3).Grow(1).Basis(0).MinWidth(0).Children(func() {
					pgConfRichRow(c, func() {
						ui.Text(c, pgStoreRoleTitle(t.Role, t.Tablespace)+" ·").FontSize(13).TextColor(p.Text)
						ui.Text(c, t.Field).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().MinWidth(0)
						ui.Text(c, "= "+orDefault(t.Declared, "not set")).FontSize(13).TextColor(p.Text2)
					})
					ui.Text(c, e.text).FontSize(12).TextColor(cond(e.some || e.none, toneInk(p, ToneDegraded), p.Text3)).Wrap().MinWidth(0).Selectable()
					if e.none && v.restore == "none" && !v.notStarted {
						ui.Row(c).Children(func() {
							if pgConfLink(c, p, "Backups →") {
								a.setTab(tabPGBackups)
							}
						})
					}
				})
				if a.settingsButton(c, e.button(), setSecondary, gate != "") {
					role := map[string]string{"PG_DATA": "data", "PG_WAL": "wal", "PG_TABLESPACE": "tablespace"}[t.Role]
					a.openCNPGAction(cnpgTarget{"Cluster", d.namespace, d.name}, "resize", map[string]string{"role": role, "tablespace": t.Tablespace})
				}
			})
		}
		foot := "Editing changes the Cluster’s declared size. Existing claims can grow only if their StorageClass allows expansion. CloudNativePG does not shrink volumes."
		if in := v.data.Expansion.ResizeInUseVolumes; in != nil && !*in {
			foot = "spec.storage.resizeInUseVolumes is false: the operator does not resize claims while their Pod uses them. See the CloudNativePG volume expansion documentation for the offline procedure."
		}
		setHint(c.Key("foot"), p, foot)
	})
}

// pgRestoreState says whether this cluster has something to restore from:
// "available", "none" or "unknown".
func (a *App) pgRestoreState(d *detailState) string {
	o := d.pg()
	switch pgRecAssess(o.data, o.loaded, d.namespace, d.read.Resource).state {
	case pgRecAvailable:
		return "available"
	case pgRecNone:
		return "none"
	}
	return "unknown"
}

func (a *App) pgStoreDatabases(c *ui.Context, p *palette, d *detailState) {
	o := d.pg()
	var primary *cnpgsvc.CNPGInstanceRuntime
	if rt := o.rt(); rt != nil {
		primary = cnpgPrimaryOf(rt)
	}
	cnpgCard(c, p, "Logical database sizes (primary)", nil, func() {
		if m := pgMetricFacts(primary); m != nil && len(m.DatabaseSizes) > 0 {
			for _, db := range m.DatabaseSizes {
				ui.Row(c.Key(db.Database)).Gap(12).Justify(ui.SpaceBetween).MinWidth(0).Children(func() {
					ui.Text(c, db.Database).Font(fontMono).FontSize(13).TextColor(p.Text).SingleLine().MinWidth(0)
					ui.Text(c, cnpgBytes(db.Bytes)).Font(fontMono).FontSize(13).TextColor(p.Text).Shrink(0)
				})
			}
		} else {
			pgConfNote(c.Key("none"), p, o.pgNoDatabaseSizes(d, primary))
		}
		setHint(c.Key("foot"), p, "pg_database_size for each database: the data PostgreSQL holds, not the space the volume uses.")
	})
}

// pgMetricFacts are an instance's exporter figures, nil unless they were read.
func pgMetricFacts(i *cnpgsvc.CNPGInstanceRuntime) *cnpgsvc.CNPGInstanceMetricFacts {
	if i == nil || !pgReadable(i.Metrics.State) {
		return nil
	}
	return i.Metrics.CNPGInstanceMetricFacts
}

func (o *cnpgObject) pgNoDatabaseSizes(d *detailState, primary *cnpgsvc.CNPGInstanceRuntime) string {
	if rt := o.rt(); rt != nil && rt.Permission.Proxy == "denied" {
		return "Database sizes unavailable: needs " + orDefault(grantText(rt.Permission.Grant), "get pods/proxy in namespace "+d.namespace) + "."
	}
	if primary == nil {
		name := str(d.read.Resource, "status", "currentPrimary")
		if name == "" {
			return "No primary reported."
		}
		return "Database sizes unavailable: " + name + " has not reported" + cond(o.runtime.err != nil, fmt.Sprintf(" (%v)", o.runtime.err), "") + "."
	}
	m := primary.Metrics.CNPGRuntimeSource
	if pgReadable(m.State) {
		return "Not reported: this sample from the primary's exporter has no database sizes."
	}
	return "Not available from the primary's exporter: " + firstNonEmpty(m.Error, m.Reason, cond(m.State == "denied", "no access (needs get pods/proxy)", m.State)) + "."
}

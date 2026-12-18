package nativeui

import (
	"cmp"
	"context"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/skyhook-io/radar/internal/prometheus"
)

// HAMi's vGPU monitor, read through Radar's raw PromQL route. DCGM Exporter
// stays the source of a physical GPU's compute and memory; HAMi only fills
// what DCGM did not report for that device, and adds what DCGM never has:
// each container's own vGPU memory and SM use.
//
// Both metric schemas are read, the current hami_* names and the names HAMi
// used before the rename (still emitted with --legacy-metrics). Per series
// the current name wins.

var (
	hamiHostNew = map[string]string{
		"hami_host_gpu_memory_used_bytes":                   "mem",
		"hami_host_gpu_utilization_ratio":                   "util",
		"hami_host_gpu_memory_controller_utilization_ratio": "memctrl",
		"hami_host_gpu_temperature_celsius":                 "temp",
		"hami_host_gpu_power_usage_watts":                   "power",
		"hami_host_gpu_ecc_errors_total":                    "ecc",
	}
	hamiHostLegacy = map[string]string{"HostGPUMemoryUsage": "mem", "HostCoreUtilization": "util"}
	hamiCtrNew     = map[string]string{
		"hami_vgpu_memory_used_bytes":                "used",
		"hami_vgpu_memory_limit_bytes":               "limit",
		"hami_container_device_utilization_ratio":    "sm",
		"hami_container_last_kernel_elapsed_seconds": "kernel",
	}
	hamiCtrLegacy = map[string]string{
		"vGPU_device_memory_usage_in_bytes":    "used",
		"vGPU_device_memory_limit_in_bytes":    "limit",
		"Device_utilization_desc_of_container": "sm",
		"Device_last_kernel_of_container":      "kernel",
	}
)

const hamiCollect = "hami_vgpumonitor_collect_success"

// hamiDevice is one physical GPU as HAMi's monitor reports it.
type hamiDevice struct {
	Node, Index, UUID, Type string
	MemUsed, Util, MemCtrl  *float64
	Temp, Power             *float64
	ECCCorrected, ECCFatal  *float64
}

// hamiAlloc is one container's share of one GPU. UUID is the device UUID cut
// to 40 characters by HAMi.
type hamiAlloc struct {
	Namespace, Pod, Container, VDevice, UUID string
	MemUsed, MemLimit, SM, LastKernel        *float64
}

type hamiRead struct {
	Devices []hamiDevice
	Allocs  []hamiAlloc
	// Failed are nodes whose monitor said a part of its last collection failed.
	Failed []string
	// Collected are nodes whose monitor reported a collection at all.
	Collected []string
	Truncated bool
	Series    int
}

// found is whether the probe saw any HAMi series.
func (r *hamiRead) found() bool { return r.Series > 0 }

type hamiRawAnswer struct {
	Series    []promSeries `json:"series"`
	Truncated bool         `json:"truncated"`
}

func hamiValue(s promSeries) *float64 {
	for i := len(s.DataPoints) - 1; i >= 0; i-- {
		if v := s.DataPoints[i].Value; v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) {
			out := *v
			return &out
		}
	}
	return nil
}

// hamiLabel prefers the exported_ copy: a scrape that attaches its own
// namespace/pod/node target labels renames the monitor's to exported_*.
func hamiLabel(l map[string]string, names ...string) string {
	for _, n := range names {
		if v := l["exported_"+n]; v != "" {
			return v
		}
		if v := l[n]; v != "" {
			return v
		}
	}
	return ""
}

// parseHAMi folds one or more answers into devices and allocations.
func parseHAMi(series []promSeries) hamiRead {
	var out hamiRead
	devs := map[string]*hamiDevice{}
	allocs := map[string]*hamiAlloc{}
	var devOrder, allocOrder []string
	collected := map[string]bool{}
	failed := map[string]bool{}
	set := func(dst **float64, v *float64, legacy bool) {
		if v != nil && (!legacy || *dst == nil) {
			*dst = v
		}
	}
	for _, legacy := range []bool{false, true} {
		hostNames, ctrNames := hamiHostNew, hamiCtrNew
		if legacy {
			hostNames, ctrNames = hamiHostLegacy, hamiCtrLegacy
		}
		for _, s := range series {
			l := s.Labels
			name := l["__name__"]
			v := hamiValue(s)
			if name == hamiCollect && !legacy {
				out.Series++
				node := hamiLabel(l, "node")
				collected[node] = true
				if v != nil && *v == 0 {
					failed[node] = true
				}
				continue
			}
			if field, ok := hostNames[name]; ok {
				out.Series++
				var node, idx, uuid, typ string
				if legacy {
					node, idx, uuid, typ = l["nodeid"], l["deviceidx"], l["deviceuuid"], l["devicetype"]
				} else {
					node, idx, uuid, typ = hamiLabel(l, "node"), l["device_index"], l["device_uuid"], l["device_type"]
				}
				key := node + "|" + cmp.Or(uuid, "#"+idx)
				d := devs[key]
				if d == nil {
					d = &hamiDevice{Node: node, Index: idx, UUID: uuid, Type: typ}
					devs[key] = d
					devOrder = append(devOrder, key)
				}
				d.Type = cmp.Or(d.Type, typ)
				d.Index = cmp.Or(d.Index, idx)
				switch field {
				case "mem":
					set(&d.MemUsed, v, legacy)
				case "util":
					set(&d.Util, v, legacy)
				case "memctrl":
					set(&d.MemCtrl, v, legacy)
				case "temp":
					set(&d.Temp, v, legacy)
				case "power":
					set(&d.Power, v, legacy)
				case "ecc":
					if l["error_type"] == "uncorrected" {
						set(&d.ECCFatal, v, legacy)
					} else {
						set(&d.ECCCorrected, v, legacy)
					}
				}
				continue
			}
			if field, ok := ctrNames[name]; ok {
				out.Series++
				var a hamiAlloc
				if legacy {
					a = hamiAlloc{Namespace: l["podnamespace"], Pod: l["podname"], Container: l["ctrname"], VDevice: l["vdeviceid"], UUID: l["deviceuuid"]}
				} else {
					a = hamiAlloc{Namespace: hamiLabel(l, "namespace"), Pod: hamiLabel(l, "pod"), Container: hamiLabel(l, "container"), VDevice: l["vdevice_index"], UUID: l["device_uuid"]}
				}
				key := strings.Join([]string{a.Namespace, a.Pod, a.Container, a.VDevice, a.UUID}, "|")
				p := allocs[key]
				if p == nil {
					p = &a
					allocs[key] = p
					allocOrder = append(allocOrder, key)
				}
				switch field {
				case "used":
					set(&p.MemUsed, v, legacy)
				case "limit":
					set(&p.MemLimit, v, legacy)
				case "sm":
					set(&p.SM, v, legacy)
				case "kernel":
					set(&p.LastKernel, v, legacy)
				}
			}
		}
	}
	for _, k := range devOrder {
		out.Devices = append(out.Devices, *devs[k])
	}
	for _, k := range allocOrder {
		out.Allocs = append(out.Allocs, *allocs[k])
	}
	slices.SortStableFunc(out.Devices, func(a, b hamiDevice) int {
		return cmp.Or(strings.Compare(a.Node, b.Node), cmp.Compare(hamiIndex(a.Index), hamiIndex(b.Index)), strings.Compare(a.UUID, b.UUID))
	})
	slices.SortStableFunc(out.Allocs, func(a, b hamiAlloc) int {
		return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Pod, b.Pod), strings.Compare(a.Container, b.Container), cmp.Compare(hamiIndex(a.VDevice), hamiIndex(b.VDevice)))
	})
	for n := range collected {
		out.Collected = append(out.Collected, n)
	}
	for n := range failed {
		out.Failed = append(out.Failed, n)
	}
	slices.Sort(out.Collected)
	slices.Sort(out.Failed)
	return out
}

func hamiIndex(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return math.MaxInt
	}
	return n
}

// hamiSameUUID: HAMi cuts container device UUIDs to 40 characters, so a
// shorter UUID matches a longer one it begins. Very short values match only
// exactly, so a cut-off label cannot claim every GPU.
func hamiSameUUID(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = strings.ToLower(a), strings.ToLower(b)
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < 12 {
		return a == b
	}
	return strings.HasPrefix(b, a)
}

// hamiDeviceFor is HAMi's view of the GPU DCGM reported. A MIG slice gets
// none: HAMi's readings are the whole card's.
func hamiDeviceFor(r *hamiRead, g *prometheus.GPUDeviceTelemetry) *hamiDevice {
	if r == nil || g == nil || g.MIGInstanceID != "" {
		return nil
	}
	for i := range r.Devices {
		h := &r.Devices[i]
		if h.Node != "" && g.Node != "" && h.Node != g.Node {
			continue
		}
		if g.UUID != "" && hamiSameUUID(g.UUID, h.UUID) || g.UUID == "" && g.GPU != "" && g.GPU == h.Index {
			return h
		}
	}
	return nil
}

// hamiCovered is whether DCGM listed the HAMi device at all.
func hamiCovered(h *hamiDevice, dcgm []prometheus.GPUDeviceTelemetry) bool {
	for i := range dcgm {
		g := &dcgm[i]
		if h.Node != "" && g.Node != "" && h.Node != g.Node {
			continue
		}
		if g.UUID != "" && hamiSameUUID(g.UUID, h.UUID) || g.UUID == "" && g.GPU != "" && g.GPU == h.Index {
			return true
		}
	}
	return false
}

func (r *hamiRead) allocsOn(h *hamiDevice) []hamiAlloc {
	var out []hamiAlloc
	for _, a := range r.Allocs {
		if hamiSameUUID(a.UUID, h.UUID) {
			out = append(out, a)
		}
	}
	return out
}

// hamiDeviceOf is the host device an allocation sits on, if the answer has it.
func (r *hamiRead) deviceOf(a *hamiAlloc) *hamiDevice {
	for i := range r.Devices {
		if hamiSameUUID(a.UUID, r.Devices[i].UUID) {
			return &r.Devices[i]
		}
	}
	return nil
}

// gpuReading is one GPU's compute and memory, each from DCGM when DCGM has
// it and otherwise from HAMi.
type gpuReading struct {
	Compute     *float64
	ComputeFrom string
	Mem         *float64
	MemTotal    *float64
	MemFrom     string
}

func mergeGPUReading(g *prometheus.GPUDeviceTelemetry, h *hamiDevice) gpuReading {
	var r gpuReading
	if g != nil {
		if g.ComputePercent != nil {
			v := *g.ComputePercent
			r.Compute, r.ComputeFrom = &v, "DCGM"
		}
		if g.FBUsedBytes != nil {
			v := float64(*g.FBUsedBytes)
			r.Mem, r.MemFrom = &v, "DCGM"
			if g.FBTotalBytes != nil {
				t := float64(*g.FBTotalBytes)
				r.MemTotal = &t
			}
		}
	}
	if h != nil && (g == nil || g.MIGInstanceID == "") {
		if r.Compute == nil && h.Util != nil {
			v := hamiPercent(*h.Util)
			r.Compute, r.ComputeFrom = &v, "HAMi"
		}
		if r.Mem == nil && h.MemUsed != nil {
			v := *h.MemUsed
			r.Mem, r.MemFrom = &v, "HAMi"
		}
	}
	return r
}

// hamiPercent: HAMi's *_ratio metrics carry NVML's 0–100 value despite the
// name.
func hamiPercent(v float64) float64 {
	return math.Max(0, math.Min(100, v))
}

// ---- Queries --------------------------------------------------------------

func promStr(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func promAlt(vals []string, prefix bool) string {
	parts := make([]string, 0, len(vals))
	for _, v := range vals {
		if v != "" {
			parts = append(parts, regexp.QuoteMeta(v))
		}
	}
	re := "(" + strings.Join(parts, "|") + ")"
	if prefix {
		re += ".*"
	}
	return promStr(re)
}

func hamiNames(m map[string]string, extra ...string) string {
	names := slices.Concat(slices.Collect(maps.Keys(m)), extra)
	slices.Sort(names)
	return promStr(strings.Join(names, "|"))
}

// hamiHostQuery reads the physical GPUs and the monitor's health of one node,
// or of every node when node is empty.
func hamiHostQuery(node string) string {
	if node == "" {
		return `{__name__=~` + promStr("hami_host_gpu_memory_used_bytes|hami_host_gpu_utilization_ratio|"+hamiCollect) + `} or {__name__=~` + hamiNames(hamiHostLegacy) + `}`
	}
	n := promStr(node)
	return `{__name__=~` + hamiNames(hamiHostNew, hamiCollect) + `,node=` + n + `} or {__name__=~` + hamiNames(hamiHostNew, hamiCollect) + `,exported_node=` + n + `} or {__name__=~` + hamiNames(hamiHostLegacy) + `,nodeid=` + n + `}`
}

// hamiAllocsByDevice reads the containers sharing the given GPUs.
func hamiAllocsByDevice(uuids []string) string {
	cut := make([]string, 0, len(uuids))
	for _, u := range uuids {
		if len(u) > 40 {
			u = u[:40]
		}
		cut = append(cut, u)
	}
	re := promAlt(cut, true)
	return `{__name__=~` + hamiNames(hamiCtrNew) + `,device_uuid=~` + re + `} or {__name__=~` + hamiNames(hamiCtrLegacy) + `,deviceuuid=~` + re + `}`
}

// hamiAllocsByPods reads the given Pods' containers, and the health of the
// monitors on their nodes.
func hamiAllocsByPods(ns string, pods, nodes []string) string {
	n, re := promStr(ns), promAlt(pods, false)
	q := `{__name__=~` + hamiNames(hamiCtrNew) + `,namespace=` + n + `,pod=~` + re + `} or {__name__=~` + hamiNames(hamiCtrNew) + `,exported_namespace=` + n + `,exported_pod=~` + re + `} or {__name__=~` + hamiNames(hamiCtrLegacy) + `,podnamespace=` + n + `,podname=~` + re + `}`
	if slices.ContainsFunc(nodes, func(s string) bool { return s != "" }) {
		q += ` or {__name__=` + promStr(hamiCollect) + `,node=~` + promAlt(nodes, false) + `}`
	}
	return q
}

func hamiAllAllocs() string {
	return `{__name__=~` + promStr("hami_vgpu_memory_limit_bytes|vGPU_device_memory_limit_in_bytes") + `}`
}

func (c *Client) hamiQuery(ctx context.Context, q string) (hamiRawAnswer, error) {
	var out hamiRawAnswer
	err := c.promRead(ctx, "/prometheus/query", url.Values{"query": {q}, "type": {"instant"}}, &out)
	return out, err
}

// hamiQueries runs the queries in order and folds what they answered.
func (c *Client) hamiQueries(ctx context.Context, qs ...string) (hamiRead, error) {
	var series []promSeries
	truncated := false
	for _, q := range qs {
		ans, err := c.hamiQuery(ctx, q)
		if err != nil {
			return hamiRead{}, err
		}
		truncated = truncated || ans.Truncated
		series = append(series, ans.Series...)
	}
	r := parseHAMi(series)
	r.Truncated = truncated
	return r, nil
}

// readNodeHAMi reads one node's GPUs, then the containers on them.
func (c *Client) readNodeHAMi(ctx context.Context, node string) (hamiRead, error) {
	host, err := c.hamiQueries(ctx, hamiHostQuery(node))
	if err != nil || len(host.Devices) == 0 {
		return host, err
	}
	var uuids []string
	for _, d := range host.Devices {
		if d.UUID != "" {
			uuids = append(uuids, d.UUID)
		}
	}
	if len(uuids) == 0 {
		return host, nil
	}
	ans, err := c.hamiQuery(ctx, hamiAllocsByDevice(uuids))
	if err != nil {
		return host, err
	}
	var all []promSeries
	all = append(all, ans.Series...)
	allocs := parseHAMi(all)
	host.Allocs = allocs.Allocs
	host.Series += allocs.Series
	host.Truncated = host.Truncated || ans.Truncated
	return host, nil
}

// hamiQuiet is whether an error means there is no store to read at all, which
// the DCGM part already says.
func hamiQuiet(err error) bool {
	return statusCode(err) == http.StatusServiceUnavailable
}

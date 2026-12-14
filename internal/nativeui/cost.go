package nativeui

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/opencost"
)

const pageCost = "page:cost"

func (c *Client) CostSummary(ctx context.Context, nss []string) (opencost.CostSummary, error) {
	var out opencost.CostSummary
	v := url.Values{}
	if len(nss) > 0 {
		v.Set("namespaces", strings.Join(nss, ","))
	}
	err := c.do(ctx, http.MethodGet, "/opencost/summary", v, &out)
	return out, err
}

func (c *Client) CostWorkloads(ctx context.Context, namespace string) (opencost.WorkloadCostResponse, error) {
	var out opencost.WorkloadCostResponse
	err := c.do(ctx, http.MethodGet, "/opencost/workloads", url.Values{"namespace": {namespace}}, &out)
	return out, err
}

func (c *Client) CostNodes(ctx context.Context) (opencost.NodeCostResponse, error) {
	var out opencost.NodeCostResponse
	err := c.do(ctx, http.MethodGet, "/opencost/nodes", nil, &out)
	return out, err
}

func (c *Client) CostTrend(ctx context.Context, rng string) (opencost.CostTrendResponse, error) {
	var out opencost.CostTrendResponse
	err := c.do(ctx, http.MethodGet, "/opencost/trend", url.Values{"range": {rng}}, &out)
	return out, err
}

var costRanges = []string{"6h", "24h", "7d"}

// costView is the Cost page's Overview.
type costView struct {
	summary   *opencost.CostSummary
	nodes     *opencost.NodeCostResponse
	trend     *opencost.CostTrendResponse
	err       error
	loading   bool
	gen       int
	at        time.Time
	rangeIdx  int
	trendGen  int
	trendBusy bool
	hover     int // the trend sample under the pointer, -1 for none

	open      map[string]bool
	workloads map[string]*opencost.WorkloadCostResponse
	wlErr     map[string]error
	help      bool
	since     time.Time // when discovery began finding no source, zero otherwise
	scroll    ui.ScrollState
}

func newCostView() *costView {
	return &costView{rangeIdx: 1, hover: -1, open: map[string]bool{}, workloads: map[string]*opencost.WorkloadCostResponse{}, wlErr: map[string]error{}}
}

func (a *App) loadCost() {
	v := a.cost
	v.gen++
	gen := v.gen
	nss := a.selectedNamespaces()
	v.loading = true
	go func() {
		ctx := context.Background()
		s, err := a.client.CostSummary(ctx, nss)
		var n *opencost.NodeCostResponse
		if err == nil && s.Available {
			if nr, nerr := a.client.CostNodes(ctx); nerr == nil {
				n = &nr
			} else {
				// The node table is an extra; the overview stands without it.
				log.Printf("[nativeui] Failed to read node costs: %v", nerr)
			}
		}
		a.post(func() {
			if gen != v.gen {
				return
			}
			v.loading = false
			if err != nil {
				v.err = err
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			v.summary, v.nodes, v.err, v.at = &s, n, nil, time.Now()
			next := costRefresh
			if !s.Available && isCostDiscoveryPending(s.Reason) {
				if v.since.IsZero() {
					v.since = time.Now()
				}
				if time.Since(v.since) < costDiscoveryGrace {
					next = costDiscoveryRetry
				}
			} else {
				v.since = time.Time{}
			}
			time.AfterFunc(next, func() {
				a.post(func() {
					if a.page == pageCost && gen == v.gen && a.costTab == 0 {
						a.loadCost()
					}
				})
			})
			for ns := range v.workloads {
				delete(v.workloads, ns)
			}
			for ns, on := range v.open {
				if on {
					a.loadCostWorkloads(ns)
				}
			}
			if s.Available {
				a.loadCostTrend()
			}
		})
	}()
}

func (a *App) loadCostTrend() {
	v := a.cost
	v.trendGen++
	gen := v.trendGen
	rng := costRanges[v.rangeIdx]
	v.trendBusy = true
	go func() {
		t, err := a.client.CostTrend(context.Background(), rng)
		a.post(func() {
			if gen != v.trendGen {
				return
			}
			v.trendBusy = false
			if err != nil {
				// A trend that fails to load is left out, as the web UI does.
				log.Printf("[nativeui] Failed to read the cost trend: %v", err)
				v.trend = nil
				return
			}
			v.trend = &t
		})
	}()
}

func (a *App) loadCostWorkloads(ns string) {
	v := a.cost
	go func() {
		w, err := a.client.CostWorkloads(context.Background(), ns)
		a.post(func() {
			if err != nil {
				v.wlErr[ns] = err
				return
			}
			delete(v.wlErr, ns)
			v.workloads[ns] = &w
		})
	}()
}

// The web UI's refresh cadence: every minute, and every few seconds while
// discovery may still find a source.
var (
	costRefresh        = time.Minute
	costDiscoveryRetry = 5 * time.Second
	costDiscoveryGrace = 30 * time.Second
)

const (
	costHoursPerDay   = 24
	costHoursPerMonth = 730
)

// Currency symbols as en-US Intl.NumberFormat writes them, with the digits
// it shows by default.
var currencySymbols = map[string]struct {
	symbol string
	digits int
}{
	"USD": {"$", 2}, "EUR": {"€", 2}, "GBP": {"£", 2}, "JPY": {"¥", 0}, "CNY": {"CN¥", 2}, "TWD": {"NT$", 2},
	"CAD": {"CA$", 2}, "AUD": {"A$", 2}, "INR": {"₹", 2}, "KRW": {"₩", 0}, "HKD": {"HK$", 2}, "NZD": {"NZ$", 2},
	"MXN": {"MX$", 2}, "BRL": {"R$", 2}, "ILS": {"₪", 2}, "VND": {"₫", 0},
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func formatCurrency(value float64, currency string, digits int) string {
	code := strings.ToUpper(strings.TrimSpace(currency))
	if code == "" {
		code = opencost.DefaultCurrency
	}
	sym, ok := currencySymbols[code]
	if digits < 0 {
		digits = 2
		if ok {
			digits = sym.digits
		}
	}
	n := groupThousands(fmt.Sprintf("%.*f", digits, value))
	switch {
	case ok:
		return sym.symbol + n
	case currencyCode.MatchString(code):
		return code + " " + n
	}
	return code + " " + n
}

func groupThousands(s string) string {
	intPart, frac, _ := strings.Cut(s, ".")
	neg := strings.HasPrefix(intPart, "-")
	intPart = strings.TrimPrefix(intPart, "-")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if frac != "" {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

func formatCostAxis(v float64, currency string) string {
	switch {
	case math.IsNaN(v) || v <= 0:
		return formatCurrency(0, currency, 0)
	case v >= 1000:
		return formatCurrency(v/1000, currency, 0) + "k"
	case v >= 1:
		return formatCurrency(v, currency, 1)
	case v >= 0.01:
		return formatCurrency(v, currency, 2)
	case v >= 0.0001:
		return formatCurrency(v, currency, 4)
	case v >= 0.00001:
		return formatCurrency(v, currency, 5)
	}
	return "<" + formatCurrency(0.00001, currency, 5)
}

// formatCost is the web UI's formatCost (web/src/components/cost/format.ts).
func formatCost(v float64, currency string) string {
	switch {
	case math.IsNaN(v) || v <= 0:
		return formatCurrency(0, currency, -1)
	case v >= 1000:
		return formatCurrency(v/1000, currency, 1) + "k"
	case v >= 1:
		return formatCurrency(v, currency, -1)
	case v >= 0.01:
		return formatCurrency(v, currency, 3)
	case v >= 0.0001:
		return formatCurrency(v, currency, 4)
	}
	return formatCostAxis(v, currency)
}

func costPerHour(h float64, cur string) string { return formatCost(h, cur) + "/hr" }
func costMonthly(h float64, cur string) string { return "~" + formatCost(h*costHoursPerMonth, cur) }
func costDaily(h float64, cur string) string {
	return "~" + formatCost(h*costHoursPerDay, cur) + "/day"
}

// costRate is costRateLabels(window).rate.
func costRate(window string) string {
	switch window {
	case "1d":
		return "1-day average hourly rate"
	case "1h":
		return "1-hour average hourly rate"
	}
	return "current hourly rate"
}

func costFreshness(source, window, dataThrough string) string {
	if source != "kubecost" {
		if window != "" {
			return "last " + window + " average"
		}
		return "current allocation average"
	}
	avg := map[string]string{"1d": "1-day allocation average", "1h": "1-hour allocation average"}[window]
	if avg == "" {
		avg = "current allocation average"
	}
	t, err := time.Parse(time.RFC3339, dataThrough)
	if dataThrough == "" || err != nil {
		return "latest Kubecost " + avg
	}
	return "Kubecost " + avg + " · data through " + t.Local().Format("Jan 2, 2006, 3:04 PM")
}

func costSourceLabel(source string) string {
	if source == "kubecost" {
		return "Kubecost"
	}
	return "OpenCost metrics"
}

func isCostDiscoveryPending(reason string) bool {
	return reason == opencost.ReasonNoPrometheus || reason == opencost.ReasonNoCostSource
}

// costUnavailableMessage is the web UI's message for a summary it cannot show.
func costUnavailableMessage(reason string, namespaceScoped bool) string {
	if reason == opencost.ReasonNoMetrics && namespaceScoped {
		return "No allocation data is visible in the current namespace scope"
	}
	switch reason {
	case opencost.ReasonQueryError:
		return "The selected cost source could not provide data. Check its connection in Settings → Metrics (OpenCost) or Settings → Cost (Kubecost)."
	case opencost.ReasonNoCostSource:
		return "No compatible cost source was found. Connect OpenCost metrics in Settings → Metrics or configure Kubecost in Settings → Cost."
	case opencost.ReasonSourceUnavailable:
		return "Kubecost Aggregator is unavailable. Check the URL, network path, and cluster ID in Settings → Cost."
	case opencost.ReasonMetricsPortForwardDisabled:
		return "Automatic port-forwarding is turned off, and Prometheus isn’t reachable directly from this machine. Set a metrics URL in Settings → Metrics."
	case opencost.ReasonKubecostPortForwardDisabled:
		return "Automatic port-forwarding is turned off, so Radar can’t reach the Kubecost Aggregator it found in this cluster. Set the Kubecost URL in Settings → Cost."
	case opencost.ReasonMetricsSettings:
		return "This cluster’s saved metrics settings need review before cost data can load. Review them in Settings → Metrics."
	case opencost.ReasonCostSettings:
		return "This cluster’s saved cost settings need review before cost data can load. Review them in Settings → Cost."
	case opencost.ReasonClusterScope:
		return "This metrics store holds several clusters, and Radar couldn't keep these costs to this one, so it withholds them rather than show another cluster's spend."
	case opencost.ReasonPartialData:
		return "The metrics store answered only partially, so cost totals could be missing data. Try again shortly."
	case opencost.ReasonDeploymentConfig:
		return "Radar's operator-supplied cost or metrics configuration is invalid. Check local launch flags or the deployment environment variables and Helm values."
	case opencost.ReasonAuthentication:
		return "Kubecost rejected the configured API key. Update it in Settings → Cost."
	case opencost.ReasonConfigMismatch:
		return "Saved Kubecost settings are not valid for this cluster. Update the cluster ID or local API key in Settings → Cost."
	case opencost.ReasonNoPrometheus:
		return "No compatible cost source found — connect OpenCost metrics through a PromQL-compatible backend or configure Kubecost"
	case opencost.ReasonNoMetrics:
		return "Cost data is not ready — the selected source returned no allocation data"
	case opencost.ReasonAccessDenied:
		return "You do not have access to view cluster cost data"
	}
	return "No compatible cost data was detected"
}

func kubecostTrendUnavailable(reason string, namespaceScoped bool) string {
	switch reason {
	case opencost.ReasonNoMetrics:
		if namespaceScoped {
			return "No allocation history is visible in the current namespace scope."
		}
		return "Kubecost has no retained allocation history for this range."
	case opencost.ReasonInsufficientHistory:
		if namespaceScoped {
			return "The current namespace scope does not have enough allocation history to draw this range."
		}
		return "Kubecost needs at least two retained samples to draw this range."
	case opencost.ReasonAuthentication:
		return "Kubecost rejected Radar’s API key. Check Settings → Cost."
	case opencost.ReasonSourceUnavailable:
		return "Radar could not reach Kubecost. Check Settings → Cost."
	case opencost.ReasonKubecostPortForwardDisabled:
		return "Automatic port-forwarding is turned off, so Radar can’t reach the Kubecost Aggregator it found in this cluster. Set the Kubecost URL in Settings → Cost."
	case opencost.ReasonConfigMismatch:
		return "Kubecost returned data for a different cluster. Check the cluster ID in Settings → Cost."
	case opencost.ReasonCostSettings:
		return "This cluster’s saved cost settings need review. Check Settings → Cost."
	}
	return "Kubecost history could not be loaded."
}

var systemCostNamespaces = setOf("kube-system", "kube-public", "kube-node-lease")

func displayCostKind(kind string) string {
	switch kind {
	case "standalone":
		return "pod"
	case "staticpod":
		return "static pod"
	}
	return kind
}

// costWorkloadRef is the object a workload cost row opens, if any.
func costWorkloadRef(kind string) (string, string, bool) {
	switch kind {
	case "staticpod":
		return "Pod", "", true
	case "Deployment", "StatefulSet", "DaemonSet":
		return kind, "apps", true
	case "Job", "CronJob":
		return kind, "batch", true
	}
	return "", "", false
}

type cloudLink struct{ label, url string }

var (
	gkeContext = regexp.MustCompile(`^gke_([^_]+)_([^_]+)_(.+)$`)
	eksContext = regexp.MustCompile(`^arn:aws:eks:([^:]+):\d{12}:cluster/(.+)$`)
	awsZone    = regexp.MustCompile(`^([a-z]{2}-[a-z]+-\d)[a-z]$`)
)

func clusterConsoleLink(ctx string) *cloudLink {
	if m := gkeContext.FindStringSubmatch(ctx); m != nil {
		return &cloudLink{"Open cluster in Google Cloud Console", fmt.Sprintf("https://console.cloud.google.com/kubernetes/clusters/details/%s/%s/details?project=%s",
			url.PathEscape(m[2]), url.PathEscape(m[3]), url.QueryEscape(m[1]))}
	}
	if m := eksContext.FindStringSubmatch(ctx); m != nil {
		return &cloudLink{"Open cluster in AWS Console", fmt.Sprintf("https://%s.console.aws.amazon.com/eks/home?region=%s#/clusters/%s", m[1], m[1], url.PathEscape(m[2]))}
	}
	return nil
}

func nodeConsoleLink(providerID string) *cloudLink {
	if rest, ok := strings.CutPrefix(providerID, "gce://"); ok {
		parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
		if len(parts) == 3 && parts[0] != "" && parts[1] != "" && parts[2] != "" {
			return &cloudLink{"Open in Google Cloud Console", fmt.Sprintf("https://console.cloud.google.com/compute/instancesDetail/zones/%s/instances/%s?project=%s",
				url.PathEscape(parts[1]), url.PathEscape(parts[2]), url.QueryEscape(parts[0]))}
		}
	}
	if rest, ok := strings.CutPrefix(providerID, "aws://"); ok {
		parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			if m := awsZone.FindStringSubmatch(parts[0]); m != nil {
				return &cloudLink{"Open in AWS Console", fmt.Sprintf("https://%s.console.aws.amazon.com/ec2/home?region=%s#InstanceDetails:instanceId=%s", m[1], m[1], url.PathEscape(parts[1]))}
			}
		}
	}
	return nil
}

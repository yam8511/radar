package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/skyhook-io/radar/internal/cloudinstall"
	"github.com/skyhook-io/radar/internal/k8s"
)

// Connecting this cluster to Radar Cloud, the web UI's CloudFunnelButton and
// CloudConnectFlow. The server owns the flow and it outlives the dialog: the
// window only shows its state and asks for the next step.

const (
	cloudFallbackApp    = "https://app.radarhq.io"
	cloudPrepareTimeout = 5 * time.Minute
	cloudInfoFor        = 5 * time.Minute
)

type cloudGuidance = cloudinstall.RecoveryGuidance

// The wire types of internal/server/cloud_install.go.

type cloudPlan struct {
	Mode                     string   `json:"mode"` // fresh or adopt
	ContextName              string   `json:"contextName"`
	Namespace                string   `json:"namespace"`
	Release                  string   `json:"release"`
	DefaultClusterName       string   `json:"defaultClusterName"`
	TargetChartVersion       string   `json:"targetChartVersion"`
	TargetAppVersion         string   `json:"targetAppVersion"`
	CurrentChartVersion      string   `json:"currentChartVersion"`
	CurrentRevision          int      `json:"currentRevision"`
	CurrentImageTag          string   `json:"currentImageTag"`
	PreservedImageRepository string   `json:"preservedImageRepository"`
	Uncertainty              string   `json:"uncertainty"`
	Advisories               []string `json:"advisories"`
	SharedListener           bool     `json:"sharedListener"`
	RetainedPodExec          bool     `json:"retainedPodExec"`
}

type cloudConnected struct {
	ClusterURL   string         `json:"clusterUrl"`
	TrackCommand string         `json:"trackCommand"`
	Rollback     *cloudGuidance `json:"rollback"`
}

type cloudFailure struct {
	Kind      string         `json:"kind"`
	Message   string         `json:"message"`
	Guidance  *cloudGuidance `json:"guidance"`
	RetrySafe bool           `json:"retrySafe"`
}

type cloudAttempted struct {
	Mode          string `json:"mode"` // fresh, adopt or gitops
	Namespace     string `json:"namespace"`
	Release       string `json:"release"`
	Method        string `json:"method"`
	Stage         string `json:"stage"` // inspect, prepare or preflight
	PartialScan   bool   `json:"partialScan"`
	ReleaseUnread bool   `json:"releaseUnread"`
}

type cloudBlocked struct {
	Reason    string          `json:"reason"` // gitops, preflight or unsupported
	Cause     string          `json:"cause"`
	Identity  string          `json:"identity"`
	Attempted *cloudAttempted `json:"attempted"`
	Message   string          `json:"message"`
	Blocking  []string        `json:"blocking"`
}

type cloudStatus struct {
	FlowID      string          `json:"flowId"`
	State       string          `json:"state"`
	PrepareStep string          `json:"prepareStep"`
	Plan        *cloudPlan      `json:"plan"`
	ClusterName string          `json:"clusterName"`
	ConnectURL  string          `json:"connectUrl"`
	Connected   *cloudConnected `json:"connected"`
	Failure     *cloudFailure   `json:"failure"`
	Blocked     *cloudBlocked   `json:"blocked"`
}

func (s cloudStatus) active() bool {
	switch s.State {
	case "preparing", "ready", "starting", "awaiting_approval", "provisioning", "waiting_tunnel":
		return true
	}
	return false
}

func (s cloudStatus) live() bool { return s.active() || s.State == "connected" || s.State == "failed" }

type cloudStart struct {
	FlowID              string `json:"flowId"`
	ClusterName         string `json:"clusterName"`
	AcceptAdoption      bool   `json:"acceptAdoption"`
	AcceptIncomplete    bool   `json:"acknowledgeIncompleteDiscovery"`
	AcceptSharedAddress bool   `json:"acknowledgeSharedListener"`
}

type cloudRadar struct {
	Namespace  string `json:"namespace"`
	Deployment string `json:"deployment"`
	Release    string `json:"release"`
	HubHost    string `json:"hubHost"`
	ClusterURL string `json:"clusterUrl"`
}

type cloudDiscovered struct {
	Connected []cloudRadar `json:"connected"`
}

// cloudInfo is what the Hub says about connecting to it, so the dialog states
// current terms instead of those of the day this build was made.
type cloudInfo struct {
	Assurances []string `json:"assurances"`
	Notice     string   `json:"notice"`
	FreeTier   string   `json:"freeTier"`
}

func (c *Client) CloudStatus(ctx context.Context) (cloudStatus, error) {
	var out cloudStatus
	err := c.do(ctx, http.MethodGet, "/cloud/install/status", nil, &out)
	return out, err
}

func (c *Client) CloudDiscover(ctx context.Context) (cloudDiscovered, error) {
	var out cloudDiscovered
	err := c.do(ctx, http.MethodGet, "/cloud/install/discover", nil, &out)
	return out, err
}

func (c *Client) CloudPrepare(ctx context.Context) (cloudStatus, error) {
	var out cloudStatus
	err := c.sendTimeout(ctx, cloudPrepareTimeout, http.MethodPost, "/cloud/install/prepare", nil, nil, &out)
	return out, err
}

func (c *Client) CloudStart(ctx context.Context, req cloudStart) (cloudStatus, error) {
	var out cloudStatus
	err := c.sendTimeout(ctx, cloudPrepareTimeout, http.MethodPost, "/cloud/install/start", nil, req, &out)
	return out, err
}

// CloudEnd cancels a running flow or dismisses a finished one.
func (c *Client) CloudEnd(ctx context.Context, how, flowID string) (cloudStatus, error) {
	var out cloudStatus
	err := c.send(ctx, http.MethodPost, "/cloud/install/"+how, nil, map[string]string{"flowId": flowID}, &out)
	return out, err
}

type cloudView int

const (
	cloudPitch cloudView = iota
	cloudSelfManaged
)

type cloudDialog struct {
	offer       *k8s.CloudConnectCapability // nil where there is nothing to offer
	open        bool
	selfManaged bool
	entry       string // the hint that opened the dialog, for its links
	moreOpen    bool

	info    loaded[cloudInfo]
	infoKey string
	infoAt  time.Time
	found   loaded[cloudDiscovered]

	status    cloudStatus
	statusGen int
	pollGen   int
	inFlow    bool
	preparing bool
	attempt   int
	// seenFlow is the flow this attempt was seen preparing, and seenStep the
	// furthest check it reached: a blocked preparation clears the flow before
	// its request answers.
	seenFlow, seenStep string
	blocked            *cloudBlocked
	handoff            *cloudHandoff
	context            string // the cluster all of this is about

	plan         cloudPlanForm
	busy         bool // a start, cancel or dismissal is on its way
	starting     bool
	rollbackOpen bool
	copiedAt     time.Time
	share        shareMenu
}

type cloudPlanForm struct {
	flowID                  string
	name                    string
	adopt, uncertain, share bool
	notesOpen               bool
}

// cloudHints is whether Radar may mention Radar Cloud outside the button.
func (a *App) cloudHints() bool { return a.cloud.offer != nil && !a.cloud.offer.HintsOff }

func (a *App) setCloudConnect(offer *k8s.CloudConnectCapability) {
	d := &a.cloud
	first := d.offer == nil
	d.offer = offer
	if offer == nil {
		d.open = false
		return
	}
	if first && offer.Lane == "driver" {
		a.readCloudStatus()
	}
}

func (d *cloudDialog) driver() bool { return d.offer != nil && d.offer.Lane == "driver" }

func (d *cloudDialog) appURL() string { return firstNonEmpty(d.offer.AppURL, cloudFallbackApp) }

// tag marks a link with the hint that opened the dialog.
func (d *cloudDialog) tag(link string) string {
	if d.entry == "" {
		return link
	}
	q := url.Values{"utm_term": {d.entry}}
	if d.entry == "oss-poll" {
		q.Set("utm_campaign", d.entry)
	}
	return withQuery(link, q)
}

func (a *App) openCloud(entry string, view cloudView) {
	d := &a.cloud
	if d.offer == nil {
		return
	}
	d.open, d.entry, d.selfManaged = true, entry, view == cloudSelfManaged
	if !a.nudge.saved.CloudSeen {
		a.nudge.saved.CloudSeen = true
		a.saveNudges()
	}
	d.followContext(a)
	if d.driver() {
		if a.conn.State == "connected" {
			// A Radar in the cluster may already carry Cloud settings, and the
			// plan would refuse to install over it.
			load(a, &d.found, a.client.CloudDiscover)
		}
		a.readCloudStatus()
		d.inFlow = d.inFlow || d.status.live()
	}
	a.loadCloudInfo()
}

// followContext forgets an outcome with the cluster it is about.
func (d *cloudDialog) followContext(a *App) {
	if d.context == a.context {
		return
	}
	d.context = a.context
	d.handoff, d.blocked = nil, nil
	d.found.gen++
	d.found = loaded[cloudDiscovered]{gen: d.found.gen}
	if d.open && d.driver() && a.conn.State == "connected" {
		load(a, &d.found, a.client.CloudDiscover)
	}
}

// loadCloudInfo asks the Hub for its terms, only while the dialog is open: it
// learns that someone opened the dialog, never that Radar is running. It is
// told the lane, how Radar runs and the hint, and nothing about the cluster.
func (a *App) loadCloudInfo() {
	d := &a.cloud
	if a.FetchURL == nil || d.offer.APIURL == "" {
		return
	}
	q := url.Values{"lane": {cond(d.driver() && a.conn.State == "connected", "driver", "wizard")}, "mode": {"local"}}
	if d.entry != "" {
		q.Set("entry", d.entry)
	}
	link := d.offer.APIURL + "/api/connect/info?" + q.Encode()
	if d.info.loading || d.infoKey == link && d.info.ok && time.Since(d.infoAt) < cloudInfoFor {
		return
	}
	d.infoKey, d.infoAt = link, time.Now()
	load(a, &d.info, func(ctx context.Context) (cloudInfo, error) {
		var out cloudInfo
		data, err := a.FetchURL(ctx, link)
		if err == nil {
			err = json.Unmarshal(data, &out)
		}
		if err != nil {
			log.Printf("[nativeui] Failed to read Radar Cloud's terms: %v", err)
		}
		return out, err
	})
}

func (a *App) readCloudStatus() {
	d := &a.cloud
	d.statusGen++
	gen := d.statusGen
	go func() {
		st, err := a.client.CloudStatus(context.Background())
		a.post(func() {
			if gen != d.statusGen {
				return
			}
			if err != nil {
				log.Printf("[nativeui] Failed to read the Radar Cloud connection: %v", err)
				a.watchCloud()
				return
			}
			a.applyCloudStatus(st)
		})
	}()
}

// applyCloudStatus takes the newest state of the flow and keeps reading while
// it moves.
func (a *App) applyCloudStatus(st cloudStatus) {
	d := &a.cloud
	d.statusGen++ // an answer asked for earlier is older than this one
	d.status = st
	if d.preparing && st.State == "preparing" && st.FlowID != "" {
		if st.FlowID != d.seenFlow {
			d.seenFlow, d.seenStep = st.FlowID, ""
		}
		d.seenStep = firstNonEmpty(st.PrepareStep, d.seenStep)
	}
	if d.open && st.live() {
		d.inFlow = true
	}
	a.watchCloud()
}

func (a *App) watchCloud() {
	d := &a.cloud
	d.pollGen++
	if !d.preparing && !d.status.active() {
		return
	}
	gen := d.pollGen
	wait := cond(d.preparing || d.status.State == "preparing", time.Second, 1500*time.Millisecond)
	time.AfterFunc(wait, func() {
		a.post(func() {
			if gen == d.pollGen {
				a.readCloudStatus()
			}
		})
	})
}

// prepareCloud inspects the cluster and makes a plan; nothing is installed.
func (a *App) prepareCloud() {
	d := &a.cloud
	d.blocked, d.handoff, d.seenFlow, d.seenStep = nil, nil, "", ""
	d.inFlow, d.preparing = true, true
	d.status = cloudStatus{State: "idle"}
	d.attempt++
	attempt := d.attempt
	a.watchCloud()
	go func() {
		st, err := a.client.CloudPrepare(context.Background())
		a.post(func() {
			// The person may have moved on and started again: a late answer must
			// not act on the new attempt.
			if attempt != d.attempt {
				return
			}
			d.preparing = false
			var ae *APIError
			switch {
			case err == nil && st.State == "blocked" && st.Blocked != nil:
				d.blocked = st.Blocked
				d.statusGen++
				d.status = cloudStatus{State: "idle"}
			case err == nil:
				a.applyCloudStatus(st)
			case errors.As(err, &ae) && ae.Status == http.StatusConflict && ae.Code == "":
				// A flow is running already: show that one.
				a.readCloudStatus()
			case d.status.FlowID != "" && d.status.FlowID == d.seenFlow && d.status.State != "preparing":
				// Only this answer was lost; the flow itself went on.
				a.readCloudStatus()
			default:
				log.Printf("[nativeui] Failed to inspect the cluster for Radar Cloud: %v", err)
				d.leaveFlow(handoffForPrepareError(err))
				a.toast = "Could not inspect this cluster for Cloud connect: " + err.Error()
			}
		})
	}()
}

func (d *cloudDialog) leaveFlow(h *cloudHandoff) {
	d.handoff, d.inFlow, d.blocked = h, false, nil
}

// outcome is what the person comes from when they leave the flow as it is.
func (d *cloudDialog) outcome() *cloudHandoff {
	st := d.status
	switch {
	case d.blocked != nil:
		return handoffForBlocked(d.blocked)
	case st.State == "failed" && st.Failure != nil:
		return &cloudHandoff{outcome: cond(outcomeShape.MatchString(st.Failure.Kind), st.Failure.Kind, "failure_kind_unknown"), retryable: st.Failure.RetrySafe}
	case st.State == "connected" || st.State == "idle" || st.State == "":
		return nil
	}
	return &cloudHandoff{outcome: "install_plan_canceled"}
}

// startCloud asks the Hub to approve the plan, in the browser.
func (a *App) startCloud() {
	d := &a.cloud
	if d.busy {
		return
	}
	d.busy, d.starting = true, true
	f := d.plan
	req := cloudStart{FlowID: f.flowID, ClusterName: f.name, AcceptAdoption: f.adopt, AcceptIncomplete: f.uncertain, AcceptSharedAddress: f.share}
	go func() {
		st, err := a.client.CloudStart(context.Background(), req)
		a.post(func() {
			d.busy, d.starting = false, false
			if err != nil {
				log.Printf("[nativeui] Failed to start the Radar Cloud connection: %v", err)
				a.toast = "Could not start the Cloud connection: " + err.Error()
				a.readCloudStatus()
				return
			}
			// A flow that was stopped meanwhile must not be offered for approval.
			if st.ConnectURL != "" && st.State == "awaiting_approval" {
				a.openLink(d.tag(st.ConnectURL))
			}
			a.applyCloudStatus(st)
		})
	}()
}

// endCloud cancels or dismisses the flow; leave returns to the pitch.
func (a *App) endCloud(how string, leave bool) {
	d := &a.cloud
	if d.busy {
		return
	}
	d.busy = true
	outcome := d.outcome()
	id := d.status.FlowID
	go func() {
		st, err := a.client.CloudEnd(context.Background(), how, id)
		a.post(func() {
			d.busy = false
			var ae *APIError
			if how == "dismiss" && errors.As(err, &ae) && ae.Status == http.StatusGone {
				// Already gone, which is what was asked for.
				st, err = cloudStatus{State: "idle"}, nil
			}
			if err != nil {
				log.Printf("[nativeui] Failed to %s the Radar Cloud connection: %v", how, err)
				a.toast = cond(how == "dismiss", "Could not dismiss the connection flow: ", "Could not cancel the connection: ") + err.Error()
				a.readCloudStatus()
				return
			}
			a.applyCloudStatus(st)
			if leave {
				d.leaveFlow(outcome)
			}
		})
	}()
}

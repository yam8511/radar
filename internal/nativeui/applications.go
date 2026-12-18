package nativeui

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/issuesapi"
)

const pageApplications = "page:applications"

// The wire shapes of GET /api/applications (internal/server/applications.go).
type appsResponse struct {
	Applications []appRow `json:"applications"`
	Access       *struct {
		Restricted bool `json:"restricted"`
	} `json:"access,omitempty"`
}

type appRow struct {
	Key            string            `json:"key"`
	Name           string            `json:"name"`
	Namespace      string            `json:"namespace,omitempty"`
	Namespaces     []string          `json:"namespaces,omitempty"`
	Tier           int               `json:"tier,omitempty"`
	Confidence     string            `json:"confidence,omitempty"`
	Category       string            `json:"category,omitempty"`
	AddonReason    string            `json:"addonReason,omitempty"`
	WorkloadClass  string            `json:"workload_class,omitempty"`
	Health         string            `json:"health"`
	RuntimeHealth  string            `json:"runtimeHealth"`
	Versions       []string          `json:"versions,omitempty"`
	VersionSkew    bool              `json:"versionSkew,omitempty"`
	AppVersion     string            `json:"appVersion,omitempty"`
	Identity       *appIdentity      `json:"identity,omitempty"`
	SourceRef      *appSourceRef     `json:"sourceRef,omitempty"`
	SourceStatus   *appSourceStatus  `json:"sourceStatus,omitempty"`
	SourceConflict bool              `json:"sourceConflict,omitempty"`
	Workloads      []appWorkload     `json:"workloads"`
	Events         []appEvent        `json:"events,omitempty"`
	Relationships  *appRelationships `json:"relationships,omitempty"`
	MatchKeys      []string          `json:"matchKeys,omitempty"`
}

type appIdentity struct {
	Key        string `json:"key"`
	Env        string `json:"env"`
	Confidence string `json:"confidence"`
	Evidence   string `json:"evidence"`
	Source     string `json:"source,omitempty"`
	Portable   bool   `json:"portable,omitempty"`
	PathKey    string `json:"pathKey,omitempty"`
}

type appSourceRef struct {
	Type      string `json:"type"`
	Tool      string `json:"tool,omitempty"`
	Group     string `json:"group,omitempty"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type appSourceStatus struct {
	Sync   string `json:"sync,omitempty"`
	Health string `json:"health,omitempty"`
}

type appRolloutActivity struct {
	Phase   string `json:"phase"`
	Active  bool   `json:"active"`
	Manual  bool   `json:"manual"`
	Label   string `json:"label"`
	Detail  string `json:"detail,omitempty"`
	Desired int    `json:"desired"`
	Ready   int    `json:"ready"`
}

type appBatch struct {
	Schedule         string `json:"schedule,omitempty"`
	Suspended        bool   `json:"suspended,omitempty"`
	ActiveRuns       int    `json:"activeRuns,omitempty"`
	RetainedRuns     int    `json:"retainedRuns,omitempty"`
	FailedRuns       int    `json:"failedRuns,omitempty"`
	SucceededRuns    int    `json:"succeededRuns,omitempty"`
	LatestRunName    string `json:"latestRunName,omitempty"`
	LatestRunPhase   string `json:"latestRunPhase,omitempty"`
	LatestStartedAt  string `json:"latestStartedAt,omitempty"`
	LatestFinishedAt string `json:"latestFinishedAt,omitempty"`
	LastScheduledAt  string `json:"lastScheduledAt,omitempty"`
	LastSuccessfulAt string `json:"lastSuccessfulAt,omitempty"`
	Message          string `json:"message,omitempty"`
}

type appWorkload struct {
	Kind             string              `json:"kind"`
	Group            string              `json:"group,omitempty"`
	Namespace        string              `json:"namespace"`
	Name             string              `json:"name"`
	WorkloadClass    string              `json:"workload_class,omitempty"`
	Image            string              `json:"image,omitempty"`
	Version          string              `json:"version,omitempty"`
	AppVersion       string              `json:"appVersion,omitempty"`
	Health           string              `json:"health"`
	Ready            int                 `json:"ready"`
	Desired          int                 `json:"desired"`
	Restarts         int                 `json:"restarts"`
	Reason           string              `json:"reason,omitempty"`
	Rollout          *appRolloutActivity `json:"rollout,omitempty"`
	Batch            *appBatch           `json:"batch,omitempty"`
	LatestRevisionAt string              `json:"latestRevisionAt,omitempty"`
	Created          string              `json:"creationTimestamp,omitempty"`
}

type appEvent struct {
	Type      string `json:"type"`
	Reason    string `json:"reason"`
	Message   string `json:"message,omitempty"`
	Count     int    `json:"count"`
	Object    string `json:"object"`
	FirstSeen string `json:"firstSeen,omitempty"`
	LastSeen  string `json:"lastSeen,omitempty"`
}

type appResourceRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Group     string `json:"group,omitempty"`
}

type appRelationships struct {
	Services          []string         `json:"services,omitempty"`
	Ingresses         []string         `json:"ingresses,omitempty"`
	Routes            []string         `json:"routes,omitempty"`
	Configs           int              `json:"configs,omitempty"`
	Scalers           int              `json:"scalers,omitempty"`
	Storage           int              `json:"storage,omitempty"`
	PDBs              int              `json:"pdbs,omitempty"`
	NetworkPolicies   int              `json:"networkPolicies,omitempty"`
	ServiceRefs       []appResourceRef `json:"serviceRefs,omitempty"`
	IngressRefs       []appResourceRef `json:"ingressRefs,omitempty"`
	RouteRefs         []appResourceRef `json:"routeRefs,omitempty"`
	ConfigRefs        []appResourceRef `json:"configRefs,omitempty"`
	ScalerRefs        []appResourceRef `json:"scalerRefs,omitempty"`
	StorageRefs       []appResourceRef `json:"storageRefs,omitempty"`
	PDBRefs           []appResourceRef `json:"pdbRefs,omitempty"`
	NetworkPolicyRefs []appResourceRef `json:"networkPolicyRefs,omitempty"`
}

// GET /api/applications/history.
type appHistory struct {
	AppKey    string        `json:"appKey,omitempty"`
	SourceRef *appSourceRef `json:"sourceRef,omitempty"`
	Summary   *struct {
		State     string `json:"state"`
		Title     string `json:"title"`
		Detail    string `json:"detail,omitempty"`
		Timestamp string `json:"timestamp,omitempty"`
	} `json:"summary,omitempty"`
	Anchors        []appHistoryAnchor   `json:"anchors,omitempty"`
	Incidents      []appHistoryIncident `json:"incidents,omitempty"`
	PartialSources []string             `json:"partialSources,omitempty"`
}

type appHistoryAnchor struct {
	Type        string `json:"type"`
	Title       string `json:"title"`
	Status      string `json:"status,omitempty"`
	Revision    string `json:"revision,omitempty"`
	Message     string `json:"message,omitempty"`
	Source      string `json:"source,omitempty"`
	InitiatedBy string `json:"initiatedBy,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	Timestamp   string `json:"timestamp,omitempty"`
}

type appHistoryIncident struct {
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	Object    string `json:"object"`
	Message   string `json:"message,omitempty"`
	Count     int    `json:"count,omitempty"`
	FirstSeen string `json:"firstSeen,omitempty"`
	LastSeen  string `json:"lastSeen,omitempty"`
}

func (c *Client) Applications(ctx context.Context, namespaces []string) (appsResponse, error) {
	var out appsResponse
	err := c.do(ctx, http.MethodGet, "/applications", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) ApplicationHistory(ctx context.Context, key string, namespaces []string) (appHistory, error) {
	q := nsQuery(namespaces)
	if q == nil {
		q = url.Values{}
	}
	q.Set("app", key)
	var out appHistory
	err := c.do(ctx, http.MethodGet, "/applications/history", q, &out)
	return out, err
}

// appsView holds the Applications list and the open application.
type appsView struct {
	data    appsResponse
	err     error
	loaded  bool
	loading bool
	gen     int
	at      time.Time

	query       string
	filters     map[string]map[string]bool // facet → values
	showSystem  bool
	table       ui.ListState
	sort        ui.SortOrder
	selected    int
	tableW      float32 // the list table's width in the last frame
	bodyW       float32 // the list body's width in the last frame
	filtersOpen bool    // the stacked filter panel is unfolded

	open       string // the open application's key
	tab        string
	cost       *appCostView // the open application's Cost tab
	detail     ui.ScrollState
	history    *appHistory
	historyErr error
	historyFor string
	histGen    int

	expanded   map[string]bool // the app groups shown with their instances
	scopeOpen  bool
	scopeQuery string
	envOpen    bool

	issues    *issuesapi.Response
	issuesErr error
	issuesFor string
	issGen    int
	issueList *issuesView

	topo      *topoView
	inventory *appInventory // what the deployment source holds, for the graph's source differences
	invGen    int
	topoFor   string

	events       []*TimelineEvent
	eventsTrunc  bool
	eventsErr    error
	eventsFor    string // the app appEvs was worked out for; empty to work it out again
	appEvs       []*TimelineEvent
	eventsLoaded bool
	evGen        int
	histCat      string

	deployOpen map[string]bool
	width      float32 // the detail's last drawn width

	code  *appCodeView // every workload's source read, for the code panel
	scope string       // the workload shown inside the application, by appScopeKey; empty for app scope

	// The application graph's owner colours, and what its legend (hint) and
	// its cards (hover) focus: this frame's, and the last frame's that is drawn.
	owners          map[string]appOwnerStamp
	colors          map[string]int
	hint, hintWas   string
	hover, hoverWas string
}

func newAppsView() *appsView {
	v := &appsView{filters: map[string]map[string]bool{}, selected: -1, expanded: map[string]bool{}, deployOpen: map[string]bool{}}
	v.table.Selected, v.table.Sort = &v.selected, &v.sort
	return v
}

func (a *App) loadApplications() {
	v := a.apps
	v.gen++
	gen, nss := v.gen, a.selectedNamespaces()
	v.loading = true
	go func() {
		d, err := a.client.Applications(context.Background(), nss)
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
			v.data, v.err, v.loaded, v.at = d, nil, true, time.Now()
			if v.open != "" {
				a.refreshOpenApplication()
			}
		})
	}()
}

func (a *App) openApplication(key string) {
	v := a.apps
	if v.open != key {
		v.history, v.historyErr, v.historyFor = nil, nil, ""
		v.issues, v.issuesErr, v.issuesFor = nil, nil, ""
		v.events, v.eventsErr, v.eventsFor, v.eventsLoaded, v.eventsTrunc = nil, nil, "", false, false
		v.topo, v.topoFor = nil, ""
		clear(v.deployOpen)
	}
	v.open, v.tab, v.detail, v.histCat = key, "overview", ui.ScrollState{}, "all"
	v.scopeOpen, v.envOpen, v.scopeQuery, v.scope = false, false, "", ""
	a.refreshOpenApplication()
}

func (v *appsView) openRow() *appRow {
	for i := range v.data.Applications {
		if v.data.Applications[i].Key == v.open {
			return &v.data.Applications[i]
		}
	}
	return nil
}

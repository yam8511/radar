package nativeui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/config"
	"github.com/skyhook-io/radar/internal/connections"
	"github.com/skyhook-io/radar/internal/k8s"
	"github.com/skyhook-io/radar/internal/openobserve"
	substrateapi "github.com/skyhook-io/radar/internal/substrate"
	"github.com/skyhook-io/radar/internal/usagedata"
)

// The shapes the Settings dialog reads. A save that probes a backend before
// it answers gets longer than a read does.
const settingsSaveTimeout = 90 * time.Second

type integrationProfiles map[config.Integration]connections.ProfileView

// savedConfig is GET /api/config. File stays raw as well: the save replaces
// the whole file, so fields the dialog does not show go back as they came.
type savedConfig struct {
	Management      string              `json:"management"`
	File            json.RawMessage     `json:"file"`
	Effective       config.Config       `json:"effective"`
	Profiles        integrationProfiles `json:"integrationProfiles"`
	OpenCostManaged bool                `json:"openCostCurrencyManaged"`
	file            map[string]json.RawMessage
	fileParsed      config.Config
}

func (c *savedConfig) parse() error {
	if len(c.File) == 0 {
		c.File = json.RawMessage("{}")
	}
	c.file, c.fileParsed = nil, config.Config{}
	if err := json.Unmarshal(c.File, &c.file); err != nil {
		return err
	}
	return json.Unmarshal(c.File, &c.fileParsed)
}

func (c *Client) Config(ctx context.Context) (savedConfig, error) {
	var out savedConfig
	if err := c.do(ctx, http.MethodGet, "/config", nil, &out); err != nil {
		return out, err
	}
	return out, out.parse()
}

// PutConfig replaces the startup configuration and returns what was saved.
func (c *Client) PutConfig(ctx context.Context, file map[string]json.RawMessage) (config.Config, error) {
	var out config.Config
	err := c.send(ctx, http.MethodPut, "/config", nil, file, &out)
	return out, err
}

type connectionsAnswer struct {
	Profiles    integrationProfiles              `json:"profiles"`
	Connections []connections.StoredSettingsView `json:"connections"`
	Connected   bool                             `json:"connected"`
	Checked     bool                             `json:"checked"`
	Error       string                           `json:"error"`
}

func (c *Client) IntegrationConnections(ctx context.Context) (connectionsAnswer, error) {
	var out connectionsAnswer
	err := c.do(ctx, http.MethodGet, "/integrations/connections", nil, &out)
	return out, err
}

func (c *Client) UpdateIntegrationConnection(ctx context.Context, u connections.Update) (connectionsAnswer, error) {
	var out connectionsAnswer
	err := c.sendTimeout(ctx, settingsSaveTimeout, http.MethodPut, "/integrations/connections", nil, u, &out)
	return out, err
}

type ooLabel struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func (l ooLabel) String() string { return l.Label + "=" + l.Value }

type ooConnection struct {
	BaseURL      string `json:"baseUrl"`
	Org          string `json:"org"`
	User         string `json:"user"`
	TokenSource  string `json:"tokenSource"`
	TokenEnv     string `json:"tokenEnv"`
	CACertFile   string `json:"caCertFile"`
	ClusterLabel string `json:"clusterLabel"`
	Clusters     []struct {
		Context string `json:"context"`
		By      string `json:"by"`
	} `json:"clusters"`
}

type ooState struct {
	Connection *ooConnection `json:"connection"`
	Cluster    struct {
		UID   string                 `json:"uid"`
		Error string                 `json:"error"`
		Match *openobserve.MatchView `json:"match"`
	} `json:"cluster"`
}

type ooSetup struct {
	UseSaved     bool     `json:"useSaved,omitempty"`
	BaseURL      string   `json:"baseUrl,omitempty"`
	Org          string   `json:"org,omitempty"`
	User         string   `json:"user,omitempty"`
	Token        string   `json:"token,omitempty"`
	CACertFile   string   `json:"caCertFile,omitempty"`
	ClusterLabel string   `json:"clusterLabel,omitempty"`
	Confirm      *ooLabel `json:"confirm,omitempty"`
	ClusterUID   string   `json:"clusterUid,omitempty"`
}

type ooSetupResult struct {
	Outcome      string                  `json:"outcome"`
	Suggestion   *ooLabel                `json:"suggestion"`
	Reason       string                  `json:"reason"`
	ClusterNames []ooLabel               `json:"clusterNames"`
	ClusterUID   string                  `json:"clusterUid"`
	Notes        *openobserve.SetupNotes `json:"notes"`
}

func (c *Client) OpenObserve(ctx context.Context) (ooState, error) {
	var out ooState
	err := c.do(ctx, http.MethodGet, "/integrations/openobserve", nil, &out)
	return out, err
}

func (c *Client) SetupOpenObserve(ctx context.Context, body ooSetup) (ooSetupResult, error) {
	var out ooSetupResult
	err := c.sendTimeout(ctx, settingsSaveTimeout, http.MethodPost, "/integrations/openobserve/setup", nil, body, &out)
	return out, err
}

func (c *Client) RemoveOpenObserve(ctx context.Context) (ooState, error) {
	var out ooState
	err := c.do(ctx, http.MethodDelete, "/integrations/openobserve", nil, &out)
	return out, err
}

// ReleaseOpenObserveCluster returns one cluster to its Prometheus settings.
func (c *Client) ReleaseOpenObserveCluster(ctx context.Context, uid string) (ooState, error) {
	var q url.Values
	if uid != "" {
		q = url.Values{"clusterUid": {uid}}
	}
	var out ooState
	err := c.do(ctx, http.MethodDelete, "/integrations/openobserve/cluster", q, &out)
	return out, err
}

// metricsSource is where metrics come from when not from a plain Prometheus.
type metricsSource struct {
	Kind            string   `json:"kind"`
	Via             string   `json:"via"`
	MatchedBy       string   `json:"matchedBy"`
	Warning         string   `json:"warning"`
	VersionWarning  string   `json:"versionWarning"`
	MissingFamilies []string `json:"missingFamilies"`
	Unavailable     bool     `json:"unavailable"`
	Pending         bool     `json:"pending"`
	Error           string   `json:"error"`
}

type metricsStatus struct {
	GKESystemMetrics bool           `json:"gkeSystemMetrics"`
	Connected        bool           `json:"connected"`
	Discovering      bool           `json:"discovering"`
	Address          string         `json:"address"`
	Error            string         `json:"error"`
	Source           *metricsSource `json:"source"`
}

// MetricsStatus reads the metrics connection. check asks Radar to query an
// OpenObserve backend first, so one that went down reads as unavailable.
func (c *Client) MetricsStatus(ctx context.Context, check bool) (metricsStatus, error) {
	var q url.Values
	if check {
		q = url.Values{"check": {"true"}}
	}
	var out metricsStatus
	err := c.sendTimeout(ctx, settingsSaveTimeout, http.MethodGet, "/prometheus/status", q, nil, &out)
	return out, err
}

type clusterInfo struct {
	Context           string `json:"context"`
	KubernetesVersion string `json:"kubernetesVersion"`
	NodeCount         int    `json:"nodeCount"`
}

func (c *Client) ClusterInfo(ctx context.Context) (clusterInfo, error) {
	var out clusterInfo
	err := c.do(ctx, http.MethodGet, "/cluster-info", nil, &out)
	return out, err
}

type settingsCaps struct {
	MCPEnabled               bool `json:"mcpEnabled"`
	MCPReadOnly              bool `json:"mcpReadOnly"`
	SubstrateLocalConnection bool `json:"substrateLocalConnection"`
}

func (c *Client) SettingsCaps(ctx context.Context) (settingsCaps, error) {
	var out settingsCaps
	err := c.do(ctx, http.MethodGet, "/capabilities", nil, &out)
	return out, err
}

type authMe struct {
	Username string `json:"username"`
}

func (c *Client) AuthMe(ctx context.Context) (authMe, error) {
	var out authMe
	err := c.do(ctx, http.MethodGet, "/auth/me", nil, &out)
	return out, err
}

type whoami struct {
	ResourceRules    []PolicyRule `json:"resourceRules"`
	NonResourceRules []PolicyRule `json:"nonResourceRules"`
	Incomplete       bool         `json:"incomplete"`
	EvaluationError  string       `json:"evaluationError"`
}

func (c *Client) Whoami(ctx context.Context, namespace string) (whoami, error) {
	var out whoami
	err := c.do(ctx, http.MethodGet, "/rbac/whoami", url.Values{"namespace": {namespace}}, &out)
	return out, err
}

type restrictedKinds struct {
	Forbidden []string          `json:"forbidden"`
	Reasons   map[string]string `json:"reasons"`
}

// denied are the kinds the caller's own RBAC hides, without their groups.
func (r restrictedKinds) denied() []string {
	var out []string
	for _, key := range r.Forbidden {
		if r.Reasons == nil || r.Reasons[key] == "rbac_denied" {
			out = append(out, displayCountKind(key))
		}
	}
	return out
}

func (c *Client) RestrictedKinds(ctx context.Context) (restrictedKinds, error) {
	var out restrictedKinds
	err := c.do(ctx, http.MethodGet, "/resource-counts", nil, &out)
	return out, err
}

func (c *Client) UsageData(ctx context.Context) (usagedata.Status, error) {
	var out usagedata.Status
	err := c.do(ctx, http.MethodGet, "/usage-data", nil, &out)
	return out, err
}

func (c *Client) SetUsageData(ctx context.Context, on bool) (usagedata.Status, error) {
	var out usagedata.Status
	err := c.send(ctx, http.MethodPut, "/usage-data", nil, map[string]bool{"enabled": on}, &out)
	return out, err
}

type substrateConnection struct {
	View            string                 `json:"view"`
	SharedPrincipal string                 `json:"sharedPrincipal"`
	Access          substrateapi.APITier   `json:"access"`
	Saved           bool                   `json:"saved"`
	TargetChanged   bool                   `json:"targetChanged"`
	Settings        *substrateapi.Settings `json:"settings"`
	Target          k8s.ProfileTarget      `json:"target"`
	Revision        string                 `json:"revision"`
}

type substrateUpdate struct {
	Target             k8s.ProfileTarget     `json:"target"`
	Revision           string                `json:"revision"`
	Action             string                `json:"action,omitempty"`
	ConfirmDestination bool                  `json:"confirmDestination,omitempty"`
	Settings           substrateapi.Settings `json:"settings"`
}

type substrateStatus struct {
	Installed  bool `json:"installed"`
	APIService struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Port      int    `json:"port"`
		Found     *bool  `json:"found"`
	} `json:"apiService"`
	APITier substrateapi.APITier `json:"apiTier"`
}

func (c *Client) SubstrateStatus(ctx context.Context) (substrateStatus, error) {
	var out substrateStatus
	err := c.do(ctx, http.MethodGet, "/substrate/status", nil, &out)
	return out, err
}

func (c *Client) SubstrateConnection(ctx context.Context) (substrateConnection, error) {
	var out substrateConnection
	err := c.do(ctx, http.MethodGet, "/substrate/connection", nil, &out)
	return out, err
}

func (c *Client) PutSubstrateConnection(ctx context.Context, u substrateUpdate) (substrateConnection, error) {
	var out substrateConnection
	err := c.sendTimeout(ctx, settingsSaveTimeout, http.MethodPut, "/substrate/connection", nil, u, &out)
	return out, err
}

func (c *Client) DismissPreviousNotice(ctx context.Context) error {
	return c.send(ctx, http.MethodPut, "/integrations/connections", nil, map[string]string{"action": "dismiss_previous_notice"}, nil)
}

// displayCountKind is a resource-counts key without its group.
func displayCountKind(key string) string {
	if _, kind, ok := strings.Cut(key, "/"); ok {
		return kind
	}
	return key
}

func (c *Client) ForgetConnection(ctx context.Context, s connections.StoredSettingsView) (connectionsAnswer, error) {
	var out connectionsAnswer
	err := c.sendTimeout(ctx, settingsSaveTimeout, http.MethodPut, "/integrations/connections", nil, map[string]any{
		"action": "forget", "kind": s.Integration, "binding": s.Binding, "sourceRevision": s.Revision, "confirmRemoval": true,
	}, &out)
	return out, err
}

package nativeui

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/skyhook-io/radar/internal/helm"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// HelmInventory is the Helm list as far as the caller's access reaches:
// releases from Helm's storage, and, where that read was denied, releases
// observed from the stamps on deployed objects.
type HelmInventory struct {
	Releases      []HelmRelease     `json:"releases"`
	Observed      []ObservedRelease `json:"observed"`
	StorageDenied *struct {
		Count int      `json:"count"`
		Names []string `json:"names"`
	} `json:"storageDenied"`
	StorageNotCollected bool `json:"storageNotCollected"`
	// ObjectCoverage is what the search for Helm's labels reached, when it ran.
	ObjectCoverage *resourceapi.SearchCoverage `json:"objectCoverage"`
}

type HelmController struct {
	Tool      string `json:"tool"`
	Kind      string `json:"kind"`
	Group     string `json:"group"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type HelmOperation struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

type HelmRelease struct {
	Name             string    `json:"name"`
	Namespace        string    `json:"namespace"`
	StorageNamespace string    `json:"storageNamespace"`
	Chart            string    `json:"chart"`
	ChartVersion     string    `json:"chartVersion"`
	AppVersion       string    `json:"appVersion"`
	Status           string    `json:"status"`
	Revision         int       `json:"revision"`
	Updated          time.Time `json:"updated"`
	ResourceHealth   string    `json:"resourceHealth"`
	HealthIssue      string    `json:"healthIssue"`
	HealthSummary    string    `json:"healthSummary"`
	// StatusUnreadCount is how many of the release's objects the health leaves out.
	StatusUnreadCount int             `json:"statusUnreadCount"`
	Controller        *HelmController `json:"controller"`
	LastOperation     *HelmOperation  `json:"lastOperation"`
}

// storage is the namespace Helm keeps the release's history in, which the
// release's own routes are addressed by.
func (r HelmRelease) storage() string {
	if r.StorageNamespace != "" {
		return r.StorageNamespace
	}
	return r.Namespace
}

type ObservedRelease struct {
	Name           string          `json:"name"`
	Namespace      string          `json:"namespace"`
	Chart          string          `json:"chart"`
	ChartVersion   string          `json:"chartVersion"`
	AppVersion     string          `json:"appVersion"`
	OtherCharts    []string        `json:"otherCharts"`
	ResourceCount  int             `json:"resourceCount"`
	ResourceHealth string          `json:"resourceHealth"`
	HealthIssue    string          `json:"healthIssue"`
	HealthSummary  string          `json:"healthSummary"`
	Controller     *HelmController `json:"controller"`
}

type HelmRevision struct {
	Revision    int       `json:"revision"`
	Status      string    `json:"status"`
	Chart       string    `json:"chart"`
	AppVersion  string    `json:"appVersion"`
	Description string    `json:"description"`
	Updated     time.Time `json:"updated"`
}

type HelmResource struct {
	Kind         string `json:"kind"`
	APIVersion   string `json:"apiVersion"`
	Name         string `json:"name"`
	Namespace    string `json:"namespace"`
	Status       string `json:"status"`
	Ready        string `json:"ready"`
	Message      string `json:"message"`
	Issue        string `json:"issue"`
	StatusUnread string `json:"statusUnread"`
}

type HelmReleaseDetail struct {
	HelmRelease
	Description string         `json:"description"`
	Notes       string         `json:"notes"`
	History     []HelmRevision `json:"history"`
	Resources   []HelmResource `json:"resources"`

	Hooks           []helm.HelmHook        `json:"hooks"`
	HookDiagnostics []helm.HookDiagnostic  `json:"hookDiagnostics"`
	Readme          string                 `json:"readme"`
	Dependencies    []helm.ChartDependency `json:"dependencies"`
}

func helmPath(ns, name string) string {
	return "/helm/releases/" + url.PathEscape(ns) + "/" + url.PathEscape(name)
}

func (c *Client) HelmInventory(ctx context.Context, namespaces []string) (HelmInventory, error) {
	var out HelmInventory
	err := c.do(ctx, http.MethodGet, "/helm/inventory", nsQuery(namespaces), &out)
	return out, err
}

func (c *Client) HelmRelease(ctx context.Context, ns, name string) (HelmReleaseDetail, error) {
	var out HelmReleaseDetail
	err := c.do(ctx, http.MethodGet, helmPath(ns, name), nil, &out)
	return out, err
}

// HelmValues are the values the user supplied, or with all set every value
// the chart computed.
func (c *Client) HelmValues(ctx context.Context, ns, name string, all bool) (map[string]any, error) {
	q := url.Values{}
	if all {
		q.Set("all", "true")
	}
	var out map[string]any
	err := c.do(ctx, http.MethodGet, helmPath(ns, name)+"/values", q, &out)
	return out, err
}

func (c *Client) HelmManifest(ctx context.Context, ns, name string) (string, error) {
	var raw rawOut
	err := c.do(ctx, http.MethodGet, helmPath(ns, name)+"/manifest", nil, &raw)
	return string(raw.data), err
}

func (c *Client) HelmRollback(ctx context.Context, ns, name string, revision int) error {
	q := url.Values{"revision": {strconv.Itoa(revision)}}
	return c.sendTimeout(ctx, 5*time.Minute, http.MethodPost, helmPath(ns, name)+"/rollback", q, nil, nil)
}

// AuditResults are the best-practice findings for what the caller can read.
type AuditResults struct {
	Summary struct {
		Passing    int `json:"passing"`
		Warning    int `json:"warning"`
		Danger     int `json:"danger"`
		Categories map[string]struct {
			Passing int `json:"passing"`
			Warning int `json:"warning"`
			Danger  int `json:"danger"`
		} `json:"categories"`
	} `json:"summary"`
	Findings      []AuditFinding        `json:"findings"`
	Checks        map[string]AuditCheck `json:"checks"`
	MissingInputs []string              `json:"missingInputs"`
}

type AuditFinding struct {
	Kind      string `json:"kind"`
	Group     string `json:"group"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	CheckID   string `json:"checkID"`
	Category  string `json:"category"`
	Severity  string `json:"severity"` // warning or danger
	Message   string `json:"message"`
}

type AuditCheck struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Remediation string `json:"remediation"`
	BadgeWorthy bool   `json:"badgeWorthy"` // a finding says the object is broken, not just unpolished
	References  []struct {
		Label string `json:"label"`
		URL   string `json:"url"`
	} `json:"references"`
}

func (c *Client) Audit(ctx context.Context, namespaces []string) (AuditResults, error) {
	var out AuditResults
	err := c.do(ctx, http.MethodGet, "/audit", nsQuery(namespaces), &out)
	return out, err
}

// AuditBadges are the findings small enough to keep beside a graph: those
// that say an object is broken.
func (c *Client) AuditBadges(ctx context.Context, namespaces []string) (AuditResults, error) {
	q := nsQuery(namespaces)
	q.Set("include", "badges")
	var out AuditResults
	err := c.do(ctx, http.MethodGet, "/audit", q, &out)
	return out, err
}

// UpgradeReadiness is the impact of upgrading the cluster to a Kubernetes
// minor version.
type UpgradeReadiness struct {
	CurrentVersion  string `json:"currentVersion"`
	TargetVersion   string `json:"targetVersion"`
	ReviewedThrough string `json:"reviewedThrough"`
	Verdict         string `json:"verdict"`
	Summary         struct {
		Blocked       int `json:"blocked"`
		Warnings      int `json:"warnings"`
		Reviews       int `json:"reviews"`
		Passed        int `json:"passed"`
		Unknown       int `json:"unknown"`
		NotApplicable int `json:"notApplicable"`
		Findings      int `json:"findings"`
	} `json:"summary"`
	Checks   []UpgradeCheck `json:"checks"`
	Coverage struct {
		State            string   `json:"state"`
		UnavailableKinds []string `json:"unavailableKinds"`
		ScopedNamespaces []string `json:"scopedNamespaces"`
	} `json:"coverage"`
}

type UpgradeCheck struct {
	ID           string           `json:"id"`
	Category     string           `json:"category"`
	Title        string           `json:"title"`
	Status       string           `json:"status"`
	Summary      string           `json:"summary"`
	EvidenceNote string           `json:"evidenceNote"`
	Caveat       string           `json:"caveat"`
	Findings     []UpgradeFinding `json:"findings"`
	References   []UpgradeRef     `json:"references"`
}

type UpgradeRef struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type UpgradeFinding struct {
	RuleID   string `json:"ruleID"`
	Title    string `json:"title"`
	Level    string `json:"level"`
	Resource *struct {
		Group     string `json:"group"`
		Kind      string `json:"kind"`
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
	} `json:"resource"`
	Evidence struct {
		Source string `json:"source"`
		Path   string `json:"path"`
		Detail string `json:"detail"`
	} `json:"evidence"`
	AppliesFrom string       `json:"appliesFrom"`
	Impact      string       `json:"impact"`
	Remediation string       `json:"remediation"`
	References  []UpgradeRef `json:"references"`
}

// UpgradeReadiness reads the impact of upgrading to target, "" for the next
// minor version. refresh bypasses the server's memo of the last scan.
func (c *Client) UpgradeReadiness(ctx context.Context, target string, refresh bool) (UpgradeReadiness, error) {
	q := url.Values{}
	if target != "" {
		q.Set("target", target)
	}
	if refresh {
		q.Set("refresh", "true")
	}
	var out UpgradeReadiness
	err := c.do(ctx, http.MethodGet, "/upgrade-readiness", q, &out)
	return out, err
}

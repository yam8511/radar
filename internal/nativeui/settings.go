package nativeui

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/skyhook-io/radar/pkg/resourceapi"
)

// PinnedKind is a kind pinned to the Resources sidebar's Favorites, as the
// web UI saves it.
type PinnedKind struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Group string `json:"group"`
}

// Settings is the part of GET /api/settings the window shares with the web
// UI: the theme and the pinned kinds follow the user from one to the other.
type Settings struct {
	Theme       string       `json:"theme"`
	PinnedKinds []PinnedKind `json:"pinnedKinds"`
}

func (c *Client) Settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := c.do(ctx, http.MethodGet, "/settings", nil, &s)
	return s, err
}

func (c *Client) PutSettings(ctx context.Context, patch map[string]any) error {
	return c.send(ctx, http.MethodPut, "/settings", nil, patch, nil)
}

// ResourceCounts is GET /api/resource-counts: how many objects of each kind
// the scope holds, keyed "Kind" for the core group and "group/Kind" else.
type ResourceCounts struct {
	Counts      map[string]int                  `json:"counts"`
	Unavailable []string                        `json:"unavailable"`
	Coverage    map[string]resourceapi.Coverage `json:"coverage"`
	// Forbidden are the kinds the caller may not list at all.
	Forbidden []string `json:"forbidden"`
	// Reasons say why a forbidden kind is hidden: rbac_denied (the caller's
	// RBAC) or unavailable (Radar itself cannot read it).
	Reasons map[string]string `json:"reasons"`
}

func (c *Client) ResourceCounts(ctx context.Context, namespaces []string) (ResourceCounts, error) {
	var q url.Values
	if len(namespaces) > 0 {
		q = url.Values{"namespaces": {strings.Join(namespaces, ",")}}
	}
	var out ResourceCounts
	err := c.do(ctx, http.MethodGet, "/resource-counts", q, &out)
	return out, err
}

// countKey is how /api/resource-counts names a kind.
func countKey(kind, group string) string {
	if group == "" {
		return kind
	}
	return group + "/" + kind
}

// loadSettings reads the theme and the pinned kinds the web UI saved.
func (a *App) loadSettings() {
	go func() {
		s, err := a.client.Settings(context.Background())
		if err != nil {
			log.Printf("[nativeui] Failed to read settings: %v", err)
			return
		}
		a.post(func() {
			a.shell.themePref = s.Theme
			if a.shell.themeChosen() {
				a.shell.dark = s.Theme == "dark"
			}
			a.shell.pinned = s.PinnedKinds
		})
	}()
}

// setDark switches the theme and saves it, as the web UI's toggle does.
func (a *App) setDark(dark bool) {
	a.shell.dark = dark
	pref := "light"
	if dark {
		pref = "dark"
	}
	a.shell.themePref = pref
	go func() {
		if err := a.client.PutSettings(context.Background(), map[string]any{"theme": pref}); err != nil {
			log.Printf("[nativeui] Failed to save the theme: %v", err)
		}
	}()
}

// loadCounts reads the sidebar's counts for the namespace picked.
func (a *App) loadCounts() {
	nss := a.selectedNamespaces()
	go func() {
		rc, err := a.client.ResourceCounts(context.Background(), nss)
		if err != nil && !IsUnavailable(err) {
			log.Printf("[nativeui] Failed to read resource counts: %v", err)
		}
		a.post(func() {
			if err != nil {
				return
			}
			a.shell.counts = rc.Counts
			a.shell.countsCoverage = rc.Coverage
			a.shell.countsForbidden = map[string]bool{}
			for _, k := range rc.Forbidden {
				a.shell.countsForbidden[k] = true
			}
			a.shell.countsReasons = rc.Reasons
			a.shell.countsUnavailable = map[string]bool{}
			for _, k := range rc.Unavailable {
				a.shell.countsUnavailable[k] = true
			}
		})
	}()
}

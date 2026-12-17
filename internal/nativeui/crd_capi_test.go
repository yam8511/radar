package nativeui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var infraNow = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// infraCase is what one object reads as: its status, some of its cells, the
// titles of its alerts, and texts that must or must not be in its overview.
type infraCase struct {
	name, kind, obj string // kind is "group/plural"
	status          string
	tone            Tone
	cells           map[string]string
	alerts          string
	shows, hides    []string
}

func runInfraCases(t *testing.T, cases []infraCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			obj := infraJSON(t, c.obj)
			group, plural, _ := strings.Cut(c.kind, "/")
			item := KindItem{Resource: plural, Kind: str(obj, "kind"), Group: group, CRD: true}
			if got, tone := statusFor(item, obj); got != c.status || tone != c.tone {
				t.Errorf("status = %q %v, want %q %v", got, tone, c.status, c.tone)
			}
			r := Row{cells: map[string]listCell{}}
			fillCells(item, obj, &r, infraNow)
			for col, want := range c.cells {
				if got := r.cells[col].text; got != want {
					t.Errorf("%s = %q, want %q", col, got, want)
				}
			}
			alerts, text := infraText(t, sectionsFor(item, obj, infraNow))
			if alerts != c.alerts {
				t.Errorf("alerts = %q, want %q", alerts, c.alerts)
			}
			infraContains(t, text, c.shows, c.hides)
		})
	}
}

func infraJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(s), &obj); err != nil {
		t.Fatal(err)
	}
	return obj
}

func infraText(t *testing.T, sections []Section) (alerts, text string) {
	t.Helper()
	var titles []string
	for _, s := range sections {
		if s.Alert != nil {
			titles = append(titles, s.Alert.Title)
		}
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, s := range sections {
		// Links and badges are keyed by position, which JSON has no form for.
		if s.Grid != nil {
			g := *s.Grid
			g.Links, g.Badges = nil, nil
			s.Grid = &g
		}
		if err := enc.Encode(s); err != nil {
			t.Fatal(err)
		}
	}
	return strings.Join(titles, " | "), b.String()
}

func infraContains(t *testing.T, text string, shows, hides []string) {
	t.Helper()
	for _, s := range shows {
		if !strings.Contains(text, s) {
			t.Errorf("overview lacks %q:\n%s", s, text)
		}
	}
	for _, s := range hides {
		if strings.Contains(text, s) {
			t.Errorf("overview shows %q", s)
		}
	}
}

func TestCAPI(t *testing.T) {
	runInfraCases(t, []infraCase{
		{name: "cluster phase", kind: "cluster.x-k8s.io/clusters", status: "Provisioned", tone: ToneHealthy,
			obj: `{"apiVersion":"cluster.x-k8s.io/v1beta1","kind":"Cluster","metadata":{"name":"c","namespace":"n"},"status":{"phase":"Provisioned"}}`},
		{name: "not ready without a phase", kind: "cluster.x-k8s.io/machines", status: "NodeNotFound", tone: ToneUnhealthy,
			obj: `{"apiVersion":"cluster.x-k8s.io/v1beta1","kind":"Machine","metadata":{"name":"m","namespace":"n","labels":{"cluster.x-k8s.io/cluster-name":"c","cluster.x-k8s.io/control-plane":""}},
				"status":{"conditions":[{"type":"Ready","status":"False","reason":"NodeNotFound","message":"no node"}]}}`,
			cells: map[string]string{"cluster": "c", "role": "Control Plane"}, alerts: "Machine Not Ready", shows: []string{"no node"}},
	})
}

func TestCAPIProviderID(t *testing.T) {
	for id, want := range map[string]capiInstance{
		"aws:///eu-west-1a/i-0abc":     {"AWS", "eu-west-1a", "i-0abc"},
		"gce://proj/europe-west1-b/vm": {"GCP", "europe-west1-b", "vm"},
		"azure:///subscriptions/s/resourceGroups/rg/providers/Microsoft.Compute/virtualMachines/vm": {"Azure", "rg", "vm"},
		"other": {provider: "other"},
	} {
		if got, _ := capiProviderID(id); got != want {
			t.Errorf("%s = %+v, want %+v", id, got, want)
		}
	}
}

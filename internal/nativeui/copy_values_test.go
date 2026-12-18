package nativeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCopyValueCells(t *testing.T) {
	cm := map[string]any{"data": map[string]any{"mode": "fast", "script": "line 1\nline 2"}}
	var grid *Grid
	for _, s := range coreConfigMapSections(cm, time.Now()) {
		if s.Grid != nil && len(s.Grid.Rows) > 0 && s.Grid.Columns[0] == "Key" {
			grid = s.Grid
		}
	}
	if grid == nil || len(grid.Rows) != 1 || !grid.Copy[[2]int{0, 1}] || grid.Copy[[2]int{0, 0}] {
		t.Fatalf("ConfigMap grid %+v", grid)
	}

	ct := map[string]any{"name": "app", "env": []any{
		map[string]any{"name": "MODE", "value": "fast"},
		map[string]any{"name": "TOKEN", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "creds", "key": "token"}}},
		map[string]any{"name": "EMPTY"},
	}}
	for _, s := range containerSections(ct) {
		if s.Title != "Environment" {
			continue
		}
		if !s.Grid.Copy[[2]int{0, 1}] || s.Grid.Copy[[2]int{1, 1}] || s.Grid.Copy[[2]int{2, 1}] {
			t.Errorf("only literal values copy: %v", s.Grid.Copy)
		}
		return
	}
	t.Fatal("no Environment section")
}

func TestListArrowKeysAndEMoveLikeTheWeb(t *testing.T) {
	h := newHarness(t)
	openWeb1(t, h)
	h.app.setTab(tabYAML)
	h.settle()
	h.tt.Key(0, ui.KeyE)
	h.settle()
	if h.app.detail == nil || h.app.detail.tab != tabOverview {
		t.Fatalf("e left the tab at %v", h.app.detail)
	}
	if h.app.selected != 1 {
		t.Fatalf("web-1 is row %d", h.app.selected)
	}
	h.tt.Key(0, ui.KeyUp)
	h.settle()
	if h.app.selected != 0 {
		t.Errorf("up arrow left row %d", h.app.selected)
	}
	h.app.helpOpen = true
	h.settle()
	h.wantTexts("help", "Detail of the open resource", "↓")
}

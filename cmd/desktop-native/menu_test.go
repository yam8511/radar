package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/skyhook-io/radar/internal/nativeui"
)

func findItem(items []*mygo.MenuItem, match func(*mygo.MenuItem) bool) *mygo.MenuItem {
	for _, it := range items {
		if match(it) {
			return it
		}
		if found := findItem(it.Submenu, match); found != nil {
			return found
		}
	}
	return nil
}

func byLabel(label string) func(*mygo.MenuItem) bool {
	return func(it *mygo.MenuItem) bool { return it.Label == label }
}

func TestMenuPerPlatform(t *testing.T) {
	for _, goos := range []string{"darwin", "windows", "linux"} {
		var refreshed int
		var opened []string
		var page string
		var about, settings int
		items := menuTemplate(goos, menuActions{
			settings: func() { settings++ },
			refresh:  func() { refreshed++ },
			showPage: func(id string) { page = id },
			open:     func(url string) { opened = append(opened, url) },
			about:    func() { about++ },
		})
		mac := goos == "darwin"
		quit := findItem(items, func(it *mygo.MenuItem) bool { return it.Role == mygo.RoleQuit })
		if (quit != nil) == mac {
			t.Errorf("%s: Quit in File = %v; macOS keeps it in the application menu", goos, quit != nil)
		}
		aboutItem := findItem(items, byLabel("About Radar"))
		if (aboutItem != nil) == mac {
			t.Errorf("%s: About in Help = %v; macOS keeps it in the application menu", goos, aboutItem != nil)
		}
		if aboutItem != nil {
			aboutItem.Click(aboutItem, nil)
			if about != 1 {
				t.Errorf("%s: About did not open", goos)
			}
		}
		refresh := findItem(items, byLabel("Refresh"))
		if refresh == nil {
			t.Fatalf("%s: no Refresh", goos)
		}
		if !mac && strings.Contains(refresh.Accelerator, "Ctrl+R") && !strings.Contains(refresh.Accelerator, "Shift") {
			t.Errorf("%s: Refresh takes Ctrl+R, the terminal's reverse search", goos)
		}
		refresh.Click(refresh, nil)
		if refreshed != 1 {
			t.Errorf("%s: Refresh did not refresh", goos)
		}
		set := findItem(items, byLabel("Settings..."))
		if set == nil {
			t.Fatalf("%s: no Settings...", goos)
		}
		if want := map[bool]string{true: "Cmd+,", false: "Ctrl+,"}[mac]; set.Accelerator != want {
			t.Errorf("%s: Settings... takes %q, want %q", goos, set.Accelerator, want)
		}
		set.Click(set, nil)
		if settings != 1 {
			t.Errorf("%s: Settings... did not open the settings", goos)
		}
		topo := findItem(items, byLabel("Topology"))
		topo.Click(topo, nil)
		if page != nativeui.PageTopology {
			t.Errorf("%s: Topology opened %q", goos, page)
		}
		docs := findItem(items, byLabel("Documentation"))
		docs.Click(docs, nil)
		if len(opened) != 1 || opened[0] != "https://radarhq.io/docs" {
			t.Errorf("%s: Documentation opened %v", goos, opened)
		}
	}
}

func TestCheckForUpdatesInTheMenu(t *testing.T) {
	updates := &mygo.MenuItem{Label: "Check for Updates…"}
	for _, goos := range []string{"darwin", "windows", "linux"} {
		items := menuTemplate(goos, menuActions{updates: updates})
		var under string
		for _, top := range items {
			if findItem(top.Submenu, func(it *mygo.MenuItem) bool { return it == updates }) != nil {
				under = top.Label
			}
		}
		want := "Help"
		if goos == "darwin" {
			want = "Radar"
			if findItem(items, func(it *mygo.MenuItem) bool { return it.Role == mygo.RoleQuit }) == nil {
				t.Errorf("darwin: the application menu lost Quit")
			}
		}
		if under != want {
			t.Errorf("%s: Check for Updates… under %q, want %q", goos, under, want)
		}
	}
	if findItem(menuTemplate("darwin", menuActions{}), func(it *mygo.MenuItem) bool { return it.Role == mygo.RoleAppMenu }) == nil {
		t.Error("darwin without the updater: the application menu is not the system's")
	}
}

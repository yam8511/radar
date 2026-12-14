package main

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/skyhook-io/radar/internal/nativeui"
)

const aboutTagline = "The open-source Kubernetes UI, by Skyhook"

// menuActions is what the menu asks of the window. Each runs on the main
// thread; window state changes go through the window's update queue.
type menuActions struct {
	refresh  func()
	showPage func(id string)
	open     func(url string)
	about    func()
	// updates is the updater's "Check for Updates…" item, nil where the
	// updater is not used.
	updates *mygo.MenuItem
}

// refreshAccelerator keeps Ctrl+R off macOS: a menu accelerator fires before
// the focused element sees the key, and Ctrl+R is the shell's reverse search
// in the pod and local terminals. macOS terminals use Ctrl, not Cmd.
func refreshAccelerator(goos string) string {
	if goos == "darwin" {
		return "Cmd+R"
	}
	return "Ctrl+Shift+R"
}

// menuTemplate builds the menu bar. macOS keeps About and Quit in the
// application menu (RoleAppMenu, left out elsewhere), so File carries Quit
// and Help carries About only off macOS.
func menuTemplate(goos string, act menuActions) []*mygo.MenuItem {
	mac := goos == "darwin"
	file := []*mygo.MenuItem{
		{Label: "Refresh", Accelerator: refreshAccelerator(goos), Click: func(*mygo.MenuItem, *mygo.Window) { act.refresh() }},
		mygo.Separator(),
		{Role: mygo.RoleClose},
	}
	if !mac {
		file = append(file, mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleQuit})
	}
	page := func(label, id string) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) { act.showPage(id) }}
	}
	help := []*mygo.MenuItem{
		{Label: "Documentation", Click: func(*mygo.MenuItem, *mygo.Window) { act.open("https://radarhq.io/docs") }},
		{Label: "GitHub Repository", Click: func(*mygo.MenuItem, *mygo.Window) { act.open("https://github.com/skyhook-io/radar") }},
	}
	if !mac {
		help = append(help, mygo.Separator())
		if act.updates != nil {
			help = append(help, act.updates)
		}
		help = append(help, &mygo.MenuItem{Label: "About Radar", Click: func(*mygo.MenuItem, *mygo.Window) { act.about() }})
	}
	appMenu := &mygo.MenuItem{Role: mygo.RoleAppMenu}
	if mac && act.updates != nil {
		// RoleAppMenu has no place for another item, so this is its macOS
		// layout with Check for Updates… after About, where Mac apps keep it.
		appMenu = &mygo.MenuItem{Label: "Radar", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			act.updates,
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}}
	}
	return []*mygo.MenuItem{
		appMenu,
		{Label: "File", Submenu: file},
		{Role: mygo.RoleEditMenu},
		{Label: "View", Submenu: []*mygo.MenuItem{
			page("Home", nativeui.PageHome),
			page("Topology", nativeui.PageTopology),
			page("Timeline", nativeui.PageTimeline),
			mygo.Separator(),
			{Role: mygo.RoleToggleFullScreen},
		}},
		{Role: mygo.RoleWindowMenu},
		{Label: "Help", Submenu: help},
	}
}

func platformLabel(goos, goarch string) string {
	name := map[string]string{"windows": "Windows", "darwin": "macOS", "linux": "Linux"}[goos]
	if name == "" {
		name = goos
	}
	return name + " · " + goarch
}

func aboutOptions(version string) mygo.AboutPanelOptions {
	return mygo.AboutPanelOptions{
		ApplicationName:    "Radar",
		ApplicationVersion: strings.TrimPrefix(version, "v"),
		Credits:            aboutTagline + "\n" + platformLabel(runtime.GOOS, runtime.GOARCH) + "\nradarhq.io",
	}
}

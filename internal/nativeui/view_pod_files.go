package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

func (a *App) filesView(c *ui.Context) {
	f := a.files
	if f == nil {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("files-dialog"), p, "Pod Files", 896, func(_ ui.Element, close func()) {
		a.filesHead(c, p, f, close)
		a.filesPath(c, p, f)
		if f.open != nil {
			a.filePreviewView(c, p, f)
		} else {
			a.filesNotices(c, p, f)
			a.filesList(c, p, f)
		}
		dialogFoot(c, p, func() {
			if f.root != nil && !f.loading && f.open == nil {
				small(c, plural(len(f.root.Children), "item", "items")+" · Container: "+f.container, p.Text3)
			}
			ui.Box(c).Grow(1)
			if inlineLink(c.Key("image-files"), p, "Browse static image from registry →") {
				a.filesToImage(f)
			}
		})
	})
	if !open && a.files == f {
		f.seq++
		a.files = nil
	}
}

func (a *App) filesHead(c *ui.Context, p *palette, f *filesDialog, close func()) {
	ui.Row(c).Padding(14, 20).Gap(10).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		title, sub := "Pod Files", f.namespace+"/"+f.name
		if f.open != nil {
			title, sub = f.open.Name, sub+" · "+f.container
			if f.open.Size > 0 {
				sub += " · " + formatBytes(float64(f.open.Size))
			}
			if a.iconButton(c.Key("back"), lucide.ArrowLeft(), "Back to files", p.Text2) {
				f.seq++
				f.open = nil
				if f.root == nil {
					a.listFiles(f, f.dir)
				}
			}
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(p.Text).SingleLine().TruncateMiddle()
			ui.Text(c, sub).FontSize(12).TextColor(p.Text2).SingleLine().TruncateMiddle()
		})
		if f.open != nil {
			if a.iconButton(c.Key("download"), lucide.Download(), cond(f.saving != "", "Downloading…", "Download file"), p.Text2) {
				a.savePodFile(f, f.open.Path)
			}
		} else {
			a.filesTools(c, f)
		}
		if dialogClose(c) {
			close()
		}
	})
}

func (a *App) filesTools(c *ui.Context, f *filesDialog) {
	busy := f.upload != nil && f.upload.busy
	if a.PickFile != nil && f.root != nil {
		blocked := uploadBlocked(f.pod, f.container, f.dir) != ""
		if a.settingsButton(c.Key("upload"), cond(busy, "Uploading…", "Upload file"), setSecondary, busy || blocked || f.loading || f.picking) {
			a.pickUpload(f)
		}
	}
	if len(f.containers) < 2 {
		return
	}
	opts := make([]field.SelectOption, len(f.containers))
	for i, n := range f.containers {
		opts[i] = field.SelectOption{Value: n, Label: n}
	}
	chosen := f.container
	if field.Select(c.Key("container"), &chosen, field.SelectProps{Options: opts, Size: theme.Small}).Disabled(busy).Changed() && chosen != f.container {
		a.setFilesContainer(f, chosen)
	}
}

func (a *App) filesPath(c *ui.Context, p *palette, f *filesDialog) {
	ui.Row(c).Padding(10, 20).Gap(12).AlignItems(ui.Center).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		at := f.dir
		if f.open != nil {
			at = f.open.Path
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			var parts []string
			if at != "/" {
				parts = strings.Split(strings.Trim(at, "/"), "/")
			}
			step := func(key, label, to string, last bool) {
				if last {
					ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(p.Text).SingleLine()
				} else if inlineLink(c.Key(key), p, label) {
					a.listFiles(f, to)
				}
			}
			step("root", "/", "/", len(parts) == 0)
			for i, part := range parts {
				ui.Icon(c, lucide.ChevronRight()).FontSize(12).TextColor(p.Text3)
				step(fmt.Sprint("part", i), part, "/"+strings.Join(parts[:i+1], "/"), i == len(parts)-1)
			}
		})
		if f.open == nil && f.root != nil {
			ui.Box(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
				field.Input(c.Key("filter"), &f.filter, field.InputProps{Placeholder: "Filter files...", Size: theme.Small}).Label("Filter files").FillWidth()
			})
		}
	})
}

func (a *App) filesNotices(c *ui.Context, p *palette, f *filesDialog) {
	if f.root == nil {
		return
	}
	ui.Column(c.Key("notices")).Shrink(0).Padding(12, 20, 0, 20).Gap(8).Children(func() {
		if why := uploadBlocked(f.pod, f.container, f.dir); why != "" {
			setHint(c, p, "Uploads are off here. "+why)
		} else if a.PickFile != nil {
			setHint(c, p, filePersistenceNote)
		}
		if f.failed != "" {
			feedback.Alert(c, "Not uploaded", feedback.AlertProps{Type: feedback.Error, Description: f.failed, Selectable: true})
		}
		if f.said != "" {
			feedback.Alert(c, f.said, feedback.AlertProps{Type: feedback.Success})
		}
		up := f.upload
		if up == nil {
			return
		}
		if up.busy {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				small(c, "Uploading "+up.name+" to "+up.dir+"…", p.Text2)
			})
			return
		}
		if !up.replace {
			return
		}
		feedback.Alert(c, "Replace "+up.name+"?", feedback.AlertProps{Type: feedback.Warning,
			Description: up.name + " already exists in " + up.dir + ". Uploading replaces it in the running container."})
		ui.Row(c).Gap(8).Children(func() {
			if a.settingsButton(c.Key("do-replace"), "Replace file", setDanger, false) {
				a.sendUpload(f, true)
			}
			if a.settingsButton(c.Key("keep"), "Cancel", setSecondary, false) {
				f.upload = nil
			}
		})
	})
}

func (a *App) filesList(c *ui.Context, p *palette, f *filesDialog) {
	area := ui.Scroll(c.Key("files-list")).Height(440).Shrink(1).MinHeight(120)
	if f.root != nil && a.PickFile != nil && uploadBlocked(f.pod, f.container, f.dir) == "" {
		if dropped := area.DroppedFiles(); len(dropped) == 1 {
			a.startUpload(f, dropped[0])
		} else if len(dropped) > 1 {
			f.failed = "Drop one file at a time."
		}
		if area.FileDragOver() {
			area.Background(p.AccentMuted)
		}
	}
	area.Children(func() {
		ui.Column(c).Padding(12, 20).Gap(1).Children(func() {
			switch {
			case f.err != nil:
				feedback.Alert(c, "Failed to list files", feedback.AlertProps{Type: feedback.Error, Description: f.err.Error(), Selectable: true})
				ui.Row(c).PaddingTop(8).Children(func() {
					if a.settingsButton(c.Key("again"), "Retry", setSecondary, f.loading) {
						a.listFiles(f, f.dir)
					}
				})
				return
			case f.root == nil:
				ui.Row(c).Padding(60, 0).Gap(8).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
					spinner(c, lucide.LoaderCircle(), 16, p.Text3, false)
					small(c, "Loading files…", p.Text2)
				})
				return
			}
			shown := 0
			want := strings.ToLower(strings.TrimSpace(f.filter))
			for _, e := range f.root.Children {
				if want == "" || strings.Contains(strings.ToLower(e.Name), want) {
					shown++
					a.fileRow(c.Key("file:"+e.Path), p, f, e)
				}
			}
			if shown == 0 {
				small(c, cond(want != "", "No files match your filter", "Empty directory"), p.Text3)
			}
		})
	})
}

func (a *App) fileRow(c *ui.Context, p *palette, f *filesDialog, e podFile) {
	row := ui.Row(c).Gap(4).AlignItems(ui.Center).Radius(4)
	if row.Hovered() {
		row.Background(p.Hover)
	}
	row.Children(func() {
		b := ui.ButtonBase(c.Key("open")).Label(e.Name).Row().Gap(10).Padding(5, 8).AlignItems(ui.Center).Justify(ui.Start).
			Grow(1).Basis(0).MinWidth(0).Cursor(ui.CursorPointer)
		if b.Clicked() {
			if e.Type == "dir" {
				a.listFiles(f, e.Path)
			} else {
				a.previewFile(f, e)
			}
		}
		b.Children(func() {
			icon, ink := lucide.File(), p.Text3
			switch e.Type {
			case "dir":
				icon, ink = lucide.Folder(), p.AccentText
			case "symlink":
				icon = lucide.Link()
			}
			ui.Icon(c, icon).FontSize(14).TextColor(ink).Shrink(0)
			name := e.Name
			if e.LinkTarget != "" {
				name += " → " + e.LinkTarget
			}
			ui.Text(c, name).FontSize(13).TextColor(p.Text).SingleLine().TruncateMiddle().Grow(1).Basis(0).MinWidth(0)
			if e.Permissions != "" {
				mono(c, e.Permissions, p.Text3)
			}
			if e.Type == "file" {
				small(c, formatBytes(float64(e.Size)), p.Text3)
			}
		})
		if e.Type != "dir" && a.iconButton(c.Key("download"), lucide.Download(), "Download "+e.Name, cond(f.saving == e.Path, p.Accent, p.Text3)) {
			a.savePodFile(f, e.Path)
		}
	})
}

func (a *App) filePreviewView(c *ui.Context, p *palette, f *filesDialog) {
	ui.Column(c.Key("preview")).Height(500).Shrink(1).MinHeight(120).Children(func() {
		if f.previewErr != nil {
			a.previewFailure(c, p, f, previewProblemOf(f.previewErr))
			return
		}
		if f.preview == nil {
			ui.Row(c).Fill().Gap(8).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				spinner(c, lucide.LoaderCircle(), 16, p.Text3, false)
				small(c, "Loading file…", p.Text2)
			})
			return
		}
		pv := f.preview
		ui.Row(c).Shrink(0).Padding(8, 20).Gap(10).AlignItems(ui.Center).Children(func() {
			small(c, formatBytes(float64(pv.Size)), p.Text3)
			if pv.Truncated {
				statusTag(c, "Truncated", ToneDegraded)
			}
			ui.Box(c).Grow(1)
			if pv.Content != "" {
				setCopy(c.Key("copy"), pv.Content, "Copy contents")
			}
		})
		if pv.Content == "" {
			a.centeredNote(c, p, lucide.File(), "This file is empty", "")
			return
		}
		ui.Scroll(c.Key("text")).Grow(1).Basis(0).MinHeight(0).Background(p.Base).Children(func() {
			ui.Text(c, pv.Content).Font(fontMono).FontSize(12).TextColor(p.Text2).Padding(12, 20).Wrap().Selectable()
		})
	})
}

func (a *App) previewFailure(c *ui.Context, p *palette, f *filesDialog, pr previewProblem) {
	ui.Column(c).Padding(20).Gap(12).Children(func() {
		feedback.Alert(c, pr.title, feedback.AlertProps{Type: cond(pr.retry && pr.download, feedback.Error, feedback.Warning), Description: pr.text, Selectable: true})
		ui.Row(c).Gap(8).Children(func() {
			if pr.download && a.settingsButton(c.Key("get"), cond(f.saving != "", "Downloading…", "Download"), setBrand, f.saving != "") {
				a.savePodFile(f, f.open.Path)
			}
			if pr.retry && a.settingsButton(c.Key("again"), "Retry", setSecondary, false) {
				a.previewFile(f, *f.open)
			}
		})
	})
}

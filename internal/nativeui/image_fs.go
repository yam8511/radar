package nativeui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// The filesystem of a container image as its registry serves it, read from
// /api/images: the web UI's Image Filesystem dialog.

type imageNode struct {
	Name        string       `json:"name"`
	Path        string       `json:"path"`
	Type        string       `json:"type"` // file, dir, symlink
	Size        int64        `json:"size"`
	Permissions string       `json:"permissions"`
	LinkTarget  string       `json:"linkTarget"`
	Children    []*imageNode `json:"children"`
}

type imageLayer struct {
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type imageFilesystem struct {
	Image      string       `json:"image"`
	Digest     string       `json:"digest"`
	Platform   string       `json:"platform"`
	Root       *imageNode   `json:"root"`
	TotalFiles int          `json:"totalFiles"`
	TotalSize  int64        `json:"totalSize"`
	Layers     []imageLayer `json:"layers"`
}

type imageMetadata struct {
	Image      string           `json:"image"`
	Digest     string           `json:"digest"`
	Platform   string           `json:"platform"`
	TotalSize  int64            `json:"totalSize"`
	LayerCount int              `json:"layerCount"`
	Cached     bool             `json:"cached"`
	Filesystem *imageFilesystem `json:"filesystem"`
	AuthMethod string           `json:"authMethod"`
}

func imageQuery(image, ns, pod string, secrets []string) url.Values {
	q := url.Values{"image": {image}}
	if ns != "" {
		q.Set("namespace", ns)
	}
	if pod != "" {
		q.Set("pod", pod)
	}
	if len(secrets) > 0 {
		q.Set("pullSecrets", strings.Join(secrets, ","))
	}
	return q
}

func (c *Client) ImageMetadata(ctx context.Context, image, ns, pod string, secrets []string) (imageMetadata, error) {
	var out imageMetadata
	err := c.do(ctx, http.MethodGet, "/images/metadata", imageQuery(image, ns, pod, secrets), &out)
	return out, err
}

// ImageFilesystem downloads the image's layers when they are not cached, so
// it gets the time a file transfer gets.
func (c *Client) ImageFilesystem(ctx context.Context, image, ns, pod string, secrets []string) (imageFilesystem, error) {
	var out imageFilesystem
	err := c.sendTimeout(ctx, fileTransferTimeout, http.MethodGet, "/images/inspect", imageQuery(image, ns, pod, secrets), nil, &out)
	return out, err
}

func (c *Client) ImageFile(ctx context.Context, image, file, ns, pod string, secrets []string) ([]byte, error) {
	q := imageQuery(image, ns, pod, secrets)
	q.Set("path", file)
	var out rawOut
	err := c.sendTimeout(ctx, fileTransferTimeout, http.MethodGet, "/images/file", q, nil, &out)
	return out.data, err
}

// imageProblem is what a failed read of an image says, by the fields the
// server adds to its error.
type imageProblem struct {
	kind         string // auth, secretsUncollected, nodeOnly, unreachable, other
	message      string
	registry     string
	registryType string
}

func imageProblemOf(err error) imageProblem {
	pr := imageProblem{kind: "other", message: err.Error()}
	var ae *APIError
	if !errors.As(err, &ae) {
		return pr
	}
	var body map[string]any
	if len(ae.Body) > 0 {
		_ = json.Unmarshal(ae.Body, &body)
	}
	field := func(k string) string { s, _ := body[k].(string); return s }
	reason := field("reason")
	switch {
	case ae.Status == http.StatusUnauthorized && reason == "radar_kind_not_collected":
		pr.kind = "secretsUncollected"
	case ae.Status == http.StatusUnauthorized:
		pr.kind, pr.registryType = "auth", field("registryType")
	case reason == "node_only":
		pr.kind, pr.registry = "nodeOnly", field("registry")
	case reason == "registry_unreachable":
		pr.kind, pr.registry = "unreachable", field("registry")
	}
	return pr
}

// imageBytes is the web UI's formatBytes: powers of 1024 named KB, MB.
func imageBytes(n int64) string {
	if n == 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := min(int(math.Floor(math.Log(math.Abs(float64(n)))/math.Log(1024))), len(units)-1)
	i = max(i, 0)
	return trimFloat(float64(n)/math.Pow(1024, float64(i))) + " " + units[i]
}

func imageAuthLabel(method string) string {
	switch method {
	case "google":
		return "Google Cloud"
	case "aws":
		return "AWS ECR"
	case "azure":
		return "Azure ACR"
	case "github":
		return "GitHub"
	case "docker":
		return "Docker Hub"
	case "quay":
		return "Quay.io"
	case "gitlab":
		return "GitLab"
	}
	return "Authenticated"
}

func imageRegistry(image string) string {
	first, _, found := strings.Cut(image, "/")
	if !found || !strings.Contains(first, ".") {
		return "docker.io"
	}
	return first
}

var (
	ecrRegion = regexp.MustCompile(`\.dkr\.ecr\.([^.]+)\.amazonaws\.com`)
	acrName   = regexp.MustCompile(`^([^.]+)\.azurecr\.io`)
)

func imageAuthCommand(method, image string) string {
	registry := imageRegistry(image)
	switch method {
	case "google":
		return "gcloud auth configure-docker " + registry + " --quiet"
	case "aws":
		region := "<region>"
		if m := ecrRegion.FindStringSubmatch(registry); m != nil {
			region = m[1]
		}
		return "aws ecr get-login-password --region " + region + " | docker login --username AWS --password-stdin " + registry
	case "azure":
		name := "<acr-name>"
		if m := acrName.FindStringSubmatch(registry); m != nil {
			name = m[1]
		}
		return "az acr login --name " + name
	case "github":
		return "echo $GITHUB_TOKEN | docker login ghcr.io -u <username> --password-stdin"
	case "docker":
		return "docker login"
	case "quay":
		return "docker login quay.io"
	case "gitlab":
		return "docker login registry.gitlab.com -u <username> -p <access-token>"
	}
	return "docker login " + registry
}

// imageFilter keeps the nodes whose name holds q, and the folders on the way
// to them; a folder whose own name matches keeps everything in it.
func imageFilter(n *imageNode, q string) *imageNode {
	if n == nil {
		return nil
	}
	if strings.Contains(strings.ToLower(n.Name), q) {
		return n
	}
	if n.Type != "dir" {
		return nil
	}
	var kept []*imageNode
	for _, ch := range n.Children {
		if m := imageFilter(ch, q); m != nil {
			kept = append(kept, m)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	cp := *n
	cp.Children = kept
	return &cp
}

type imageRow struct {
	node  *imageNode
	depth int
}

// imageRows lists the rows the tree shows. A folder starts open in the top
// two levels, and closed while searching, as the web UI's tree does.
func imageRows(root *imageNode, searching bool, toggled map[string]bool) []imageRow {
	var out []imageRow
	var walk func(n *imageNode, depth int)
	walk = func(n *imageNode, depth int) {
		if n == nil {
			return
		}
		out = append(out, imageRow{n, depth})
		if n.Type != "dir" {
			return
		}
		open, ok := toggled[n.Path]
		if !ok {
			open = !searching && depth < 2
		}
		if open {
			for _, ch := range n.Children {
				walk(ch, depth+1)
			}
		}
	}
	if root != nil {
		for _, ch := range root.Children {
			walk(ch, 0)
		}
	}
	return out
}

type imageFSDialog struct {
	pod             map[string]any
	namespace, name string
	image           string
	secrets         []string

	meta     *imageMetadata
	metaErr  error
	checking bool
	fs       *imageFilesystem
	fsErr    error
	fetching bool
	seq      int

	query   string
	toggled map[string]bool
	saving  string
	list    ui.ListState

	// The rows drawn last, kept while the tree, the search and the toggles
	// stay the same: a large image has tens of thousands of files.
	rows      []imageRow
	rowsFor   *imageNode
	rowsQuery string
	rowsVer   int
	ver       int
}

func imagePullSecrets(pod map[string]any) []string {
	var out []string
	for _, s := range list(pod, "spec", "imagePullSecrets") {
		if n, _ := s["name"].(string); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func (a *App) openImageFS(pod map[string]any, image string) {
	if image == "" {
		return
	}
	f := &imageFSDialog{pod: pod, namespace: str(pod, "metadata", "namespace"), name: str(pod, "metadata", "name"),
		image: image, secrets: imagePullSecrets(pod), toggled: map[string]bool{}}
	a.imageFS = f
	a.checkImage(f)
}

func (a *App) checkImage(f *imageFSDialog) {
	f.seq++
	seq := f.seq
	f.checking, f.metaErr = true, nil
	go func() {
		m, err := a.client.ImageMetadata(context.Background(), f.image, f.namespace, f.name, f.secrets)
		a.post(func() {
			if f.seq != seq {
				return
			}
			f.checking, f.metaErr = false, err
			if err == nil {
				f.meta = &m
			}
		})
	}()
}

// inspectedImage is the reference the later reads name: the server may pin a
// tag to the digest the Pod pulled, so the listing and the files cannot drift
// to whatever the tag points at by then.
func (f *imageFSDialog) inspectedImage() string {
	if f.meta != nil && f.meta.Image != "" {
		return f.meta.Image
	}
	return f.image
}

func (f *imageFSDialog) shown() *imageFilesystem {
	if f.meta != nil && f.meta.Cached {
		return f.meta.Filesystem
	}
	return f.fs
}

func (a *App) inspectImage(f *imageFSDialog) {
	f.seq++
	seq := f.seq
	f.fetching, f.fsErr = true, nil
	image := f.inspectedImage()
	go func() {
		fs, err := a.client.ImageFilesystem(context.Background(), image, f.namespace, f.name, f.secrets)
		a.post(func() {
			if f.seq != seq {
				return
			}
			f.fetching, f.fsErr = false, err
			if err == nil {
				f.fs = &fs
			}
		})
	}()
}

func (a *App) saveImageFile(f *imageFSDialog, n *imageNode) {
	if f.saving != "" || a.SaveText == nil {
		return
	}
	image := f.inspectedImage()
	if fs := f.shown(); fs != nil && fs.Image != "" {
		image = fs.Image
	}
	f.saving = n.Path
	save := a.SaveText
	go func() {
		data, err := a.client.ImageFile(context.Background(), image, n.Path, f.namespace, f.name, f.secrets)
		saved := ""
		if err == nil {
			saved, err = save(n.Name, string(data))
		}
		a.post(func() {
			f.saving = ""
			switch {
			case err != nil:
				log.Printf("[nativeui] Failed to download %s from %s: %v", n.Path, image, err)
				a.toast = "Could not download " + n.Name + ": " + err.Error()
			case saved != "":
				a.notice = "Saved " + saved
			}
		})
	}()
}

// imageRunningContainer is the running container that runs the image, for
// the switch to its live files.
func imageRunningContainer(pod map[string]any, image string) string {
	running := runningContainers(pod)
	for _, key := range []string{"containers", "initContainers"} {
		for _, ct := range list(pod, "spec", key) {
			if str(ct, "image") == image && slices.Contains(running, str(ct, "name")) {
				return str(ct, "name")
			}
		}
	}
	return ""
}

func (a *App) imageLiveFiles(f *imageFSDialog) (func(), bool) {
	if !a.execAllowed(f.namespace) || len(runningContainers(f.pod)) == 0 {
		return nil, false
	}
	return func() {
		pod, want := f.pod, imageRunningContainer(f.pod, f.image)
		a.imageFS = nil
		a.openFiles(pod)
		if a.files != nil && want != "" && a.files.container != want {
			a.setFilesContainer(a.files, want)
		}
	}, true
}

func (a *App) imageFSView(c *ui.Context) {
	f := a.imageFS
	if f == nil {
		return
	}
	p := a.pal()
	open := overlayDialog(c.Key("image-fs"), p, "Image Filesystem", 896, func(_ ui.Element, close func()) {
		a.imageFSHead(c, p, f)
		fs := f.shown()
		if fs != nil && fs.Root != nil {
			ui.Row(c).Padding(10, 20).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				field.Input(c.Key("search"), &f.query, field.InputProps{Placeholder: "Search files...", Size: theme.Small}).Label("Search files").FillWidth()
			})
		}
		ui.Column(c.Key("body")).Height(480).Shrink(1).MinHeight(160).Children(func() {
			a.imageFSBody(c, p, f, close)
		})
		a.imageFSFoot(c, p, f, close)
	})
	if !open && a.imageFS == f {
		f.seq++
		a.imageFS = nil
	}
}

func (a *App) imageFSHead(c *ui.Context, p *palette, f *imageFSDialog) {
	ui.Row(c).Padding(14, 20).Gap(10).AlignItems(ui.Start).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, "Image Filesystem").FontSize(16).FontWeight(600).TextColor(p.Text)
			ui.Text(c, f.image).FontSize(13).TextColor(p.Text2).SingleLine().TruncateMiddle().Selectable()
			if pinned := f.inspectedImage(); pinned != f.image {
				_, digest, _ := strings.Cut(pinned, "@")
				ui.Row(c).Gap(4).MinWidth(0).Children(func() {
					small(c, "Pulled digest:", p.Text3)
					mono(c, digest, p.Text3).SingleLine().TruncateMiddle().MinWidth(0)
				})
			}
			platform := ""
			if fs := f.shown(); fs != nil {
				platform = fs.Platform
			}
			if platform == "" && f.meta != nil {
				platform = f.meta.Platform
			}
			if platform != "" {
				small(c, "Platform: "+platform, p.Text3)
			}
		})
		if dialogClose(c) {
			f.seq++
			a.imageFS = nil
		}
	})
}

func (a *App) imageFSBody(c *ui.Context, p *palette, f *imageFSDialog, close func()) {
	_, live := a.imageLiveFiles(f)
	err := f.metaErr
	if err == nil {
		err = f.fsErr
	}
	switch {
	case f.checking || f.fetching:
		ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
			spinner(c, lucide.LoaderCircle(), 28, p.Text3, false)
			small(c, cond(f.checking, "Checking image…", "Downloading image layers…"), p.Text2)
			if f.fetching && f.meta != nil {
				small(c, "This may take a moment for large images", p.Text3)
			}
		})
	case err != nil:
		a.imageFSProblem(c, p, f, imageProblemOf(err), live)
	case f.meta != nil && !f.meta.Cached && f.fs == nil:
		a.imageFSConfirm(c, p, f, close)
	default:
		if fs := f.shown(); fs != nil && fs.Root != nil {
			a.imageFSTree(c, p, f, fs.Root)
		}
	}
}

// imageNotice is one of the dialog's centered explanations.
func imageNotice(c *ui.Context, p *palette, icon *ui.SVG, ink ui.Color, title string, fn func()) {
	ui.Scroll(c.Key("notice")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Padding(28, 24).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(48).TextColor(ink)
			ui.Text(c, title).FontSize(16).FontWeight(500).TextColor(p.Text).TextAlign(ui.Center)
			fn()
		})
	})
}

func imageLine(c *ui.Context, p *palette, text string, ink ui.Color) {
	ui.Text(c, text).FontSize(12).TextColor(ink).Wrap().MaxWidth(460).TextAlign(ui.Center).Selectable()
}

func (a *App) imageCommand(c *ui.Context, p *palette, title, intro, cmd string) {
	ui.Column(c.Key("command")).Width(520).MaxWidth(520).Gap(8).Padding(14).Radius(8).Background(p.Well).Border(1, p.Warning).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Terminal()).FontSize(14).TextColor(p.Warning)
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Warning)
		})
		if intro != "" {
			small(c, intro, p.Text2)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(10).Radius(6).Background(p.Elevated).Children(func() {
			ui.Text(c, cmd).Font(fontMono).FontSize(12).TextColor(p.Text).Wrap().Selectable().Grow(1).Basis(0).MinWidth(0)
			setCopy(c.Key("copy"), cmd, "Copy to clipboard")
		})
	})
}

func (a *App) imageFSProblem(c *ui.Context, p *palette, f *imageFSDialog, pr imageProblem, live bool) {
	liveLine := func() {
		if live {
			imageLine(c, p, "To see the files now, use Browse live files from running pod below.", p.Text3)
		}
	}
	switch pr.kind {
	case "auth":
		imageNotice(c, p, lucide.Shield(), p.Warning, "Authentication Required", func() {
			imageLine(c, p, "This image is hosted on a private registry that requires authentication.", p.Text2)
			reg := "Registry: " + imageRegistry(f.image)
			if pr.registryType != "" && pr.registryType != "generic" {
				reg += " (" + imageAuthLabel(pr.registryType) + ")"
			}
			imageLine(c, p, reg, p.Text3)
			a.imageCommand(c, p, "Run this command to authenticate", "", imageAuthCommand(cmp.Or(pr.registryType, "generic"), f.image))
			imageLine(c, p, "Radar uses your local Docker credentials (~/.docker/config.json). Run the command above in your terminal, then click Retry.", p.Text3)
			if a.settingsButton(c.Key("retry"), "Retry", setBrand, false) {
				a.checkImage(f)
			}
		})
	case "secretsUncollected":
		imageNotice(c, p, lucide.Shield(), p.Warning, "Secrets aren't collected on this cluster", func() {
			imageLine(c, p, pr.message, p.Text2)
			liveLine()
		})
	case "nodeOnly":
		imageNotice(c, p, lucide.HardDrive(), p.Warning, "This image was added to the node, not pulled", func() {
			imageLine(c, p, "The node didn't pull this image from a registry. It was added to the node directly, for example with kind load or ctr images import. Radar can only open images it downloads from a registry, and it couldn't get this one from "+pr.registry+".", p.Text2)
			imageLine(c, p, "To browse it here, push the image to a registry Radar can reach and run the Pod from there.", p.Text3)
			liveLine()
		})
	case "unreachable":
		imageNotice(c, p, lucide.WifiOff(), p.Warning, "Radar can't reach this image's registry", func() {
			imageLine(c, p, "The connection failed while fetching this image from "+pr.registry+". If your nodes pull images through a mirror or an internal copy of this registry, Radar doesn't use it, so it can't open this image.", p.Text2)
			imageLine(c, p, "If "+pr.registry+" should be reachable from where Radar runs, check the connection and retry.", p.Text3)
			liveLine()
			if a.settingsButton(c.Key("retry"), "Retry", setBrand, false) {
				a.checkImage(f)
			}
		})
	default:
		ui.Column(c).Padding(16, 20).Children(func() {
			feedback.Alert(c, "Failed to inspect image", feedback.AlertProps{Type: feedback.Error, Description: pr.message, Selectable: true})
		})
	}
}

func (a *App) imageFSConfirm(c *ui.Context, p *palette, f *imageFSDialog, close func()) {
	m := f.meta
	public := m.AuthMethod == "anonymous"
	imageNotice(c, p, lucide.HardDrive(), p.AccentText, "Download Image Layers?", func() {
		imageLine(c, p, "This image is not cached locally. To view the filesystem, the image layers need to be downloaded.", p.Text2)
		ui.Column(c.Key("facts")).Width(360).Gap(8).Padding(14).Radius(8).Background(p.Well).Border(1, p.Border).Children(func() {
			fact := func(label string, value func()) {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(13).TextColor(p.Text3).Grow(1)
					value()
				})
			}
			fact("Download Size:", func() { ui.Text(c, imageBytes(m.TotalSize)).FontSize(13).FontWeight(500).TextColor(p.Text) })
			fact("Layers:", func() { ui.Text(c, fmt.Sprint(m.LayerCount)).FontSize(13).TextColor(p.Text) })
			fact("Platform:", func() { ui.Text(c, m.Platform).FontSize(13).TextColor(p.Text) })
			fact("Access:", func() {
				icon, ink, label := lucide.Shield(), p.Warning, imageAuthLabel(m.AuthMethod)
				if public {
					icon, ink, label = lucide.ShieldCheck(), p.Success, "Public"
				}
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icon).FontSize(13).TextColor(ink)
					ui.Text(c, label).FontSize(13).TextColor(ink)
				})
			})
		})
		if !public {
			a.imageCommand(c, p, "Authentication Command", "Run this command to configure authentication for this registry:", imageAuthCommand(m.AuthMethod, m.Image))
		}
		ui.Row(c).Gap(10).PaddingTop(6).Children(func() {
			if a.settingsButton(c.Key("cancel"), "Cancel", setSecondary, false) {
				close()
			}
			if a.settingsButton(c.Key("download"), "Download & View", setBrand, false) {
				a.inspectImage(f)
			}
		})
	})
}

func (a *App) imageFSTree(c *ui.Context, p *palette, f *imageFSDialog, root *imageNode) {
	if f.rowsFor != root || f.rowsQuery != f.query || f.rowsVer != f.ver {
		shown := root
		searching := strings.TrimSpace(f.query) != ""
		if searching {
			shown = imageFilter(root, strings.ToLower(f.query))
		}
		if shown == nil {
			f.rows = nil
		} else {
			f.rows = imageRows(shown, searching, f.toggled)
		}
		f.rowsFor, f.rowsQuery, f.rowsVer = root, f.query, f.ver
	}
	rows := f.rows
	if len(rows) == 0 {
		ui.Column(c).Padding(32, 20).AlignItems(ui.Center).Children(func() {
			small(c, cond(f.query != "", "No files match your search", "Empty filesystem"), p.Text3)
		})
		return
	}
	ui.List(c.Key("tree"), &f.list, len(rows), func(i int) {
		a.imageFSRow(c.Key(rows[i].node.Path), p, f, rows[i])
	}).Grow(1).Basis(0).MinHeight(0).Padding(8, 12)
}

func (a *App) imageFSRow(c *ui.Context, p *palette, f *imageFSDialog, r imageRow) {
	n := r.node
	dir := n.Type == "dir"
	row := ui.Row(c).Gap(4).AlignItems(ui.Center).Radius(4).PaddingLeft(float32(r.depth)*16 + 4)
	if row.Hovered() {
		row.Background(p.Hover)
	}
	row.Children(func() {
		b := ui.ButtonBase(c.Key("open")).Label(n.Name).Row().Gap(6).Padding(3, 4).AlignItems(ui.Center).Justify(ui.Start).
			Grow(1).Basis(0).MinWidth(0)
		if dir {
			b.Cursor(ui.CursorPointer)
			if b.Clicked() {
				f.toggled[n.Path] = !imageOpen(f, r)
				f.ver++
			}
		}
		b.Children(func() {
			if dir {
				ui.Icon(c, cond(imageOpen(f, r), lucide.ChevronDown(), lucide.ChevronRight())).FontSize(13).TextColor(p.Text3).Width(16)
			} else {
				ui.Box(c).Width(16)
			}
			icon, ink := lucide.File(), p.Text3
			switch n.Type {
			case "dir":
				icon, ink = lucide.Folder(), p.Warning
			case "symlink":
				icon, ink = lucide.Link2(), p.Info
			}
			ui.Icon(c, icon).FontSize(14).TextColor(ink).Shrink(0)
			ui.Text(c, n.Name).Font(fontMono).FontSize(13).FontWeight(cond(dir, 500, 400)).TextColor(p.Text).SingleLine().TruncateMiddle().Grow(1).Basis(0).MinWidth(0)
			if n.Type == "symlink" && n.LinkTarget != "" {
				ui.Text(c, "-> "+n.LinkTarget).FontSize(12).TextColor(p.Info).SingleLine().TruncateMiddle().MaxWidth(192)
			}
			if !dir && n.Size != 0 {
				small(c, imageBytes(n.Size), p.Text3)
			}
			if n.Permissions != "" {
				mono(c, n.Permissions, p.Text3)
			}
		})
		if n.Type == "file" && a.SaveText != nil &&
			a.iconButton(c.Key("download"), lucide.Download(), cond(f.saving == n.Path, "Downloading…", "Download file"), cond(f.saving == n.Path, p.Accent, p.Text3)) {
			a.saveImageFile(f, n)
		}
	})
}

func imageOpen(f *imageFSDialog, r imageRow) bool {
	if v, ok := f.toggled[r.node.Path]; ok {
		return v
	}
	return strings.TrimSpace(f.query) == "" && r.depth < 2
}

func (a *App) imageFSFoot(c *ui.Context, p *palette, f *imageFSDialog, close func()) {
	fs := f.shown()
	switchTo, live := a.imageLiveFiles(f)
	if fs == nil && !live {
		return
	}
	dialogFoot(c, p, func() {
		if fs != nil {
			small(c, groupDigits(fs.TotalFiles)+" files", p.Text3)
			small(c, imageBytes(fs.TotalSize), p.Text3)
			if fs.Layers != nil {
				small(c, fmt.Sprint(len(fs.Layers))+" layers", p.Text3)
			}
			if fs.Digest != "" {
				d := fs.Digest
				if len(d) > 20 {
					d = d[:20]
				}
				small(c, "Digest: "+d+"...", p.Text3).SingleLine().MinWidth(0).Shrink(1)
			}
		}
		ui.Box(c).Grow(1)
		if live && inlineLink(c.Key("live"), p, "Browse live files from running pod →") {
			close()
			switchTo()
		}
	})
}

// imageFSLink opens the container's image as its registry serves it.
func (a *App) imageFSLink(c *ui.Context, p *palette, pod, ct map[string]any) {
	image := str(ct, "image")
	if image == "" {
		return
	}
	ui.Row(c.Key("image-fs")).PaddingTop(4).Children(func() {
		if inlineLink(c.Key("open"), p, "Browse image filesystem from registry") {
			a.openImageFS(pod, image)
		}
	})
}

// filesToImage leaves a running container's files for its image as the
// registry serves it.
func (a *App) filesToImage(f *filesDialog) {
	f.seq++
	a.files = nil
	for _, key := range []string{"containers", "initContainers"} {
		for _, ct := range list(f.pod, "spec", key) {
			if str(ct, "name") == f.container {
				a.openImageFS(f.pod, str(ct, "image"))
				return
			}
		}
	}
}

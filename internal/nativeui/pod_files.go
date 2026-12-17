package nativeui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Browsing, previewing, saving and uploading the files of a container.

type podFile struct {
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Type        string    `json:"type"` // dir, file, symlink
	Size        int64     `json:"size"`
	Permissions string    `json:"permissions"`
	LinkTarget  string    `json:"linkTarget"`
	Children    []podFile `json:"children"`
}

type filePreview struct {
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
	MimeType  string `json:"mimeType"`
	Code      string `json:"code"`
}

type uploadedFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Replaced bool   `json:"replaced"`
}

const (
	maxUpload = 100 << 20
	// The server waits for the save dialog, then for the whole file.
	fileTransferTimeout = time.Hour
	filePersistenceNote = "Changes apply to the running container immediately. Files in the container's own filesystem are lost when it's recreated; files on volumes may persist. For lasting changes, update the source (image, ConfigMap, manifest)."
)

func podFileQuery(container, p string) url.Values {
	return url.Values{"container": {container}, "path": {p}}
}

func (c *Client) PodFiles(ctx context.Context, ns, pod, container, dir string) (podFile, error) {
	var out struct {
		Root podFile `json:"root"`
	}
	err := c.do(ctx, http.MethodGet, objectPath("/pods", ns, pod)+"/files", podFileQuery(container, dir), &out)
	return out.Root, err
}

func (c *Client) PreviewPodFile(ctx context.Context, ns, pod, container, file string) (filePreview, error) {
	var out filePreview
	err := c.do(ctx, http.MethodGet, objectPath("/pods", ns, pod)+"/file", podFileQuery(container, file), &out)
	return out, err
}

// SavePodFile has the server stream a file to a place the user picks. The
// path is empty when they closed the dialog.
func (c *Client) SavePodFile(ctx context.Context, ns, pod, container, file string) (string, error) {
	var out struct {
		Path string `json:"path"`
	}
	err := c.sendTimeout(ctx, fileTransferTimeout, http.MethodPost, objectPath("/pods", ns, pod)+"/files/save", podFileQuery(container, file), nil, &out)
	return out.Path, err
}

func (c *Client) UploadPodFile(ctx context.Context, ns, pod, container, dir, name string, data []byte, overwrite bool) (uploadedFile, error) {
	q := url.Values{"container": {container}, "dir": {dir}, "name": {name}}
	if overwrite {
		q.Set("overwrite", "true")
	}
	var out uploadedFile
	err := c.sendTimeout(ctx, fileTransferTimeout, http.MethodPost, objectPath("/pods", ns, pod)+"/files/upload", q,
		rawBody{data: data, contentType: "application/octet-stream"}, &out)
	return out, err
}

type filesDialog struct {
	pod             map[string]any
	namespace, name string
	containers      []string
	container       string

	dir     string
	root    *podFile
	loading bool
	err     error
	filter  string
	seq     int // of the read that may still answer

	open       *podFile // the file being previewed
	preview    *filePreview
	previewErr error

	saving  string // the path being saved
	upload  *fileUpload
	picking bool
	said    string // what the last upload did
	failed  string
}

// fileUpload is a local file on its way into the container.
type fileUpload struct {
	local, name, dir string
	container        string
	replace          bool // waits for the user to agree to replace a file
	busy             bool
}

func (a *App) openFiles(pod map[string]any) {
	names := runningContainers(pod)
	if len(names) == 0 {
		return
	}
	f := &filesDialog{pod: pod, namespace: str(pod, "metadata", "namespace"), name: str(pod, "metadata", "name"), containers: names}
	f.container = defaultContainer(pod)
	if !slices.Contains(names, f.container) {
		f.container = names[0]
	}
	a.files = f
	a.listFiles(f, "/")
}

func (a *App) listFiles(f *filesDialog, dir string) {
	f.seq++
	seq := f.seq
	if dir != f.dir {
		f.filter, f.root = "", nil
	}
	f.dir, f.loading, f.err, f.open = dir, true, nil, nil
	go func() {
		root, err := a.client.PodFiles(context.Background(), f.namespace, f.name, f.container, dir)
		a.post(func() {
			if f.seq != seq {
				return
			}
			f.loading, f.err = false, err
			if err == nil {
				slices.SortStableFunc(root.Children, func(x, y podFile) int {
					if (x.Type == "dir") != (y.Type == "dir") {
						return cond(x.Type == "dir", -1, 1)
					}
					return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
				})
				f.root = &root
			}
		})
	}()
}

func (a *App) setFilesContainer(f *filesDialog, name string) {
	f.container, f.said, f.failed, f.upload = name, "", "", nil
	f.root = nil
	a.listFiles(f, "/")
}

func (a *App) previewFile(f *filesDialog, file podFile) {
	f.seq++
	seq := f.seq
	f.loading = false
	f.open, f.preview, f.previewErr = &file, nil, nil
	go func() {
		p, err := a.client.PreviewPodFile(context.Background(), f.namespace, f.name, f.container, file.Path)
		a.post(func() {
			if f.seq != seq {
				return
			}
			if err != nil {
				f.previewErr = err
				return
			}
			f.preview = &p
		})
	}()
}

func (a *App) savePodFile(f *filesDialog, file string) {
	if f.saving != "" {
		return
	}
	f.saving = file
	container := f.container
	go func() {
		saved, err := a.client.SavePodFile(context.Background(), f.namespace, f.name, container, file)
		a.post(func() {
			f.saving = ""
			switch {
			case err != nil:
				log.Printf("[nativeui] Failed to save %s of %s/%s: %v", file, f.namespace, f.name, err)
				a.toast = "Could not download " + path.Base(file) + ": " + err.Error()
			case saved != "":
				a.notice = "Saved " + saved
			}
		})
	}()
}

func (a *App) pickUpload(f *filesDialog) {
	if f.picking || a.PickFile == nil {
		return
	}
	f.picking = true
	go func() {
		p, err := a.PickFile()
		a.post(func() {
			f.picking = false
			if err != nil {
				f.failed = err.Error()
				return
			}
			if p != "" {
				a.startUpload(f, p)
			}
		})
	}()
}

// startUpload checks what a local file would do to the folder on screen,
// and sends it unless it replaces something.
func (a *App) startUpload(f *filesDialog, local string) {
	if f.root == nil || f.loading || (f.upload != nil && f.upload.busy) {
		return
	}
	f.said, f.failed, f.upload = "", "", nil
	up := &fileUpload{local: local, name: filepath.Base(local), dir: f.dir, container: f.container}
	info, err := os.Stat(local)
	switch {
	case err != nil:
		f.failed = err.Error()
	case !info.Mode().IsRegular():
		f.failed = up.name + " is not a file. Only single files can be uploaded."
	case info.Size() > maxUpload:
		f.failed = fmt.Sprintf("This file is %s; uploads on this Radar are limited to %s.", formatBytes(float64(info.Size())), formatBytes(maxUpload))
	default:
		f.failed = fileMountReason(f.pod, f.container, path.Join(f.dir, up.name))
	}
	if f.failed != "" {
		return
	}
	for _, have := range f.root.Children {
		if have.Name != up.name {
			continue
		}
		switch have.Type {
		case "dir":
			f.failed = up.name + " is a directory here."
			return
		case "symlink":
			f.failed = up.name + " is a symlink here; uploads never follow symlinks."
			return
		}
		up.replace = true
	}
	f.upload = up
	if !up.replace {
		a.sendUpload(f, false)
	}
}

func (a *App) sendUpload(f *filesDialog, overwrite bool) {
	up := f.upload
	if up == nil || up.busy {
		return
	}
	up.busy = true
	go func() {
		var res uploadedFile
		data, err := readUpload(up.local)
		if err == nil {
			res, err = a.client.UploadPodFile(context.Background(), f.namespace, f.name, up.container, up.dir, up.name, data, overwrite)
		}
		a.post(func() {
			up.busy = false
			if f.upload != up {
				return
			}
			if err != nil {
				log.Printf("[nativeui] Failed to upload %s into %s/%s: %v", up.name, f.namespace, f.name, err)
				if !overwrite && errorCode(err) == "file_exists" {
					up.replace = true
					return
				}
				f.upload, f.failed = nil, err.Error()
				if IsContextChanged(err) {
					a.refreshCluster()
				}
				return
			}
			f.upload = nil
			f.said = cond(res.Replaced, "Replaced ", "Uploaded ") + res.Path + " (" + formatBytes(float64(res.Size)) + ")"
			if f.dir == up.dir && f.container == up.container && f.open == nil {
				a.listFiles(f, f.dir)
			}
		})
	}()
}

func readUpload(p string) ([]byte, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxUpload {
		return nil, errors.New("the file grew past the upload limit")
	}
	return os.ReadFile(p)
}

// podMounts is a container's spec, and the Pod's volumes by name.
func podMounts(pod map[string]any, container string) (c map[string]any, volumes map[string]map[string]any) {
	for _, field := range []string{"containers", "initContainers", "ephemeralContainers"} {
		for _, have := range list(pod, "spec", field) {
			if c == nil && str(have, "name") == container {
				c = have
			}
		}
	}
	volumes = map[string]map[string]any{}
	for _, v := range list(pod, "spec", "volumes") {
		volumes[str(v, "name")] = v
	}
	return c, volumes
}

// uploadBlocked is why a folder can't be written to, as far as the Pod's
// spec says. The server has the last word.
func uploadBlocked(pod map[string]any, container, dir string) string {
	c, volumes := podMounts(pod, container)
	if c == nil {
		return ""
	}
	var mount map[string]any
	at := ""
	for _, m := range list(c, "volumeMounts") {
		mp := str(m, "mountPath")
		if mp == "" {
			continue
		}
		if trimmed := strings.TrimRight(mp, "/"); (dir == trimmed || strings.HasPrefix(dir, trimmed+"/")) && len(mp) > len(at) {
			mount, at = m, mp
		}
	}
	if mount == nil {
		if ro, _ := dig(c, "securityContext", "readOnlyRootFilesystem").(bool); ro {
			return "This container's root filesystem is read-only (readOnlyRootFilesystem), and this directory is not on a writable volume."
		}
		return ""
	}
	v := volumes[str(mount, "name")]
	switch {
	case v["configMap"] != nil:
		return at + " is a ConfigMap volume. Kubernetes manages these files and they are read-only; change the ConfigMap instead."
	case v["secret"] != nil:
		return at + " is a Secret volume. Kubernetes manages these files and they are read-only; change the Secret instead."
	case v["projected"] != nil:
		return at + " is a projected volume. Kubernetes manages these files and they are read-only; change their source instead."
	case v["downwardAPI"] != nil:
		return at + " is a downward API volume. Kubernetes writes these files from the pod's own fields."
	}
	if ro, _ := mount["readOnly"].(bool); ro {
		return at + " is mounted read-only."
	}
	return ""
}

// fileMountReason is why a path that is a mount of its own can't be replaced.
func fileMountReason(pod map[string]any, container, file string) string {
	c, volumes := podMounts(pod, container)
	for _, m := range list(c, "volumeMounts") {
		if str(m, "mountPath") != file {
			continue
		}
		s := file + " is mounted into the container on its own, so it cannot be replaced here."
		switch v := volumes[str(m, "name")]; {
		case v["configMap"] != nil:
			s += " Change the ConfigMap instead."
		case v["secret"] != nil:
			s += " Change the Secret instead."
		}
		return s
	}
	return ""
}

// previewProblem is how a file that can't be shown reads, and whether it can
// still be downloaded or tried again (PodFilePreview's curateError).
type previewProblem struct {
	title, text     string
	download, retry bool
}

func previewProblemOf(err error) previewProblem {
	switch errorCode(err) {
	case "file_too_large":
		return previewProblem{"File too large to preview", "This file is larger than the 1 MiB preview limit. Download to view.", true, false}
	case "binary_file":
		return previewProblem{"Binary file — cannot preview", "This file is not valid text and cannot be shown inline. Download to view.", true, false}
	case "not_a_regular_file":
		return previewProblem{"Not a regular file", "This entry is a directory, device, or pipe — Radar cannot preview its contents.", false, false}
	case "not_found":
		return previewProblem{"File not found", "The file no longer exists in the container. It may have been rotated or deleted since the listing.", false, true}
	case "permission_denied":
		return previewProblem{"Permission denied", "The container user cannot read this file. Try switching to a different container, or run Radar with an identity that has broader access.", false, false}
	case "no_shell":
		return previewProblem{"Preview not available", "This container has no shell (likely distroless or scratch-based), so its filesystem cannot be read this way. Download is unavailable for the same reason.", false, false}
	case "container_missing_tools":
		return previewProblem{"Container tools missing", "This container lacks the tools Radar needs to read files (tar and cat). Download may still work in a fallback mode.", true, false}
	}
	return previewProblem{"Could not read the file", "Radar could not read the file. This may be transient — try again, or download instead. " + err.Error(), true, true}
}

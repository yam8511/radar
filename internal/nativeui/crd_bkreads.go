package nativeui

import (
	"context"
	"time"
)

// bkReads are the objects an overview reads to explain its own: each once,
// again as it ages, and all again once the object itself says something new.
type bkReads struct {
	version string
	objects map[string]*bkRead
}

type bkRead struct {
	loaded[ResourceRead]
	version string
	at      time.Time
}

const bkReadEvery = 30 * time.Second

func (r *bkReads) get(a *App, resource, group, namespace, name string) *loaded[ResourceRead] {
	key := resource + "/" + namespace + "/" + name
	x := r.objects[key]
	if x == nil {
		x = &bkRead{}
		if r.objects == nil {
			r.objects = map[string]*bkRead{}
		}
		r.objects[key] = x
	}
	if x.version != r.version || time.Since(x.at) > bkReadEvery {
		x.version, x.at = r.version, time.Now()
		load(a, &x.loaded, func(ctx context.Context) (ResourceRead, error) {
			return a.client.GetResource(ctx, resource, group, namespace, name)
		})
	}
	return &x.loaded
}

// bkVersion tells one state of an object from the next.
func bkVersion(d *detailState) string {
	return str(d.read.Resource, "metadata", "uid") + "/" + str(d.read.Resource, "metadata", "resourceVersion")
}

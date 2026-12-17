package nativeui

import (
	"cmp"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The declarations of every cluster: Databases, what lives in them, and roles
// (web/src/components/cnpg/CNPGDeclarations.tsx, databaseRole.ts).

type pgScreenDecl struct {
	key        string
	kind       string // Database, Publication, Subscription, DatabaseRole or Managed role
	pgName     string
	database   string // the PostgreSQL database it lives in
	inDatabase bool   // false for roles, which are cluster-wide
	state      string // applied, failed or pending
	meta, err  string
	source     string
	field      bool // of the Cluster's own spec

	cluster  string
	ns, name string // of the object to open
	opens    string // its kind
}

type pgScreenDeclGroup struct {
	namespace, cluster string
	visible            bool
	items              []pgScreenDecl
}

// pgScreenDeclBlock is a database with the Publications and Subscriptions in
// it, or the cluster's roles.
type pgScreenDeclBlock struct {
	database string
	roles    bool
	head     *pgScreenDecl // nil when the database is not declared
	children []pgScreenDecl
}

// pgScreenApplied reads an object's outcome. One the operator has not seen the
// current spec of is pending, whatever it said of the last.
func pgScreenApplied(o map[string]any) string {
	observed, ok := num(o, "status", "observedGeneration")
	generation, known := num(o, "metadata", "generation")
	if ok && known && observed < generation {
		return "pending"
	}
	applied, ok := dig(o, "status", "applied").(bool)
	if !ok {
		return "pending"
	}
	return cond(applied, "applied", "failed")
}

func pgScreenManagedRole(cluster map[string]any, role string) (state, err string) {
	status, _ := dig(cluster, "status", "managedRolesStatus").(map[string]any)
	if errs := texts(status, "cannotReconcile", role); len(errs) > 0 {
		return "failed", strings.Join(errs, "; ")
	}
	if slices.Contains(texts(status, "byStatus", "reconciled"), role) {
		return "applied", ""
	}
	return "pending", ""
}

// pgScreenRoleMeta is a DatabaseRole in a few words. The same role in the
// Cluster's spec.managed.roles wins over the object.
func pgScreenRoleMeta(o map[string]any, pgName string, cluster *unstructured.Unstructured) string {
	var parts []string
	if cluster != nil {
		for _, r := range list(cluster.Object, "spec", "managed", "roles") {
			if str(r, "name") == pgName {
				parts = append(parts, "overridden by spec.managed.roles")
				break
			}
		}
	}
	parts = append(parts, cond(dig(o, "spec", "login") == true, "login", "no login"))
	if until := str(o, "spec", "validUntil"); until != "" {
		parts = append(parts, "password valid until "+until)
	}
	if cc, _ := dig(o, "spec", "clientCertificate").(map[string]any); cc != nil && cc["enabled"] != false {
		if at := str(o, "status", "clientCertificate", "expiration"); at != "" {
			parts = append(parts, "client cert until "+at)
		} else {
			parts = append(parts, "client cert expiry not reported")
		}
	}
	return strings.Join(parts, " · ")
}

func pgScreenLogicalMeta(kind string, o map[string]any) string {
	if kind == "Publication" {
		return cond(dig(o, "spec", "target", "allTables") == true, "all tables", "selected objects")
	}
	return "from " + orDefault(str(o, "spec", "publicationName"), "an unnamed publication") + " on " +
		orDefault(str(o, "spec", "externalClusterName"), "an unnamed external cluster")
}

// pgScreenDeclGroups are the declarations by cluster, narrowed to one
// ("namespace/name") when filter is set.
func pgScreenDeclGroups(w cnpgWorkspace, rows []cnpgFleetRow, filter string) []pgScreenDeclGroup {
	var groups []*pgScreenDeclGroup
	rowOf := func(ns, cluster string) *cnpgFleetRow {
		for i := range rows {
			if rows[i].Namespace == ns && rows[i].Name == cluster {
				return &rows[i]
			}
		}
		return nil
	}
	add := func(d pgScreenDecl) {
		i := slices.IndexFunc(groups, func(g *pgScreenDeclGroup) bool { return g.namespace == d.ns && g.cluster == d.cluster })
		if i < 0 {
			i = len(groups)
			groups = append(groups, &pgScreenDeclGroup{namespace: d.ns, cluster: d.cluster, visible: rowOf(d.ns, d.cluster) != nil})
		}
		groups[i].items = append(groups[i].items, d)
	}
	object := func(kind string, o *unstructured.Unstructured) pgScreenDecl {
		d := pgScreenDecl{kind: kind, pgName: orDefault(str(o.Object, "spec", "name"), o.GetName()), state: pgScreenApplied(o.Object),
			source: pgScreenManager(w, o), opens: kind, ns: o.GetNamespace(), name: o.GetName(),
			key: kind + "/" + o.GetNamespace() + "/" + o.GetName(), cluster: orDefault(specCluster(o), "(no cluster)")}
		if d.state == "failed" {
			d.err = str(o.Object, "status", "message")
		}
		return d
	}
	for _, o := range w.list("databases") {
		d := object("Database", o)
		d.database, d.inDatabase = d.pgName, true
		if owner := str(o.Object, "spec", "owner"); owner != "" {
			d.meta = "owner " + owner
		}
		add(d)
	}
	for _, k := range []struct{ key, kind string }{{"publications", "Publication"}, {"subscriptions", "Subscription"}} {
		for _, o := range w.list(k.key) {
			d := object(k.kind, o)
			d.database, d.inDatabase = orDefault(str(o.Object, "spec", "dbname"), "(no database named)"), true
			d.meta = pgScreenLogicalMeta(k.kind, o.Object)
			add(d)
		}
	}
	for _, o := range w.list("databaseRoles") {
		d := object("DatabaseRole", o)
		var cluster *unstructured.Unstructured
		if r := rowOf(d.ns, d.cluster); r != nil {
			cluster = r.Cluster
		}
		d.meta = pgScreenRoleMeta(o.Object, d.pgName, cluster)
		add(d)
	}
	for _, r := range rows {
		for _, role := range list(r.Cluster.Object, "spec", "managed", "roles") {
			name := str(role, "name")
			if name == "" {
				continue
			}
			state, err := pgScreenManagedRole(r.Cluster.Object, name)
			add(pgScreenDecl{kind: "Managed role", pgName: name, state: state, err: err, field: true, source: "Cluster " + r.Name + " spec",
				meta:  cond(str(role, "ensure") == "absent", "ensure absent", "spec.managed.roles"),
				opens: "Cluster", ns: r.Namespace, name: r.Name, cluster: r.Name,
				key: "role/" + r.Namespace + "/" + r.Name + "/" + name})
		}
	}
	var out []pgScreenDeclGroup
	for _, g := range groups {
		if filter == "" || g.namespace+"/"+g.cluster == filter {
			out = append(out, *g)
		}
	}
	return out
}

// count is how many items are in a state, or all of them for "".
func (g *pgScreenDeclGroup) count(state string) int {
	n := 0
	for _, i := range g.items {
		if state == "" || i.state == state {
			n++
		}
	}
	return n
}

// pgScreenDeclShown are the groups with something to show, those with a
// failure first.
func pgScreenDeclShown(groups []pgScreenDeclGroup, show string) []pgScreenDeclGroup {
	var out []pgScreenDeclGroup
	for _, g := range groups {
		if g.count(show) > 0 {
			out = append(out, g)
		}
	}
	calm := func(g *pgScreenDeclGroup) int { return cond(show != "pending" && g.count("failed") > 0, 0, 1) }
	slices.SortStableFunc(out, func(a, b pgScreenDeclGroup) int {
		return cmp.Or(calm(&a)-calm(&b), strings.Compare(a.namespace, b.namespace), strings.Compare(a.cluster, b.cluster))
	})
	return out
}

// pgScreenDeclBlocks puts each item under its database, declared databases
// first and roles last. A database stays as context for a matching item in it.
func pgScreenDeclBlocks(items []pgScreenDecl, show string) []pgScreenDeclBlock {
	match := func(d pgScreenDecl) bool { return show == "" || d.state == show }
	var blocks []*pgScreenDeclBlock
	roles := pgScreenDeclBlock{roles: true}
	for _, d := range items {
		if !d.inDatabase {
			if match(d) {
				roles.children = append(roles.children, d)
			}
			continue
		}
		i := slices.IndexFunc(blocks, func(b *pgScreenDeclBlock) bool { return b.database == d.database })
		if i < 0 {
			i = len(blocks)
			blocks = append(blocks, &pgScreenDeclBlock{database: d.database})
		}
		if b := blocks[i]; d.kind == "Database" && b.head == nil {
			b.head = &d
		} else {
			b.children = append(b.children, d)
		}
	}
	slices.SortStableFunc(blocks, func(a, b *pgScreenDeclBlock) int { return cond(a.head != nil, 0, 1) - cond(b.head != nil, 0, 1) })
	var out []pgScreenDeclBlock
	for _, b := range blocks {
		b.children = slices.DeleteFunc(b.children, func(d pgScreenDecl) bool { return !match(d) })
		if b.head != nil && match(*b.head) || len(b.children) > 0 {
			out = append(out, *b)
		}
	}
	if len(roles.children) > 0 {
		out = append(out, roles)
	}
	return out
}

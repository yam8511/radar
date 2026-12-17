package nativeui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	cnpgrules "github.com/skyhook-io/radar/pkg/cnpg"
)

// ---- PostgreSQL parameters: declared beside what each instance reports

// pgTakesEffect is when a change to a parameter applies, from
// pg_settings.context.
func pgTakesEffect(context string) string {
	switch context {
	case "postmaster":
		return "restart"
	case "sighup":
		return "reload"
	case "user", "superuser":
		return "reload · a session can override it"
	case "backend", "superuser-backend":
		return "new connections"
	case "internal":
		return "fixed (cannot be changed)"
	}
	return "unknown"
}

type pgPodValue struct{ pod, value string }

type pgParamRow struct {
	name, declared string
	values         []pgPodValue // what each instance that has a value reports
	differs        bool
	takesEffect    string
	source         string
	setByClient    bool
	pendingRestart []string
	unreported     []string // answered, without this parameter
}

type pgParamsView struct {
	rows         []pgParamRow
	read, unread []cnpgsvc.CNPGInstanceSettings
	summary      fact
}

// pgParamsScope is which instances the answer should have covered.
type pgParamsScope struct {
	declared int64 // 0 when the spec does not say
	expected []string
}

func pgDeclaredParams(cluster map[string]any) []cnpgsvc.CNPGParameterValue {
	params, _ := dig(cluster, "spec", "postgresql", "parameters").(map[string]any)
	var out []cnpgsvc.CNPGParameterValue
	for _, name := range slices.Sorted(maps.Keys(params)) {
		out = append(out, cnpgsvc.CNPGParameterValue{Name: name, Value: jsonText(params[name])})
	}
	return out
}

// pgParamsViewOf sets the declared parameters beside what each instance
// reports. It gives no declared-versus-effective verdict: PostgreSQL
// normalizes units ("1024MB" reads "1GB"), and CloudNativePG merges some
// values itself. Instances that disagree, or wait for a restart, are
// observations: a rolling restart passes through both.
func pgParamsViewOf(resp cnpgsvc.CNPGParametersResponse, declared []cnpgsvc.CNPGParameterValue, scope pgParamsScope) pgParamsView {
	var v pgParamsView
	for _, i := range resp.Instances {
		if i.State == "ok" && i.Settings != nil {
			v.read = append(v.read, i)
		} else {
			v.unread = append(v.unread, i)
		}
	}
	queried := map[string]bool{}
	for _, p := range resp.Declared {
		if !slices.Contains(resp.Skipped, p.Name) {
			queried[strings.ToLower(p.Name)] = true
		}
	}
	pending := map[string]bool{}
	differing, unsampled := 0, 0
	for _, d := range declared {
		row := pgParamRow{name: d.Name, declared: d.Value}
		var sources, contexts, texts []string
		var effects []string
		for _, i := range v.read {
			k := slices.IndexFunc(i.Settings, func(s cnpgsvc.CNPGParameterSetting) bool { return strings.EqualFold(s.Name, d.Name) })
			if k < 0 {
				row.unreported = append(row.unreported, i.Pod)
				continue
			}
			s := i.Settings[k]
			if s.Value != nil {
				row.values = append(row.values, pgPodValue{i.Pod, *s.Value})
				texts = append(texts, *s.Value)
			}
			sources, contexts = append(sources, s.Source), append(contexts, s.Context)
			effects = append(effects, i.Pod+": "+pgTakesEffect(s.Context))
			row.setByClient = row.setByClient || s.SetByClient
			if s.PendingRestart {
				row.pendingRestart = append(row.pendingRestart, i.Pod)
				pending[i.Pod] = true
			}
		}
		distinct := func(l []string) int { return len(slices.Compact(slices.Sorted(slices.Values(l)))) }
		row.differs = distinct(texts) > 1
		switch distinct(contexts) {
		case 0:
			row.takesEffect = "unknown"
		case 1:
			row.takesEffect = pgTakesEffect(contexts[0])
		default:
			row.takesEffect = strings.Join(effects, " · ")
		}
		switch distinct(sources) {
		case 0:
		case 1:
			row.source = sources[0]
		default:
			row.source = "differs by instance"
		}
		if row.differs {
			differing++
		}
		if !queried[strings.ToLower(d.Name)] {
			unsampled++
		}
		v.rows = append(v.rows, row)
	}

	count := fmt.Sprintf("%d declared", len(v.rows))
	switch {
	case len(queried) == 0:
		v.summary = fact{Text: count + " · no parameters sampled", Unknown: true}
		return v
	case len(resp.Instances) == 0:
		v.summary = fact{Text: count + " · no instance Pod to read", Unknown: true}
		return v
	}
	bits := []string{count}
	if unsampled > 0 {
		bits = append(bits, fmt.Sprintf("%d sampled", len(v.rows)-unsampled), fmt.Sprintf("%d not sampled", unsampled))
	}
	bits = append(bits, cond(len(v.read) > 0, "read on "+strings.Join(pgSettingsPods(v.read), ", "), "no instance answered"))
	var missing []string
	for _, pod := range scope.expected {
		if !slices.ContainsFunc(resp.Instances, func(i cnpgsvc.CNPGInstanceSettings) bool { return i.Pod == pod }) {
			missing = append(missing, pod)
		}
	}
	if len(missing) > 0 {
		bits = append(bits, strings.Join(missing, ", ")+" not running")
	}
	if scope.declared > 0 {
		bits = append(bits, plural(int(scope.declared), "instance", "instances")+" declared")
	}
	if len(v.unread) > 0 {
		bits = append(bits, "not read on "+strings.Join(pgSettingsPods(v.unread), ", "))
	}
	if len(pending) > 0 {
		bits = append(bits, "restart pending on "+strings.Join(slices.Sorted(maps.Keys(pending)), ", "))
	}
	if differing > 0 {
		bits = append(bits, fmt.Sprintf("%d differ between instances", differing))
	}
	v.summary = fact{Text: strings.Join(bits, " · "), Tone: ToneHealthy}
	switch {
	case len(pending) > 0 || differing > 0:
		v.summary.Tone = ToneDegraded
	case len(v.unread) > 0 || unsampled > 0 || len(missing) > 0 || scope.declared > 0 && len(v.read) < int(scope.declared):
		v.summary.Tone, v.summary.Unknown = ToneNeutral, true
	}
	return v
}

func pgSettingsPods(l []cnpgsvc.CNPGInstanceSettings) []string {
	var out []string
	for _, i := range l {
		out = append(out, i.Pod)
	}
	return out
}

// pgParamBool reads a value as PostgreSQL reads a boolean: any unambiguous
// start of on, off, true, false, yes or no, and 1 or 0.
func pgParamBool(value string) (v, ok bool) {
	s := strings.ToLower(strings.TrimSpace(value))
	switch s {
	case "1":
		return true, true
	case "0", "":
		return false, s == "0"
	}
	matches := 0
	for _, w := range []string{"on", "off", "true", "false", "yes", "no"} {
		if strings.HasPrefix(w, s) {
			matches++
			v = w == "on" || w == "true" || w == "yes"
		}
	}
	return v && matches == 1, matches == 1
}

// sameBoolean says every instance reports the declared boolean in another
// spelling, such as off for a declared false.
func (r pgParamRow) sameBoolean() bool {
	want, ok := pgParamBool(r.declared)
	if !ok || len(r.values) == 0 {
		return false
	}
	respelled := false
	for _, v := range r.values {
		word := strings.ToLower(strings.TrimSpace(v.value))
		got, _ := pgParamBool(v.value)
		if word != "on" && word != "off" || got != want {
			return false
		}
		respelled = respelled || v.value != r.declared
	}
	return respelled
}

// ---- What the Cluster declares

// pgDeclaredRef is an object a declared value names, and the text after it.
type pgDeclaredRef struct {
	Ref
	after string
}

// pgDeclaredFact is one declared setting with the field it was read from.
type pgDeclaredFact struct {
	label, path string
	value       string
	raw         string // the value as declared, where value explains it
	more        string // a second line
	refs        []pgDeclaredRef
	toScreen    string // the workspace screen that lists what value counts
}

type pgDeclaredCard struct {
	title     string
	facts     []pgDeclaredFact
	link, tab string
}

// pgResourcesText reads "requests: cpu 50m, memory 128Mi · limits: memory 256Mi".
func pgResourcesText(cluster map[string]any) string {
	var parts []string
	for _, k := range []string{"requests", "limits"} {
		m, _ := dig(cluster, "spec", "resources", k).(map[string]any)
		var each []string
		for _, name := range slices.Sorted(maps.Keys(m)) {
			each = append(each, name+" "+jsonText(m[name]))
		}
		if len(each) > 0 {
			parts = append(parts, k+": "+strings.Join(each, ", "))
		}
	}
	return strings.Join(parts, " · ")
}

type pgFacts []pgDeclaredFact

func (f *pgFacts) add(label, path string, v any) {
	s := jsonText(v)
	if b, ok := v.(bool); ok {
		s = cond(b, "Enabled", "Disabled")
	}
	if s != "" {
		*f = append(*f, pgDeclaredFact{label: label, path: path, value: s})
	}
}

func (f *pgFacts) explain(label, path, raw string, means map[string]string) {
	if raw != "" {
		*f = append(*f, pgDeclaredFact{label: label, path: path, raw: raw, value: orDefault(means[raw], raw)})
	}
}

func (f *pgFacts) ref(label, path string, r Ref) {
	if r.Name != "" {
		*f = append(*f, pgDeclaredFact{label: label, path: path, refs: []pgDeclaredRef{{Ref: r}}})
	}
}

func pgNames(items []map[string]any, path ...string) string {
	var out []string
	for _, i := range items {
		out = append(out, str(i, path...))
	}
	return strings.Join(out, ", ")
}

// pgDeclaredSettings are the Cluster's declared settings, card by card; a card
// with nothing declared is left out.
func pgDeclaredSettings(cluster map[string]any) []pgDeclaredCard {
	ns := str(cluster, "metadata", "namespace")
	spec, _ := cluster["spec"].(map[string]any)
	at := func(path ...string) any { return dig(spec, path...) }
	text := func(path ...string) string { return val(spec, path...) }
	own := func(kind, name string) Ref { return Ref{Kind: kind, Group: cnpgGroup, Namespace: ns, Name: name} }

	var basic pgFacts
	basic.add("Instances", "spec.instances", at("instances"))
	running := str(cluster, "status", "image")
	if catalog, ok := at("imageCatalogRef").(map[string]any); ok {
		kind := orDefault(str(catalog, "kind"), "ImageCatalog")
		f := pgDeclaredFact{label: "Image", path: "spec.imageCatalogRef", refs: []pgDeclaredRef{{own(kind, str(catalog, "name")), " · major " + val(catalog, "major")}}}
		if kind == "ClusterImageCatalog" {
			f.refs[0].Namespace = ""
		}
		f.more = cond(running != "", "Target image (status.image): "+running, "")
		basic = append(basic, f)
	} else if image := text("imageName"); image != "" {
		basic = append(basic, pgDeclaredFact{label: "Image", path: "spec.imageName", value: image,
			more: cond(running != "" && running != image, "Target image (status.image): "+running, "")})
	}
	basic.explain("Primary update strategy", "spec.primaryUpdateStrategy", text("primaryUpdateStrategy"), map[string]string{
		"unsupervised": "Updates the primary automatically (switchover or restart per update method)", "supervised": "Waits for a manual switchover"})
	basic.explain("Primary update method", "spec.primaryUpdateMethod", text("primaryUpdateMethod"), map[string]string{
		"restart": "Updates the primary in place, interrupting its connections", "switchover": "Promotes an updated standby before updating the old primary"})
	basic.add("Superuser access", "spec.enableSuperuserAccess", at("enableSuperuserAccess"))
	basic.add("Minimum sync replicas", "spec.minSyncReplicas", at("minSyncReplicas"))
	basic.add("Maximum sync replicas", "spec.maxSyncReplicas", at("maxSyncReplicas"))
	for _, k := range []string{"method", "number", "dataDurability", "maxStandbyNamesFromCluster"} {
		basic.add("Synchronous "+k, "spec.postgresql.synchronous."+k, at("postgresql", "synchronous", k))
	}

	var placement pgFacts
	placement.add("Resources", "spec.resources", pgResourcesText(cluster))
	if affinity, ok := at("affinity").(map[string]any); ok && len(affinity) > 0 {
		var bits []string
		on, said := affinity["enablePodAntiAffinity"].(bool)
		if said {
			bits = append(bits, "pod anti-affinity "+cond(on, "enabled", "disabled"))
		}
		topology := str(affinity, "topologyKey")
		if kind := str(affinity, "podAntiAffinityType"); kind != "" {
			where := cond(topology != "" && topology != "kubernetes.io/hostname", "topology domains", "nodes")
			means := map[string]string{"preferred": "Spreads instances across " + where + " when possible", "required": "Requires instances on separate " + where}
			if said && !on {
				means = map[string]string{kind: "Not applied: pod anti-affinity is disabled"}
			}
			placement.explain("Pod anti-affinity", "spec.affinity.podAntiAffinityType", kind, means)
		}
		if topology != "" {
			bits = append(bits, "topology "+topology)
		}
		if nodes := pairs(strMap(affinity, "nodeSelector")); len(nodes) > 0 {
			bits = append(bits, "nodes "+strings.Join(nodes, ", "))
		}
		for _, k := range []string{"nodeAffinity", "podAffinity", "podAntiAffinity", "additionalPodAffinity", "additionalPodAntiAffinity", "tolerations"} {
			m, _ := affinity[k].(map[string]any)
			l, _ := affinity[k].([]any)
			if len(m)+len(l) > 0 {
				bits = append(bits, k+" declared")
			}
		}
		placement.add("Affinity", "spec.affinity", strings.Join(bits, " · "))
	}
	var spread []string
	for _, s := range list(spec, "topologySpreadConstraints") {
		spread = append(spread, str(s, "topologyKey")+" · max skew "+val(s, "maxSkew")+" · "+str(s, "whenUnsatisfiable"))
	}
	placement.add("Topology spread", "spec.topologySpreadConstraints", strings.Join(spread, "; "))
	placement.add("Priority class", "spec.priorityClassName", at("priorityClassName"))

	var storage pgFacts
	volume := func(label, path string, config any) {
		m, ok := config.(map[string]any)
		if !ok {
			return
		}
		if m["size"] != nil {
			storage.add(label+" size", path+".size", m["size"])
		} else {
			storage.add(label+" size", path+".pvcTemplate.resources.requests.storage", dig(m, "pvcTemplate", "resources", "requests", "storage"))
		}
		if m["storageClass"] != nil {
			storage.add(label+" storage class", path+".storageClass", m["storageClass"])
		} else {
			storage.add(label+" storage class", path+".pvcTemplate.storageClassName", dig(m, "pvcTemplate", "storageClassName"))
		}
	}
	volume("Data", "spec.storage", at("storage"))
	volume("WAL", "spec.walStorage", at("walStorage"))
	for _, t := range list(spec, "tablespaces") {
		volume("Tablespace "+str(t, "name"), "spec.tablespaces[name="+str(t, "name")+"].storage", t["storage"])
	}

	var bootstrap pgFacts
	bootstrap.add("Application database", "spec.bootstrap.initdb.database", at("bootstrap", "initdb", "database"))
	bootstrap.add("Owner", "spec.bootstrap.initdb.owner", at("bootstrap", "initdb", "owner"))
	if at("bootstrap", "initdb") != nil && len(bootstrap) == 0 {
		bootstrap.add("Bootstrap", "spec.bootstrap.initdb", "initdb declared")
	}
	source, backup := text("bootstrap", "recovery", "source"), text("bootstrap", "recovery", "backup", "name")
	bootstrap.add("Recovery source", "spec.bootstrap.recovery.source", source)
	bootstrap.ref("Recovery backup", "spec.bootstrap.recovery.backup.name", own("Backup", backup))
	if at("bootstrap", "recovery") != nil && source == "" && backup == "" {
		bootstrap.add("Bootstrap", "spec.bootstrap.recovery", "recovery declared")
	}
	bootstrap.add("Base backup source", "spec.bootstrap.pg_basebackup.source", at("bootstrap", "pg_basebackup", "source"))
	for _, k := range []string{"source", "primary"} {
		if from := text("replica", k); from != "" {
			bootstrap.add("Replica source", "spec.replica."+k, from)
			break
		}
	}
	bootstrap.add("Replica enabled", "spec.replica.enabled", at("replica", "enabled"))
	bootstrap.add("External clusters", "spec.externalClusters", pgNames(list(spec, "externalClusters"), "name"))

	var backups pgFacts
	if at("backup", "barmanObjectStore") != nil {
		backups.add("Method", "spec.backup.barmanObjectStore", "barmanObjectStore")
		backups.add("Destination", "spec.backup.barmanObjectStore.destinationPath", at("backup", "barmanObjectStore", "destinationPath"))
	}
	if plugin, ok := cnpgrules.ParseBackupDeclaration(pgCluster(cluster)).BarmanPlugin(); ok {
		path := "spec.plugins[name=" + plugin.Name + "]"
		backups.add("Method", "spec.plugins", "plugin "+plugin.Name)
		for _, p := range list(spec, "plugins") {
			if str(p, "name") == plugin.Name {
				backups.add("WAL archiver", path+".isWALArchiver", p["isWALArchiver"])
				backups.add("Archive server", path+".parameters.serverName", dig(p, "parameters", "serverName"))
				break
			}
		}
		backups.ref("Destination", path+".parameters.barmanObjectName", Ref{Kind: "ObjectStore", Group: barmanGroup, Namespace: ns, Name: plugin.ObjectStore})
	}
	if at("backup", "volumeSnapshot") != nil {
		backups.add("Method", "spec.backup.volumeSnapshot", "volumeSnapshot")
		backups.add("Snapshot class", "spec.backup.volumeSnapshot.className", at("backup", "volumeSnapshot", "className"))
		backups.add("WAL snapshot class", "spec.backup.volumeSnapshot.walClassName", at("backup", "volumeSnapshot", "walClassName"))
		backups.add("Snapshot ownership", "spec.backup.volumeSnapshot.snapshotOwnerReference", at("backup", "volumeSnapshot", "snapshotOwnerReference"))
	}
	backups.add("Retention", "spec.backup.retentionPolicy", at("backup", "retentionPolicy"))
	backups.add("Backup target", "spec.backup.target", at("backup", "target"))

	var other pgFacts
	if n := len(list(spec, "managed", "roles")); n > 0 {
		other = append(other, pgDeclaredFact{label: "Managed roles", path: "spec.managed.roles", value: fmt.Sprint(n), toScreen: cnpgTabDeclarations})
	}
	other.add("Additional services", "spec.managed.services.additional", pgNames(list(spec, "managed", "services", "additional"), "serviceTemplate", "metadata", "name"))
	other.add("Disabled services", "spec.managed.services.disabledDefaultServices", strings.Join(pgTextList(at("managed", "services", "disabledDefaultServices")), ", "))
	other.add("PodMonitor", "spec.monitoring.enablePodMonitor", at("monitoring", "enablePodMonitor"))
	for _, q := range [][2]string{{"customQueriesConfigMap", "ConfigMap"}, {"customQueriesSecret", "Secret"}} {
		f := pgDeclaredFact{label: "Query " + q[1] + "s", path: "spec.monitoring." + q[0]}
		for _, r := range list(spec, "monitoring", q[0]) {
			f.refs = append(f.refs, pgDeclaredRef{Ref{Kind: q[1], Namespace: ns, Name: str(r, "name")}, " · key " + str(r, "key")})
		}
		if len(f.refs) > 0 {
			other = append(other, f)
		}
	}
	var plugins []string
	for _, p := range list(spec, "plugins") {
		plugins = append(plugins, str(p, "name")+cond(p["enabled"] == false, " (disabled)", ""))
	}
	other.add("Plugins", "spec.plugins", strings.Join(plugins, ", "))

	cards := []pgDeclaredCard{
		{title: "Instances and image", facts: basic},
		{title: "Placement and resources", facts: placement},
		{title: "Storage", facts: storage, link: "Usage → Storage tab", tab: tabPGStorage},
		{title: "Bootstrap and source", facts: bootstrap},
		{title: "Backups configuration", facts: backups, link: "Runs and recovery evidence → Backups tab", tab: tabPGBackups},
		{title: "Roles, services and monitoring", facts: other},
	}
	return slices.DeleteFunc(cards, func(c pgDeclaredCard) bool { return len(c.facts) == 0 })
}

// ---- Certificates

type pgCertView struct {
	cnpgsvc.CNPGHACertificate
	dated bool
	days  int // whole days left, negative once expired
	tone  Tone
}

// pgCertViews applies the Issues engine's thresholds: a certificate its owner
// renews is flagged from 30 days; the operator renews its own, so those only
// matter once renewal is overdue.
func pgCertViews(certs []cnpgsvc.CNPGHACertificate, now time.Time) []pgCertView {
	var out []pgCertView
	for _, c := range certs {
		v := pgCertView{CNPGHACertificate: c}
		if at := parseTime(c.ExpiresAt); !at.IsZero() {
			left := at.Sub(now)
			v.dated, v.days, v.tone = true, int(math.Floor(left.Hours()/24)), ToneHealthy
			const day = 24 * time.Hour
			switch user := c.Renewal == "user"; {
			case left <= 0, user && left < 7*day, !user && left < day:
				v.tone = ToneUnhealthy
			case user && left < 30*day:
				v.tone = ToneDegraded
			}
		}
		out = append(out, v)
	}
	return out
}

func (v pgCertView) text() string {
	switch {
	case !v.dated:
		return "expiry unreadable (“" + v.Raw + "”)"
	case v.days < 0:
		return "expired " + v.ExpiresAt
	}
	return fmt.Sprintf("expires in %d d", v.days)
}

// pgCertSummary is the nearest expiry and who renews the certificates.
func pgCertSummary(views []pgCertView) (text string, attention bool) {
	if len(views) == 0 {
		return "No expiry reported by the operator", false
	}
	var nearest *pgCertView
	unreadable, user := 0, 0
	for i := range views {
		v := &views[i]
		if v.Renewal == "user" {
			user++
		}
		if !v.dated {
			unreadable++
		} else if nearest == nil || v.days < nearest.days {
			nearest = v
		}
		// An unreadable expiry could be past already.
		attention = attention || !v.dated || v.tone != ToneHealthy
	}
	parts := []string{plural(len(views), "certificate", "certificates")}
	if nearest != nil {
		parts = append(parts, cond(nearest.days < 0, nearest.Secret+" expired", fmt.Sprintf("nearest reported expiry in %d d (%s)", nearest.days, nearest.Secret)))
	}
	if unreadable > 0 {
		parts = append(parts, fmt.Sprintf("%d expiry unreadable", unreadable))
	}
	who := "some renewed by you"
	switch user {
	case 0:
		who = "CloudNativePG renews them"
	case len(views):
		who = "you renew them"
	}
	return strings.Join(append(parts, who), " · "), attention
}

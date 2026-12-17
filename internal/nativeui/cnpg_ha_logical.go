package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	cnpgsvc "github.com/skyhook-io/radar/internal/cnpg"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Logical replication between CloudNativePG Clusters: where a Subscription's
// publisher lives, the slot it keeps, and whether the slot outlives a
// failover (packages/k8s-ui/src/components/cnpg/logicalReplication.ts).

// pgHAPublisher is a visible Cluster, or external with the reason it could
// not be resolved to one.
type pgHAPublisher struct {
	cluster         *unstructured.Unstructured
	namespace, name string
	via             string
	reason          string
}

func (p pgHAPublisher) known() bool { return p.cluster != nil }

type pgHALogicalPath struct {
	sub        *unstructured.Unstructured
	subApplied *bool // nil while the operator has not answered

	external  string // the external cluster's name in the subscriber's spec
	host      string
	publisher pgHAPublisher

	pubName, pubDB string
	pub            *unstructured.Unstructured
	pubApplied     *bool
	// pubUnavailable is why Publications could not be read there; their
	// absence then proves nothing.
	pubUnavailable string

	slot, slotReason string
	failover         fact
}

var pgHAServiceHost = regexp.MustCompile(`(?i)\.svc(\.cluster\.local)?\.?$`)

func pgHAHost(host string) (name, namespace string) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	h = strings.TrimSuffix(strings.TrimSuffix(h, ".svc.cluster.local"), ".svc")
	parts := strings.Split(h, ".")
	if len(parts) > 1 {
		namespace = parts[1]
	}
	return parts[0], namespace
}

func pgHAFind(objs []*unstructured.Unstructured, namespace, name string) *unstructured.Unstructured {
	for _, o := range objs {
		if o.GetNamespace() == namespace && o.GetName() == name {
			return o
		}
	}
	return nil
}

// pgHAResolvePublisher finds the Cluster a host serves through its -rw, -ro
// or -r Service or a Pooler's. Anything else stays external: a host is never
// guessed to be a Cluster it only resembles.
func pgHAResolvePublisher(host, subscriberNS string, clusters, poolers []*unstructured.Unstructured) pgHAPublisher {
	if host == "" {
		return pgHAPublisher{reason: "the external cluster names no host"}
	}
	if len(strings.Split(host, ".")) > 2 && !pgHAServiceHost.MatchString(strings.TrimSpace(host)) {
		return pgHAPublisher{reason: "the host is not a Kubernetes Service name"}
	}
	name, ns := pgHAHost(host)
	ns = orDefault(ns, subscriberNS)
	for _, suffix := range []string{"-rw", "-ro", "-r"} {
		base, ok := strings.CutSuffix(name, suffix)
		if !ok {
			continue
		}
		if c := pgHAFind(clusters, ns, base); c != nil {
			return pgHAPublisher{cluster: c, namespace: ns, name: base, via: name + "." + ns}
		}
	}
	if p := pgHAFind(poolers, ns, name); p != nil {
		if c := pgHAFind(clusters, ns, specCluster(p)); c != nil {
			return pgHAPublisher{cluster: c, namespace: ns, name: c.GetName(), via: "Pooler " + name}
		}
	}
	return pgHAPublisher{reason: "no visible CloudNativePG Cluster serves this host"}
}

func pgHAExternalCluster(sub *unstructured.Unstructured, clusters []*unstructured.Unstructured) (subscriber *unstructured.Unstructured, ext map[string]any) {
	subscriber = pgHAFind(clusters, sub.GetNamespace(), specCluster(sub))
	if subscriber == nil {
		return nil, nil
	}
	for _, e := range list(subscriber.Object, "spec", "externalClusters") {
		if n := str(e, "name"); n != "" && n == str(sub.Object, "spec", "externalClusterName") {
			return subscriber, e
		}
	}
	return subscriber, nil
}

// pgHAHostNamespace is the namespace a Subscription's publisher host names,
// which may have to be read too.
func pgHAHostNamespace(sub *unstructured.Unstructured, clusters []*unstructured.Unstructured) string {
	_, ext := pgHAExternalCluster(sub, clusters)
	host := str(ext, "connectionParameters", "host")
	if host == "" {
		return ""
	}
	_, ns := pgHAHost(host)
	return orDefault(ns, sub.GetNamespace())
}

func pgHATruthy(v string) (on, known bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "on", "yes", "1":
		return true, true
	case "false", "off", "no", "0":
		return false, true
	}
	return false, false
}

const pgHAFailoverSource = "Publisher's spec.replicationSlots.highAvailability (enabled and synchronizeLogicalDecoding), its PostgreSQL major and the Subscription's failover parameter; /pg/status does not report a slot's failover flag"

// pgHASlotFailover says whether the publisher's standbys keep this
// subscription's slot. Declared configuration only: CloudNativePG does not
// report which slots were synchronized.
func pgHASlotFailover(pub pgHAPublisher, sub *unstructured.Unstructured) fact {
	say := func(text string, tone Tone) fact { return fact{Text: text, Tone: tone, Source: pgHAFailoverSource} }
	unknown := func(text string) fact { return fact{Text: text, Unknown: true, Source: pgHAFailoverSource} }
	if !pub.known() {
		return unknown("Unknown: the publisher is not a CloudNativePG Cluster Radar can see")
	}
	if n, ok := num(pub.cluster.Object, "spec", "instances"); !ok || n <= 1 {
		return say("No standby to fail over to: a single-instance publisher", ToneNeutral)
	}
	ha, _ := dig(pub.cluster.Object, "spec", "replicationSlots", "highAvailability").(map[string]any)
	if ha["synchronizeLogicalDecoding"] != true {
		return say("Lost on failover: the publisher does not synchronize logical slots to standbys (synchronizeLogicalDecoding is off)", ToneDegraded)
	}
	if ha["enabled"] == false {
		return say("Lost on failover: synchronizeLogicalDecoding is on, but HA replication slots are disabled, so standbys have no physical slot to synchronize through", ToneDegraded)
	}
	major, ok := num(pub.cluster.Object, "status", "pgDataImageInfo", "majorVersion")
	if !ok {
		major, ok = num(pub.cluster.Object, "spec", "imageCatalogRef", "major")
	}
	if !ok || major <= 0 {
		return unknown("Unknown: synchronization is on, but the publisher's PostgreSQL major is not reported")
	}
	if major < 17 {
		return unknown("Synchronized only if pg_failover_slots is loaded on the publisher (PostgreSQL < 17); Radar cannot tell")
	}
	if on, _ := pgHATruthy(val(sub.Object, "spec", "parameters", "failover")); on {
		return say("Kept on standbys (declared): synchronization is on and the subscription requests failover", ToneHealthy)
	}
	return say("Lost on failover: PostgreSQL 17 synchronizes only slots created with failover = true, and the subscription's parameters do not set it", ToneDegraded)
}

// pgHAApplied is nil while the operator has not answered for the current spec.
func pgHAApplied(obj map[string]any) *bool {
	if pgHAObserved(obj).Tone == ToneDegraded {
		return nil
	}
	if on, ok := dig(obj, "status", "applied").(bool); ok {
		return &on
	}
	return nil
}

func pgHALogicalPathOf(sub *unstructured.Unstructured, clusters, publications, poolers []*unstructured.Unstructured, unavailable func(namespace string) string) pgHALogicalPath {
	obj := sub.Object
	subscriber, ext := pgHAExternalCluster(sub, clusters)
	p := pgHALogicalPath{sub: sub, subApplied: pgHAApplied(obj), external: str(obj, "spec", "externalClusterName"), host: str(ext, "connectionParameters", "host"),
		pubName: str(obj, "spec", "publicationName"), pubDB: firstNonEmpty(str(obj, "spec", "publicationDBName"), str(ext, "connectionParameters", "dbname"))}
	switch {
	case subscriber == nil:
		p.publisher.reason = "the subscriber Cluster is not visible, so its external cluster cannot be read"
	case ext == nil:
		p.publisher.reason = "external cluster " + orDefault(p.external, "(unset)") + " is not declared on " + subscriber.GetName()
	default:
		p.publisher = pgHAResolvePublisher(p.host, sub.GetNamespace(), clusters, poolers)
	}
	if p.publisher.known() {
		for _, x := range publications {
			if x.GetNamespace() == p.publisher.namespace && specCluster(x) == p.publisher.name && str(x.Object, "spec", "name") == p.pubName &&
				(p.pubDB == "" || str(x.Object, "spec", "dbname") == p.pubDB) {
				p.pub, p.pubApplied = x, pgHAApplied(x.Object)
				break
			}
		}
		if p.pub == nil && unavailable != nil {
			p.pubUnavailable = unavailable(p.publisher.namespace)
		}
	}
	p.slot = str(obj, "spec", "name")
	if named := val(obj, "spec", "parameters", "slot_name"); strings.EqualFold(named, "none") {
		p.slot, p.slotReason = "", "slot_name = NONE: the subscription uses no slot"
	} else if named != "" {
		p.slot = named
	} else if on, known := pgHATruthy(val(obj, "spec", "parameters", "create_slot")); known && !on {
		p.slotReason = "create_slot = false: the slot must be created by hand"
	}
	p.failover = pgHASlotFailover(p.publisher, sub)
	return p
}

// pgHASlots is what the publisher's primary said of its slots.
type pgHASlots struct {
	state  string // ok, partial, denied, unavailable or notRead
	reason string
	stale  bool
	slots  []cnpgsvc.CNPGSlotStatus
}

func pgHASlotsOf(l loaded[cnpgsvc.CNPGClusterRuntimeResponse]) pgHASlots {
	if !l.ok {
		s := pgHASlots{state: "notRead"}
		if l.err != nil {
			s.reason = l.err.Error()
		}
		return s
	}
	stale := l.err != nil
	if l.data.Permission.Proxy == "denied" {
		return pgHASlots{state: "denied", reason: grantText(l.data.Permission.Grant)}
	}
	primary := cnpgPrimaryOf(&l.data)
	if primary == nil {
		return pgHASlots{state: "unavailable", reason: "no primary reported"}
	}
	st := primary.Status
	if st.State != "ok" && st.State != "partial" {
		return pgHASlots{state: cond(st.State == "denied", "denied", "unavailable"), reason: orDefault(st.Error, st.State), stale: stale}
	}
	if st.CNPGInstanceStatusFacts == nil || st.Slots == nil {
		return pgHASlots{state: "unavailable", reason: orDefault(st.Reason, "the report carried no slots"), stale: stale}
	}
	return pgHASlots{state: st.State, reason: cond(st.State == "partial", st.Reason, ""), stale: stale, slots: st.Slots}
}

const pgHASlotSource = "Publisher primary's instance manager (/pg/status replicationSlotsInfo) and exporter (retained WAL)"

func pgHASlotFact(p pgHALogicalPath, seen pgHASlots) fact {
	name := "Slot " + p.slot
	unknown := func(text string) fact { return fact{Text: text, Unknown: true, Source: pgHASlotSource} }
	switch {
	case p.slot == "":
		return fact{Text: orDefault(p.slotReason, "No slot")}
	case !p.publisher.known():
		return fact{Text: name + ": not observable (publisher outside this cluster's view)", Unknown: true}
	case seen.state == "denied":
		return unknown(name + ": no access (needs get pods/proxy on the publisher)")
	case seen.state != "ok" && seen.state != "partial":
		return unknown(name + ": not read" + cond(seen.reason != "", " ("+seen.reason+")", ""))
	}
	i := slices.IndexFunc(seen.slots, func(s cnpgsvc.CNPGSlotStatus) bool { return s.Name == p.slot })
	if i < 0 {
		if seen.stale {
			return unknown(name + ": not in the reported slots (from an earlier read; the latest refresh failed)")
		}
		if seen.state == "partial" {
			return unknown(name + ": not in the reported slots (report incomplete" + cond(seen.reason != "", ": "+seen.reason, "") + ")")
		}
		f := unknown(name + " not found on the publisher primary" + cond(p.slotReason != "", ": "+p.slotReason, ""))
		if p.subApplied != nil && *p.subApplied {
			f.Unknown, f.Tone = false, ToneDegraded
		}
		return f
	}
	s := seen.slots[i]
	parts := []string{name, orDefault(s.Type, "type unknown"), cond(s.Active, "active", "inactive")}
	if s.RetainedBytes != nil {
		parts = append(parts, "retains "+cnpgBytes(*s.RetainedBytes)+" of WAL")
	}
	if s.WalStatus != "" {
		parts = append(parts, "WAL "+s.WalStatus)
	}
	text := strings.Join(parts, " · ")
	if seen.stale {
		return unknown(text + " (from an earlier read; the latest refresh failed)")
	}
	f := fact{Text: text, Tone: ToneHealthy, Source: pgHASlotSource}
	switch {
	case s.WalStatus == "lost":
		f.Tone = ToneUnhealthy
	case !s.Active || s.WalStatus == "unreserved":
		f.Tone = ToneDegraded
	}
	return f
}

// ---- As the summaries show it

// pgHAMonoLink is a link whose label is an object's own name.
func pgHAMonoLink(r pgHARun) pgHARun {
	r.Mono = true
	return r
}

func (p pgHALogicalPath) chain(slot fact) []pgHARow {
	ns, cluster := p.sub.GetNamespace(), specCluster(p.sub)
	db := func(name string) string { return cond(name != "", "/"+name, " · database unknown") }
	from := pgLine(pgHAMonoLink(pgTo("Subscription", cnpgGroup, ns, p.sub.GetName(), orDefault(str(p.sub.Object, "spec", "name"), p.sub.GetName()))),
		pgFaint(" on "+orDefault(cluster, "an unknown cluster")+db(str(p.sub.Object, "spec", "dbname"))))
	name := pgFaint("name unknown")
	if p.pub != nil {
		name = pgHAMonoLink(pgTo("Publication", cnpgGroup, p.pub.GetNamespace(), p.pub.GetName(), p.pubName))
	} else if p.pubName != "" {
		name = pgMono(p.pubName)
	}
	where := pgFaint(firstNonEmpty(p.host, cond(p.external != "", "external cluster "+p.external, ""), "an unnamed external cluster"))
	if b := p.publisher; b.known() {
		where = pgTo("Cluster", cnpgGroup, b.namespace, b.name, cond(b.namespace == ns && b.name == cluster, "the same cluster", b.namespace+"/"+b.name))
	}
	return []pgHARow{pgRow("Subscription", from), pgRow("→ Publication", pgLine(name, pgFaint(" on "), where, pgFaint(db(p.pubDB)))), pgRow("→ Slot on the publisher", pgFactLine(slot))}
}

// compact is the path as a Publication lists it.
func (p pgHALogicalPath) compact(slot fact) []pgHARow {
	return append(p.chain(slot), pgRow("Failover", pgFactLine(p.failover)))
}

func (p pgHALogicalPath) detail(slot fact) []pgHARow {
	publisher := pgRow("Publisher", pgLine(pgDim("Outside Radar's view: "+p.publisher.reason)))
	if b := p.publisher; b.known() {
		publisher.Lines[0] = pgLine(pgTxt(b.namespace+"/"+b.name), pgFaint(" via "+b.via))
	}
	host := "The subscriber's spec.externalClusterName is not set, so no external cluster names the host"
	if p.external != "" {
		host = fmt.Sprintf("From the subscriber's spec.externalClusters[%s].connectionParameters.host", p.external)
	}
	publisher.Lines = append(publisher.Lines, pgNote(host))

	object := pgFaint("No Publication object declares it: it may exist in SQL only")
	switch {
	case p.pub != nil && p.pubApplied == nil:
		object = pgTxt("Pending")
	case p.pub != nil:
		object = cond(*p.pubApplied, pgTxt("Applied"), pgWarn("Not applied"))
	case !p.publisher.known():
		object = pgFaint("Unknown")
	case p.pubUnavailable != "":
		object = pgFaint("Unknown: " + p.pubUnavailable + " in " + p.publisher.namespace)
	}

	status := pgFaint("Pending")
	if p.subApplied != nil {
		m := str(p.sub.Object, "status", "message")
		status = cond(*p.subApplied, pgTxt("Applied"), pgWarn("Not applied"+cond(m != "", ": "+m, "")))
	}
	rows := p.chain(slot)
	rows[2] = pgFactRow(rows[2].Label, slot)
	return append(rows, publisher, pgRow("Publication object", pgLine(object)), pgFactRow("Survives failover", p.failover),
		pgRow("Subscription status", pgLine(status), pgNote("Subscription status. Apply errors and lag are not reported: CloudNativePG's default exporter has no pg_stat_subscription query.")))
}

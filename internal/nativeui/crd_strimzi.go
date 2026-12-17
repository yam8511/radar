package nativeui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

const strimziGroup = "kafka.strimzi.io"

var strimziKinds = map[string]kindView{
	"kafka.strimzi.io/kafkaconnectors": {status: strimziConnectorStatus, cells: strimziConnectorCells, sections: strimziConnectorSections, ownConditions: true},
	"kafka.strimzi.io/kafkas":          {status: strimziKafkaStatus, cells: strimziKafkaCells, sections: strimziKafkaSections, ownConditions: true},
	"kafka.strimzi.io/kafkanodepools":  {status: strimziPoolStatus, cells: strimziPoolCells, sections: strimziPoolSections, ownConditions: true},
}

// strimziState is a status badge, with whether the operator wrote it for the
// spec as it is now. Without that, what it says is history.
type strimziState struct {
	text    string
	tone    Tone
	current bool
}

func strimziPaused(obj map[string]any) bool {
	return strings.EqualFold(strMap(obj, "metadata", "annotations")["strimzi.io/pause-reconciliation"], "true")
}

// strimziObserved is whether the operator has reported at all, and whether it
// did for this generation.
func strimziObserved(obj map[string]any) (reported, current bool) {
	seen, _ := num(obj, "status", "observedGeneration")
	generation, _ := num(obj, "metadata", "generation")
	return seen > 0, seen == generation
}

func strimziConnector(obj map[string]any) strimziState {
	reported, current := strimziObserved(obj)
	switch {
	case str(obj, "metadata", "deletionTimestamp") != "":
		return strimziState{text: "Terminating"}
	case strimziPaused(obj):
		return strimziState{text: "Reconciliation paused"}
	case !reported:
		return strimziState{text: "Status unknown"}
	case !current:
		return strimziState{text: "Status stale"}
	case condition(obj, "ReconciliationPaused") == "True":
		return strimziState{text: "Reconciliation paused"}
	}
	state := str(obj, "status", "connectorStatus", "connector", "state")
	tasks := list(obj, "status", "connectorStatus", "tasks")
	in := func(want string) bool {
		return slices.ContainsFunc(tasks, func(t map[string]any) bool { return str(t, "state") == want })
	}
	idle := slices.ContainsFunc(tasks, func(t map[string]any) bool { return str(t, "state") != "RUNNING" })
	switch {
	case state == "FAILED":
		return strimziState{"Connector failed", ToneDegraded, true}
	case in("FAILED"):
		return strimziState{"Tasks failed", ToneDegraded, true}
	case condition(obj, "NotReady") == "True":
		return strimziState{"Not ready", ToneDegraded, true}
	case condition(obj, "Ready") == "True" && state == "RUNNING" && len(tasks) > 0 && !idle:
		return strimziState{"Running", ToneHealthy, true}
	}
	return strimziConnectorRest(state, in)
}

// strimziKafka reads a failed reconciliation from NotReady=True: Strimzi never
// writes Ready=False.
func strimziKafka(obj map[string]any) strimziState {
	reported, current := strimziObserved(obj)
	notReady := conditionOf(obj, "NotReady")
	switch {
	case str(obj, "metadata", "deletionTimestamp") != "":
		return strimziState{text: "Terminating"}
	case strimziPaused(obj):
		return strimziState{text: "Reconciliation paused"}
	case !reported:
		// Written, without a generation, before the first reconciliation ends.
		if str(notReady, "status") == "True" && str(notReady, "reason") == "Creating" {
			return strimziState{text: "Creating"}
		}
		return strimziState{text: "Status unknown"}
	case !current:
		return strimziState{text: "Status stale"}
	case condition(obj, "ReconciliationPaused") == "True":
		return strimziState{text: "Reconciliation paused"}
	case str(notReady, "status") == "True":
		return strimziState{"Not ready", ToneDegraded, true}
	case condition(obj, "Ready") == "True":
		return strimziState{"Ready", ToneHealthy, true}
	}
	return strimziState{"Status unknown", ToneNeutral, true}
}

// strimziPool reads a pool. Strimzi never says that one is ready, so a current
// status only means its spec was accepted; and when brokers it would remove
// still hold partitions it keeps the old replicas or roles without a word here,
// which only the difference with the spec gives away.
func strimziPool(obj map[string]any) strimziState {
	reported, current := strimziObserved(obj)
	replicas, roles := strimziDrift(obj)
	switch {
	case str(obj, "metadata", "deletionTimestamp") != "":
		return strimziState{text: "Terminating"}
	case !reported:
		return strimziState{text: "Not reconciled"}
	case !current:
		return strimziState{text: "Status stale"}
	case replicas || roles:
		return strimziState{"Not applied", ToneDegraded, true}
	case len(strimziWarnings(obj)) > 0:
		return strimziState{"Warnings", ToneDegraded, true}
	}
	return strimziState{"Accepted", ToneNeutral, true}
}

func strimziDrift(obj map[string]any) (replicas, roles bool) {
	want, ok := num(obj, "spec", "replicas")
	have, reported := num(obj, "status", "replicas")
	declared, given := dig(obj, "spec", "roles").([]any)
	_, seen := dig(obj, "status", "roles").([]any)
	if given && seen {
		r := texts(obj, "status", "roles")
		roles = len(declared) != len(r) || slices.ContainsFunc(texts(obj, "spec", "roles"), func(x string) bool { return !slices.Contains(r, x) })
	}
	return ok && reported && want != have, roles
}

func strimziConnectorStatus(obj map[string]any) (string, Tone) {
	s := strimziConnector(obj)
	return s.text, s.tone
}

func strimziKafkaStatus(obj map[string]any) (string, Tone) {
	s := strimziKafka(obj)
	return s.text, s.tone
}

func strimziPoolStatus(obj map[string]any) (string, Tone) {
	s := strimziPool(obj)
	return s.text, s.tone
}

// strimziWarnings are the reasons of the warnings, each once.
func strimziWarnings(obj map[string]any) []string {
	var out []string
	for _, c := range list(obj, "status", "conditions") {
		if str(c, "type") != "Warning" || str(c, "status") != "True" {
			continue
		}
		if reason := firstNonEmpty(str(c, "reason"), "Warning"); !slices.Contains(out, reason) {
			out = append(out, reason)
		}
	}
	return out
}

// strimziVersion is the reported version with the declared one where they
// differ, which they rightly do during an upgrade.
func strimziVersion(reported, declared, missing string) string {
	switch {
	case reported != "" && declared != "" && reported != declared:
		return reported + " (declared " + declared + ")"
	case reported != "":
		return reported
	case declared != "":
		return cond(missing != "", missing+"; ", "") + "declared " + declared
	}
	return missing
}

func strimziRoles(obj map[string]any) []string {
	if _, ok := dig(obj, "status", "roles").([]any); ok {
		return texts(obj, "status", "roles")
	}
	return texts(obj, "spec", "roles")
}

func strimziPoolNames(obj map[string]any) []string {
	var out []string
	for _, p := range list(obj, "status", "kafkaNodePools") {
		if name := str(p, "name"); name != "" {
			out = append(out, name)
		}
	}
	return out
}

type strimziListener struct {
	name, typ, port, tls, auth, bootstrap string
}

// strimziListeners joins the declared listeners with what is reported of them.
// Their certificates stay out.
func strimziListeners(obj map[string]any) []strimziListener {
	var out []strimziListener
	at := map[string]int{}
	for _, l := range list(obj, "spec", "kafka", "listeners") {
		name := str(l, "name")
		if name == "" {
			continue
		}
		if _, ok := at[name]; !ok {
			at[name] = len(out)
			out = append(out, strimziListener{})
		}
		tls := "Not declared"
		if b, ok := l["tls"].(bool); ok {
			tls = bkYesNo(b)
		}
		out[at[name]] = strimziListener{name, firstNonEmpty(str(l, "type"), "Not declared"), firstNonEmpty(val(l, "port"), "Not declared"), tls,
			firstNonEmpty(str(l, "authentication", "type"), "None"), "Not reported"}
	}
	for _, l := range list(obj, "status", "listeners") {
		name := str(l, "name")
		if name == "" {
			continue
		}
		if _, ok := at[name]; !ok {
			at[name] = len(out)
			out = append(out, strimziListener{name, "Not declared", "Not declared", "Not declared", "Not declared", "Not reported"})
		}
		var addresses []string
		for _, a := range list(l, "addresses") {
			if host := str(a, "host"); host != "" {
				addresses = append(addresses, host+cond(val(a, "port") != "", ":"+val(a, "port"), ""))
			}
		}
		out[at[name]].bootstrap = firstNonEmpty(str(l, "bootstrapServers"), strings.Join(addresses[:min(5, len(addresses))], ", "), "Not reported")
	}
	return out
}

func strimziStorage(s map[string]any) []string {
	if s == nil {
		return nil
	}
	if str(s, "type") == "jbod" {
		var out []string
		for _, v := range list(s, "volumes") {
			out = append(out, strimziStorage(v)...)
		}
		return out
	}
	var parts []string
	if id := val(s, "id"); id != "" {
		parts = append(parts, "id "+id)
	}
	if class := str(s, "class"); class != "" {
		parts = append(parts, "class "+class)
	}
	if s["deleteClaim"] == true {
		parts = append(parts, "PVC deleted once unused, including after scale-down")
	}
	line := firstNonEmpty(str(s, "type"), "unknown") + cond(str(s, "size") != "", " "+str(s, "size"), "")
	return []string{line + cond(len(parts) > 0, " ("+strings.Join(parts, ", ")+")", "")}
}

func strimziConnectorCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(strimziConnectorStatus(obj))
	r.cells["connectCluster"] = plainCell(strMap(obj, "metadata", "labels")["strimzi.io/cluster"])
	r.cells["connectorClass"] = plainCell(str(obj, "spec", "class"))
	tasks := "Unknown"
	if bkSet(obj, "status", "connectorStatus", "tasks") {
		tasks = fmt.Sprint(bkLen(obj, "status", "connectorStatus", "tasks"))
	}
	r.cells["connectorTasks"] = plainCell(tasks + " / " + firstNonEmpty(val(obj, "spec", "tasksMax"), "Not specified"))
}

func strimziKafkaCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(strimziKafkaStatus(obj))
	r.cells["kafkaWarnings"] = plainCell(strings.Join(strimziWarnings(obj), ", "))
	r.cells["kafkaVersion"] = plainCell(strimziVersion(str(obj, "status", "kafkaVersion"), str(obj, "spec", "kafka", "version"), ""))
	r.cells["kafkaPools"] = plainCell(strings.Join(strimziPoolNames(obj), ", "))
	var names []string
	for _, l := range strimziListeners(obj) {
		names = append(names, l.name)
	}
	r.cells["kafkaListeners"] = plainCell(strings.Join(names, ", "))
}

func strimziPoolReplicas(obj map[string]any) string {
	return firstNonEmpty(val(obj, "status", "replicas"), "Unknown") + " / " + firstNonEmpty(val(obj, "spec", "replicas"), "Unknown")
}

func strimziPoolCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(strimziPoolStatus(obj))
	r.cells["poolKafka"] = plainCell(strMap(obj, "metadata", "labels")["strimzi.io/cluster"])
	r.cells["poolRoles"] = plainCell(strings.Join(strimziRoles(obj), ", "))
	r.cells["poolReplicas"] = plainCell(strimziPoolReplicas(obj))
}

// strimziConditions withholds the messages, which can quote connector
// configuration.
func strimziConditions(obj map[string]any, current bool) []Section {
	var conds []map[string]any
	for _, c := range list(obj, "status", "conditions") {
		if str(c, "type") == "" || str(c, "status") == "" {
			continue
		}
		c := map[string]any{"type": c["type"], "status": c["status"], "reason": c["reason"], "lastTransitionTime": c["lastTransitionTime"], "message": c["message"]}
		if strings.TrimSpace(str(c, "message")) != "" {
			c["message"] = "Strimzi condition message withheld; inspect status.conditions in YAML."
		}
		conds = append(conds, c)
	}
	return bkConditions(conds, func(c map[string]any) (Tone, bool) {
		on := current && str(c, "status") == "True"
		switch {
		case on && str(c, "type") == "NotReady":
			return ToneUnhealthy, true
		case on && str(c, "type") == "Warning":
			return ToneDegraded, true
		}
		return ToneNeutral, true
	})
}

func strimziGenerations(obj map[string]any) Field {
	return kv("Observed / desired generation", firstNonEmpty(val(obj, "status", "observedGeneration"), "Unknown")+" / "+firstNonEmpty(val(obj, "metadata", "generation"), "Unknown"))
}

func strimziMore(n, limit int, text string) string {
	return cond(n > limit, fmt.Sprintf(text, n-limit), "")
}

func strimziConnectorSections(obj map[string]any, now time.Time) []Section {
	state := strimziConnector(obj)
	spec := bkMap(obj, "spec")
	want := str(spec, "state")
	if want == "" {
		old := str(obj, "apiVersion") == "kafka.strimzi.io/v1beta2" && spec["pause"] == true
		want = cond(old, "paused (spec.pause)", "running (default)")
	}
	connect := refFact("KafkaConnect", "KafkaConnect", strimziGroup, str(obj, "metadata", "namespace"), strMap(obj, "metadata", "labels")["strimzi.io/cluster"])
	connect.Value = firstNonEmpty(connect.Value, "Not specified")
	out := []Section{factSection("Connector", toned("Operator snapshot", state.text, state.tone), connect,
		kv("Connector class", firstNonEmpty(str(spec, "class"), "Not specified")), kv("Desired state", want), kv("Maximum tasks", firstNonEmpty(val(spec, "tasksMax"), "Not specified")))}
	if state.tone == ToneDegraded {
		out = append(out, issueAlert(ToneDegraded, state.text, "Strimzi reports a failure in this operator snapshot. Inspect task states, condition details in YAML, and worker logs."))
	}

	connector := bkMap(obj, "status", "connectorStatus", "connector")
	runtime := factSection("Reported Runtime", kv("Connector state", firstNonEmpty(str(connector, "state"), "Not reported")),
		kv("Worker", firstNonEmpty(str(connector, "worker_id"), "Not reported")), strimziGenerations(obj))
	runtime.Note = cond(state.current, "Strimzi operator snapshot, not a live runtime check. Runtime state may have changed since reconciliation.",
		"Historical or unassessed status. These observations do not establish current runtime health.")
	tasks := slices.Clone(list(obj, "status", "connectorStatus", "tasks"))
	rank := func(t map[string]any) int {
		return cond(str(t, "state") == "FAILED", 0, cond(str(t, "state") == "RUNNING", 2, 1))
	}
	slices.SortStableFunc(tasks, func(a, b map[string]any) int { return cmp.Compare(rank(a), rank(b)) })
	reported := Section{Title: fmt.Sprintf("Reported tasks (%d)", len(tasks))}
	if len(tasks) == 0 {
		reported.Note = "No task states reported. This does not establish that tasks are running."
	} else {
		reported.Grid = &Grid{Columns: []string{"Task", "State", "Worker"}}
		for _, t := range tasks[:min(100, len(tasks))] {
			reported.Grid.Rows = append(reported.Grid.Rows, []string{firstNonEmpty(val(t, "id"), "Unknown"), firstNonEmpty(str(t, "state"), "Not reported"), firstNonEmpty(str(t, "worker_id"), "Not reported")})
		}
		if len(tasks) > 100 {
			reported.Note = fmt.Sprintf("Task preview is limited to 100 of %d. Inspect YAML for the full reported list.", len(tasks))
		}
	}
	out = append(out, runtime, reported, Section{Note: "For failure details, inspect task traces in YAML and worker logs. Open KafkaConnect and follow its related resources to the worker Pods. A task count below the configured maximum is not itself a failure."})

	auto, seen := bkMap(spec, "autoRestart"), bkMap(obj, "status", "autoRestart")
	if auto != nil || seen != nil {
		enabled := "Not specified"
		if b, ok := auto["enabled"].(bool); ok {
			enabled = bkYesNo(b)
		} else if auto != nil {
			enabled = "Yes (default)"
		}
		limit := firstNonEmpty(val(auto, "maxRestarts"), cond(auto != nil, "Unlimited (default)", "Not specified"))
		out = append(out, factSection("Automatic Restart", kv("Enabled", enabled), kv("Maximum restarts", cond(auto["enabled"] == false, "", limit)),
			kv("Reported restarts", firstNonEmpty(val(seen, "count"), "Not reported")), kv("Last reported restart", bkWhen(str(seen, "lastRestartTimestamp"), "Not reported", now))))
	}
	if topics := texts(obj, "status", "topics"); len(topics) > 0 {
		out = append(out, Section{Title: fmt.Sprintf("Reported Topics (%d)", len(topics)), Lines: []string{strings.Join(topics[:min(20, len(topics))], ", ") + strimziMore(len(topics), 20, "; %d more in YAML")}})
	}
	return append(out, strimziConditions(obj, state.current)...)
}

func strimziIDs(obj map[string]any, path ...string) (n int, text string) {
	raw, _ := dig(obj, path...).([]any)
	var ids []string
	for i := range raw[:min(50, len(raw))] {
		ids = append(ids, val(map[string]any{"id": raw[i]}, "id"))
	}
	return len(raw), strings.Join(ids, ", ") + strimziMore(len(raw), 50, "; %d more in YAML")
}

func strimziKafkaSections(obj map[string]any, _ time.Time) []Section {
	state := strimziKafka(obj)
	spec, status := bkMap(obj, "spec", "kafka"), bkMap(obj, "status")
	zookeeper := bkMap(obj, "spec", "zookeeper")
	metadata := firstNonEmpty(str(status, "kafkaMetadataState"), cond(zookeeper != nil, "ZooKeeper (declared)", ""))
	s := factSection("Kafka Cluster", toned("Operator status", state.text, state.tone),
		kv("Kafka version", strimziVersion(str(status, "kafkaVersion"), str(spec, "version"), "Not reported")),
		kv("Metadata version", strimziVersion(str(status, "kafkaMetadataVersion"), str(spec, "metadataVersion"), "Not reported")),
		kv("Metadata state", metadata), kv("Cluster ID", firstNonEmpty(str(status, "clusterId"), "Not reported")),
		kv("Broker replicas (spec.kafka)", val(spec, "replicas")), kv("ZooKeeper replicas", val(zookeeper, "replicas")),
		kv("Last successful operator", str(status, "operatorLastSuccessfulVersion")), strimziGenerations(obj))
	s.Note = cond(state.current, "Strimzi operator snapshot of the last reconciliation. A reconciled resource does not establish that clients can connect.",
		"Reconciliation is paused, stale or unreported. These observations do not establish current state.")
	out := []Section{s}
	if state.tone == ToneDegraded {
		out = append(out, issueAlert(ToneDegraded, state.text, "Strimzi reports NotReady. Inspect the conditions below, the cluster operator logs and the broker Pods."))
	} else if warnings := strimziWarnings(obj); state.tone == ToneHealthy && len(warnings) > 0 {
		out = append(out, alertSection(ToneDegraded, "Strimzi reported warnings", "Reconciliation succeeded, but Strimzi flagged the configuration ("+strings.Join(warnings, ", ")+"). Some warnings mean data loss on restart or an ignored change; inspect the conditions below."))
	}

	names := strimziPoolNames(obj)
	pools := Section{Title: fmt.Sprintf("Node Pools (%d)", len(names))}
	switch {
	case len(names) == 0 && bkSet(spec, "replicas"):
		pools.Note = "No node pools reported. Brokers are declared on the Kafka resource (spec.kafka.replicas), which Strimzi supports only before 0.46."
	case len(names) == 0:
		pools.Note = "No node pools reported. Strimzi leaves this list empty when a reconciliation fails before reaching the pools, and from 0.46 a Kafka needs at least one KafkaNodePool labelled strimzi.io/cluster=" + firstNonEmpty(str(obj, "metadata", "name"), "<this Kafka>") + "."
	}
	for _, name := range names[:min(20, len(names))] {
		pools.Fields = append(pools.Fields, refFact("KafkaNodePool", "KafkaNodePool", strimziGroup, str(obj, "metadata", "namespace"), name))
	}
	if len(names) > 20 {
		pools.Lines = append(pools.Lines, fmt.Sprintf("Showing 20 of %d pools.", len(names)))
	}
	if n, ids := strimziIDs(status, "registeredNodeIds"); n > 0 {
		pools.Lines = append(pools.Lines, "Registered node IDs: "+ids)
	}

	listeners := strimziListeners(obj)
	ls := Section{Title: fmt.Sprintf("Listeners (%d)", len(listeners)), Note: "No listeners declared or reported."}
	if len(listeners) > 0 {
		ls.Note = "Addresses are reported by Strimzi; reachability from clients is not checked. Listener certificates are not shown."
		ls.Grid = &Grid{Columns: []string{"Name", "Type", "Port", "TLS", "Auth", "Bootstrap address"}}
		for _, l := range listeners[:min(20, len(listeners))] {
			ls.Grid.Rows = append(ls.Grid.Rows, []string{l.name, l.typ, l.port, l.tls, l.auth, l.bootstrap})
		}
		if len(listeners) > 20 {
			ls.Lines = append(ls.Lines, fmt.Sprintf("Showing 20 of %d listeners.", len(listeners)))
		}
	}
	out = append(out, pools, ls)
	if storage := strimziStorage(bkMap(spec, "storage")); len(storage) > 0 {
		out = append(out, Section{Title: "Broker Storage (spec.kafka)", Lines: storage[:min(20, len(storage))]})
	}
	return append(out, strimziConditions(obj, state.current)...)
}

func strimziPoolSections(obj map[string]any, _ time.Time) []Section {
	state := strimziPool(obj)
	kafka := refFact("Kafka", "Kafka", strimziGroup, str(obj, "metadata", "namespace"), strMap(obj, "metadata", "labels")["strimzi.io/cluster"])
	kafka.Value = firstNonEmpty(kafka.Value, "Not specified (strimzi.io/cluster label missing)")
	roles := firstNonEmpty(strings.Join(strimziRoles(obj), ", "), "Not reported")
	if _, drifted := strimziDrift(obj); drifted {
		roles += " (declared " + firstNonEmpty(strings.Join(texts(obj, "spec", "roles"), ", "), "none") + ")"
	}
	resource := func(name string) string {
		return firstNonEmpty(val(obj, "spec", "resources", "requests", name), "Not set") + " / " + firstNonEmpty(val(obj, "spec", "resources", "limits", name), "Not set")
	}
	s := factSection("Node Pool", toned("Operator status", state.text, state.tone), kafka, kv("Roles", roles), kv("Replicas (assigned / desired)", strimziPoolReplicas(obj)),
		kv("CPU request / limit", resource("cpu")), kv("Memory request / limit", resource("memory")), strimziGenerations(obj))
	s.Note = cond(state.current, "Strimzi wrote this status for the pool's current spec and assigned its node IDs. Broker health is reported on the Kafka resource, not on the pool.",
		"Strimzi has not written status for this pool's current spec. It does so only while reconciling the Kafka named in the strimzi.io/cluster label.")
	s.Lines = []string{"Assigned counts the node IDs Strimzi allocated for the pool, not the broker Pods that are running."}
	out := []Section{s}
	switch state.text {
	case "Not applied":
		out = append(out, alertSection(ToneDegraded, "Strimzi did not apply this change", "Strimzi kept the previous replicas or roles, usually because brokers that would be removed still hold partitions. The Kafka resource carries the reason as a ScaleDownPreventionCheck warning."))
	case "Warnings":
		out = append(out, alertSection(ToneDegraded, "Strimzi reported a warning", "Part of this pool's spec may not have been applied. Inspect the conditions below and the cluster operator logs."))
	}
	n, ids := strimziIDs(obj, "status", "nodeIds")
	nodes := Section{Title: fmt.Sprintf("Node IDs (%d)", n), Note: cond(n == 0, "No node IDs reported.", "")}
	if n > 0 {
		nodes.Lines = []string{ids}
	}
	out = append(out, nodes)
	if storage := strimziStorage(bkMap(obj, "spec", "storage")); len(storage) > 0 {
		out = append(out, Section{Title: "Storage (spec)", Lines: storage[:min(20, len(storage))]})
	}
	return append(out, strimziConditions(obj, state.current)...)
}

// strimziConnectorRest names the states that are neither running nor failing.
func strimziConnectorRest(state string, in func(string) bool) strimziState {
	switch {
	case state == "PAUSED":
		return strimziState{"Paused", ToneNeutral, true}
	case state == "STOPPED":
		return strimziState{"Stopped", ToneNeutral, true}
	case state == "RESTARTING":
		return strimziState{"Restarting", ToneNeutral, true}
	case state == "UNASSIGNED":
		return strimziState{"Unassigned", ToneNeutral, true}
	case in("RESTARTING"):
		return strimziState{"Tasks restarting", ToneNeutral, true}
	}
	return strimziState{"Runtime unknown", ToneNeutral, true}
}

package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

var kedaKinds = map[string]kindView{
	"keda.sh/scaledobjects":                 {status: kedaObjectStatus, cells: kedaObjectCells, sections: kedaObjectSections, ownConditions: true},
	"keda.sh/scaledjobs":                    {status: scaledJobState, cells: kedaJobCells, sections: kedaJobSections},
	"keda.sh/triggerauthentications":        {cells: kedaAuthCells, sections: kedaAuthSections},
	"keda.sh/clustertriggerauthentications": {cells: kedaAuthCells, sections: kedaAuthSections},
}

func kedaPaused(obj map[string]any) bool {
	notes := strMap(obj, "metadata", "annotations")
	_, held := notes["autoscaling.keda.sh/paused-replicas"]
	return held || notes["autoscaling.keda.sh/paused"] == "true" || condition(obj, "Paused") == "True"
}

func kedaObjectStatus(obj map[string]any) (string, Tone) {
	switch {
	case kedaPaused(obj):
		return "Paused", ToneNeutral
	case condition(obj, "Fallback") == "True":
		return "Fallback", ToneUnhealthy
	}
	return scaledJobState(obj)
}

func kedaTriggerTypes(obj map[string]any) string {
	var types []string
	for _, t := range list(obj, "spec", "triggers") {
		if typ := str(t, "type"); typ != "" && !slices.Contains(types, typ) {
			types = append(types, typ)
		}
	}
	if len(types) > 3 {
		return fmt.Sprintf("%s +%d", strings.Join(types[:3], ", "), len(types)-3)
	}
	return strings.Join(types, ", ")
}

func kedaTarget(obj map[string]any) string {
	ref := bkMap(obj, "spec", "scaleTargetRef")
	if ref == nil {
		return ""
	}
	return firstNonEmpty(str(ref, "kind"), "Deployment") + "/" + str(ref, "name")
}

func kedaReplicas(obj map[string]any) string {
	out := fmt.Sprintf("%d-%s", n64(obj, "spec", "minReplicaCount"), firstNonEmpty(val(obj, "spec", "maxReplicaCount"), "-"))
	if idle := val(obj, "spec", "idleReplicaCount"); idle != "" {
		out += " idle: " + idle
	}
	return out
}

func kedaObjectCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(kedaObjectStatus(obj))
	r.cells["target"] = plainCell(kedaTarget(obj))
	r.cells["replicas"] = plainCell(kedaReplicas(obj))
	r.cells["triggerTypes"] = plainCell(kedaTriggerTypes(obj))
}

func kedaJobCells(obj map[string]any, r *Row, _ time.Time) {
	r.cells[colStatus] = badgeCell(scaledJobState(obj))
	r.cells["target"] = plainCell(str(obj, "spec", "jobTargetRef", "name"))
	r.cells["strategy"] = plainCell(firstNonEmpty(str(obj, "spec", "scalingStrategy", "strategy"), "default"))
	r.cells["triggerTypes"] = plainCell(kedaTriggerTypes(obj))
}

func kedaObjectSections(obj map[string]any, now time.Time) []Section {
	var out []Section
	ns := str(obj, "metadata", "namespace")
	switch text, tone := kedaObjectStatus(obj); {
	case text == "Fallback":
		out = append(out, alertSection(ToneUnhealthy, "Fallback Active",
			firstNonEmpty(str(conditionOf(obj, "Fallback"), "message"), "KEDA is using fallback replicas because triggers are failing.")))
	case tone == ToneUnhealthy:
		out = append(out, issueAlert(ToneUnhealthy, "ScaledObject Not Ready",
			firstNonEmpty(str(conditionOf(obj, "Ready"), "message"), "The ScaledObject is not in a ready state.")))
	case text == "Paused":
		out = append(out, alertSection(ToneNeutral, "Scaling Paused",
			"Autoscaling is paused via annotation. This is intentional — resume by removing the paused annotation."))
	}
	target := bkMap(obj, "spec", "scaleTargetRef")
	api := firstNonEmpty(str(target, "apiVersion"), "apps/v1")
	group, _, grouped := strings.Cut(api, "/")
	to := refFact("Target", firstNonEmpty(str(target, "kind"), "Deployment"), cond(grouped, group, ""), ns, str(target, "name"))
	to.Value = firstNonEmpty(kedaTarget(obj), "-")
	hpa := refFact("Generated HPA", "HorizontalPodAutoscaler", "autoscaling", ns, str(obj, "status", "hpaName"))
	hpa.Value = firstNonEmpty(hpa.Value, "-")
	out = append(out, factSection("Scaling", to, kv("Target API", api), kv("Replicas", kedaReplicas(obj)),
		kv("Polling Interval", fmt.Sprintf("%ds", bkOr(obj, 30, "spec", "pollingInterval"))),
		kv("Cooldown Period", fmt.Sprintf("%ds", bkOr(obj, 300, "spec", "cooldownPeriod"))),
		hpa, kv("Last Active", bkWhen(str(obj, "status", "lastActiveTime"), "-", now))))
	if f := bkMap(obj, "spec", "fallback"); f != nil {
		out = append(out, factSection("Fallback", kv("Failure Threshold", firstNonEmpty(val(f, "failureThreshold"), "-")), kv("Replicas", firstNonEmpty(val(f, "replicas"), "-"))))
	}
	out = append(out, kedaTriggers(obj))

	advanced := bkMap(obj, "spec", "advanced")
	restore := ""
	if v := dig(advanced, "restoreToOriginalReplicaCount"); v != nil {
		restore = bkYesNo(v == true)
	}
	window := func(way string) string {
		return bkSuffixed(val(advanced, "horizontalPodAutoscalerConfig", "behavior", way, "stabilizationWindowSeconds"), "s")
	}
	out = append(out, factSection("Advanced", kv("Restore Original Replicas", restore),
		kv("Scale Up", kedaPolicies(advanced, "scaleUp")), kv("Scale Down", kedaPolicies(advanced, "scaleDown")),
		kv("Scale Up Stabilization", window("scaleUp")), kv("Scale Down Stabilization", window("scaleDown"))))
	return append(out, bkConditions(list(obj, "status", "conditions"), func(c map[string]any) (Tone, bool) {
		if typ := str(c, "type"); typ != "Fallback" && typ != "Paused" {
			return ToneNeutral, false
		}
		switch str(c, "status") {
		case "True":
			return ToneDegraded, true
		case "False":
			return ToneHealthy, true
		}
		return ToneNeutral, true
	})...)
}

func kedaPolicies(advanced map[string]any, way string) string {
	rules := bkMap(advanced, "horizontalPodAutoscalerConfig", "behavior", way)
	if rules == nil {
		return ""
	}
	var out []string
	for _, p := range list(rules, "policies") {
		n := firstNonEmpty(val(p, "value"), "?")
		unit := cond(str(p, "type") == "Percent", "%", cond(n == "1", " pod", " pods"))
		out = append(out, fmt.Sprintf("max %s%s/%ss", n, unit, firstNonEmpty(val(p, "periodSeconds"), val(rules, "stabilizationWindowSeconds"), "?")))
	}
	return firstNonEmpty(strings.Join(out, ", "), "-")
}

func kedaTriggers(obj map[string]any) Section {
	triggers := list(obj, "spec", "triggers")
	if len(triggers) == 0 {
		return Section{}
	}
	s := Section{Title: fmt.Sprintf("Triggers (%d)", len(triggers))}
	for _, t := range triggers {
		card := Card{Title: str(t, "type"), Sub: cond(str(t, "name") != "", "("+str(t, "name")+")", "")}
		if auth := str(t, "authenticationRef", "name"); auth != "" {
			card.Badge = "auth: " + auth
		}
		for _, kv := range pairs(bkStrings(bkMap(t, "metadata"))) {
			card.Tags = append(card.Tags, strings.Replace(kv, "=", ": ", 1))
		}
		s.Cards = append(s.Cards, card)
	}
	return s
}

func kedaJobSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	if _, tone := scaledJobState(obj); tone == ToneUnhealthy {
		out = append(out, issueAlert(ToneUnhealthy, "ScaledJob Not Ready",
			firstNonEmpty(str(conditionOf(obj, "Ready"), "message"), "The ScaledJob is not in a ready state.")))
	}
	return append(out, factSection("Job Scaling", kv("Job Target", firstNonEmpty(str(obj, "spec", "jobTargetRef", "name"), "-")),
		kv("Strategy", firstNonEmpty(str(obj, "spec", "scalingStrategy", "strategy"), "default")),
		kv("Polling Interval", bkSuffixed(val(obj, "spec", "pollingInterval"), "s")),
		kv("Success History", val(obj, "spec", "successfulJobsHistoryLimit")), kv("Failure History", val(obj, "spec", "failedJobsHistoryLimit")),
		kv("Min Replicas", val(obj, "spec", "minReplicaCount")), kv("Max Replicas", val(obj, "spec", "maxReplicaCount"))), kedaTriggers(obj))
}

func kedaAuthCells(obj map[string]any, r *Row, _ time.Time) {
	count := func(key string) listCell {
		if n := bkLen(obj, "spec", key); n > 0 {
			return numCell(int64(n))
		}
		return plainCell("")
	}
	r.cells["secretTargetRef"] = count("secretTargetRef")
	r.cells["env"] = count("env")
	r.cells["hashiCorpVault"] = plainCell(cond(bkSet(obj, "spec", "hashiCorpVault"), "Yes", ""))
}

func kedaAuthSections(obj map[string]any, _ time.Time) []Section {
	ns := str(obj, "metadata", "namespace")
	// A cluster-wide authentication does not say which namespace KEDA reads
	// its Secrets in, so there is nothing to link to.
	secret := func(label, name string) Field {
		if ns == "" {
			return kv(label, name)
		}
		return refFact(label, "Secret", "", ns, name)
	}
	var out []Section
	if id := bkMap(obj, "spec", "podIdentity"); id != nil {
		out = append(out, factSection("Pod Identity", kv("Provider", firstNonEmpty(str(id, "provider"), "-")), kv("Identity ID", str(id, "identityId")), kv("Identity Owner", str(id, "identityOwner"))))
	}
	if refs := list(obj, "spec", "secretTargetRef"); len(refs) > 0 {
		s := Section{Title: fmt.Sprintf("Secret References (%d)", len(refs))}
		for _, r := range refs {
			s.Cards = append(s.Cards, Card{Title: str(r, "parameter"), Fields: nonEmpty(secret("Secret", str(r, "name")), kv("Key", str(r, "key")))})
		}
		out = append(out, s)
	}
	if env := list(obj, "spec", "env"); len(env) > 0 {
		s := Section{Title: fmt.Sprintf("Environment Variables (%d)", len(env))}
		for _, e := range env {
			s.Cards = append(s.Cards, Card{Title: str(e, "parameter"), Fields: nonEmpty(kv("Env", str(e, "name")), kv("Container", str(e, "containerName")))})
		}
		out = append(out, s)
	}
	store := func(key string, s Section, where func(x map[string]any) string) {
		if !bkSet(obj, "spec", key) {
			return
		}
		out = append(out, s)
		if secrets := list(obj, "spec", key, "secrets"); len(secrets) > 0 {
			g := &Grid{Columns: []string{"Parameter", "Secret"}}
			for _, x := range secrets {
				g.Rows = append(g.Rows, []string{str(x, "parameter"), where(x)})
			}
			out = append(out, Section{Title: s.Title + " Secrets", Grid: g})
		}
	}
	name := func(x map[string]any) string { return str(x, "name") }
	vault := bkMap(obj, "spec", "hashiCorpVault")
	store("hashiCorpVault", factSection("HashiCorp Vault", kv("Address", firstNonEmpty(str(vault, "address"), "-")), kv("Authentication", str(vault, "authentication")),
		kv("Role", str(vault, "role")), kv("Mount", str(vault, "mount"))), func(x map[string]any) string { return str(x, "path") + " / " + str(x, "key") })
	store("azureKeyVault", factSection("Azure Key Vault", kv("Vault URI", firstNonEmpty(str(obj, "spec", "azureKeyVault", "vaultUri"), "-")),
		kv("Client ID", str(obj, "spec", "azureKeyVault", "credentials", "clientId"))), name)
	store("awsSecretManager", factSection("AWS Secrets Manager", kv("Region", str(obj, "spec", "awsSecretManager", "region"))), name)
	credentials := bkMap(obj, "spec", "gcpSecretManager", "credentials", "clientSecret", "valueFrom", "secretKeyRef")
	store("gcpSecretManager", factSection("GCP Secret Manager", secret("Credentials Secret", str(credentials, "name")), kv("Credentials Key", str(credentials, "key"))),
		func(x map[string]any) string {
			return str(x, "id") + cond(val(x, "version") != "", " (v"+val(x, "version")+")", "")
		})
	return out
}

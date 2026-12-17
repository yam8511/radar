package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const coreDRAGroup = "resource.k8s.io"

var coreDRAKinds = map[string]kindView{
	coreDRAGroup + "/resourceclaims": {sections: coreClaimSections, status: coreClaimStatus},
	coreDRAGroup + "/resourceclaimtemplates": {status: coreFixed("Template", ToneNeutral), sections: func(obj map[string]any, _ time.Time) []Section {
		s := coreDeviceRequests(list(obj, "spec", "spec", "devices", "requests"), false)
		s.Note = cond(len(s.Cards) == 0, "No device requests in template", "")
		return []Section{s}
	}},
	coreDRAGroup + "/deviceclasses":  {sections: coreDeviceClassSections, status: coreFixed("Available", ToneNeutral)},
	coreDRAGroup + "/resourceslices": {sections: coreResourceSliceSections, status: coreFixed("Published", ToneNeutral)},
}

func coreClaimStatus(obj map[string]any) (string, Tone) {
	switch {
	case len(list(obj, "status", "allocation", "devices", "results")) == 0:
		return "Pending", ToneNeutral
	case len(list(obj, "status", "reservedFor")) == 0:
		return "Unreserved", ToneDegraded
	}
	return "Allocated", ToneHealthy
}

// coreDeviceRequests reads every served shape of a request: v1 nests it under
// exactly or firstAvailable, v1beta1 has it on the request.
func coreDeviceRequests(reqs []map[string]any, mode bool) Section {
	s := Section{Title: coreCount("Device Requests", len(reqs))}
	for i, r := range reqs {
		d := r
		if e := coreMapAt(r, "exactly"); e != nil {
			d = e
		}
		class := str(d, "deviceClassName")
		if class == "" {
			var any []string
			for _, sub := range list(r, "firstAvailable") {
				any = append(any, str(sub, "deviceClassName"))
			}
			class = strings.Join(nonEmptyTexts(any...), " | ")
		}
		x := Card{Title: firstNonEmpty(str(r, "name"), fmt.Sprintf("request-%d", i)), Sub: firstNonEmpty(class, "-")}
		if n := val(d, "count"); n != "" {
			x.Tags = append(x.Tags, "count: "+n)
		}
		if m := str(d, "allocationMode"); mode && m != "" {
			x.Tags = append(x.Tags, m)
		}
		s.Cards = append(s.Cards, x)
	}
	return s
}

func coreClaimSections(obj map[string]any, _ time.Time) []Section {
	var out []Section
	if _, tone := coreClaimStatus(obj); tone == ToneDegraded {
		out = append(out, alertSection(ToneDegraded, "Allocated but unreserved", "",
			"A device is allocated to this claim but no consumer holds it — long-lived, this leaks the device."))
	}
	out = append(out, coreDeviceRequests(list(obj, "spec", "devices", "requests"), true))
	alloc := Section{Title: "Allocation"}
	for _, r := range list(obj, "status", "allocation", "devices", "results") {
		alloc.Cards = append(alloc.Cards, Card{Fields: nonEmpty(kv("Driver", str(r, "driver")), kv("Pool", str(r, "pool")), kv("Device", str(r, "device")))})
	}
	if len(alloc.Cards) == 0 {
		alloc.Note = "Not allocated — waiting for a driver to satisfy this claim"
	}
	holders := list(obj, "status", "reservedFor")
	held := Section{Title: coreCount("Reserved For", len(holders))}
	for _, r := range holders {
		if str(r, "resource") == "pods" {
			held.Fields = append(held.Fields, refFact("Pod", "Pod", "", coreNS(obj), str(r, "name")))
			continue
		}
		held.Fields = append(held.Fields, kv("Consumer", firstNonEmpty(str(r, "resource"), str(r, "apiGroup"))+"/"+str(r, "name")))
	}
	devices := list(obj, "status", "devices")
	states := Section{Title: coreCount("Device Status", len(devices))}
	for _, d := range devices {
		x := Card{Title: firstNonEmpty(str(d, "device"), "-")}
		for _, cd := range list(d, "conditions") {
			line := str(cd, "type") + ": " + str(cd, "status")
			if msg := str(cd, "message"); msg != "" {
				line += " — " + msg
			}
			x.Lines = append(x.Lines, line)
		}
		states.Cards = append(states.Cards, x)
	}
	return append(out, alloc, held, states)
}

func coreDeviceClassSections(obj map[string]any, _ time.Time) []Section {
	sels, conf := list(obj, "spec", "selectors"), list(obj, "spec", "config")
	ss := Section{Title: coreCount("Selectors", len(sels)), Note: cond(len(sels) == 0, "No selectors — matches all devices", "")}
	for _, s := range sels {
		ss.Cards = append(ss.Cards, Card{Code: firstNonEmpty(str(s, "cel", "expression"), "-")})
	}
	cs := Section{Title: coreCount("Configuration", len(conf))}
	for i, x := range conf {
		driver := str(x, "opaque", "driver")
		cs.Lines = append(cs.Lines, cond(driver != "", "opaque config for driver "+driver, fmt.Sprintf("config entry %d", i+1)))
	}
	return []Section{ss, cs}
}

func coreResourceSliceSections(obj map[string]any, _ time.Time) []Section {
	const most = 20
	devices := list(obj, "spec", "devices")
	info := factSection("Slice Info", kv("Driver", str(obj, "spec", "driver")), kv("Pool", str(obj, "spec", "pool", "name")),
		refFact("Node", "Node", "", "", str(obj, "spec", "nodeName")), kv("Scope", cond(dig(obj, "spec", "allNodes") == true, "All nodes", "")))
	ds := Section{Title: coreCount("Devices", len(devices)), Note: cond(len(devices) == 0, "No devices published in this slice", "")}
	if len(devices) > most {
		ds.Note = fmt.Sprintf("+%d more devices — see YAML for the full list", len(devices)-most)
	}
	for i, d := range devices[:min(most, len(devices))] {
		x := Card{Title: firstNonEmpty(str(d, "name"), fmt.Sprintf("device-%d", i))}
		// v1beta1 kept both under "basic".
		attrs, capacity := coreMapAt(d, "attributes"), coreMapAt(d, "capacity")
		if attrs == nil {
			attrs = coreMapAt(d, "basic", "attributes")
		}
		if capacity == nil {
			capacity = coreMapAt(d, "basic", "capacity")
		}
		for n, k := range slices.Sorted(maps.Keys(attrs)) {
			if n == 6 {
				break
			}
			x.Lines = append(x.Lines, k+": "+firstNonEmpty(val(attrs, k, "string"), val(attrs, k, "int"), val(attrs, k, "bool"), val(attrs, k, "version"), "-"))
		}
		var sizes []string
		for _, k := range slices.Sorted(maps.Keys(capacity)) {
			v := val(capacity, k, "value")
			if v == "" {
				v = val(capacity, k)
			}
			sizes = append(sizes, k+"="+v)
		}
		if len(sizes) > 0 {
			x.Lines = append(x.Lines, "capacity: "+strings.Join(sizes, ", "))
		}
		ds.Cards = append(ds.Cards, x)
	}
	return []Section{info, ds}
}

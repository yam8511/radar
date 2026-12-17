package nativeui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/skyhook-io/radar/pkg/resourceapi"
)

func releaseNoun(n int) string { return cond(n == 1, "release", "releases") }

// unreadNames names the namespaces a read left out; more are the ones the
// server counted without naming.
func unreadNames(names []string, more int) string {
	if len(names) == 0 {
		if more <= 0 {
			return ""
		}
		return plural(more, "namespace", "namespaces") + " not read"
	}
	sorted := slices.Clone(names)
	slices.Sort(sorted)
	shown := sorted[:min(10, len(sorted))]
	more += len(sorted) - len(shown)
	return "Not read: " + strings.Join(shown, ", ") + cond(more > 0, fmt.Sprintf(" and %d more", more), "")
}

func nameSetGap(s *resourceapi.NameSet) string {
	if s == nil || s.Extent != "" {
		return ""
	}
	return unreadNames(s.Names, s.Count-len(s.Names))
}

// releaseRow is one release on the card, from Helm's records, the summary or the
// labels Helm puts on objects. rank orders broken releases first.
type releaseRow struct {
	rank int
	line attentionRow
}

const (
	rankFailed = iota
	rankPending
	rankUnwell
	rankRest
)

func releaseRank(status, health string) int {
	switch {
	case status == "failed":
		return rankFailed
	case strings.HasPrefix(status, "pending") || status == "uninstalling":
		return rankPending
	case status == "deployed" && health != "" && health != "healthy" && health != "unknown" && health != "neutral":
		return rankUnwell
	}
	return rankRest
}

func releaseText(rank int, name, chart, version, status, health, issue string, unreadObjects int) attentionRow {
	out := attentionRow{tone: toneOK, name: name, reason: cond(chart == name, version, chart+" "+version), keepReason: chart == name}
	switch {
	case rank == rankFailed || rank == rankPending:
		out.tone, out.reason, out.keepReason = cond(rank == rankFailed, toneCrit, toneWarn), status, false
	case rank == rankUnwell:
		out.tone, out.reason, out.keepReason = toneWarn, orDefault(issue, "resources "+health), false
	case unreadObjects > 0:
		out.tone, out.reason, out.keepReason = toneQuiet, plural(unreadObjects, "object", "objects")+" not checked", false
	}
	return out
}

func observedBad(r *ObservedRelease) bool {
	return r.ResourceHealth == "degraded" || r.ResourceHealth == "unhealthy"
}

func observedLine(r *ObservedRelease) attentionRow {
	out := attentionRow{tone: toneQuiet, name: r.Name, reason: r.ChartVersion, keepReason: true,
		tip: "Namespace " + r.Namespace + " · " + groupedInt(r.ResourceCount) + " objects with Helm’s labels · release status not read"}
	switch {
	case observedBad(r):
		out.tone, out.keepReason = toneWarn, false
		out.reason = firstNonEmpty(r.HealthIssue, r.HealthSummary, "resources "+r.ResourceHealth)
	case r.Chart != "" && r.Chart != r.Name:
		out.reason = strings.TrimSpace(r.Chart + " " + r.ChartVersion)
	}
	return out
}

const helmCardRows = 40

func (a *App) helmCard() *homeCard {
	open := func() { a.setKind(pageHelm) }
	inv, sum := &a.home.helm, &a.home.helmSum
	invFailed := inv.err != nil
	releases, observed := inv.data.Releases, inv.data.Observed
	storageDenied := inv.data.StorageDenied != nil
	none := len(releases) == 0 && len(observed) == 0
	s := &sum.data
	switch {
	case !inv.ok && !sum.ok:
		if invFailed {
			return a.uncheckedCard("Helm", "helm", "Helm releases", "", true, open)
		}
		return nil
	case s.Restricted && inv.ok && !invFailed && none && inv.data.ObjectCoverage != nil && inv.data.ObjectCoverage.Status == resourceapi.CoverageComplete:
		a.noteUnread("Helm", "Helm keeps its release records in Secrets, which can’t be read here, and no object you can read carries Helm’s release labels.")
		return nil
	case inv.ok && !invFailed && !storageDenied && none && s.UnreadNamespaces == nil:
		return nil
	case none && !storageDenied && s.Total == 0 && !s.Restricted && s.Error == "" && s.UnreadNamespaces == nil:
		return nil
	case len(releases) == 0 && len(observed) > 0:
		return a.observedHelmCard(observed, open)
	case (s.Restricted || s.Error != "") && len(releases) == 0:
		return &homeCard{title: "Helm", art: "helm", tone: toneQuiet, status: "Couldn't check", open: open,
			partial: cond(s.Restricted, "you can’t read Helm’s release records", "the read of Helm’s release records failed"),
			body: func(c *ui.Context, p *palette) {
				cardNote(c, "Radar couldn't read Helm releases, so this isn't a health verdict.", p.Text2)
				if s.Error != "" {
					ui.Text(c, s.Error).Font(fontMono).FontSize(11).TextColor(p.Text3).MaxLines(2).PaddingTop(8)
				}
			}}
	case len(releases) == 0 && len(s.Releases) == 0 && (s.UnreadNamespaces != nil || storageDenied):
		return a.uncheckedCard("Helm", "helm", "Helm releases", nameSetGap(s.UnreadNamespaces), false, open)
	}

	var rows []releaseRow
	var count [4]int
	var otherStatuses []string
	other, unknownStatus, unknownHealth, unreadObjects := 0, 0, 0, false
	newest := slices.Clone(releases)
	sort.SliceStable(newest, func(i, j int) bool { return newest[i].Updated.After(newest[j].Updated) })
	for _, r := range newest {
		rank := releaseRank(r.Status, r.ResourceHealth)
		count[rank]++
		line := releaseText(rank, r.Name, r.Chart, r.ChartVersion, r.Status, r.ResourceHealth, firstNonEmpty(r.HealthIssue, r.HealthSummary), r.StatusUnreadCount)
		line.tip = fmt.Sprintf("Namespace %s · chart %s %s · revision %d, %s", r.Namespace, r.Chart, r.ChartVersion, r.Revision, r.Status)
		if !r.Updated.IsZero() {
			line.age = compactAge(r.Updated)
			line.tip += " " + r.Updated.Local().Format("Jan 2, 2006")
		}
		rows = append(rows, releaseRow{rank, line})
		switch {
		case r.Status == "unknown":
			unknownStatus++
		case rank == rankRest && r.Status != "deployed":
			other++
			otherStatuses = append(otherStatuses, r.Status)
		case r.Status == "deployed" && r.ResourceHealth == "unknown":
			unknownHealth++
		}
		unreadObjects = unreadObjects || r.StatusUnreadCount > 0
	}
	omitted, floor := 0, ""
	if !inv.ok {
		for _, r := range s.Releases {
			rank := releaseRank(r.Status, r.ResourceHealth)
			count[rank]++
			line := releaseText(rank, r.Name, r.Chart, r.ChartVersion, r.Status, r.ResourceHealth, "", r.StatusUnreadCount)
			line.tip = fmt.Sprintf("Namespace %s · chart %s %s, %s", r.Namespace, r.Chart, r.ChartVersion, r.Status)
			rows = append(rows, releaseRow{rank, line})
		}
		omitted = max(0, s.Total-len(s.Releases))
		// The summary lists broken releases first; when all of those are
		// broken, more may be among the ones it left out.
		if omitted > 0 && count[rankRest] == 0 {
			floor = "≥"
		}
	}
	for _, r := range s.Releases {
		unreadObjects = unreadObjects || r.StatusUnreadCount > 0
	}
	unwell := count[rankUnwell]
	for i := range observed {
		rank := rankRest
		if observedBad(&observed[i]) {
			rank = rankUnwell
			unwell++
		}
		rows = append(rows, releaseRow{rank, observedLine(&observed[i])})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].rank < rows[j].rank })

	total := cond(inv.ok, len(releases), s.Total)
	card := &homeCard{title: "Helm", art: "helm", open: open, calmText: "All deployed, and their workloads are healthy.", status: groupedInt(total) + " " + releaseNoun(total)}
	switch {
	case count[rankFailed] > 0:
		card.tone, card.status = toneCrit, fmt.Sprintf("%s%d failed", floor, count[rankFailed])
	case count[rankPending] > 0:
		card.tone, card.status = toneWarn, fmt.Sprintf("%s%d pending", floor, count[rankPending])
	case unwell > 0:
		card.tone, card.status = toneWarn, fmt.Sprintf("%s%d unhealthy", floor, unwell)
	case other > 0:
		card.status = fmt.Sprintf("%d %s", other, strings.Join(uniqueStrings(otherStatuses), ", "))
	}
	card.calm = card.tone == toneOK && other == 0 && inv.ok && len(releases) > 0 && len(observed) == 0
	switch {
	case s.UnreadNamespaces != nil || storageDenied:
		card.partial, card.partialTip = "some namespaces weren’t read", nameSetGap(s.UnreadNamespaces)
	case unreadObjects:
		card.partial = "some workloads’ live status wasn’t read"
	case invFailed:
		card.partial = cond(inv.ok, "the release list didn’t refresh", "the release list didn’t load")
	case unknownStatus > 0:
		card.partial = fmt.Sprintf("%d %s an unknown status", unknownStatus, cond(unknownStatus == 1, "release reports", "releases report"))
	case unknownHealth > 0:
		card.partial = fmt.Sprintf("workload health unknown for %d %s", unknownHealth, releaseNoun(unknownHealth))
	}
	if card.calm && card.partial == "" {
		return card
	}
	card.body = func(c *ui.Context, p *palette) {
		if len(rows) == 0 {
			cardNote(c, cond(invFailed, "The release list didn’t load.", "Reading releases…"), p.Text3)
			return
		}
		lines := helmLines(rows)
		fitList(c, p, lines, omitted+len(rows)-len(lines), releaseNoun)
	}
	return card
}

func helmLines(rows []releaseRow) []attentionRow {
	var out []attentionRow
	for _, r := range rows[:min(helmCardRows, len(rows))] {
		out = append(out, r.line)
	}
	return out
}

// observedHelmCard lists releases known only by the labels Helm puts on
// objects. Whether one failed is in Helm's own records, which weren't read, so
// the card gives no all-clear.
func (a *App) observedHelmCard(observed []ObservedRelease, open func()) *homeCard {
	var rows []releaseRow
	bad := 0
	for i := range observed {
		rank := rankRest
		if observedBad(&observed[i]) {
			rank = rankUnwell
			bad++
		}
		rows = append(rows, releaseRow{rank, observedLine(&observed[i])})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].rank != rows[j].rank {
			return rows[i].rank < rows[j].rank
		}
		return rows[i].line.name < rows[j].line.name
	})
	card := &homeCard{title: "Helm", art: "helm", tone: toneQuiet, status: groupedInt(len(rows)) + " found from labels", open: open,
		partial:    "release status not read",
		partialTip: "Listed from the labels Helm puts on objects. Helm’s own records are Secrets, which can’t be read here, so a failed or pending release isn’t shown as one.",
		body: func(c *ui.Context, p *palette) {
			lines := helmLines(rows)
			fitList(c, p, lines, len(rows)-len(lines), releaseNoun)
		}}
	if bad > 0 {
		card.tone, card.status = toneWarn, fmt.Sprintf("%d with unhealthy workloads", bad)
	}
	return card
}

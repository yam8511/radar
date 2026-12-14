package nativeui

import (
	"strings"
	"testing"
	"time"

	"github.com/skyhook-io/radar/pkg/issuesapi"
)

func issuesFixture() issuesapi.Response {
	seen := time.Now().Add(-4 * 24 * time.Hour)
	return issuesapi.Response{
		Total: 2, TotalMatched: 2,
		Issues: []issuesapi.Issue{
			{
				ID: "job-1", Severity: issuesapi.SeverityCritical, Category: "job_failed", CategoryGroup: "runtime",
				Kind: "Job", Group: "batch", Namespace: "todo", Name: "cleanup-1", Reason: "BackoffLimitExceeded",
				Message: "Job has reached the specified backoff limit", FirstSeen: seen, LastSeen: time.Now(),
				Affected: issuesapi.Affected{Workloads: 2}, Count: 2,
				Members: []issuesapi.Ref{{Group: "batch", Kind: "Job", Namespace: "todo", Name: "cleanup-2"}},
				DiagnosticContext: &issuesapi.DiagnosticContext{Role: "rollup", Facts: []issuesapi.DiagnosticFact{
					{Type: "owner_rollup", Message: "Grouped from 2 affected resource(s) under this Job."},
				}},
			},
			{
				ID: "pod-1", Severity: issuesapi.SeverityWarning, Category: "image_pull_failed", CategoryGroup: "startup",
				Kind: "Pod", Namespace: "web", Name: "web-1", Reason: "ImagePullBackOff",
				Message: `Failed to pull image "ghcr.io/x/web:9": manifest unknown`, FirstSeen: seen,
				Action: "Check the image tag", ActionPrimary: "Check the image tag",
			},
		},
		UncheckedSources: []issuesapi.UncheckedSource{{Source: "kueue", Reason: "caller_access_denied", Kinds: []issuesapi.UncheckedKind{{Kind: "ClusterQueue"}}}},
	}
}

func issueCorrelationFixture(id string) correlatedIssues {
	for _, is := range issuesFixture().Issues {
		if is.ID == id {
			is.CorrelatedChanges = []issuesapi.RecentChange{{Kind: "Job", Namespace: "todo", Name: "cleanup-1", ChangeType: "update",
				Timestamp: is.FirstSeen.Add(-time.Hour).UTC().Format(time.RFC3339),
				Fields:    []issuesapi.ChangeField{{Path: "spec.template.spec.containers[0].image"}}}}
			return correlatedIssues{Issues: []issuesapi.Issue{is}}
		}
	}
	return correlatedIssues{CorrelationStatus: "not_found"}
}

func TestIssuesPage(t *testing.T) {
	h := newHarness(t)
	if err := h.tt.Click("Issues"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("the queue", "Live cluster problems, with critical issues first.", "Job failed", "Runtime", "BackoffLimitExceeded — Job has reached the specified backoff limit",
		"todo / cleanup-1", "2 workloads", "Image pull failed", "Check the image tag", "Critical", "Warning",
		"You can't read ClusterQueues, so Radar can't tell you whether a queue your runs wait on is stopped on purpose or broken.")

	if err := h.tt.Click("Job failed"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.wantTexts("the open issue", "WHAT'S WRONG", "RECENT CHANGES", "Before this was first seen failing", "Image changed", "CONTEXT", "Grouped",
		"Grouped resources", "SUBJECT", "AFFECTED RESOURCES", "todo / cleanup-2")
	for _, s := range h.tt.Texts() {
		if strings.HasPrefix(s, "active at least") {
			return
		}
	}
	t.Errorf("no onset line; texts %q", h.tt.Texts())
}

func TestIssuesSeverityFilter(t *testing.T) {
	h := newHarness(t)
	h.app.showPage(pageIssues)
	h.settle()
	if err := h.tt.Click("1 Warning"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.tt.HasText("Job failed") || !h.tt.HasText("Image pull failed") {
		t.Errorf("the Warning tile should leave only warnings; texts %q", h.tt.Texts())
	}
}

func TestIssueMessageParts(t *testing.T) {
	head, detail := issueMessageParts(issuesapi.Issue{Category: "image_pull_failed", Message: `Failed to pull image "a/b:1": not found`})
	if head != "Image not found: a/b:1" || detail == "" {
		t.Errorf("got %q, %q", head, detail)
	}
}

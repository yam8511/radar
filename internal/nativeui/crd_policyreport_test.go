package nativeui

import (
	"testing"
	"time"
)

func TestPolicyReportStatusAndAlert(t *testing.T) {
	result := func(policy, rule, result string) any {
		return map[string]any{"policy": policy, "rule": rule, "result": result, "message": "bad"}
	}
	for _, x := range []struct {
		summary            map[string]any
		results            []any
		status, title, say string
	}{
		{map[string]any{"error": 1.0, "fail": 2.0}, []any{result("p", "r", "fail"), result("q", "", "fail")}, "1 Error", "2 policy checks failed", "p/r: bad; q: bad"},
		{map[string]any{"fail": 4.0}, []any{result("a", "", "fail"), result("b", "", "fail"), result("c", "", "fail"), result("d", "", "fail")}, "4 Fail", "4 policy checks failed", "a, b and 2 more"},
		{map[string]any{"warn": 1.0, "pass": 3.0}, nil, "1 Warn", "1 policy warning", ""},
		{map[string]any{"pass": 3.0}, nil, "Pass", "", ""},
		{map[string]any{"skip": 3.0}, nil, "Skip", "", ""},
		{nil, nil, "Empty", "", ""},
	} {
		obj := map[string]any{"summary": x.summary, "results": x.results}
		if got, _ := policyReportStatus(obj); got != x.status {
			t.Errorf("%v = %q, want %q", x.summary, got, x.status)
		}
		title, say := "", ""
		if a := policyReportSections(obj, time.Now())[0].Alert; a != nil {
			title, say = a.Title, a.Text
		}
		if title != x.title || say != x.say {
			t.Errorf("%v alerts %q %q, want %q %q", x.summary, title, say, x.title, x.say)
		}
	}
}

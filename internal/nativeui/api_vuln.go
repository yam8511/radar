package nativeui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/skyhook-io/radar/internal/images"
	"github.com/skyhook-io/radar/internal/vulnerabilities"
	"github.com/skyhook-io/radar/pkg/readreason"
)

// The wire types of GET /api/vulnerabilities, under shorter names.
type (
	vulnResponse = vulnerabilities.Response
	vulnWorkload = vulnerabilities.WorkloadRef
	vulnCounts   = vulnerabilities.Counts
	vulnSeverity = vulnerabilities.Severity
	vulnRisk     = vulnerabilities.RiskFactor
	vulnBy       = vulnerabilities.View
)

// vulnQuery is what one read asks for: a view of the findings, its filters
// and the namespaces or the one workload it covers.
type vulnQuery struct {
	view       vulnBy
	namespaces []string
	severities []vulnSeverity
	fixable    bool
	exposed    bool
	eol        bool
	risks      []vulnRisk
	kev        bool
	text       string
	workload   *vulnWorkload
}

func joinAs[T ~string](list []T) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = string(s)
	}
	return strings.Join(out, ",")
}

func (q vulnQuery) values() url.Values {
	v := url.Values{"view": {string(q.view)}}
	set := func(key, value string) {
		if value != "" {
			v.Set(key, value)
		}
	}
	set("namespaces", strings.Join(q.namespaces, ","))
	set("severity", joinAs(q.severities))
	set("fixable", cond(q.fixable, "1", ""))
	set("exposed", cond(q.exposed, "1", ""))
	set("eol", cond(q.eol, "1", ""))
	set("risk", joinAs(q.risks))
	set("kev", cond(q.kev, "1", ""))
	set("q", strings.TrimSpace(q.text))
	if w := q.workload; w != nil {
		set("workloadKind", w.Kind)
		set("workloadGroup", w.Group)
		set("workloadNamespace", w.Namespace)
		set("workloadName", w.Name)
	}
	return v
}

func (c *Client) Vulnerabilities(ctx context.Context, q vulnQuery) (*vulnResponse, error) {
	out := &vulnResponse{}
	return out, c.do(ctx, http.MethodGet, "/vulnerabilities", q.values(), out)
}

// vulnExportTimeout allows for a file of every finding in a large cluster.
const vulnExportTimeout = 2 * time.Minute

// VulnerabilitiesCSV reads the query's rows as CSV, or every finding when as
// is vulnerabilities.ViewFindings.
func (c *Client) VulnerabilitiesCSV(ctx context.Context, q vulnQuery, as vulnBy) (string, error) {
	values := q.values()
	values.Set("view", string(as))
	var raw rawOut
	err := c.sendTimeout(ctx, vulnExportTimeout, http.MethodGet, "/vulnerabilities/export", values, nil, &raw)
	return string(raw.data), err
}

// vulnReadSettles reports whether a failed read settles by itself: Radar is
// still loading the reports or the KEV catalog, or its connection changed.
func vulnReadSettles(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return false
	}
	if ae.Status == http.StatusConflict {
		return true
	}
	if ae.Status != http.StatusServiceUnavailable {
		return false
	}
	action, known := readreason.ActionFor(readreason.Code(ae.Code))
	return ae.Code == "" || ae.Code == "kev_loading" || (known && action == readreason.ActionRetry)
}

// java4ShellPath is the namespaces the check covers, nil for all of them.
func java4ShellPath(namespaces []string) url.Values {
	if len(namespaces) == 0 {
		return nil
	}
	ns := slices.Sorted(slices.Values(namespaces))
	return url.Values{"namespaces": {strings.Join(ns, ",")}}
}

// Java4Shell runs the check, telling progress of each image group read.
func (c *Client) Java4Shell(ctx context.Context, namespaces []string, progress func(done, total int)) (*images.Java4ShellReport, error) {
	target := "/api/vulnerabilities/java4shell/stream"
	if q := java4ShellPath(namespaces); q != nil {
		target += "?" + q.Encode()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	req.Host = c.host
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Sec-Fetch-Site", "same-origin")

	pr, pw := io.Pipe()
	w := &streamWriter{header: http.Header{}, pw: pw}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.handler.ServeHTTP(w, req)
		_ = pw.Close()
	}()
	report, err := readJava4Shell(pr, progress)
	canceled := ctx.Err()
	cancel()
	_ = pr.Close()
	<-done
	switch {
	case canceled != nil:
		return nil, canceled
	case w.status >= 300:
		var payload struct {
			Error     string `json:"error"`
			ErrorCode string `json:"error_code"`
		}
		_ = json.Unmarshal(w.refusal.Bytes(), &payload)
		return nil, &APIError{Status: w.status, Message: payload.Error, Code: payload.ErrorCode}
	}
	return report, err
}

func readJava4Shell(r io.Reader, progress func(done, total int)) (*images.Java4ShellReport, error) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var m struct {
				Type     string `json:"type"`
				Progress struct {
					Done  int `json:"done"`
					Total int `json:"total"`
				} `json:"progress"`
				Report *images.Java4ShellReport `json:"report"`
				Error  string                   `json:"error"`
			}
			if jsonErr := json.Unmarshal(line, &m); jsonErr != nil {
				return nil, jsonErr
			}
			switch {
			case m.Type == "result" && m.Report != nil:
				return m.Report, nil
			case m.Type == "error":
				return nil, errors.New(m.Error)
			case m.Type == "progress":
				progress(m.Progress.Done, m.Progress.Total)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
				return nil, errors.New("The Java4Shell scan ended before Radar returned a result. Run the check again.")
			}
			return nil, err
		}
	}
}

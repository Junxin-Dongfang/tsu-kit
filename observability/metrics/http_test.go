package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// TestStatusClass verifies the HTTP status bucketing helper.
// statusClass is now exported as StatusClass; this test is kept in the core
// package to avoid losing coverage of the pure helper.
func TestStatusClass(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{100, "1xx"},
		{204, "2xx"},
		{302, "3xx"},
		{404, "4xx"},
		{503, "5xx"},
		{700, "unknown"},
	} {
		if got := StatusClass(tc.status); got != tc.want {
			t.Fatalf("StatusClass(%d) = %s, want %s", tc.status, got, tc.want)
		}
	}
}

func TestObserveHTTPRequestExemplar(t *testing.T) {
	const traceID = "0123456789abcdef0123456789abcdef"

	t.Run("attaches trace_id exemplar when non-empty", func(t *testing.T) {
		resetForTest()
		reg := Init(Config{Namespace: "tsu", Service: "exemplar-with-trace"})

		reg.ObserveHTTPRequest("/heroes/:id", "GET", http.StatusOK, 42*time.Millisecond, traceID)

		if got := counterValue(t, reg, "tsu_http_requests_total", map[string]string{
			"service":      "exemplar-with-trace",
			"route":        "/heroes/:id",
			"method":       "GET",
			"status_class": "2xx",
		}); got != 1 {
			t.Fatalf("http requests counter = %v, want 1", got)
		}

		hist := metricForLabels(t, reg, "tsu_http_request_duration_seconds", map[string]string{
			"service": "exemplar-with-trace",
			"route":   "/heroes/:id",
			"method":  "GET",
		})
		if hist.GetHistogram().GetSampleCount() != 1 {
			t.Fatalf("histogram sample count = %d, want 1", hist.GetHistogram().GetSampleCount())
		}
		gotTraceID, ok := findBucketExemplar(hist.GetHistogram(), "trace_id")
		if !ok {
			t.Fatalf("expected trace_id exemplar on histogram bucket, found none")
		}
		if gotTraceID != traceID {
			t.Fatalf("exemplar trace_id = %q, want %q", gotTraceID, traceID)
		}
	})

	t.Run("omits exemplar when traceID is empty or invalid", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			service string
			traceID string
		}{
			{
				name:    "empty",
				service: "exemplar-empty-trace",
				traceID: "",
			},
			{
				name:    "oversized",
				service: "exemplar-oversized",
				traceID: strings.Repeat("a", prometheus.ExemplarMaxRunes),
			},
			{
				name:    "invalid utf8",
				service: "exemplar-invalid-utf8",
				traceID: string([]byte{0xff, 0xfe}),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resetForTest()
				reg := Init(Config{Namespace: "tsu", Service: tc.service})

				reg.ObserveHTTPRequest("/heroes/:id", "GET", http.StatusOK, 42*time.Millisecond, tc.traceID)

				hist := metricForLabels(t, reg, "tsu_http_request_duration_seconds", map[string]string{
					"service": tc.service,
					"route":   "/heroes/:id",
					"method":  "GET",
				})
				if hist.GetHistogram().GetSampleCount() != 1 {
					t.Fatalf("histogram sample count = %d, want 1", hist.GetHistogram().GetSampleCount())
				}
				if gotTraceID, ok := findBucketExemplar(hist.GetHistogram(), "trace_id"); ok {
					t.Fatalf("unexpected exemplar trace_id = %q for %s input", gotTraceID, tc.name)
				}
			})
		}
	})
}

func TestPromHandlerNegotiatesOpenMetricsExemplars(t *testing.T) {
	resetForTest()
	const traceID = "abcdef0123456789abcdef0123456789"
	reg := Init(Config{Namespace: "tsu", Service: "prom-handler-exemplar"})
	reg.ObserveHTTPRequest("/healthz", "GET", http.StatusOK, 15*time.Millisecond, traceID)

	handler := reg.PromHandler()

	t.Run("OpenMetrics Accept emits exemplar", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		req.Header.Set("Accept", "application/openmetrics-text; version=1.0.0")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/openmetrics-text") {
			t.Fatalf("Content-Type = %q, want openmetrics-text", ct)
		}
		want := `# {trace_id="` + traceID + `"}`
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("OpenMetrics response missing %q:\n%s", want, rec.Body.String())
		}
	})

	t.Run("default Accept omits exemplar and preserves Prometheus text format", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, "# {trace_id=") {
			t.Fatalf("default Accept response must not contain exemplar:\n%s", body)
		}
		if !strings.Contains(body, "tsu_http_request_duration_seconds_bucket") {
			t.Fatalf("default Accept response missing bucket metric:\n%s", body)
		}
	})
}

func findBucketExemplar(h *dto.Histogram, labelName string) (string, bool) {
	for _, b := range h.GetBucket() {
		ex := b.GetExemplar()
		if ex == nil {
			continue
		}
		for _, lp := range ex.GetLabel() {
			if lp.GetName() == labelName {
				return lp.GetValue(), true
			}
		}
	}
	return "", false
}

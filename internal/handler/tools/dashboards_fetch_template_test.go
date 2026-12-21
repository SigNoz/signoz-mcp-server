package tools

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// withTemplateRepoBaseURL points the template fetcher at a test server for the
// duration of a test.
func withTemplateRepoBaseURL(t *testing.T, baseURL string) {
	t.Helper()
	previous := templateRepoBaseURLVar
	templateRepoBaseURLVar = baseURL
	t.Cleanup(func() { templateRepoBaseURLVar = previous })
}

// A template larger than the cap must fail the fetch rather than be read into
// memory in full. Templates are small JSON documents, so a body this large is
// not a template.
func TestFetchTemplateRejectsOversizedBody(t *testing.T) {
	const bodySize = 6 << 20 // 6 MiB
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(bytes.Repeat([]byte("a"), bodySize))
	}))
	defer server.Close()
	withTemplateRepoBaseURL(t, server.URL)

	body, err := fetchTemplate(context.Background(), "hostmetrics/hostmetrics.json")
	if err == nil {
		t.Fatalf("fetchTemplate returned %d bytes and no error; want an error over the cap", len(body))
	}
	if len(body) != 0 {
		t.Fatalf("fetchTemplate returned %d bytes alongside the error; want no body", len(body))
	}
}

// A redirect to another host must not be followed: the fetcher is meant to
// read from the SigNoz/dashboards host only.
func TestFetchTemplateRefusesCrossHostRedirect(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"redirected"}`))
	}))
	defer elsewhere.Close()

	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/elsewhere.json", http.StatusFound)
	}))
	defer redirecting.Close()
	withTemplateRepoBaseURL(t, redirecting.URL)

	body, err := fetchTemplate(context.Background(), "hostmetrics/hostmetrics.json")
	if err == nil {
		t.Fatalf("fetchTemplate followed a redirect to another host and returned no error; got %d bytes", len(body))
	}
	if bytes.Contains(body, []byte("redirected")) {
		t.Fatalf("fetchTemplate returned the body served by the redirect target; want the redirect refused")
	}
}

// A normal template within the cap still loads, so the guard does not break the
// path it protects.
func TestFetchTemplateReadsNormalBody(t *testing.T) {
	payload := `{"name":"Host Metrics","panels":[]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/main/hostmetrics/hostmetrics.json") {
			t.Errorf("unexpected fetch path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()
	withTemplateRepoBaseURL(t, server.URL)

	body, err := fetchTemplate(context.Background(), "hostmetrics/hostmetrics.json")
	if err != nil {
		t.Fatalf("fetchTemplate returned error for a normal body: %v", err)
	}
	if string(body) != payload {
		t.Fatalf("fetchTemplate body = %q, want %q", string(body), payload)
	}
}

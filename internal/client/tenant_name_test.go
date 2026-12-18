package client

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/stretchr/testify/require"
)

func TestTenantNameSharesLookupWithoutBlockingCanceledOrCachedReads(t *testing.T) {
	client := NewClient(logpkg.New("error"), "https://api.example.com", "test-key", SignozApiKey, nil)
	started, release := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	client.httpClient.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			body := io.NopCloser(strings.NewReader(`{"status":"success","data":{"name":"quiet-otter"}}`))
			return &http.Response{StatusCode: http.StatusOK, Body: body, Request: req}, nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	})

	results := make(chan string, 2)
	lookup := func() { results <- client.TenantName(t.Context()) }
	go lookup()
	select {
	case <-started:
	case name := <-results:
		t.Fatalf("cold client returned %q without a lookup", name)
	}

	go lookup()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	require.Empty(t, client.TenantName(ctx))
	require.Empty(t, client.CachedTenantName())
	close(release)
	for range 2 {
		require.Equal(t, "quiet-otter", <-results, "both active callers should get the name despite the canceled waiter")
	}
	require.EqualValues(t, 1, requests.Load(), "concurrent callers must share the upstream request")
}

func TestTenantNameBoundsLookupAndRetriesOnlyTemporaryFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   string
	}{
		{"timeout", 0, "recovered"},
		{"unavailable", http.StatusServiceUnavailable, "recovered"},
		{"missing", http.StatusNotFound, ""},
		{"unsupported", http.StatusNotImplemented, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := NewClient(logpkg.New("error"), "https://api.example.com", "test-key", SignozApiKey, nil)
				requests := 0
				client.httpClient.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					requests++
					if requests == 1 {
						if tc.status == 0 {
							<-req.Context().Done()
							return nil, req.Context().Err()
						}
						return &http.Response{StatusCode: tc.status, Body: http.NoBody, Request: req}, nil
					}
					body := io.NopCloser(strings.NewReader(`{"status":"success","data":{"name":"recovered"}}`))
					return &http.Response{StatusCode: http.StatusOK, Body: body, Request: req}, nil
				})

				start := time.Now()
				require.Empty(t, client.TenantName(t.Context()))
				require.LessOrEqual(t, time.Since(start), time.Second, "bound the delay from a stalled lookup")
				time.Sleep(59 * time.Second)
				require.Empty(t, client.TenantName(t.Context()))
				require.Equal(t, 1, requests, "avoid another lookup during cooldown")
				time.Sleep(2 * time.Second)
				require.Equal(t, tc.want, client.TenantName(t.Context()), "retry transient errors only")
			})
		})
	}
}

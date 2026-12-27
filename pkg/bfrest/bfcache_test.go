package bfrest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	computerXML = `<BESAPI><Computer Resource="x"><ID>7</ID></Computer></BESAPI>`
	queryJSON   = `{"result":[1]}`

	computerPath = "/api/computer/7"
	queryPath    = "/api/query?output=json&relevance=a"
)

// mockBigFix is a TLS server whose response can be changed during a test.
type mockBigFix struct {
	*httptest.Server
	mu   sync.Mutex
	code int
	body string
}

func (m *mockBigFix) respond(code int, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.code, m.body = code, body
}

// newTestCache returns an empty cache connected to a mock BigFix server.
func newTestCache(t *testing.T) (*BigFixCache, *BigFixServerCache, *mockBigFix) {
	t.Helper()

	m := &mockBigFix{code: http.StatusOK}
	m.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		w.WriteHeader(m.code)
		w.Write([]byte(m.body))
	}))
	t.Cleanup(m.Close)

	// The cache is a singleton, so start and finish each test with a clean one.
	ResetCache()
	t.Cleanup(ResetCache)

	cache := GetCache(0, 3600)
	if _, err := cache.AddServer(m.URL, "user", "password", 1, 300); err != nil {
		t.Fatalf("AddServer: %v", err)
	}
	value, ok := cache.ServerCache.Load(m.URL)
	if !ok {
		t.Fatalf("no server cache for %s", m.URL)
	}
	return cache, value.(*BigFixServerCache), m
}

func cachedItem(sc *BigFixServerCache, url string) *CacheItem {
	value, ok := sc.CacheMap.Load(url)
	if !ok {
		return nil
	}
	return value.(*CacheItem)
}

func checkHTTPError(t *testing.T, item *CacheItem, err error, code int) {
	t.Helper()
	if item != nil {
		t.Errorf("returned item with JSON %q, want none", item.Json)
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error = %v, want an *HTTPError", err)
	}
	if httpErr.StatusCode != code {
		t.Errorf("status code = %d, want %d", httpErr.StatusCode, code)
	}
	if got, want := IsNotFound(err), code == http.StatusNotFound; got != want {
		t.Errorf("IsNotFound = %v, want %v", got, want)
	}
}

// Refreshing an existing entry removes it on a 404 and keeps the old data on
// any other error.
func TestRefreshHTTPErrors(t *testing.T) {
	refreshes := map[string]func(*BigFixCache, *BigFixServerCache, string) (*CacheItem, error){
		"expired Get": func(c *BigFixCache, sc *BigFixServerCache, url string) (*CacheItem, error) {
			expired := *cachedItem(sc, url)
			expired.Timestamp = time.Now().Unix() - int64(expired.MaxAge) - 1
			sc.CacheMap.Store(url, &expired)
			return c.Get(url)
		},
		"ForceGet": func(c *BigFixCache, _ *BigFixServerCache, url string) (*CacheItem, error) {
			return c.ForceGet(url)
		},
	}
	tests := []struct {
		name, path, goodBody string
		code                 int
		errorBody            string
		wantKept             bool
	}{
		{"404 text", computerPath, computerXML, 404, "Not Found", false},
		{"404 HTML", computerPath, computerXML, 404, "<html><body>Not Found</body></html>", false},
		{"404 JSON query", queryPath, queryJSON, 404, "Not Found", false},
		{"401 JSON query", queryPath, queryJSON, 401, "Unauthorized", true},
		{"500 JSON query", queryPath, queryJSON, 500, "Server error", true},
		{"500 HTML", computerPath, computerXML, 500, "<html><body>Error</body></html>", true},
	}

	for refreshName, refresh := range refreshes {
		for _, tt := range tests {
			t.Run(refreshName+"/"+tt.name, func(t *testing.T) {
				cache, sc, server := newTestCache(t)
				url := server.URL + tt.path

				server.respond(http.StatusOK, tt.goodBody)
				original, err := cache.Get(url)
				if err != nil {
					t.Fatalf("initial Get: %v", err)
				}

				server.respond(tt.code, tt.errorBody)
				item, err := refresh(cache, sc, url)
				checkHTTPError(t, item, err, tt.code)

				kept := cachedItem(sc, url)
				if (kept != nil) != tt.wantKept {
					t.Fatalf("entry kept = %v, want %v", kept != nil, tt.wantKept)
				}
				if kept != nil && (kept.Json != original.Json || kept.ContentHash != original.ContentHash) {
					t.Errorf("kept entry changed: JSON %q, want %q", kept.Json, original.Json)
				}

				// The only pooled connection must have been released, and the
				// next request must work once the server recovers.
				server.respond(http.StatusOK, tt.goodBody)
				if item, err = cache.ForceGet(url); err != nil {
					t.Fatalf("ForceGet after recovery: %v", err)
				}
				if item.Json != original.Json {
					t.Errorf("JSON after recovery = %q, want %q", item.Json, original.Json)
				}
			})
		}
	}
}

// An error on the first request for a URL must not be cached.
func TestFirstRequestErrorIsNotCached(t *testing.T) {
	for _, code := range []int{401, 404, 500} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			cache, sc, server := newTestCache(t)
			url := server.URL + queryPath

			server.respond(code, "error text")
			item, err := cache.Get(url)
			checkHTTPError(t, item, err, code)
			if cachedItem(sc, url) != nil {
				t.Error("error response was cached")
			}
		})
	}
}

func TestHTTPErrorMessage(t *testing.T) {
	cache, _, server := newTestCache(t)
	server.respond(http.StatusNotFound, "")
	_, err := cache.Get(server.URL + computerPath)
	if err == nil {
		t.Fatal("no error for a 404")
	}
	if got := strings.Count(err.Error(), "404"); got != 1 {
		t.Errorf("status code appears %d times in %q, want 1", got, err)
	}
}

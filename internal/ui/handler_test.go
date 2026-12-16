package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"testing/fstest"
)

const indexHTML = "<!doctype html><html><head><title>app</title><!--config--></head><body></body></html>"

var testAssets = fstest.MapFS{
	"index.html":       {Data: []byte(indexHTML)},
	"assets/app-1.js":  {Data: []byte("console.log(1)")},
	"favicon.svg":      {Data: []byte("<svg/>")},
	"assets/nested/.x": {Data: []byte("x")},
}

func staticConfig(json string) Config {
	return func() ([]byte, error) { return []byte(json), nil }
}

func TestHandler(t *testing.T) {
	t.Parallel()

	h, err := Handler(slog.New(slog.DiscardHandler), testAssets, staticConfig(`{"name":"app"}`))
	if err != nil {
		t.Fatal(err)
	}

	injected := `<script>window.__CONFIG__={"name":"app"};</script>`

	tests := []struct {
		name, path string
		status     int
		body       string
		cache      string
	}{
		{name: "root serves index with config", path: "/", status: http.StatusOK, body: injected, cache: "no-cache"},
		{name: "client route falls back to index", path: "/items/42", status: http.StatusOK, body: injected, cache: "no-cache"},
		{name: "asset directory", path: "/assets/nested", status: http.StatusNotFound},
		{name: "missing extensionless asset", path: "/assets/gone", status: http.StatusNotFound},
		{name: "fingerprinted asset is immutable", path: "/assets/app-1.js", status: http.StatusOK, body: "console.log(1)", cache: "public, max-age=31536000, immutable"},
		{name: "static file", path: "/favicon.svg", status: http.StatusOK, body: "<svg/>"},
		{name: "missing file is not the app", path: "/favicon.ico", status: http.StatusNotFound},
		{name: "missing nested file is not the app", path: "/assets/gone.js", status: http.StatusNotFound},
		{name: "unknown api path is not the app", path: "/api/v1/missing", status: http.StatusNotFound},
		{name: "api root is not the app", path: "/api", status: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, nil))

			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if tt.body != "" && !strings.Contains(rec.Body.String(), tt.body) {
				t.Fatalf("body = %q, want it to contain %q", rec.Body.String(), tt.body)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cache {
				t.Fatalf("Cache-Control = %q, want %q", got, tt.cache)
			}
			if tt.status == http.StatusOK && strings.Contains(tt.body, "<title>") && strings.Contains(rec.Body.String(), Placeholder) {
				t.Fatal("placeholder left in the page")
			}
		})
	}
}

// Without a placeholder, or when the configuration fails, the page is served
// as built and the UI fetches the configuration itself.
func TestHandlerServesPageWithoutConfig(t *testing.T) {
	t.Parallel()

	plain := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><html><head></head></html>")}}

	for name, tc := range map[string]struct {
		assets fstest.MapFS
		config Config
	}{
		"no placeholder": {plain, staticConfig(`{}`)},
		"no config":      {testAssets, nil},
		"config fails":   {testAssets, func() ([]byte, error) { return nil, errors.New("not ready") }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h, err := Handler(slog.New(slog.DiscardHandler), tc.assets, tc.config)
			if err != nil {
				t.Fatal(err)
			}

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

			want := string(tc.assets["index.html"].Data)
			if rec.Code != http.StatusOK || rec.Body.String() != want {
				t.Fatalf("got %d %q, want the page as built", rec.Code, rec.Body.String())
			}
		})
	}
}

// A value that could close the script block is escaped, and JSON still
// parses it to the original string.
func TestInjectEscapesScriptBreakers(t *testing.T) {
	t.Parallel()

	got := string(inject([]byte(indexHTML), configScript([]byte(`{"name":"</script><b>&"}`))))

	if strings.Contains(got, "</script><b>") {
		t.Fatalf("script block can be closed: %s", got)
	}

	if !strings.Contains(got, `window.__CONFIG__={"name":"\u003c/script\u003e\u003cb\u003e\u0026"};`) {
		t.Fatalf("injected %s", got)
	}
}

func TestHandlerRequiresIndex(t *testing.T) {
	t.Parallel()

	if _, err := Handler(slog.New(slog.DiscardHandler), fstest.MapFS{}, nil); err == nil {
		t.Fatal("want an error without index.html")
	}
}

// The page may run the injected script, found by its hash, and nothing else
// inline; every other response gets the same policy without that script.
func TestContentSecurityPolicy(t *testing.T) {
	t.Parallel()

	serve := func(t *testing.T, config Config, path string) *httptest.ResponseRecorder {
		t.Helper()

		h, err := Handler(slog.New(slog.DiscardHandler), testAssets, config)
		if err != nil {
			t.Fatal(err)
		}

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))

		return rec
	}

	t.Run("injected page allows its script", func(t *testing.T) {
		t.Parallel()

		rec := serve(t, staticConfig(`{"name":"</script>"}`), "/")

		body := rec.Body.String()
		start := strings.Index(body, "<script>") + len("<script>")
		end := strings.Index(body, "</script>")
		sum := sha256.Sum256([]byte(body[start:end]))
		want := policy + "; script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"

		if got := rec.Header().Get("Content-Security-Policy"); got != want {
			t.Fatalf("Content-Security-Policy = %q, want %q", got, want)
		}
	})

	for name, tc := range map[string]struct {
		config Config
		path   string
	}{
		"page without injection": {nil, "/"},
		"asset":                  {staticConfig(`{}`), "/favicon.svg"},
		"missing file":           {staticConfig(`{}`), "/gone.js"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := serve(t, tc.config, tc.path).Header().Get("Content-Security-Policy"); got != policy {
				t.Fatalf("Content-Security-Policy = %q, want %q", got, policy)
			}
		})
	}
}

func FuzzConfigScript(f *testing.F) {
	f.Add("</script><script>", "a&b")
	f.Add("name", "\n\"\\")
	f.Fuzz(func(t *testing.T, name, version string) {
		var buf bytes.Buffer
		encoder := json.NewEncoder(&buf)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(map[string]string{"name": name, "version": version}); err != nil {
			t.Fatal(err)
		}

		input := buf.Bytes()
		script := configScript(input)
		if strings.ContainsAny(script, "<>&") {
			t.Fatal("unescaped HTML in script")
		}

		var got, want map[string]string
		payload := strings.TrimSuffix(strings.TrimPrefix(script, "window.__CONFIG__="), ";")
		if json.Unmarshal(input, &want) != nil || json.Unmarshal([]byte(payload), &got) != nil || !maps.Equal(want, got) {
			t.Fatal("injection changed the configuration")
		}
	})
}

func FuzzReservedPaths(f *testing.F) {
	f.Add("missing")
	f.Add("nested/../missing")
	f.Add("gone.js")
	f.Fuzz(func(t *testing.T, suffix string) {
		h, err := Handler(slog.New(slog.DiscardHandler), testAssets, nil)
		if err != nil {
			t.Fatal(err)
		}

		for _, prefix := range []string{"/assets/", "/api/"} {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.URL.Path = prefix + suffix
			if !strings.HasPrefix(path.Clean(req.URL.Path), prefix) {
				continue
			}

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if strings.Contains(rec.Body.String(), indexHTML) {
				t.Fatalf("served index for %q", req.URL.Path)
			}
		}
	})
}

package usecase

import (
	"context"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A faithful site fixture: HTML declaring small icons and a manifest,
// the manifest declaring the large one, and a /favicon.ico fallback.
// The fetcher must return the largest usable icon (the manifest's).
func TestFetchSiteIconPicksLargestDeclared(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><head>
			<link rel="icon" type="image/png" sizes="32x32" href="/icon-32.png">
			<link rel="apple-touch-icon" sizes="180x180" href="/apple.png">
			<link rel="manifest" href="/manifest.webmanifest">
			<link rel="mask-icon" href="/mask.svg" color="#000000">
		</head><body>site</body></html>`)
	})
	mux.HandleFunc("/manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		fmt.Fprint(w, `{"icons":[
			{"src":"/icon-192.png","sizes":"192x192","type":"image/png"},
			{"src":"/icon-512.png","sizes":"512x512","type":"image/png","purpose":"any maskable"},
			{"src":"/icon-mono.png","sizes":"512x512","type":"image/png","purpose":"monochrome"}
		]}`)
	})
	for path, size := range map[string]int{
		"/icon-32.png": 32, "/apple.png": 180,
		"/icon-192.png": 192, "/icon-512.png": 512, "/icon-mono.png": 512,
	} {
		data := pngBytes(t, solidIcon(size, color.RGBA{30, 120, 200, 255}))
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(data)
		})
	}
	ico := icoWithPNGEntry(t, pngBytes(t, solidIcon(64, color.RGBA{0, 0, 0, 255})), 64)
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(ico)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	fetcher := &siteIconFetcher{allowPrivate: true}
	img, source, err := fetcher.fetch(context.Background(), server.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds().Dx(); got != 512 {
		t.Errorf("icon edge = %d, want 512 (manifest icon)", got)
	}
	if !strings.HasSuffix(source, "/icon-512.png") {
		t.Errorf("source = %s, want the manifest 512 icon", source)
	}
}

// A site with no usable icon is an error the caller turns into a
// default-artwork fallback; creation itself never breaks.
func TestFetchSiteIconNoIconFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			fmt.Fprint(w, "<html><head><title>no icons</title></head></html>")
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	fetcher := &siteIconFetcher{allowPrivate: true}
	if _, _, err := fetcher.fetch(context.Background(), server.URL+"/"); err == nil {
		t.Error("site without icons succeeded, want error for fallback")
	}
}

// An SVG-only site falls back too: SVG is never rasterized.
func TestFetchSiteIconSVGOnlyFails(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><head><link rel="icon" type="image/svg+xml" href="/icon.svg"></head></html>`)
	})
	mux.HandleFunc("/icon.svg", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"></svg>`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	fetcher := &siteIconFetcher{allowPrivate: true}
	if _, _, err := fetcher.fetch(context.Background(), server.URL+"/"); err == nil {
		t.Error("SVG-only site succeeded, want error for fallback")
	}
}

// The production fetcher refuses loopback/private targets (SSRF
// guard), even when the project URL itself points at one.
func TestFetchSiteIconRefusesPrivateAddress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html></html>")
	}))
	defer server.Close()

	if _, _, err := FetchSiteIcon(context.Background(), server.URL+"/"); err == nil {
		t.Error("loopback site icon fetched, want SSRF refusal")
	}
}

// The scheme floor: https never downgrades to http, http may upgrade.
func TestCheckSchemeFloor(t *testing.T) {
	for _, tc := range []struct {
		floor, target string
		ok            bool
	}{
		{"https", "https://example.com/icon.png", true},
		{"https", "http://example.com/icon.png", false},
		{"http", "https://example.com/icon.png", true},
		{"http", "http://example.com/icon.png", true},
		{"https", "file:///etc/passwd", false},
		{"http", "ftp://example.com/icon.png", false},
	} {
		target, err := url.Parse(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkSchemeFloor(tc.floor, target); (err == nil) != tc.ok {
			t.Errorf("floor %s target %s: err=%v, want ok=%v", tc.floor, tc.target, err, tc.ok)
		}
	}
}

func TestParseIconSizes(t *testing.T) {
	for sizes, want := range map[string]int{
		"16x16 32x32 48x48": 48,
		"192x192":           192,
		"any":               0,
		"":                  0,
		"512x512":           512,
	} {
		if got := parseIconSizes(sizes); got != want {
			t.Errorf("parseIconSizes(%q) = %d, want %d", sizes, got, want)
		}
	}
}

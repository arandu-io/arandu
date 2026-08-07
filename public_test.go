package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arandu-io/framework/config"

	"github.com/arandu-io/arandu/public"
)

// The URLs nobody writes a link to and every client asks for anyway.
//
// A browser requests /favicon.ico on its own, and the layout links it by name;
// a crawler requests /robots.txt before anything else. Both used to answer 404,
// because the skeleton had the files on disk and no way to serve them: there is
// no document root here, so a file that is not embedded and routed does not
// exist.

// TestTheFixedPublicPathsAreServed asks the package what it embeds and then
// asks the application for it. The list is read rather than written down:
// public/ is where a project drops the next name the outside world already
// knows -- an apple-touch-icon, a security.txt -- and a test holding its own
// copy of the list would go red for a file that works.
func TestTheFixedPublicPathsAreServed(t *testing.T) {
	k := testKernel(t, config.EnvDev)

	names := public.Names()
	if len(names) == 0 {
		t.Fatal("public embeds nothing, so no fixed path is served")
	}

	for _, name := range names {
		path := "/" + name
		rec := httptest.NewRecorder()
		k.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code != http.StatusOK {
			t.Errorf("GET %s answered %d, want 200: the file is embedded but not routed", path, rec.Code)
			continue
		}
		// A body served with no type is a body the browser guesses at, and an
		// empty one is a 200 that shows nothing -- which is what a zero-byte
		// favicon looks like from here.
		if rec.Header().Get("Content-Type") == "" {
			t.Errorf("GET %s served no Content-Type", path)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s served an empty body", path)
		}
	}
}

// TestTheLayoutLinksAFaviconThatExists closes the loop the layout opens. It
// emits <link rel="icon" href="/favicon.ico">, and a page that asks for a file
// the application does not answer for is a 404 on every single request.
func TestTheLayoutLinksAFaviconThatExists(t *testing.T) {
	k := testKernel(t, config.EnvDev)

	page := httptest.NewRecorder()
	k.Handler().ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
	href := `href="/favicon.ico"`
	if !strings.Contains(page.Body.String(), href) {
		t.Skipf("the layout no longer links %s; nothing to close the loop on", href)
	}

	icon := httptest.NewRecorder()
	k.Handler().ServeHTTP(icon, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
	if icon.Code != http.StatusOK {
		t.Fatalf("the layout links /favicon.ico and the application answers %d", icon.Code)
	}
}

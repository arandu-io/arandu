package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arandu-io/framework/config"
)

// TestNoPageLoadsAScriptTheCSPWillRefuse.
//
// The response carries Content-Security-Policy: default-src 'self', so a
// <script> the browser will actually run is a same-origin one with a src. An
// inline block is refused outright, and so is a CDN -- which is the shape RULE
// 13 forbids and the shape a copied snippet arrives in.
//
// It checks the two things the CSP checks, and not a third: where the file
// lives is the project's business. The skeleton's pages load the embedded
// assets from /_arandu/assets/, an application that adds a script of its own
// serves it from its own route, and both are same-origin and both run.
func TestNoPageLoadsAScriptTheCSPWillRefuse(t *testing.T) {
	k := testKernel(t, config.EnvDev)

	rec := httptest.NewRecorder()
	k.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()

	found := false
	for rest := body; ; {
		i := strings.Index(rest, "<script")
		if i < 0 {
			break
		}
		rest = rest[i+len("<script"):]
		end := strings.Index(rest, ">")
		if end < 0 {
			break
		}
		tag := rest[:end]
		rest = rest[end:]
		found = true

		src, ok := attribute(tag, "src")
		if !ok {
			t.Errorf("the page carries an inline <script>, which the CSP refuses: %q", tag)
			continue
		}
		// One leading slash and no scheme: "//cdn.example.com/x.js" is a URL to
		// another host written to look like a path, and it is the one form that
		// slips past a check for "://".
		if !strings.HasPrefix(src, "/") || strings.HasPrefix(src, "//") || strings.Contains(src, "://") {
			t.Errorf("<script src=%q> is not same-origin, and the CSP is default-src 'self'", src)
		}
	}
	if !found {
		t.Error("the page loads no script at all: HTMX is what makes an interaction a fragment of HTML")
	}
}

// attribute pulls one double-quoted attribute out of a tag body.
func attribute(tag, name string) (string, bool) {
	i := strings.Index(tag, name+`="`)
	if i < 0 {
		return "", false
	}
	rest := tag[i+len(name)+2:]
	end := strings.Index(rest, `"`)
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}

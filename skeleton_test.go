package main

import (
	"encoding/binary"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// This file is the skeleton's test of itself, and it is the only one that does
// not travel: `aru new` deletes it right after it deletes .git, because both are
// the repository's furniture rather than the project's.
//
// The distinction is the whole reason it exists. Every other test here is a test
// of the running application -- a route answers, the layout wrapped the page,
// the probe reports the module that went down -- and those stay true, and stay
// worth keeping, after the owner has rewritten every page in the project. The
// checks below are of a different kind: they assert the CONTENT OF FILES WE
// SHIP. Whether the workflow says --strict, whether the toolchain pins a tool
// nobody downloads, whether the icon we committed is a real icon.
//
// Those files stop being ours the moment `aru new` finishes. Left in place they
// would fail an owner for adding --strict once their policies are open, for
// commenting their own CI in their own language, or for replacing the favicon
// with a PNG a browser is perfectly happy with -- and a test that goes red
// because somebody customized their own project is a test they delete. They
// delete the file, and the tests that mattered go with it.
//
// So a check belongs here when it is about a file the skeleton ships, and next
// to the application when it is about what the application does.

// The workflow is not this repository's private business. `aru new` clones the
// skeleton and deletes its history, so .github/workflows/ci.yml is the CI of
// every project made with this framework, from its first commit. The two
// properties below are what a file in that position has to have -- on the day it
// is copied.

const workflowPath = ".github/workflows/ci.yml"

func workflow(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatalf("reading %s: %v", workflowPath, err)
	}
	return string(body)
}

// TestTheGeneratedCIIsGreenOnADayOldProject.
//
// `aru doctor --strict` promotes every warning to an error, and one of the
// warnings is `policy-never-opened`: `aru make:module` writes a policy that
// denies every action, on purpose, and the doctor says so. Under --strict the
// first push of a project that has done nothing but generate a module fails,
// for a file the generator wrote and a decision the developer has not had the
// chance to make yet.
//
// The policy still denies by default -- that is the thesis and it does not move.
// What this pins is that the shipped CI does not turn an expected to-do into a
// build failure. Errors still fail: `aru doctor` exits non-zero on any of them.
func TestTheGeneratedCIIsGreenOnADayOldProject(t *testing.T) {
	body := workflow(t)

	ranDoctor := false
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || !strings.Contains(trimmed, "aru doctor") {
			continue
		}
		ranDoctor = true
		if strings.Contains(trimmed, "--strict") {
			t.Errorf("the shipped CI runs %q: a freshly generated module trips policy-never-opened, "+
				"so the first push of every new project would be red", trimmed)
		}
	}
	if !ranDoctor {
		t.Error("the workflow does not run `aru doctor`: the architecture rules would only hold where the type system reaches")
	}
}

// portugueseMarkers are function words that exist in Portuguese and not in
// English. The list is short and boring on purpose: it has to catch a comment
// somebody wrote in the language of the conversation, and never fire on an
// English one.
var portugueseMarkers = []string{
	"nao", "não", "sao", "são", "arquivo", "proposito", "propósito",
	"porque", "pela", "pelo", "tambem", "também", "entao", "então",
	"isso", "aqui", "uma", "quando", "onde", "tudo", "toda", "qualquer",
	"sempre", "nunca", "cada", "entre", "sobre", "fazer", "feito",
	"coisa", "linha", "nome", "erro", "dados", "que", "para",
}

// TestTheWorkflowIsWrittenInEnglish.
//
// RULE 6: Portuguese belongs to the conversation and to the decision documents.
// Everything that ships is English, and this workflow ships -- into the
// repository of a person who has no reason to read Portuguese, to explain why
// their build just failed.
//
// The check is scoped to this one file rather than to the tree, and it is in
// this file rather than beside the application, for the same reason: it is our
// rule about our source. The tree becomes the owner's own code the moment
// `aru new` finishes, and a skeleton that failed a Brazilian developer's build
// for commenting in Portuguese would be enforcing a rule that is ours, not
// theirs.
func TestTheWorkflowIsWrittenInEnglish(t *testing.T) {
	body := workflow(t)

	for _, marker := range portugueseMarkers {
		re := regexp.MustCompile(`(?i)(^|[^\p{L}])` + regexp.QuoteMeta(marker) + `($|[^\p{L}])`)
		for i, line := range strings.Split(body, "\n") {
			if re.MatchString(line) {
				t.Errorf("%s:%d is not English (%q): %s", workflowPath, i+1, marker, strings.TrimSpace(line))
			}
		}
	}
}

// arandu.toml pins the binaries `aru view:build` downloads, and every project
// made with `aru new` receives this exact file.
//
// It used to pin templ, with a comment saying the CLI fetches it. It does not:
// the view engine is kyse, which is code inside `aru` rather than a release on
// somebody's GitHub (ADR 0020). A pin for a tool nobody downloads is worse than
// no pin -- it is a version number people maintain, upgrade and argue about for
// a build step that does not exist.

// tools parses the [tools] table. The format is the subset `aru` reads: a
// section header and key = "value" lines.
func tools(t *testing.T) map[string]string {
	t.Helper()

	body, err := os.ReadFile("arandu.toml")
	if err != nil {
		t.Fatalf("reading arandu.toml: %v", err)
	}

	out := map[string]string{}
	section := ""
	for _, raw := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.Trim(line, "[]")
			continue
		}
		if section != "tools" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("arandu.toml: expected key = \"value\", got %q", line)
		}
		out[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"`)
	}
	return out
}

func TestTheToolchainPinsOnlyWhatIsDownloaded(t *testing.T) {
	pinned := tools(t)

	if version, found := pinned["templ"]; found {
		t.Errorf("arandu.toml still pins templ %q, and nothing downloads it: "+
			"the view engine is kyse, which ships inside `aru` (ADR 0020)", version)
	}
	if pinned["tailwindcss"] == "" {
		t.Error("arandu.toml does not pin tailwindcss, and it is the one binary `aru view:build` fetches")
	}
	for name := range pinned {
		if name != "tailwindcss" {
			t.Errorf("arandu.toml pins %q; `aru view:build` downloads tailwindcss and nothing else", name)
		}
	}
}

// TestTheToolchainCommentDoesNotPromiseATemplBuild: the pin was one half of the
// claim and the comment above it was the other. It said templ is a Go binary
// the CLI downloads, which sends the next person looking for a build step that
// does not exist. Every mention had to go, not only the key.
func TestTheToolchainCommentDoesNotPromiseATemplBuild(t *testing.T) {
	body, err := os.ReadFile("arandu.toml")
	if err != nil {
		t.Fatalf("reading arandu.toml: %v", err)
	}

	for i, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		// "templ" and not "templates": the word is the tool.
		for _, field := range strings.FieldsFunc(trimmed, func(r rune) bool {
			return !('a' <= r && r <= 'z') && !('A' <= r && r <= 'Z')
		}) {
			if strings.EqualFold(field, "templ") {
				t.Errorf("arandu.toml:%d still describes templ, and this project does not use it: %s", i+1, trimmed)
			}
		}
	}
}

// TestTheFaviconIsARealIcon: an empty file is served with 200 and shows nothing,
// which is indistinguishable from a working icon in every test that only checks
// the status. The skeleton shipped exactly that -- favicon.ico, zero bytes.
//
// The format is pinned here and nowhere else. What we commit has to be an .ico,
// because that is what the layout links and what every browser asks for by that
// name; what an owner later drops in its place is theirs, and browsers take a
// PNG under that name without complaining.
func TestTheFaviconIsARealIcon(t *testing.T) {
	body, err := os.ReadFile("public/favicon.ico")
	if err != nil {
		t.Fatalf("reading public/favicon.ico: %v", err)
	}
	if len(body) < 22 {
		t.Fatalf("public/favicon.ico is %d bytes: too short to be an icon", len(body))
	}
	// ICONDIR: two reserved bytes, type 1 (icon), then the number of images.
	if binary.LittleEndian.Uint16(body[0:2]) != 0 || binary.LittleEndian.Uint16(body[2:4]) != 1 {
		t.Fatal("public/favicon.ico does not start with an ICONDIR header")
	}
	count := binary.LittleEndian.Uint16(body[4:6])
	if count == 0 {
		t.Fatal("public/favicon.ico declares no images")
	}
	// Every declared image has to be inside the file, or a renderer reads past
	// the end and draws nothing.
	for i := 0; i < int(count); i++ {
		entry := 6 + i*16
		if entry+16 > len(body) {
			t.Fatalf("image %d has no directory entry", i)
		}
		length := binary.LittleEndian.Uint32(body[entry+8 : entry+12])
		offset := binary.LittleEndian.Uint32(body[entry+12 : entry+16])
		if length == 0 {
			t.Errorf("image %d is empty", i)
		}
		if int(offset)+int(length) > len(body) {
			t.Errorf("image %d claims %d bytes at %d, past the end of a %d byte file", i, length, offset, len(body))
		}
	}
}

// TestTheSkeletonShipsNoJavaScriptSource: the skeleton used to carry
// resources/js/app.js, which attached the CSRF header from a htmx:configRequest
// listener. Nothing embedded it, nothing served it and no layout referenced it,
// so it never ran -- and had it run it would have been a second answer to a
// question that already has one, since the token travels in hx-headers on
// <body> (RULE 9). It was deleted, and this is what keeps it deleted.
//
// It checks what we ship, not what an owner may write: resources/ is the input
// of `aru view:build`, which knows .kyse.go and .css, so a .js there is dead
// weight -- but it is the owner's dead weight to carry if they want it.
func TestTheSkeletonShipsNoJavaScriptSource(t *testing.T) {
	err := filepath.WalkDir("resources", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".js" {
			return nil
		}
		t.Errorf("%s is never built, embedded or served: `aru view:build` compiles .kyse.go and .css, "+
			"and the CSRF token travels in hx-headers on <body>", path)
		return nil
	})
	if err != nil {
		t.Fatalf("walking resources: %v", err)
	}
}

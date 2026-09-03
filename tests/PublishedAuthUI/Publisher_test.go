//go:build authuipublish

// Package publishedauthui_test proves the application the Auth UI publisher
// produces, which is not the application in this repository.
//
// The starter kit is published rather than imported: `go run
// github.com/arandu-io/ui@latest auth` writes controllers, views and mail
// templates into the project and leaves. So the skeleton alone cannot hold the
// symbols the published application has, and tests/NativeAuthSession sits
// behind the authui tag for exactly that reason -- it imports
// app/Http/Controllers/Auth, which does not exist until the command has run.
//
// What that leaves is a suite nothing builds. The tag hides it here, and here
// is the only place it was ever asked for, so a publisher that stopped writing
// a file, started writing one nobody expected, or produced code that no longer
// compiles would be found by the first person who ran the command rather than
// by a build.
//
// This suite is that build. It has a tag of its own because it is minutes
// rather than seconds: it publishes into a copy, compiles the views there, and
// runs the tagged suite under race inside it.
package publishedauthui_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arandu-io/arandu/tests"
)

// publisher is the module invoked, at the version a project would get.
//
// Unpinned, which is the same choice the shipped workflow makes for the CLI. A
// pin would keep this green forever against a publisher nobody runs any more;
// unpinned, the manifest below goes red on the day the published output changes
// -- which is the day somebody should be reading it.
const publisher = "github.com/arandu-io/ui@latest"

// published is every file the publisher adds.
//
// A list rather than a count, because "25 files appeared" is true of the right
// 25 and of any other 25. A screen that stops being written is missing from the
// tree; a file nobody expected is in the tree and not here.
var published = []string{
	"app/Http/Controllers/Auth/LoginController.go",
	"app/Http/Controllers/Auth/LoginController_handlers.go",
	"app/Http/Controllers/Auth/PasswordController.go",
	"app/Http/Controllers/Auth/RegisterController.go",
	"app/Http/Controllers/Auth/TwoFactorController.go",
	"app/Http/Controllers/Auth/page.go",
	"app/Http/Controllers/Auth/render.go",
	"app/Mail/PasswordReset.go",
	"app/Mail/VerifyEmail.go",
	"resources/views/auth/login.kyse.go",
	"resources/views/auth/passwords/confirm.kyse.go",
	"resources/views/auth/passwords/email.kyse.go",
	"resources/views/auth/passwords/reset.kyse.go",
	"resources/views/auth/register.kyse.go",
	"resources/views/auth/two-factor/challenge.kyse.go",
	"resources/views/auth/two-factor/recovery-codes.kyse.go",
	"resources/views/auth/two-factor/recovery.kyse.go",
	"resources/views/auth/two-factor/setup.kyse.go",
	"resources/views/auth/verify.kyse.go",
	"resources/views/mail/password-reset-text.kyse.go",
	"resources/views/mail/password-reset.kyse.go",
	"resources/views/mail/verify-email-text.kyse.go",
	"resources/views/mail/verify-email.kyse.go",
	"resources/views/partials/login_form.kyse.go",
	"resources/views/welcome.kyse.go",
}

// rewritten is every file the publisher replaces.
//
// Kept apart from the list above because the two failures read differently: a
// file that stops being written is a screen with no code, and one that stops
// being replaced is a screen still showing the skeleton's placeholder. Both
// compile, which is why neither is caught by building alone.
var rewritten = []string{
	"app/Http/Controllers/HomeController.go",
	"resources/views/home.kyse.go",
	"resources/views/layouts/app.kyse.go",
}

// TestThePublishedApplicationIsCompleteAndBuildable.
func TestThePublishedApplicationIsCompleteAndBuildable(t *testing.T) {
	root := tests.Root(t)
	project := checkout(t, root)

	before := tree(t, project)
	run(t, project, goTool(t), "run", publisher, "auth")
	after := tree(t, project)

	assertManifest(t, before, after)

	// The views are build output, so nothing compiles until they exist. Looked
	// up rather than assumed, because the failure without the command is a
	// missing identifier, which is the wrong thing to read at the wrong moment.
	aru, err := exec.LookPath("aru")
	if err != nil {
		t.Fatalf("aru is not on PATH, so the published views cannot be compiled: %v.\n"+
			"Install it with `go install github.com/arandu-io/aru@latest`.", err)
	}
	run(t, project, aru, "view:build")

	run(t, project, goTool(t), "build", "-tags", "authui", "./...")
	run(t, project, goTool(t), "test", "-race", "-count=1", "-tags", "authui", "./tests/NativeAuthSession/...")

	// The publisher adds no dependency, and that is what makes the command one
	// with nothing to undo. A go.mod it had edited would be a starter kit the
	// project cannot be rid of.
	for _, name := range []string{"go.mod", "go.sum"} {
		if before[name] != after[name] {
			t.Errorf("the publisher rewrote %s: publishing the starter kit is supposed to add no dependency", name)
		}
	}
}

// assertManifest compares what the publisher wrote with what it is expected to
// write, in both directions.
func assertManifest(t *testing.T, before, after map[string]string) {
	t.Helper()

	accounted := map[string]bool{}

	for _, path := range published {
		accounted[path] = true
		if _, found := before[path]; found {
			t.Errorf("%s is in the skeleton already, so publishing it proves nothing", path)
		}
		if _, found := after[path]; !found {
			t.Errorf("the publisher did not write %s: the screen it belongs to has no code", path)
		}
	}

	for _, path := range rewritten {
		accounted[path] = true
		if _, found := before[path]; !found {
			t.Errorf("%s is not in the skeleton, so nothing about it is being replaced", path)
			continue
		}
		if before[path] == after[path] {
			t.Errorf("the publisher left %s as the skeleton wrote it: the screen still shows the placeholder", path)
		}
	}

	for path, content := range after {
		if accounted[path] {
			continue
		}
		if _, found := before[path]; !found {
			t.Errorf("the publisher wrote %s, which nothing expected", path)
		} else if before[path] != content {
			t.Errorf("the publisher rewrote %s, which nothing expected", path)
		}
	}

	for path := range before {
		if _, found := after[path]; !found {
			t.Errorf("the publisher removed %s", path)
		}
	}
}

// checkout copies the committed tree into a directory of its own.
//
// Committed and not working, so the manifest describes what a project receives
// rather than what is half-written on this machine.
func checkout(t *testing.T, root string) string {
	t.Helper()

	project := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "skeleton.tar")
	run(t, root, "git", "archive", "--format=tar", "-o", archive, "HEAD")
	run(t, project, "tar", "-xf", archive)
	return project
}

// tree is every file under dir, by path, with a digest of its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()

	found := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		found[filepath.ToSlash(relative)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	return found
}

// goTool is the Go on PATH, resolved once so a failure names the lookup rather
// than the command that could not be started.
func goTool(t *testing.T) string {
	t.Helper()
	found, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("no Go toolchain on PATH: %v", err)
	}
	return found
}

// run executes one command in dir and fails with its whole output.
//
// The output is what a person needs: a build that breaks inside the published
// copy breaks for a reason written there and nowhere else.
func run(t *testing.T, dir, name string, args ...string) {
	t.Helper()

	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	// The workspace is off, so the copy is built against the versions its own
	// go.mod declares. With it on, this would prove the publisher against
	// whatever happens to be checked out beside this repository.
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s failed in %s: %v\n%s", name, strings.Join(args, " "), dir, err, output)
	}
	t.Logf("%s %s\n%s", name, strings.Join(args, " "), tail(string(output)))
}

// tail keeps the last lines of a command's output, which is where a Go
// toolchain puts the answer.
func tail(output string) string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return strings.Join(lines, "\n")
}

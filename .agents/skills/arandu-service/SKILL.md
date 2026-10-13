---
name: arandu-service
description: A long-running service inside an Arandu (Go) application -- a loop that owns its own timers and connections rather than answering a request: a camera or stream pipeline, an inference engine, a consumer of a feed, a fleet supervisor, a worker that is one replica of a cluster. Use when the request is to "run this all the time", "process the stream", "keep N connections open", "port this worker/daemon", "run as a replica behind an orchestrator", "the service needs the GPU", or when kernel.Background, Start, Close, Health or Diagnose is involved. It is not CRUD (arandu-module), not a job or a scheduled task (arandu-async), not a client of another system (arandu-integrations).
license: MIT
---

# A long-running service

## When to use

The work never finishes on its own: it opens connections, keeps them alive,
and reacts to what arrives on them until the process is asked to stop. No
entity, no table, no request starts it. If the work is "do X, retry until it
is done" it is a job; if it is "do X every night" it is a task -- both are
`arandu-async`. If it is "call Y and read the answer" it is a client --
`arandu-integrations`. This skill is for the loop that is the product.

## Before you start

- Read the optional interfaces in `github.com/arandu-io/hesape/foundation`:
  `Bootable`, `Background`, `Closable`, `Health` and `Diagnostic`. A service is
  a `foundation.Module` that implements the last five, and nothing else.
- Read a module of the framework that already runs a loop: the scheduler
  (`github.com/arandu-io/framework/scheduler`) and the outbox relay
  (`github.com/arandu-io/framework/events`). Both validate in `Boot`, run in
  `Start`, and stop when the context ends.
- Know where it runs. `aru serve` calls `Kernel.Run`, which boots every module
  and then calls `Start` on each `Background`. Every other command boots and
  never starts: `aru doctor`, `aru migrate`, `aru queue:work` do not run your
  loop, and must not.
- Decide the two halves of the boundary first: where the work comes from (a
  source) and where the results go (a sink). The service owns neither. Billing,
  tenancy, persistence and notification are the application's, on the other
  side of those two interfaces.

## Contracts and imports

| piece | contract |
| --- | --- |
| core | `app/Services/<name>/`: plain Go over the standard library. It imports nothing from `github.com/arandu-io/...`, and a test of its own fails the build when it does. This is what lets the loop be benchmarked and tested without booting an application |
| boundary | `app/Services/<name>/contract`: the `Source` the work comes from and the `Sink` the results go to, as interfaces. The application implements both |
| engine | anything expensive or hardware-bound sits behind an interface in the core, with a fake beside it, so the supervisor and the tests cannot tell which one they hold |
| adapter | `app/Modules/<name>/module.go`: the only file that imports both the core and the framework. It is a `foundation.Module` (`Name`, `Routes`) and implements `Bootable`, `Background`, `Closable`, `Health` and `Diagnostic` from `github.com/arandu-io/hesape/foundation` |
| `Boot(ctx) error` | validates and returns: binaries on PATH, files that must exist, a source that answers. It starts nothing |
| `Start(ctx) error` | runs the loop and blocks until `ctx` ends. A loop stopped because it was asked to stop returns nil, not `context.Canceled` |
| `Close(ctx) error` | releases what `Boot` and `Start` acquired, within the deadline on `ctx` |
| `Health(ctx) error`, `Diagnose(ctx) []string` | what `/_arandu/health` and the error page read: one error, or sentences a person can act on |
| configuration | a struct of the service's settings in `config/<name>.go`, a field on `config.Config` and a `load<Name>()` called from `config.Load`. Read once, at boot, never inside the loop |
| a machine calling it | `middleware.RequireToken` (`github.com/arandu-io/framework/http/middleware`) with a `TokenResolver` that answers the digest of the configured secret with a `Subject` of its own: an id naming the caller, the tenant, and only the `Actions` it may use |

## Procedure

1. **Write the core first, without the framework.** The loop, its supervisor
   and its engine live in `app/Services/<name>/` and import only the standard
   library and each other. Add the test that walks the package's imports and
   fails on `github.com/arandu-io/`.
2. **Name the boundary.** `contract.Source` and `contract.Sink` are
   interfaces in the core. A file, an HTTP feed or the orchestrator's API is
   a `Source` the application writes; a database, a webhook or a log is a
   `Sink`. An example implementation may live under `cmd/` or `tests/` -- it
   is never the default.
3. **Write the adapter.** `app/Modules/<name>/module.go` builds the core from a
   config struct, and splits the lifecycle: what can fail fast goes in `Boot`,
   the loop goes in `Start`, the release goes in `Close`. Nothing starts a
   goroutine before `Start` is called.
4. **Put the settings in `config/`.** One struct, one loader, environment
   names with the service's prefix. Values that are objects -- a dialer, an
   engine, a sink -- are built in `bootstrap/app.go`, not read from the
   environment.
5. **Register it in `bootstrap/app.go`.** Build the engine, the source and the
   sink there, hand them to the module's constructor, and add the module to
   `k.Register(...)`. That one list is what makes `aru serve` start it, the
   health endpoint ask it, and the doctor see it.
6. **Expose an HTTP surface only through the router.** Its routes are
   registered in `Routes`, as `arandu-http` and `arandu-api` describe. A
   second `http.Server` inside the service is a surface no tool can see.
7. **Guard machine callers with a token.** A `TokenResolver` over the secret
   in `config/`, behind `RequireToken`, on the routes a program calls. CORS,
   when a browser on another origin reads them, goes in the same group.

## Commands

- `aru serve` -- boots the application and starts every `Background` module.
- `aru doctor` -- the contracts, including that the module is registered.
- `aru skills:sync` -- brings this skill and its siblings in step with the skeleton.

There is no generator for a service yet: the files above are written by hand,
in the layout this skill names.

## Example

A service that reads from a source and hands each item to a sink, with the
token a machine caller presents:

```go compile
package example

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"

	"github.com/arandu-io/framework/http/middleware"
	"github.com/arandu-io/hesape/auth"
	"github.com/arandu-io/hesape/foundation"
	"github.com/arandu-io/hesape/routing"
)

// Source is where the work comes from. In a project it lives in the core's
// contract package, and the application implements it.
type Source interface {
	Next(ctx context.Context) (string, error)
}

// Sink is where a result goes. The service never decides what happens to it.
type Sink interface {
	Deliver(ctx context.Context, result string) error
}

// Stream is the adapter: the one type that knows both the loop and the
// framework.
type Stream struct {
	source Source
	sink   Sink
	ffmpeg string

	mu      sync.Mutex
	running bool
	last    error
}

var (
	_ foundation.Module     = (*Stream)(nil)
	_ foundation.Bootable   = (*Stream)(nil)
	_ foundation.Background = (*Stream)(nil)
	_ foundation.Closable   = (*Stream)(nil)
	_ foundation.Health     = (*Stream)(nil)
	_ foundation.Diagnostic = (*Stream)(nil)
)

// NewStream refuses a missing half of the boundary at construction.
func NewStream(source Source, sink Sink, ffmpeg string) (*Stream, error) {
	if source == nil || sink == nil {
		return nil, errors.New("stream: a source and a sink are required")
	}
	return &Stream{source: source, sink: sink, ffmpeg: ffmpeg}, nil
}

// Name is the module's stable slug.
func (s *Stream) Name() string { return "stream" }

// Routes registers nothing here; the HTTP surface is arandu-http's.
func (s *Stream) Routes(r *routing.Router) {}

// Boot validates what would make the loop fail, and starts nothing.
func (s *Stream) Boot(ctx context.Context) error {
	if _, err := exec.LookPath(s.ffmpeg); err != nil {
		return fmt.Errorf("stream: %s is not on PATH: %w", s.ffmpeg, err)
	}
	return nil
}

// Start runs until ctx ends. Stopping because it was asked to is success.
func (s *Stream) Start(ctx context.Context) error {
	s.setRunning(true)
	defer s.setRunning(false)
	for {
		item, err := s.source.Next(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			err = s.sink.Deliver(ctx, item)
		}
		if err != nil {
			s.record(err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
		}
	}
}

// Close releases what Boot and Start acquired. This one holds nothing.
func (s *Stream) Close(ctx context.Context) error { return nil }

// Health answers the health endpoint.
func (s *Stream) Health(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return errors.New("stream: the loop is not running")
	}
	return nil
}

// Diagnose is what the error page shows next to an unrelated failure.
func (s *Stream) Diagnose(ctx context.Context) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return nil
	}
	return []string{"stream: the last item failed: " + s.last.Error()}
}

func (s *Stream) setRunning(v bool) {
	s.mu.Lock()
	s.running = v
	s.mu.Unlock()
}

func (s *Stream) record(err error) {
	s.mu.Lock()
	s.last = err
	s.mu.Unlock()
}

// ServiceToken lets one other system call the service's routes. It is a
// TokenResolver for RequireToken, over a secret read from config/.
type ServiceToken struct {
	digest middleware.TokenDigest
	caller auth.Subject
	off    bool
}

var _ middleware.TokenResolver = ServiceToken{}

// NewServiceToken names the caller and what it may do. An empty secret
// refuses every token rather than accepting them.
func NewServiceToken(secret, tenant string) ServiceToken {
	return ServiceToken{
		digest: middleware.DigestToken(secret),
		caller: auth.Subject{
			ID:      "service:orchestrator",
			Tenant:  tenant,
			Actions: []auth.Action{"stream.sync"},
		},
		off: secret == "",
	}
}

// ResolveToken compares in constant time and answers the caller's subject.
func (t ServiceToken) ResolveToken(ctx context.Context, d middleware.TokenDigest) (auth.Subject, error) {
	if t.off || subtle.ConstantTimeCompare(d[:], t.digest[:]) != 1 {
		return auth.Subject{}, middleware.ErrUnknownToken
	}
	return t.caller, nil
}
```

## Do not

- Write a second `main` that builds the service by hand -- its own config
  loader, signal handling, logger and `http.Server`. That binary is invisible
  to `aru doctor`, the route list, the API document and the skills, and the
  application `aru new` wrote becomes an empty scaffold nobody deploys.
- Start a goroutine in a constructor or in `Boot`. `aru doctor` and every other
  command boot the application; only `aru serve` starts it.
- Read the environment inside the loop. Two cameras started a minute apart
  must not disagree about a setting.
- Put tenancy, billing or persistence in the core. They arrive through the
  `Sink` or leave through it.
- Write a session check for a machine caller. A program presents a token;
  `RequireToken` and a resolver are the guard.
- Use a scheduled task for the service's own timers. The supervisor owns them,
  and a second clock races the first.

## Extending it

A new source or sink is a new implementation of the interface, wired in
`bootstrap/app.go`; the core does not change. A new knob is a field in the
service's config struct and in its loader. A second engine is a second
implementation behind the same interface, chosen by configuration at boot.

## Wiring

In `bootstrap/app.go`, inside `Build`: build the engine, the source and the
sink from `cfg.<Name>`, hand them to the module's constructor, and add the
module to `k.Register(...)` beside the others. Return it in `App` when a
command or a test needs it. The token resolver goes on the route group that
the module's `Routes` registers.

One case changes `main.go`: an engine that must run on the process's main
thread. CUDA sessions of ONNX Runtime are one -- created off the main thread
they end in SIGSEGV. Go reaches that thread only through a
`runtime.LockOSThread()` called from an `init()` of the engine's package, and
`bootstrap.Dispatch` would otherwise hold it until the process exits. Give
`main.main` to the engine and run the application beside it:

```go
func main() {
	command, args := "serve", []string{}
	if len(os.Args) > 1 {
		command, args = os.Args[1], os.Args[2:]
	}
	if err := engine.Init(); err != nil { // refuses off the main thread
		log.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- bootstrap.Dispatch(command, args) }()
	engine.Serve(done) // blocks on the main thread until done receives
}
```

The application is still the one `bootstrap` composes. `Dispatch` takes a
command and its arguments and builds the application itself, so there is no
parameter to hand the engine through: `Build` asks the engine package for the
builder `Init` prepared, and that one handoff is the only package-level state
this skill accepts. `Limits` says why.

## Acceptance test

- The core: a test that fails when any package under `app/Services/<name>`
  imports `github.com/arandu-io/`.
- The loop: `Start` driven with the fake engine, a source that yields a fixed
  list and a sink that records, then the context cancelled -- every item
  delivered, and `Start` returns nil.
- The lifecycle: `Boot` refuses what is missing with a sentence that names it;
  `Health` fails before `Start` and passes during it; `Close` returns within
  its deadline.
- The wiring: a feature test that builds the application with `bootstrap.Build`
  and finds the module among the registered ones.
- The guard: a route behind `RequireToken` answers 401 without the token, with
  a wrong one and with an empty configured secret, and passes with the right
  one.

## Limits

There is no `make:service` generator and no service-shaped skeleton: the files
are written by hand and `aru new` still writes views a headless service does
not use. There is no framework contract for the main thread, which is why the
`main.go` above and its one handoff exist. Process metrics are gauges only --
no counter, no histogram, no labels beyond tenant -- so a service that needs
percentiles keeps a registry of its own in the core. Replicas have no identity
in the framework: N identical instances behind an orchestrator each receive
their share through the `Source`, and the `Locker` only makes a task run on one
replica, it does not divide work among them.

## Gates

Run them all, in this order, as `AGENTS.md` lists them:

```sh
export GOWORK=off
aru model:build --check
aru view:build
gofmt -l $(find . -name '*.go' -not -path '*/testdata/*' -not -name '*.kyse.go')
go vet ./...
bash tests/test-layout-guard.sh
go test -race ./...
go build ./...
aru doctor
```

<!-- arandu:begin custom -->
<!-- arandu:end custom -->

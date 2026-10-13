---
name: arandu-service
description: A service -- also called a cluster -- in an Arandu (Go) application. It is an API with the same MVC anatomy as any Arandu application (routes, controllers, requests, policies, services, models, resources) that runs as identical replicas, is called by machines with a token, and reads and writes a database another application owns and migrates. Use when the request is to "create a service", "create a cluster", "a worker API", "a replica behind the platform", "read the platform's tables", "port this worker", or when the database already exists and its migrations live elsewhere. Covers aru make:model without a migration, model.TableSpec over an existing table, RequireToken with a TokenResolver, SystemGrant for work without a request, and a long-running loop fed by services.
license: MIT
---

# A service (cluster)

## When to use

The application answers machines rather than people, runs as more than one
identical replica, and its tables belong to another application that creates
and migrates them. Everything else is an API, unchanged: a request goes route,
controller, request, policy, service, model, resource. If the application owns
its schema and people log into it, it is not a service -- start at
`arandu-feature`.

## Before you start

- Read `arandu-feature`, `arandu-http`, `arandu-api`, `arandu-policy` and
  `arandu-module`. A service uses all of them as they are; this skill only adds
  what differs.
- Find the application that owns the database and read its migrations for
  every table you will touch. That repository is where any change of shape
  starts.
- List the tables, which are read and which are written. That list is the
  database role this service connects with.
- Decide how replicas divide the work: a column the owner writes -- an instance
  assignment -- read with the replica's configured identity. The framework
  knows nothing about replicas, and does not need to.

## Contracts and imports

| piece | contract |
| --- | --- |
| route, controller, request, resource | `routes/web.go`, `app/Http/Controllers`, `app/Http/Requests`, `app/Http/Resources`, exactly as `arandu-http` and `arandu-api` describe |
| policy | `app/Policies`, as `arandu-policy` describes; its actions are the ones the machine caller's token carries |
| service | `app/Services/<n>Service.go`, as `arandu-module` describes: it orders the use case, opens the transaction and stores the event |
| model | `app/Models/<n>.go`, from `aru make:model` with no `-m`. Its `model.TableSpec` (`github.com/arandu-io/hesape/database/model`) names the existing table: `Name`, `PrimaryKey`, `KeyType`, `ManualKey` when whoever inserts writes the key, `NoTimestamps` or the timestamp column names, `TenantColumn`, or `Global` for a table every tenant shares |
| migrations | none. `database/migrations` stays empty and no deploy runs `aru migrate` |
| machine caller | `middleware.RequireToken` (`github.com/arandu-io/framework/http/middleware`) with a `TokenResolver` over the secret in `config/`, answering a `Subject` of its own: an id naming the caller, the tenant, and only the `Actions` it uses |
| work without a request | `security.SystemGrant(<action>, <tenant>)` with `//arandu:system-grant <reason>` on the same line; the tenant is the owner of the row in the database, never something the work carried in |
| events | `outbox.Store` in the transaction of the write. The owner's relay delivers them, because the outbox is a table and not the process that wrote it |
| replica | `config/<n>.go` holds the instance identity, read once at boot; every other setting is the same on every replica |
| a long-running loop | a core in `app/Services/<n>/` in plain Go, fed and drained by services through `Source` and `Sink` interfaces, wrapped by `app/Modules/<n>/module.go`, which implements `Bootable`, `Background`, `Closable`, `Health` and `Diagnostic` from `github.com/arandu-io/hesape/foundation` |

## Procedure

1. **Connect with a role of its own.** `SELECT` on what is read, `INSERT` or
   `UPDATE` on what is written, nothing else. The connection string goes in
   `config/database.go` like any other.
2. **Map the tables.** `aru make:model <n> --fields "..."` with no `-m`, the
   fields copied from the owner's migration, then the `TableSpec` adjusted to
   the table as it is, then `aru model:build`.
3. **Pin the schema.** CI migrates a database with the owner's migrations at a
   pinned version and runs this service's feature tests against it. A field
   with no column fails the build, not production.
4. **Build the use cases as an API does.** Policy, service, request,
   controller and resource, with their generators, completed inside the custom
   blocks.
5. **Register the routes.** `routes/web.go`, the group machines call behind
   `RequireToken`; liveness outside it. Paths that clients already call keep
   their exact form.
6. **Write the token resolver.** It compares the digest in constant time, and
   an empty secret refuses every token rather than accepting them.
7. **Add the loop, when there is one.** The core in plain Go; its `Source` and
   `Sink` implemented by services; the module validates in `Boot`, runs in
   `Start`, releases in `Close`, and is registered in `bootstrap.Build`.
8. **Ship one binary.** The Dockerfile builds `.` and runs `serve`.

## Commands

- `aru make:model <n> --fields "..."`, with no `-m`, and `aru model:build`
- `aru make:policy`, `aru make:service`, `aru make:request`, `aru make:controller`, `aru make:resource`
- `aru serve`, `aru doctor`, `aru skills:sync`

## Example

A model over a table another application owns, and the token a machine caller
presents:

```go compile
package example

import (
	"context"
	"crypto/subtle"
	"time"

	"github.com/arandu-io/framework/http/middleware"
	"github.com/arandu-io/hesape/auth"
	"github.com/arandu-io/hesape/database/model"
)

// EngineCamera is one row of engine_cameras. Another application creates
// and migrates the table; this service reads it and never changes its shape.
type EngineCamera struct {
	model.Model

	ID             string    `db:"id"`
	TenantID       string    `db:"tenant_id"`
	OrganizationID string    `db:"organization_id"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

// engineCameraTable maps the table as it is. ManualKey: the owner writes the
// id, so nothing here fills it.
var engineCameraTable = model.NewTable(model.TableSpec{
	Name:      "engine_cameras",
	New:       func() model.Entity { return new(EngineCamera) },
	ManualKey: true,
})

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
			ID:      "service:platform",
			Tenant:  tenant,
			Actions: []auth.Action{"cameras.view", "cameras.sync"},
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

- Write a migration, a production seeder or `aru migrate` in the service. A
  change of shape is a migration in the owner, first.
- Import the owner's `app/` packages. The contract between the two is the
  schema and the events in the outbox, not code.
- Put a query, a disk write or a call to the engine in a controller. The
  controller reads the input, calls a service and picks the answer.
- Read the tenant from a path, a query, a body or a header. It comes from the
  token's `Subject` or from the owner of the row.
- Answer a machine with a session, a login or a view. A program presents a
  token.
- Leave a diagnostics route open because the address is private.
- Write a second `main`, an `http.Server` or an environment reader outside
  `config/`. That binary is invisible to `aru doctor`, the route list and the
  API document.
- Start a goroutine in a constructor or in `Boot`. Only `aru serve` starts the
  loop.

## Extending it

A new table is a migration in the owner, then a model here in the same deploy
cycle. A new route is a controller, a request and a resource, as in any API. A
new caller is another resolver, or another `Subject`, with the narrowest
actions it needs. A new source or sink of the loop is a service implementing
the interface; the core does not change.

## Wiring

In `bootstrap/app.go`, inside `Build`: the database connection from `config/`,
the outbox over it, the services, the controllers in `routes.Deps`, the token
resolver on the route group that needs it, and the loop's module in
`k.Register(...)`. Return in `App` what a command or a test needs.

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

`Dispatch` takes a command and its arguments and builds the application
itself, so there is no parameter to hand the engine through: `Build` asks the
engine package for the builder `Init` prepared. That one handoff is the only
package-level state this skill accepts.

## Acceptance test

- The schema: the feature tests pass against a database migrated with the
  owner's migrations at the pinned version.
- The routes: every protected route answers 401 without a token, with a wrong
  one and with an empty configured secret, and passes with the right one;
  `aru routes` lists each with its controller.
- A write: the row and its event stored in one transaction, and a refused
  write storing neither.
- Work without a request: the row lands in the tenant of the record's owner,
  whatever the input said.
- The loop, when there is one: `Start` driven with a fake engine, a source
  that yields a fixed list and a sink that records, then the context
  cancelled -- every item delivered, and `Start` returns nil.
- The replicas: a row assigned to another instance is not processed here.

## Limits

There is no generator and no skeleton for a service: `aru new` still writes
views, session authentication and mail, which a service removes. There is no
framework contract for the main thread, which is why the `main.go` above and
its one handoff exist. Process metrics are gauges only -- no counter, no
histogram, no labels beyond tenant -- so a service that needs percentiles keeps
a registry of its own in the core. Replicas have no identity in the framework:
the identity is a configuration value and the assignment a column the owner
writes, and the `Locker` only makes a scheduled task run on one replica.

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

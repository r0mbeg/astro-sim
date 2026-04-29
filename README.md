# astro-sim

Real-time N-body gravitational simulation with a web-based visualizer.

The backend computes orbital mechanics using configurable numerical integrators; the frontend renders bodies and trails in the browser via Three.js and communicates with the server through a WebSocket/gRPC bridge.

```
Browser (Three.js)
      │  WebSocket JSON
      ▼
   gateway  (Go · net/http + gorilla/websocket)
      │  gRPC bidirectional stream
      ▼
 sim-service  (Go · gRPC)
      │  physics loop
      └─ Euler / Velocity Verlet / RK4
```

---

## Stack

| Layer | Technology |
|---|---|
| Frontend | HTML5 · Bootstrap 5 · Three.js (ES modules, no bundler) |
| API gateway | Go · `net/http` · gorilla/websocket · gRPC client |
| Simulation | Go · gRPC server · custom N-body physics engine |
| Proto contract | Protocol Buffers 3 · buf (lint + codegen) |
| Container | Docker Compose · nginx (frontend) · multi-stage builds |
| Tooling | Task · golangci-lint v2 · gofumpt · gci |

---

## Deployment

- [Docker Desktop](https://www.docker.com/products/docker-desktop/) (or Docker Engine + Compose plugin)
- [Task](https://taskfile.dev/#/installation) — task runner

For local development without Docker:

- Go ≥ 1.25
- `task install-buf && task proto:install-plugins` for proto codegen

---

## Quick start

```sh
task build   # build all Docker images
task up      # start containers in background
```

Open **http://localhost** in your browser.

Choose a preset (Binary Star / Solar System / Three Body) and click **▶ Start**.

---

## Task commands

```
task              # list all commands
task build        # docker compose build
task up           # docker compose up -d
task down         # docker compose down
task restart      # docker compose restart
task logs         # follow all service logs
task logs-sim     # follow sim-service logs
task logs-gateway # follow gateway logs
task ps           # container status

task proto:gen    # lint + regenerate Go code from sim.proto
task lint         # golangci-lint on all modules
task format       # gofumpt + gci (skips generated proto files)
task vet          # go vet on all modules
task test         # go test -race on all modules
```

---

## Architecture

### WebSocket protocol

The browser speaks JSON over WebSocket to the gateway. The gateway translates to/from the gRPC protobuf contract.

**Client → gateway** (commands):

```jsonc
{ "type": "create_session", "request_id": "req-1",
  "payload": { "settings": { "dt": 0.005, "state_hz": 30, "g": 6.674,
                              "softening": 2, "integrator": "VELOCITY_VERLET",
                              "collision_policy": "MERGE" },
               "initial_bodies": [...] } }

{ "type": "start",  "session_id": "…" }
{ "type": "pause",  "session_id": "…" }
{ "type": "stop",   "session_id": "…" }
{ "type": "update_settings", "session_id": "…", "payload": { "patch": { "dt": 0.001 } } }
{ "type": "add_body",    "session_id": "…", "payload": { "body": { … } } }
{ "type": "remove_body", "session_id": "…", "payload": { "body_id": "…" } }
```

**Gateway → client** (events):

```jsonc
{ "type": "session_created", "session_id": "…", "payload": { "status": "IDLE", "settings": {…} } }
{ "type": "ack",         "payload": { "request_id": "…", "message": "…" } }
{ "type": "world_state", "payload": { "tick": 42, "sim_time": 0.21, "status": "RUNNING",
                                      "bodies": [{ "id": "…", "pos": {"x":0,"y":0},
                                                   "vel": {"x":0,"y":0},
                                                   "mass": 1000, "radius": 8 }] } }
{ "type": "merge", "payload": { "left_body_id": "…", "right_body_id": "…",
                                 "merged_body": {…} } }
{ "type": "error", "payload": { "code": "VALIDATION", "message": "…", "fatal": false } }
```

### Physics

- **Integrators**: Euler (1st order), Velocity Verlet (2nd order, default), RK4 (4th order)
- **Gravity**: pairwise `F = G·m₁·m₂ / (r² + ε²)` with softening ε to prevent singularities
- **Collisions**: `MERGE` policy — mass conserved, velocity from momentum, radius = √(r₁² + r₂²)
- **Units**: simulation units; `pos`/`vel`/`radius` are world units, `dt` is simulation seconds

### Settings

| Parameter | Description | Default |
|---|---|---|
| `dt` | Physics time step (sim seconds) | `0.005` |
| `state_hz` | World-state broadcast rate | `30` |
| `G` | Gravitational constant | `6.674` |
| `softening` ε | Singularity guard distance | `2` |
| `integrator` | `EULER` / `VELOCITY_VERLET` / `RK4` | `VELOCITY_VERLET` |
| `collision_policy` | `MERGE` | `MERGE` |

---

## Project layout

```
astro-sim/
├── proto/               # Protobuf contract (buf module)
│   └── sim/v1/sim.proto
├── sim-service/         # gRPC simulation service (Go module)
│   ├── cmd/sim-service/
│   └── internal/
│       └── physics/     # N-body engine + tests
├── gateway/             # HTTP/WebSocket ↔ gRPC bridge (Go module)
│   ├── cmd/gateway/
│   └── internal/handler/
├── frontend/            # Static web client
│   ├── js/              # ES modules: ws · state · renderer · ui · main
│   ├── css/
│   ├── index.html
│   ├── nginx.conf
│   └── Dockerfile
├── docs/spec.md         # Project specification
├── Taskfile.yaml
├── docker-compose.yml
├── buf.gen.yaml         # buf code generation config
├── buf.work.yaml        # buf workspace
├── .golangci.yml        # golangci-lint config
└── go.work              # Go workspace (proto + sim-service + gateway)
```

---

## Development

### Rebuild a single service

```sh
docker compose build sim-service
docker compose up -d --no-deps sim-service
```

### Regenerate proto code

```sh
task proto:gen   # runs buf lint → buf generate
```

### Run tests

```sh
task test        # go test -race ./... on all modules
```

### Lint & format

```sh
task lint        # golangci-lint
task format      # gofumpt + gci
```

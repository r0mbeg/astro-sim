# Changelog

All notable changes to this project will be documented in this file.

---

## [0.1.0] — 2026-04-29

### Added

#### Infrastructure
- Multi-stage Docker builds (`FROM scratch`) for `sim-service` and `gateway`; `nginx:1.27-alpine` for `frontend`
- `docker-compose.yml` with three services: `sim-service` (gRPC, internal), `gateway` (HTTP/WS, internal), `frontend` (nginx, port 80)
- `Taskfile.yaml` replacing Makefile — tasks: `build`, `up`, `down`, `restart`, `logs`, `logs-sim`, `logs-gateway`, `ps`, `clean`, `proto:gen`, `lint`, `format`, `vet`, `test`
- Go workspace (`go.work`) covering three modules: `proto`, `sim-service`, `gateway`

#### Proto & tooling
- `proto/sim/v1/sim.proto` — full gRPC contract: `SimulationService.Connect` bidirectional stream, 7 commands, 5 events, `optional` fields in `SettingsPatch` for patch semantics
- `buf.work.yaml` + `proto/buf.yaml` + `buf.gen.yaml` — buf v1 for proto linting and Go code generation (replaces raw `protoc`)
- `.golangci.yml` — golangci-lint v2 config; generated proto files excluded; `cyclop.max-complexity = 20` for physics code
- `gofumpt` + `gci` for code formatting (run on `sim-service` and `gateway` only, skipping generated files)

#### sim-service
- `internal/physics/physics.go` — N-body physics engine:
  - Euler, Velocity Verlet, and RK4 integrators
  - Pairwise gravity with softening parameter ε: `a = G·m·r / (|r|² + ε²)^(3/2)`
  - `DetectAndMerge`: collision detection when `|rᵢⱼ| ≤ rᵢ + rⱼ`; `MERGE` policy conserves mass, momentum, and uses `√(r₁² + r₂²)` for the merged radius
- `internal/physics/physics_test.go` — 29 white-box tests covering all integrators, collision/merge correctness, energy/momentum conservation, cascading merges; all pass with `-race`
- `cmd/sim-service/main.go` — gRPC server with:
  - Session lifecycle: `IDLE → RUNNING → PAUSED/RUNNING → STOPPED`
  - Physics goroutine publishing `WorldState` at `state_hz` Hz
  - Goroutine-safe `stream.Send` via buffered channel + sender goroutine
  - ID-based diff for concurrent `AddBody`/`RemoveBody` mid-tick
  - Full input validation (`dt > 0`, `state_hz > 0`, `G ≥ 0`, `softening ≥ 0`, `mass > 0`)

#### gateway
- `internal/handler/handler.go` — WebSocket ↔ gRPC bridge:
  - JSON envelope protocol (`WSCommand` / `WSEvent`)
  - All 7 commands and 5 events converted between JSON and proto
  - `wsPump` goroutine for safe concurrent WebSocket writes (gorilla/websocket is not goroutine-safe)
  - Patch semantics preserved via pointer fields in `jsonSettingsPatch`
- `cmd/gateway/main.go` — HTTP server: `GET /health`, `GET /ws`, optional static file serving via `STATIC_DIR`; graceful shutdown with 10 s timeout

#### frontend
- `index.html` — Bootstrap 5 single-page app with importmap (no bundler):
  - Left sidebar: Session controls (New Session / Reset / Start / Pause / Stop), Settings with labels, Add Body with labels, Presets
  - Centre: Three.js canvas with pan (drag), zoom (scroll), reset view (double-click)
  - Right: event log with colour-coded entries
  - Top-right overlay: tick, sim_time, bodies, status, KE, PE, E, |p|
- `js/ws.js` — WebSocket manager with typed event emitter
- `js/state.js` — authoritative client-side simulation state (`applyWorldState`, `applyMerge`)
- `js/renderer.js` — Three.js 2D renderer:
  - `OrthographicCamera` (pan + zoom)
  - `CircleGeometry` bodies with colour palette
  - Trail rendering via `THREE.Line` (last 80 positions)
  - Velocity vectors via `THREE.ArrowHelper`
  - Starfield background (1 000 `THREE.Points`)
- `js/ui.js` — DOM management, preset definitions (Binary Star, Solar System, Three Body)
- `js/main.js` — entry point; auto-connects on load; `createSession` always reconnects to get a fresh gRPC stream (prevents blank-screen bug when switching presets); client-side energy computation (KE + PE + |p|)
- `nginx.conf` — serves static files, proxies `/ws` → `gateway:8080/ws` with WebSocket headers, `/health` passthrough

### Built-in presets

| Preset | Bodies | Integrator |
|---|---|---|
| Binary Star | 2 equal-mass stars in circular orbit | Velocity Verlet |
| Solar System | Sun + 3 planets in stable orbits | Velocity Verlet |
| Three Body | Equilateral triangle, equal masses | RK4 |

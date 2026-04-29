import { SimWS }       from './ws.js'
import { SimState }    from './state.js'
import { SimRenderer } from './renderer.js'
import { UI }          from './ui.js'

// Relative WS URL — nginx proxies /ws → gateway:8080/ws
const WS_URL = `ws://${location.host}/ws`

/**
 * Compute kinetic energy, potential energy, total energy, and total momentum
 * magnitude from the current body set.
 *
 * KE  = Σ  ½ · m · v²
 * PE  = Σᵢ<ⱼ  −G · mᵢ · mⱼ / √(rᵢⱼ² + ε²)   (same softening as physics engine)
 * |p| = |Σ  m·v|
 *
 * @param {Map<string, object>} bodies
 * @param {number} G
 * @param {number} softening
 */
function computeEnergy(bodies, G, softening) {
  const arr  = [...bodies.values()]
  const eps2 = softening * softening
  let ke = 0, pe = 0, px = 0, py = 0

  for (const b of arr) {
    const vx = b.vel?.x ?? 0
    const vy = b.vel?.y ?? 0
    ke += 0.5 * b.mass * (vx * vx + vy * vy)
    px += b.mass * vx
    py += b.mass * vy
  }

  for (let i = 0; i < arr.length; i++) {
    for (let j = i + 1; j < arr.length; j++) {
      const dx   = arr[j].pos.x - arr[i].pos.x
      const dy   = arr[j].pos.y - arr[i].pos.y
      const dist = Math.sqrt(dx * dx + dy * dy + eps2)
      pe -= G * arr[i].mass * arr[j].mass / dist
    }
  }

  return { ke, pe, total: ke + pe, momentum: Math.sqrt(px * px + py * py) }
}

export class App {
  #ws       = new SimWS()
  #state    = new SimState()
  #renderer = null
  #ui       = null

  init() {
    this.#renderer = new SimRenderer(document.getElementById('sim-canvas'))
    this.#ui = new UI(this)

    this.#ws.on('session_created', (msg) => this.#onSessionCreated(msg))
    this.#ws.on('world_state',     (msg) => this.#onWorldState(msg))
    this.#ws.on('merge',           (msg) => this.#onMerge(msg))
    this.#ws.on('ack',             (msg) => this.#onAck(msg))
    this.#ws.on('error',           (msg) => this.#onError(msg))
    this.#ws.on('close',           ()    => this.#onClose())

    // Auto-connect on startup
    this.#connect().catch((e) => this.#ui.log('error', `Auto-connect failed: ${e}`))
  }

  // ── Actions (called by UI) ─────────────────────────────────────────────────

  /**
   * Create a new session.
   * Always reconnects first so we get a fresh gRPC stream on sim-service —
   * this is what fixes the "switch preset → blank screen" bug.
   */
  async createSession(settings, bodies) {
    const s = settings ?? this.#ui.readSettings()
    const b = bodies   ?? []

    this.#ui.setStatusBadge('connecting')

    try {
      await this.#reconnect()
    } catch (e) {
      this.#ui.log('error', `Connection failed: ${e}`)
      this.#ui.setStatusBadge('disconnected')
      return
    }

    this.#state.reset()
    this.#state.applySettings(s)
    this.#renderer.clear()
    this.#renderer.resetView()
    this.#ui.setSessionActive(false)
    this.#ui.setStatusBadge('connected')
    this.#ui.log('session', 'Creating session…')
    this.#ws.send('create_session', null, { settings: s, initial_bodies: b })
  }

  /** Disconnect, clear canvas, reconnect — clean slate without a new session. */
  async resetSession() {
    this.#state.reset()
    this.#renderer.clear()
    this.#renderer.resetView()
    this.#ui.setSessionActive(false)
    this.#ui.resetOverlay()

    try {
      await this.#reconnect()
      this.#ui.setStatusBadge('connected')
      this.#ui.log('conn', 'Reset — ready for a new session')
    } catch (e) {
      this.#ui.log('error', `Reconnect failed: ${e}`)
      this.#ui.setStatusBadge('disconnected')
    }
  }

  start()  { this.#ws.send('start', this.#state.sessionId) }
  pause()  { this.#ws.send('pause', this.#state.sessionId) }
  stop()   { this.#ws.send('stop',  this.#state.sessionId) }

  toggleBodiesPanel() { this.#ui.toggleBodiesPanel() }

  applySettings() {
    const patch = this.#ui.readSettings()
    this.#state.applySettings(patch)
    this.#ws.send('update_settings', this.#state.sessionId, { patch })
    this.#ui.log('conn', 'Settings patch sent')
  }

  addBody(body) {
    const b = body ?? this.#ui.readBody()
    this.#ws.send('add_body', this.#state.sessionId, { body: b })
  }

  /** Load a preset: write settings to form, then create a fresh session. */
  loadPreset(preset) {
    this.#ui.writeSettings(preset.settings)
    this.createSession(preset.settings, preset.bodies)
  }

  // ── Internal connection helpers ────────────────────────────────────────────

  /** Connect for the first time (startup). */
  async #connect() {
    await this.#ws.connect(WS_URL)
    this.#ui.setStatusBadge('connected')
    this.#ui.log('conn', `Connected to ${WS_URL}`)
  }

  /**
   * Disconnect (if connected) and open a fresh WebSocket.
   * A fresh WS → fresh gRPC stream on gateway → fresh session runtime on sim-service.
   */
  async #reconnect() {
    if (this.#ws.connected) {
      this.#ws.disconnect()
      // Brief wait for the browser to actually close the socket
      await new Promise((r) => setTimeout(r, 80))
    }
    await this.#ws.connect(WS_URL)
  }

  // ── Gateway event handlers ─────────────────────────────────────────────────

  #onSessionCreated(msg) {
    this.#state.sessionId = msg.session_id   // in the outer WS envelope
    this.#state.status    = msg.payload?.status ?? 'IDLE'

    if (msg.payload?.settings) {
      this.#ui.writeSettings(msg.payload.settings)
      this.#state.applySettings(msg.payload.settings)
    }

    this.#ui.setSessionActive(true)
    this.#ui.setSimStatus(this.#state.status)
    this.#ui.log('session', `Session created: ${msg.session_id}`)

    document.getElementById('btn-start').disabled = false
    document.getElementById('btn-stop' ).disabled = false
  }

  #onWorldState(msg) {
    const p = msg.payload
    this.#state.applyWorldState(p)
    this.#renderer.update([...this.#state.bodies.values()])
    const energy = computeEnergy(this.#state.bodies, this.#state.G, this.#state.softening)
    this.#ui.updateOverlay(this.#state, energy)
    this.#ui.updateBodiesPanel(this.#state.bodies)
    this.#ui.setSimStatus(p.status)

    if (p.tick % 120 === 0) {
      this.#ui.log('world',
        `tick=${p.tick}  bodies=${p.bodies?.length ?? 0}  t=${p.sim_time?.toFixed(2)}s`)
    }
  }

  #onMerge(msg) {
    const p = msg.payload
    this.#state.applyMerge(p)
    this.#ui.log('merge',
      `Merge: ${p.left_body_id} + ${p.right_body_id} → ${p.merged_body?.id ?? '?'}`)
  }

  #onAck(msg) {
    const p = msg.payload
    this.#ui.log('ack', `ACK [${p.request_id}]: ${p.message}`)
  }

  #onError(msg) {
    const p = msg.payload
    this.#ui.log('error', `Error ${p.code}: ${p.message}${p.fatal ? ' (fatal)' : ''}`)
    if (p.fatal) {
      this.#ui.setSimStatus('STOPPED')
      this.#ui.setSessionActive(false)
    }
  }

  #onClose() {
    // Only update UI if this is an unexpected close (not a reconnect we initiated)
    if (!this.#ws.connected) {
      this.#ui.setStatusBadge('disconnected')
      this.#ui.setSessionActive(false)
    }
  }
}

const app = new App()
app.init()

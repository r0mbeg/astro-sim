/**
 * Built-in simulation presets.
 *
 * Settings use string integrator/collision_policy to match the gateway JSON schema.
 */
export const PRESETS = {
  binary: {
    label: 'Binary Star',
    settings: {
      dt: 0.005, state_hz: 30, g: 6.674, softening: 1.0,
      integrator: 'VELOCITY_VERLET', collision_policy: 'MERGE',
    },
    bodies: [
      { id: 'star-a', pos: { x: -50, y: 0 }, vel: { x: 0, y: -8 }, mass: 1000, radius: 8 },
      { id: 'star-b', pos: { x:  50, y: 0 }, vel: { x: 0, y:  8 }, mass: 1000, radius: 8 },
    ],
  },

  solar: {
    label: 'Solar System',
    settings: {
      dt: 0.005, state_hz: 30, g: 6.674, softening: 0.5,
      integrator: 'VELOCITY_VERLET', collision_policy: 'MERGE',
    },
    bodies: [
      { id: 'sun',     pos: { x:   0, y:  0 }, vel: { x: 0,     y:  0    }, mass: 10000, radius: 14 },
      { id: 'planet1', pos: { x:  80, y:  0 }, vel: { x: 0,     y: 28.9  }, mass: 10,    radius: 3  },
      { id: 'planet2', pos: { x: 130, y:  0 }, vel: { x: 0,     y: 22.6  }, mass: 15,    radius: 4  },
      { id: 'planet3', pos: { x: 190, y:  0 }, vel: { x: 0,     y: 18.7  }, mass: 8,     radius: 2.5},
    ],
  },

  three: {
    label: 'Three Body',
    settings: {
      dt: 0.002, state_hz: 30, g: 6.674, softening: 1.5,
      integrator: 'RK4', collision_policy: 'MERGE',
    },
    bodies: [
      { id: 'body-a', pos: { x:   0, y:  60 }, vel: { x: -10, y:  0    }, mass: 500, radius: 6 },
      { id: 'body-b', pos: { x:  52, y: -30 }, vel: { x:   5, y:  8.66 }, mass: 500, radius: 6 },
      { id: 'body-c', pos: { x: -52, y: -30 }, vel: { x:   5, y: -8.66 }, mass: 500, radius: 6 },
    ],
  },
}

/** Escape HTML special chars (for safely injecting text into innerHTML). */
function esc(s) {
  return String(s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
}

/**
 * Format a number compactly:
 *   |v| >= 1e5 or |v| < 0.01  → scientific notation (3 sig figs)
 *   otherwise                  → fixed (2 decimal places)
 */
function fmt(v) {
  if (v == null || !isFinite(v)) return '–'
  const a = Math.abs(v)
  if (a === 0) return '0'
  return (a >= 1e5 || (a < 0.01 && a > 0))
    ? v.toExponential(3)
    : v.toFixed(2)
}

const STATUS_BADGE_CLASS = {
  connected:   'bg-info',
  disconnected:'bg-secondary',
  IDLE:        'bg-primary',
  RUNNING:     'bg-success',
  PAUSED:      'bg-warning text-dark',
  STOPPED:     'bg-danger',
}

/** @param {string} id */
const el = (id) => document.getElementById(id)

/**
 * UI manages all DOM interactions and delegates actions to the App.
 */
export class UI {
  /** @type {import('./main.js').App} */
  #app

  constructor(app) {
    this.#app = app
    this.#bindButtons()
    this.#bindPresets()
  }

  // ── Read/write settings form ───────────────────────────────────────────────

  readSettings() {
    return {
      dt:               parseFloat(el('s-dt').value)   || 0.005,
      state_hz:         parseInt(el('s-hz').value, 10) || 30,
      g:                parseFloat(el('s-g').value),
      softening:        parseFloat(el('s-soft').value),
      integrator:       el('s-integrator').value,
      collision_policy: el('s-collision').value,
    }
  }

  /** @param {object} s — settings object from gateway (string integrator etc.) */
  writeSettings(s) {
    if (!s) return
    if (s.dt       != null) el('s-dt').value         = s.dt
    if (s.state_hz != null) el('s-hz').value         = s.state_hz
    if (s.g        != null) el('s-g').value          = s.g
    if (s.softening != null) el('s-soft').value      = s.softening
    if (s.integrator)        el('s-integrator').value = s.integrator
    if (s.collision_policy)  el('s-collision').value  = s.collision_policy
  }

  // ── Read body form ─────────────────────────────────────────────────────────

  readBody() {
    const id = el('b-id').value.trim()
    return {
      ...(id ? { id } : {}),
      pos:    { x: parseFloat(el('b-px').value) || 0, y: parseFloat(el('b-py').value) || 0 },
      vel:    { x: parseFloat(el('b-vx').value) || 0, y: parseFloat(el('b-vy').value) || 0 },
      mass:   parseFloat(el('b-mass').value)   || 1,
      radius: parseFloat(el('b-radius').value) || 1,
    }
  }

  // ── Button state ───────────────────────────────────────────────────────────

  setSessionActive(v) {
    el('btn-add-body').disabled        = !v
    el('btn-apply-settings').disabled  = !v
  }

  /** @param {string} status — e.g. "RUNNING" */
  setSimStatus(status) {
    const isRunning = status === 'RUNNING'
    const isPaused  = status === 'PAUSED'
    const isIdle    = status === 'IDLE'
    const isStopped = status === 'STOPPED'

    el('btn-start').disabled = isRunning || isStopped
    el('btn-pause').disabled = !isRunning
    el('btn-stop' ).disabled = isStopped

    el('ov-status').textContent = status.toLowerCase()
    this.setStatusBadge(status)

    // After stop, deactivate session-level controls
    if (isStopped) this.setSessionActive(false)
    // After start, make sure session-level controls are on
    if (isRunning || isPaused || isIdle) this.setSessionActive(true)
  }

  setStatusBadge(text) {
    const badge = el('status-badge')
    badge.textContent = text.toLowerCase()
    badge.className   = 'badge ' + (STATUS_BADGE_CLASS[text] ?? 'bg-secondary')
  }

  // ── Overlay ────────────────────────────────────────────────────────────────

  /**
   * @param {{ tick: number, simTime: number, bodies: Map }} state
   * @param {{ ke: number, pe: number, total: number, momentum: number }} energy
   */
  updateOverlay(state, energy) {
    el('ov-tick').textContent    = state.tick
    el('ov-simtime').textContent = state.simTime.toFixed(3)
    el('ov-bodies').textContent  = state.bodies.size

    if (energy) {
      el('ov-ke').textContent = fmt(energy.ke)
      el('ov-pe').textContent = fmt(energy.pe)
      el('ov-e' ).textContent = fmt(energy.total)
      el('ov-p' ).textContent = fmt(energy.momentum)
    }
  }

  // ── Overlay reset ──────────────────────────────────────────────────────────

  resetOverlay() {
    for (const id of ['ov-tick','ov-simtime','ov-bodies','ov-status',
                       'ov-ke','ov-pe','ov-e','ov-p']) {
      el(id).textContent = '–'
    }
  }

  // ── Event log ──────────────────────────────────────────────────────────────

  /**
   * @param {'conn'|'session'|'ack'|'merge'|'error'|'world'} type
   * @param {string} text
   */
  log(type, text) {
    const container = el('event-log')
    const div = document.createElement('div')
    div.className   = `log-entry ev-${type}`
    div.textContent = `[${new Date().toLocaleTimeString()}] ${text}`
    container.prepend(div)
    while (container.children.length > 300) container.removeChild(container.lastChild)
  }

  // ── Body inspector ─────────────────────────────────────────────────────────

  /**
   * Show or hide the body inspector panel.
   * @returns {boolean} new visibility state
   */
  toggleBodiesPanel() {
    const panel   = el('bodies-panel')
    const visible = panel.classList.contains('d-none')
    panel.classList.toggle('d-none', !visible)
    el('btn-toggle-bodies').classList.toggle('active', visible)
    return visible
  }

  /**
   * Refresh the body inspector table.
   * No-op when the panel is hidden (avoids unnecessary DOM churn).
   * @param {Map<string, object>} bodies
   */
  updateBodiesPanel(bodies) {
    // Always update the badge count in the navbar
    el('nav-body-count').textContent = bodies.size
    el('bp-count').textContent       = bodies.size

    // Skip table rebuild when panel is hidden
    if (el('bodies-panel').classList.contains('d-none')) return

    const rows = [...bodies.values()].map((b) => {
      const vx    = b.vel?.x ?? 0
      const vy    = b.vel?.y ?? 0
      const speed = Math.sqrt(vx * vx + vy * vy)
      const x     = b.pos?.x ?? 0
      const y     = b.pos?.y ?? 0

      return `<tr>
        <td class="ps-2 text-info">${esc(b.id)}</td>
        <td class="text-end">${fmt(x)}</td>
        <td class="text-end">${fmt(y)}</td>
        <td class="text-end">${fmt(vx)}</td>
        <td class="text-end">${fmt(vy)}</td>
        <td class="text-end text-warning">${fmt(speed)}</td>
        <td class="text-end">${fmt(b.mass)}</td>
        <td class="text-end pe-2">${fmt(b.radius)}</td>
      </tr>`
    }).join('')

    el('bodies-tbody').innerHTML = rows
  }

  // ── Internal ───────────────────────────────────────────────────────────────

  #bindButtons() {
    el('btn-create'        ).addEventListener('click', () => this.#app.createSession())
    el('btn-reset'         ).addEventListener('click', () => this.#app.resetSession())
    el('btn-start'         ).addEventListener('click', () => this.#app.start())
    el('btn-pause'         ).addEventListener('click', () => this.#app.pause())
    el('btn-stop'          ).addEventListener('click', () => this.#app.stop())
    el('btn-apply-settings').addEventListener('click', () => this.#app.applySettings())
    el('btn-add-body'      ).addEventListener('click', () => this.#app.addBody())
    el('btn-toggle-bodies' ).addEventListener('click', () => this.#app.toggleBodiesPanel())
    el('btn-close-bodies'  ).addEventListener('click', () => {
      el('bodies-panel').classList.add('d-none')
      el('btn-toggle-bodies').classList.remove('active')
    })
  }

  #bindPresets() {
    document.querySelectorAll('.preset-btn').forEach((btn) => {
      btn.addEventListener('click', () => {
        const preset = PRESETS[btn.dataset.preset]
        if (preset) this.#app.loadPreset(preset)
      })
    })
  }
}

import * as THREE from 'three'

const TRAIL_LEN     = 80    // positions kept per body
const BODY_SEGMENTS = 32
const MIN_RADIUS    = 2     // minimum visual radius in world units
const STAR_COUNT    = 1000

// Velocity arrow: arrow_length = clamp(|v| * VEL_SCALE, MIN_ARROW, MAX_ARROW)
const VEL_SCALE = 3
const MIN_ARROW = 4
const MAX_ARROW = 80

/** Color palette — cycles on body creation. */
const PALETTE = [
  0x4d96ff, 0xff6b6b, 0x6bcb77, 0xffd93d,
  0xc77dff, 0xff9f43, 0x00d2d3, 0xff6b9d,
  0xa8ff78, 0xf9ca24, 0x6c5ce7, 0xfd79a8,
]

/**
 * SimRenderer manages the Three.js scene for the 2-D N-body simulation.
 *
 * Coordinate system: world units from sim-service map 1:1 to camera units.
 * Initial zoom = 2 → camera shows ±(canvas/2/2) world units on each axis.
 */
export class SimRenderer {
  #canvas
  #renderer
  #scene
  #camera

  /**
   * @type {Map<string, {
   *   mesh:  THREE.Mesh,
   *   trail: THREE.Line,
   *   arrow: THREE.ArrowHelper,
   *   history: number[]
   * }>}
   */
  #bodies = new Map()
  #colorIdx = 0

  #zoom = 2
  #pan  = { x: 0, y: 0 }
  #drag = null

  #showVelocities = true

  constructor(canvas) {
    this.#canvas = canvas

    this.#renderer = new THREE.WebGLRenderer({ canvas, antialias: true })
    this.#renderer.setPixelRatio(window.devicePixelRatio)

    this.#scene = new THREE.Scene()
    this.#scene.background = new THREE.Color(0x000814)

    this.#camera = new THREE.OrthographicCamera(-1, 1, 1, -1, -1000, 1000)
    this.#camera.position.z = 10

    this.#addStarField()
    this.#listenResize()
    this.#listenPanZoom()
    this.resize()
    this.#loop()
  }

  // ── Public API ─────────────────────────────────────────────────────────────

  /**
   * Update the scene from the latest body list.
   * @param {object[]} bodies
   */
  update(bodies) {
    const alive = new Set()

    for (const body of bodies) {
      const id = body.id
      alive.add(id)

      if (!this.#bodies.has(id)) {
        this.#bodies.set(id, this.#makeEntry())
      }

      const entry = this.#bodies.get(id)
      const x = body.pos?.x ?? 0
      const y = body.pos?.y ?? 0
      const r = Math.max(MIN_RADIUS, body.radius ?? 1)

      // ── Body disk ──────────────────────────────────────────────────────
      entry.mesh.position.set(x, y, 0)
      entry.mesh.scale.setScalar(r)   // CircleGeometry(radius=1) × r

      // ── Trail ──────────────────────────────────────────────────────────
      entry.history.push(x, y, -0.5)
      if (entry.history.length > TRAIL_LEN * 3) {
        entry.history.splice(0, 3)
      }
      if (entry.history.length >= 6) {
        const arr = new Float32Array(entry.history)
        entry.trail.geometry.setAttribute(
          'position', new THREE.BufferAttribute(arr, 3),
        )
        entry.trail.geometry.setDrawRange(0, arr.length / 3)
      }

      // ── Velocity arrow ─────────────────────────────────────────────────
      const vx = body.vel?.x ?? 0
      const vy = body.vel?.y ?? 0
      const speed = Math.sqrt(vx * vx + vy * vy)

      if (this.#showVelocities && speed > 1e-6) {
        const dir = new THREE.Vector3(vx / speed, vy / speed, 0)
        const len = Math.max(MIN_ARROW, Math.min(speed * VEL_SCALE, MAX_ARROW))
        const headLen   = Math.max(len * 0.22, r * 0.6)
        const headWidth = headLen * 0.5

        entry.arrow.position.set(x, y, 0.5)   // slightly in front of trail
        entry.arrow.setDirection(dir)
        entry.arrow.setLength(len, headLen, headWidth)
        entry.arrow.visible = true
      } else {
        entry.arrow.visible = false
      }
    }

    // Remove bodies that disappeared
    for (const [id, entry] of this.#bodies) {
      if (!alive.has(id)) this.#removeEntry(id, entry)
    }
  }

  /** Remove all body objects from the scene. */
  clear() {
    for (const [id, entry] of this.#bodies) {
      this.#removeEntry(id, entry)
    }
    this.#bodies.clear()
    this.#colorIdx = 0
  }

  /** Reset camera pan and zoom. */
  resetView() {
    this.#zoom = 2
    this.#pan  = { x: 0, y: 0 }
    this.#updateCamera()
  }

  /** Toggle velocity arrow rendering on/off. */
  toggleVelocities() {
    this.#showVelocities = !this.#showVelocities
    if (!this.#showVelocities) {
      for (const [, e] of this.#bodies) e.arrow.visible = false
    }
    return this.#showVelocities
  }

  /** Call when the canvas container changes size. */
  resize() {
    const w = this.#canvas.clientWidth
    const h = this.#canvas.clientHeight
    if (w === 0 || h === 0) return
    this.#renderer.setSize(w, h, false)
    this.#updateCamera()
  }

  // ── Private ────────────────────────────────────────────────────────────────

  #makeEntry() {
    const color = PALETTE[this.#colorIdx++ % PALETTE.length]

    // Body disk
    const mesh = new THREE.Mesh(
      new THREE.CircleGeometry(1, BODY_SEGMENTS),
      new THREE.MeshBasicMaterial({ color }),
    )
    this.#scene.add(mesh)

    // Trail
    const trailGeo = new THREE.BufferGeometry()
    const trail = new THREE.Line(
      trailGeo,
      new THREE.LineBasicMaterial({ color, transparent: true, opacity: 0.28 }),
    )
    this.#scene.add(trail)

    // Velocity arrow (starts invisible until first update)
    const arrow = new THREE.ArrowHelper(
      new THREE.Vector3(1, 0, 0),
      new THREE.Vector3(0, 0, 0),
      1,
      color,
      0.3,
      0.15,
    )
    arrow.visible = false
    // Make the arrow slightly transparent
    arrow.line.material.transparent = true
    arrow.line.material.opacity     = 0.75
    arrow.cone.material.transparent = true
    arrow.cone.material.opacity     = 0.75
    this.#scene.add(arrow)

    return { mesh, trail, arrow, history: [] }
  }

  #removeEntry(id, entry) {
    this.#scene.remove(entry.mesh)
    this.#scene.remove(entry.trail)
    this.#scene.remove(entry.arrow)
    entry.mesh.geometry.dispose()
    entry.mesh.material.dispose()
    entry.trail.geometry.dispose()
    entry.trail.material.dispose()
    // ArrowHelper disposes internally
    this.#bodies.delete(id)
  }

  #addStarField() {
    const positions = new Float32Array(STAR_COUNT * 3)
    for (let i = 0; i < STAR_COUNT; i++) {
      positions[i * 3]     = (Math.random() - 0.5) * 6000
      positions[i * 3 + 1] = (Math.random() - 0.5) * 6000
      positions[i * 3 + 2] = -10
    }
    const geo = new THREE.BufferGeometry()
    geo.setAttribute('position', new THREE.BufferAttribute(positions, 3))
    this.#scene.add(new THREE.Points(
      geo,
      new THREE.PointsMaterial({ color: 0xffffff, size: 1.2, sizeAttenuation: false }),
    ))
  }

  #updateCamera() {
    const w  = this.#canvas.clientWidth
    const h  = this.#canvas.clientHeight
    const hw = (w / 2) / this.#zoom
    const hh = (h / 2) / this.#zoom
    this.#camera.left   = -hw + this.#pan.x
    this.#camera.right  =  hw + this.#pan.x
    this.#camera.top    =  hh + this.#pan.y
    this.#camera.bottom = -hh + this.#pan.y
    this.#camera.updateProjectionMatrix()
  }

  #listenResize() {
    new ResizeObserver(() => this.resize()).observe(this.#canvas.parentElement)
  }

  #listenPanZoom() {
    const el = this.#canvas

    el.addEventListener('wheel', (e) => {
      e.preventDefault()
      const factor = e.deltaY > 0 ? 0.9 : 1.1
      this.#zoom = Math.max(0.005, Math.min(500, this.#zoom * factor))
      this.#updateCamera()
    }, { passive: false })

    el.addEventListener('mousedown', (e) => {
      this.#drag = { sx: e.clientX, sy: e.clientY, px: this.#pan.x, py: this.#pan.y }
    })
    window.addEventListener('mousemove', (e) => {
      if (!this.#drag) return
      this.#pan.x = this.#drag.px - (e.clientX - this.#drag.sx) / this.#zoom
      this.#pan.y = this.#drag.py + (e.clientY - this.#drag.sy) / this.#zoom
      this.#updateCamera()
    })
    window.addEventListener('mouseup', () => { this.#drag = null })

    el.addEventListener('dblclick', () => this.resetView())
  }

  #loop() {
    requestAnimationFrame(() => this.#loop())
    this.#renderer.render(this.#scene, this.#camera)
  }
}

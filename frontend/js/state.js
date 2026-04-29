/**
 * SimState holds the authoritative client-side view of the simulation.
 * It is updated by incoming gateway events.
 */
export class SimState {
  /** @type {string|null} */
  sessionId = null

  /** @type {string} status string from gateway: IDLE | RUNNING | PAUSED | STOPPED */
  status = 'UNSPECIFIED'

  /** @type {Map<string, object>} body id → jsonBody */
  bodies = new Map()

  tick    = 0
  simTime = 0.0

  /** Physics constants needed for energy calculation. Updated from settings. */
  G         = 6.674
  softening = 1.0

  /**
   * Replace the body list with the incoming world_state payload.
   * @param {{ tick: number, sim_time: number, status: string, bodies: object[] }} ws
   */
  applyWorldState(ws) {
    this.tick    = ws.tick
    this.simTime = ws.sim_time
    this.status  = ws.status

    this.bodies = new Map()
    for (const b of ws.bodies ?? []) {
      this.bodies.set(b.id, b)
    }
  }

  /**
   * Apply a merge event before the next world_state arrives.
   * @param {{ right_body_id: string, merged_body: object }} ev
   */
  applyMerge(ev) {
    this.bodies.delete(ev.right_body_id)
    if (ev.merged_body) {
      this.bodies.set(ev.merged_body.id, ev.merged_body)
    }
  }

  /** Update G and softening from a settings object. */
  applySettings(s) {
    if (!s) return
    if (s.g        != null) this.G         = s.g
    if (s.softening != null) this.softening = s.softening
  }

  reset() {
    this.sessionId = null
    this.status    = 'UNSPECIFIED'
    this.bodies    = new Map()
    this.tick      = 0
    this.simTime   = 0.0
  }
}

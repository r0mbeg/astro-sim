/**
 * SimWS — lightweight WebSocket client with a typed event emitter.
 *
 * The gateway sends:
 *   { type, session_id, sent_at_unix_ms, payload }
 *
 * The gateway expects:
 *   { type, session_id?, request_id, sent_at_unix_ms, payload? }
 */
export class SimWS {
  /** @type {WebSocket|null} */
  #ws = null
  /** @type {Record<string, Function[]>} */
  #handlers = {}
  #reqCounter = 0

  get connected() {
    return this.#ws?.readyState === WebSocket.OPEN
  }

  /**
   * Open a WebSocket connection. Resolves when OPEN, rejects on error.
   * @param {string} url
   */
  connect(url) {
    return new Promise((resolve, reject) => {
      this.#ws = new WebSocket(url)

      this.#ws.onopen = () => resolve()

      this.#ws.onerror = (e) => reject(e)

      this.#ws.onclose = () => this.#emit('close', {})

      this.#ws.onmessage = (e) => {
        try {
          const msg = JSON.parse(e.data)
          this.#emit(msg.type, msg)
          this.#emit('*', msg)
        } catch (err) {
          console.error('[ws] parse error', err, e.data)
        }
      }
    })
  }

  /**
   * Send a command to the gateway.
   * @param {string}  type      — command type
   * @param {string|null} sessionId
   * @param {object|null} payload
   * @returns {string} request_id
   */
  send(type, sessionId, payload) {
    if (!this.connected) {
      console.warn('[ws] send called while not connected')
      return ''
    }
    const reqId = `req-${++this.#reqCounter}`
    const msg = { type, request_id: reqId, sent_at_unix_ms: Date.now() }
    if (sessionId) msg.session_id = sessionId
    if (payload)   msg.payload    = payload
    this.#ws.send(JSON.stringify(msg))
    return reqId
  }

  /**
   * Register an event handler. Returns an unsubscribe function.
   * Use '*' to receive every event.
   * @param {string}   event
   * @param {Function} handler
   */
  on(event, handler) {
    ;(this.#handlers[event] ??= []).push(handler)
    return () => {
      this.#handlers[event] = this.#handlers[event].filter((h) => h !== handler)
    }
  }

  disconnect() {
    this.#ws?.close()
    this.#ws = null
  }

  /** @param {string} event @param {*} data */
  #emit(event, data) {
    this.#handlers[event]?.forEach((h) => h(data))
  }
}

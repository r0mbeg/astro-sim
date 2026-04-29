// Package handler implements the WebSocket ↔ gRPC bridge.
//
// Protocol (client ↔ gateway):
//
//	Client sends JSON:  { "type": "<cmd>", "session_id": "…", "request_id": "…", "payload": {…} }
//	Gateway sends JSON: { "type": "<event>", "session_id": "…", "sent_at_unix_ms": N, "payload": {…} }
//
// Command types: create_session | start | pause | stop | update_settings | add_body | remove_body
// Event  types:  session_created | ack | world_state | merge | error
package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/grpc"

	simpb "astro-sim/proto/sim/v1"
)

// ---------------------------------------------------------------------------
// WebSocket upgrader
// ---------------------------------------------------------------------------

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	// Allow all origins for development; restrict in production.
	CheckOrigin: func(r *http.Request) bool { return true },
}

// ---------------------------------------------------------------------------
// Inbound JSON types  (client → gateway)
// ---------------------------------------------------------------------------

// WSCommand is the envelope for every message sent by the client.
type WSCommand struct {
	Type      string          `json:"type"`
	SessionID string          `json:"session_id,omitempty"`
	RequestID string          `json:"request_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type createSessionPayload struct {
	Settings      *jsonSettings `json:"settings,omitempty"`
	InitialBodies []jsonBody    `json:"initial_bodies,omitempty"`
}

type updateSettingsPayload struct {
	Patch *jsonSettingsPatch `json:"patch"`
}

type addBodyPayload struct {
	Body *jsonBody `json:"body"`
}

type removeBodyPayload struct {
	BodyID string `json:"body_id"`
}

// ---------------------------------------------------------------------------
// Outbound JSON types  (gateway → client)
// ---------------------------------------------------------------------------

// WSEvent is the envelope for every message sent to the client.
type WSEvent struct {
	Type         string      `json:"type"`
	SessionID    string      `json:"session_id,omitempty"`
	SentAtUnixMs int64       `json:"sent_at_unix_ms,omitempty"`
	Payload      interface{} `json:"payload,omitempty"`
}

type sessionCreatedPayload struct {
	RequestID string        `json:"request_id,omitempty"`
	Status    string        `json:"status"`
	Settings  *jsonSettings `json:"settings,omitempty"`
}

type ackPayload struct {
	RequestID string `json:"request_id"`
	Message   string `json:"message"`
}

type worldStatePayload struct {
	Tick    uint64     `json:"tick"`
	SimTime float64    `json:"sim_time"`
	Status  string     `json:"status"`
	Bodies  []jsonBody `json:"bodies"`
}

type mergePayload struct {
	Tick        uint64    `json:"tick"`
	LeftBodyID  string    `json:"left_body_id"`
	RightBodyID string    `json:"right_body_id"`
	MergedBody  *jsonBody `json:"merged_body,omitempty"`
}

type errorPayload struct {
	Code             string `json:"code"`
	Message          string `json:"message"`
	Fatal            bool   `json:"fatal"`
	RelatedRequestID string `json:"related_request_id,omitempty"`
}

// ---------------------------------------------------------------------------
// Shared JSON sub-types
// ---------------------------------------------------------------------------

type jsonVec2 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type jsonBody struct {
	ID     string    `json:"id,omitempty"`
	Pos    *jsonVec2 `json:"pos,omitempty"`
	Vel    *jsonVec2 `json:"vel,omitempty"`
	Mass   float64   `json:"mass"`
	Radius float64   `json:"radius"`
}

type jsonSettings struct {
	Dt              float64 `json:"dt"`
	StateHz         uint32  `json:"state_hz"`
	G               float64 `json:"g"`
	Softening       float64 `json:"softening"`
	Integrator      string  `json:"integrator"`
	CollisionPolicy string  `json:"collision_policy"`
}

// jsonSettingsPatch uses pointer fields so omitted JSON keys stay nil
// and are not forwarded as proto optional fields (patch semantics).
type jsonSettingsPatch struct {
	Dt              *float64 `json:"dt,omitempty"`
	StateHz         *uint32  `json:"state_hz,omitempty"`
	G               *float64 `json:"g,omitempty"`
	Softening       *float64 `json:"softening,omitempty"`
	Integrator      *string  `json:"integrator,omitempty"`
	CollisionPolicy *string  `json:"collision_policy,omitempty"`
}

// ---------------------------------------------------------------------------
// Enum string ↔ proto maps
// ---------------------------------------------------------------------------

var integratorToProto = map[string]simpb.Integrator{
	"EULER":           simpb.Integrator_INTEGRATOR_EULER,
	"VELOCITY_VERLET": simpb.Integrator_INTEGRATOR_VELOCITY_VERLET,
	"RK4":             simpb.Integrator_INTEGRATOR_RK4,
}

var integratorToString = map[simpb.Integrator]string{
	simpb.Integrator_INTEGRATOR_UNSPECIFIED:     "UNSPECIFIED",
	simpb.Integrator_INTEGRATOR_EULER:           "EULER",
	simpb.Integrator_INTEGRATOR_VELOCITY_VERLET: "VELOCITY_VERLET",
	simpb.Integrator_INTEGRATOR_RK4:             "RK4",
}

var collisionPolicyToProto = map[string]simpb.CollisionPolicy{
	"MERGE": simpb.CollisionPolicy_COLLISION_POLICY_MERGE,
}

var collisionPolicyToString = map[simpb.CollisionPolicy]string{
	simpb.CollisionPolicy_COLLISION_POLICY_UNSPECIFIED: "UNSPECIFIED",
	simpb.CollisionPolicy_COLLISION_POLICY_MERGE:       "MERGE",
}

var statusToString = map[simpb.SimulationStatus]string{
	simpb.SimulationStatus_SIMULATION_STATUS_UNSPECIFIED: "UNSPECIFIED",
	simpb.SimulationStatus_SIMULATION_STATUS_IDLE:        "IDLE",
	simpb.SimulationStatus_SIMULATION_STATUS_RUNNING:     "RUNNING",
	simpb.SimulationStatus_SIMULATION_STATUS_PAUSED:      "PAUSED",
	simpb.SimulationStatus_SIMULATION_STATUS_STOPPED:     "STOPPED",
}

var errorCodeToString = map[simpb.ErrorCode]string{
	simpb.ErrorCode_ERROR_CODE_UNSPECIFIED:   "UNSPECIFIED",
	simpb.ErrorCode_ERROR_CODE_VALIDATION:    "VALIDATION",
	simpb.ErrorCode_ERROR_CODE_NOT_FOUND:     "NOT_FOUND",
	simpb.ErrorCode_ERROR_CODE_INVALID_STATE: "INVALID_STATE",
	simpb.ErrorCode_ERROR_CODE_INTERNAL:      "INTERNAL",
	simpb.ErrorCode_ERROR_CODE_CONFLICT:      "CONFLICT",
}

// ---------------------------------------------------------------------------
// JSON → proto conversions  (inbound)
// ---------------------------------------------------------------------------

func jsonVec2ToProto(v *jsonVec2) *simpb.Vec2 {
	if v == nil {
		return nil
	}
	return &simpb.Vec2{X: v.X, Y: v.Y}
}

func jsonBodyToProto(b *jsonBody) *simpb.Body {
	if b == nil {
		return nil
	}
	return &simpb.Body{
		Id:     b.ID,
		Pos:    jsonVec2ToProto(b.Pos),
		Vel:    jsonVec2ToProto(b.Vel),
		Mass:   b.Mass,
		Radius: b.Radius,
	}
}

func jsonSettingsToProto(s *jsonSettings) *simpb.Settings {
	if s == nil {
		return nil
	}
	return &simpb.Settings{
		Dt:              s.Dt,
		StateHz:         s.StateHz,
		G:               s.G,
		Softening:       s.Softening,
		Integrator:      integratorToProto[s.Integrator],
		CollisionPolicy: collisionPolicyToProto[s.CollisionPolicy],
	}
}

func jsonPatchToProto(p *jsonSettingsPatch) *simpb.SettingsPatch {
	if p == nil {
		return nil
	}
	out := &simpb.SettingsPatch{}
	if p.Dt != nil {
		out.Dt = p.Dt
	}
	if p.StateHz != nil {
		out.StateHz = p.StateHz
	}
	if p.G != nil {
		out.G = p.G
	}
	if p.Softening != nil {
		out.Softening = p.Softening
	}
	if p.Integrator != nil {
		v := integratorToProto[*p.Integrator]
		out.Integrator = &v
	}
	if p.CollisionPolicy != nil {
		v := collisionPolicyToProto[*p.CollisionPolicy]
		out.CollisionPolicy = &v
	}
	return out
}

// wsCommandToProto converts an inbound JSON command to a proto ClientCommand.
func wsCommandToProto(cmd *WSCommand) (*simpb.ClientCommand, error) {
	out := &simpb.ClientCommand{
		SessionId:    cmd.SessionID,
		RequestId:    cmd.RequestID,
		SentAtUnixMs: time.Now().UnixMilli(),
	}

	switch cmd.Type {
	case "create_session":
		var p createSessionPayload
		if len(cmd.Payload) > 0 {
			if err := json.Unmarshal(cmd.Payload, &p); err != nil {
				return nil, fmt.Errorf("create_session payload: %w", err)
			}
		}
		bodies := make([]*simpb.Body, len(p.InitialBodies))
		for i, b := range p.InitialBodies {
			b := b // capture
			bodies[i] = jsonBodyToProto(&b)
		}
		out.Command = &simpb.ClientCommand_CreateSession{
			CreateSession: &simpb.CreateSessionCommand{
				Settings:      jsonSettingsToProto(p.Settings),
				InitialBodies: bodies,
			},
		}

	case "start":
		out.Command = &simpb.ClientCommand_Start{Start: &simpb.StartCommand{}}

	case "pause":
		out.Command = &simpb.ClientCommand_Pause{Pause: &simpb.PauseCommand{}}

	case "stop":
		out.Command = &simpb.ClientCommand_Stop{Stop: &simpb.StopCommand{}}

	case "update_settings":
		var p updateSettingsPayload
		if err := json.Unmarshal(cmd.Payload, &p); err != nil {
			return nil, fmt.Errorf("update_settings payload: %w", err)
		}
		if p.Patch == nil {
			return nil, fmt.Errorf("update_settings: patch is required")
		}
		out.Command = &simpb.ClientCommand_UpdateSettings{
			UpdateSettings: &simpb.UpdateSettingsCommand{
				Patch: jsonPatchToProto(p.Patch),
			},
		}

	case "add_body":
		var p addBodyPayload
		if err := json.Unmarshal(cmd.Payload, &p); err != nil {
			return nil, fmt.Errorf("add_body payload: %w", err)
		}
		out.Command = &simpb.ClientCommand_AddBody{
			AddBody: &simpb.AddBodyCommand{Body: jsonBodyToProto(p.Body)},
		}

	case "remove_body":
		var p removeBodyPayload
		if err := json.Unmarshal(cmd.Payload, &p); err != nil {
			return nil, fmt.Errorf("remove_body payload: %w", err)
		}
		out.Command = &simpb.ClientCommand_RemoveBody{
			RemoveBody: &simpb.RemoveBodyCommand{BodyId: p.BodyID},
		}

	default:
		return nil, fmt.Errorf("unknown command type %q", cmd.Type)
	}

	return out, nil
}

// ---------------------------------------------------------------------------
// proto → JSON conversions  (outbound)
// ---------------------------------------------------------------------------

func protoVec2ToJSON(v *simpb.Vec2) *jsonVec2 {
	if v == nil {
		return nil
	}
	return &jsonVec2{X: v.X, Y: v.Y}
}

func protoBodyToJSON(b *simpb.Body) jsonBody {
	if b == nil {
		return jsonBody{}
	}
	return jsonBody{
		ID:     b.Id,
		Pos:    protoVec2ToJSON(b.Pos),
		Vel:    protoVec2ToJSON(b.Vel),
		Mass:   b.Mass,
		Radius: b.Radius,
	}
}

func protoSettingsToJSON(s *simpb.Settings) *jsonSettings {
	if s == nil {
		return nil
	}
	return &jsonSettings{
		Dt:              s.Dt,
		StateHz:         s.StateHz,
		G:               s.G,
		Softening:       s.Softening,
		Integrator:      integratorToString[s.Integrator],
		CollisionPolicy: collisionPolicyToString[s.CollisionPolicy],
	}
}

// protoToWSEvent converts a gRPC ServerMessage to an outbound WSEvent.
func protoToWSEvent(msg *simpb.ServerMessage) (*WSEvent, error) {
	ev := &WSEvent{
		SessionID:    msg.SessionId,
		SentAtUnixMs: msg.SentAtUnixMs,
	}

	switch e := msg.Event.(type) {
	case *simpb.ServerMessage_SessionCreated:
		sc := e.SessionCreated
		ev.Type = "session_created"
		ev.Payload = sessionCreatedPayload{
			RequestID: sc.RequestId,
			Status:    statusToString[sc.Status],
			Settings:  protoSettingsToJSON(sc.Settings),
		}

	case *simpb.ServerMessage_Ack:
		ev.Type = "ack"
		ev.Payload = ackPayload{
			RequestID: e.Ack.RequestId,
			Message:   e.Ack.Message,
		}

	case *simpb.ServerMessage_WorldState:
		ws := e.WorldState
		ev.Type = "world_state"
		bodies := make([]jsonBody, len(ws.Bodies))
		for i, b := range ws.Bodies {
			bodies[i] = protoBodyToJSON(b)
		}
		ev.Payload = worldStatePayload{
			Tick:    ws.Tick,
			SimTime: ws.SimTime,
			Status:  statusToString[ws.Status],
			Bodies:  bodies,
		}

	case *simpb.ServerMessage_Merge:
		me := e.Merge
		ev.Type = "merge"
		merged := protoBodyToJSON(me.MergedBody)
		ev.Payload = mergePayload{
			Tick:        me.Tick,
			LeftBodyID:  me.LeftBodyId,
			RightBodyID: me.RightBodyId,
			MergedBody:  &merged,
		}

	case *simpb.ServerMessage_Error:
		ee := e.Error
		ev.Type = "error"
		ev.Payload = errorPayload{
			Code:             errorCodeToString[ee.Code],
			Message:          ee.Message,
			Fatal:            ee.Fatal,
			RelatedRequestID: ee.RelatedRequestId,
		}

	default:
		return nil, fmt.Errorf("unhandled event type %T", msg.Event)
	}

	return ev, nil
}

// ---------------------------------------------------------------------------
// WebSocket write pump
// ---------------------------------------------------------------------------

// wsPump serialises all WebSocket writes through a single goroutine.
// gorilla/websocket is NOT goroutine-safe for concurrent writes.
type wsPump struct {
	ch chan []byte
}

func newWsPump(buf int) *wsPump { return &wsPump{ch: make(chan []byte, buf)} }

// run blocks until ctx is done or a write error occurs.
// It sends a close frame before returning.
func (p *wsPump) run(ctx context.Context, conn *websocket.Conn, cancel context.CancelFunc) {
	defer func() {
		deadline := time.Now().Add(time.Second)
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			deadline,
		)
	}()

	for {
		select {
		case data := <-p.ch:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				log.Printf("gateway: ws write error: %v", err)
				cancel()
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// send encodes v as JSON and queues it for writing.
// Drops silently if ctx is done or the buffer is full.
func (p *wsPump) send(ctx context.Context, v interface{}) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("gateway: marshal error: %v", err)
		return
	}
	select {
	case p.ch <- data:
	case <-ctx.Done():
	}
}

// sendError queues an error event to the client.
func (p *wsPump) sendError(ctx context.Context, code, message, requestID string) {
	p.send(ctx, WSEvent{
		Type: "error",
		Payload: errorPayload{
			Code:             code,
			Message:          message,
			RelatedRequestID: requestID,
		},
	})
}

// ---------------------------------------------------------------------------
// Handler
// ---------------------------------------------------------------------------

// Handle upgrades the HTTP request to a WebSocket connection and bridges it
// to a gRPC bidirectional stream on sim-service.
//
// Lifecycle:
//  1. HTTP → WebSocket upgrade
//  2. Open gRPC Connect stream
//  3. ws-reader goroutine: WS JSON → proto → gRPC Send
//  4. ws-writer goroutine: serialises all WebSocket writes
//  5. Main goroutine: gRPC Recv → proto → WS JSON
//  6. Any side closing (WS disconnect, gRPC stream end) cancels the context
//     and triggers clean shutdown of all goroutines.
func Handle(w http.ResponseWriter, r *http.Request, grpcConn *grpc.ClientConn) {
	wsConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("gateway: ws upgrade: %v", err)
		return
	}
	defer wsConn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Open gRPC stream.
	client := simpb.NewSimulationServiceClient(grpcConn)
	stream, err := client.Connect(ctx)
	if err != nil {
		log.Printf("gateway: grpc connect: %v", err)
		return
	}

	pump := newWsPump(128)

	// Writer goroutine.
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		pump.run(ctx, wsConn, cancel)
	}()

	// ws-reader goroutine: reads JSON commands from the browser, forwards to gRPC.
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer cancel() // ensure main loop exits when browser disconnects

		for {
			_, data, err := wsConn.ReadMessage()
			if err != nil {
				if !websocket.IsCloseError(err,
					websocket.CloseNormalClosure,
					websocket.CloseGoingAway,
					websocket.CloseNoStatusReceived,
				) {
					log.Printf("gateway: ws read: %v", err)
				}
				return
			}

			var cmd WSCommand
			if err := json.Unmarshal(data, &cmd); err != nil {
				pump.sendError(ctx, "VALIDATION", fmt.Sprintf("invalid JSON: %v", err), "")
				continue
			}

			protoCmd, err := wsCommandToProto(&cmd)
			if err != nil {
				pump.sendError(ctx, "VALIDATION", err.Error(), cmd.RequestID)
				continue
			}

			if err := stream.Send(protoCmd); err != nil {
				log.Printf("gateway: grpc send: %v", err)
				return
			}
		}
	}()

	// Main loop: receives gRPC events and forwards to WebSocket.
	for {
		msg, err := stream.Recv()
		if err != nil {
			if err != io.EOF {
				log.Printf("gateway: grpc recv: %v", err)
			}
			break
		}

		event, err := protoToWSEvent(msg)
		if err != nil {
			log.Printf("gateway: convert server message: %v", err)
			continue
		}

		pump.send(ctx, event)
	}

	// Tear down: signal the gRPC stream we are done sending, then wait for
	// both goroutines to finish.
	_ = stream.CloseSend()
	cancel()

	<-readerDone
	<-writerDone
}

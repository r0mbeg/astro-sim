package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc"

	simpb "astro-sim/proto/sim/v1"
	"astro-sim/sim-service/internal/physics"
)

// ---------------------------------------------------------------------------
// Validation helpers
// ---------------------------------------------------------------------------

// validateSettings checks Settings against the spec validation rules.
// UNSPECIFIED enum values are replaced with defaults in-place.
// Returns a non-empty error description string on failure.
func validateSettings(s *simpb.Settings) string {
	if s == nil {
		return "settings are required"
	}
	if s.Dt <= 0 {
		return "dt must be > 0"
	}
	if s.StateHz == 0 {
		return "state_hz must be > 0"
	}
	if s.G < 0 {
		return "g must be >= 0"
	}
	if s.Softening < 0 {
		return "softening must be >= 0"
	}
	if s.Integrator == simpb.Integrator_INTEGRATOR_UNSPECIFIED {
		s.Integrator = simpb.Integrator_INTEGRATOR_VELOCITY_VERLET
	}
	if s.CollisionPolicy == simpb.CollisionPolicy_COLLISION_POLICY_UNSPECIFIED {
		s.CollisionPolicy = simpb.CollisionPolicy_COLLISION_POLICY_MERGE
	}
	return ""
}

// validateBody checks a Body before adding it to the simulation.
// A missing vel is normalised to (0,0) in-place; a missing pos is an error.
// Returns a non-empty error description string on failure.
func validateBody(b *simpb.Body) string {
	if b == nil {
		return "body is required"
	}
	if b.Pos == nil {
		return "body.pos is required"
	}
	if b.Mass <= 0 {
		return "body.mass must be > 0"
	}
	if b.Radius < 0 {
		return "body.radius must be >= 0"
	}
	if b.Vel == nil {
		b.Vel = &simpb.Vec2{}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Settings helpers
// ---------------------------------------------------------------------------

func defaultSettings() *simpb.Settings {
	return &simpb.Settings{
		Dt:              0.01,
		StateHz:         30,
		G:               1.0,
		Softening:       0.001,
		Integrator:      simpb.Integrator_INTEGRATOR_VELOCITY_VERLET,
		CollisionPolicy: simpb.CollisionPolicy_COLLISION_POLICY_MERGE,
	}
}

func cloneSettings(in *simpb.Settings) *simpb.Settings {
	if in == nil {
		return defaultSettings()
	}
	return &simpb.Settings{
		Dt:              in.Dt,
		StateHz:         in.StateHz,
		G:               in.G,
		Softening:       in.Softening,
		Integrator:      in.Integrator,
		CollisionPolicy: in.CollisionPolicy,
	}
}

func applySettingsPatch(s *simpb.Settings, p *simpb.SettingsPatch) {
	if s == nil || p == nil {
		return
	}
	if p.Dt != nil {
		s.Dt = p.GetDt()
	}
	if p.StateHz != nil {
		s.StateHz = p.GetStateHz()
	}
	if p.G != nil {
		s.G = p.GetG()
	}
	if p.Softening != nil {
		s.Softening = p.GetSoftening()
	}
	if p.Integrator != nil {
		s.Integrator = p.GetIntegrator()
	}
	if p.CollisionPolicy != nil {
		s.CollisionPolicy = p.GetCollisionPolicy()
	}
}

// ---------------------------------------------------------------------------
// Proto ↔ physics conversions
// ---------------------------------------------------------------------------

func protoToPhysicsBody(b *simpb.Body) physics.Body {
	pb := physics.Body{ID: b.Id, Mass: b.Mass, Radius: b.Radius}
	if b.Pos != nil {
		pb.Pos = physics.Vec2{X: b.Pos.X, Y: b.Pos.Y}
	}
	if b.Vel != nil {
		pb.Vel = physics.Vec2{X: b.Vel.X, Y: b.Vel.Y}
	}
	return pb
}

func physicsToProtoBody(b physics.Body) *simpb.Body {
	return &simpb.Body{
		Id:     b.ID,
		Pos:    &simpb.Vec2{X: b.Pos.X, Y: b.Pos.Y},
		Vel:    &simpb.Vec2{X: b.Vel.X, Y: b.Vel.Y},
		Mass:   b.Mass,
		Radius: b.Radius,
	}
}

func protoIntegrator(i simpb.Integrator) physics.Integrator {
	switch i {
	case simpb.Integrator_INTEGRATOR_EULER:
		return physics.Euler
	case simpb.Integrator_INTEGRATOR_RK4:
		return physics.RK4
	default:
		return physics.VelocityVerlet
	}
}

// ---------------------------------------------------------------------------
// Message builders
// ---------------------------------------------------------------------------

func buildAck(sessionID, requestID, msg string) *simpb.ServerMessage {
	return &simpb.ServerMessage{
		SessionId:    sessionID,
		SentAtUnixMs: time.Now().UnixMilli(),
		Event: &simpb.ServerMessage_Ack{
			Ack: &simpb.CommandAckEvent{RequestId: requestID, Message: msg},
		},
	}
}

func buildError(sessionID, requestID string, code simpb.ErrorCode, msg string, fatal bool) *simpb.ServerMessage {
	return &simpb.ServerMessage{
		SessionId:    sessionID,
		SentAtUnixMs: time.Now().UnixMilli(),
		Event: &simpb.ServerMessage_Error{
			Error: &simpb.ErrorEvent{
				Code:             code,
				Message:          msg,
				Fatal:            fatal,
				RelatedRequestId: requestID,
			},
		},
	}
}

func buildWorldState(sessionID string, tick uint64, simTime float64, status simpb.SimulationStatus, bodies []physics.Body) *simpb.ServerMessage {
	pb := make([]*simpb.Body, len(bodies))
	for i, b := range bodies {
		pb[i] = physicsToProtoBody(b)
	}
	return &simpb.ServerMessage{
		SessionId:    sessionID,
		SentAtUnixMs: time.Now().UnixMilli(),
		Event: &simpb.ServerMessage_WorldState{
			WorldState: &simpb.WorldStateEvent{
				Tick:    tick,
				SimTime: simTime,
				Status:  status,
				Bodies:  pb,
			},
		},
	}
}

func buildMerge(sessionID string, tick uint64, me physics.MergeEvent) *simpb.ServerMessage {
	return &simpb.ServerMessage{
		SessionId:    sessionID,
		SentAtUnixMs: time.Now().UnixMilli(),
		Event: &simpb.ServerMessage_Merge{
			Merge: &simpb.MergeEvent{
				Tick:        tick,
				LeftBodyId:  me.LeftID,
				RightBodyId: me.RightID,
				MergedBody:  physicsToProtoBody(me.Merged),
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Session runtime
// ---------------------------------------------------------------------------

// sessionRuntime holds all mutable state for one gRPC stream.
// All fields under mu must be accessed while holding mu.
// simCancel is only touched by the command-handler goroutine (no lock needed).
type sessionRuntime struct {
	mu        sync.Mutex
	created   bool
	sessionID string
	status    simpb.SimulationStatus
	settings  *simpb.Settings
	bodies    []physics.Body // canonical physics state
	tick      uint64
	simTime   float64

	simCancel context.CancelFunc // non-nil while physics goroutine is alive
}

func newSessionRuntime() *sessionRuntime {
	return &sessionRuntime{
		status:   simpb.SimulationStatus_SIMULATION_STATUS_IDLE,
		settings: defaultSettings(),
	}
}

// ---------------------------------------------------------------------------
// Physics loop
// ---------------------------------------------------------------------------

// runPhysics is the simulation goroutine.
//
// It ticks at dt real seconds per step, applying the configured integrator and
// collision resolution, then publishes WorldState (and any MergeEvents) at
// state_hz real Hz.
//
// The goroutine exits when ctx is cancelled (Stop command or stream close).
// While status is not RUNNING (Pause / Idle) it sleeps and polls.
//
// Concurrent body mutations (AddBody / RemoveBody) are handled safely: the
// goroutine snapshots bodies before computation and merges results back using
// ID-based diffing, so mid-tick additions/removals are never lost.
func runPhysics(ctx context.Context, st *sessionRuntime, outCh chan<- *simpb.ServerMessage) {
	var (
		lastStateSent time.Time
		pendingMerges []physics.MergeEvent
	)

	for {
		// Exit check.
		select {
		case <-ctx.Done():
			return
		default:
		}

		st.mu.Lock()
		status := st.status
		if status != simpb.SimulationStatus_SIMULATION_STATUS_RUNNING {
			st.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}

		// Snapshot for computation (released before heavy work).
		bodiesCopy := make([]physics.Body, len(st.bodies))
		copy(bodiesCopy, st.bodies)
		snapshotIDs := make(map[string]struct{}, len(bodiesCopy))
		for _, b := range bodiesCopy {
			snapshotIDs[b.ID] = struct{}{}
		}
		settings := cloneSettings(st.settings)
		st.mu.Unlock()

		tickStart := time.Now()

		// ---- Physics step (no lock held) --------------------------------
		stepped := physics.Step(bodiesCopy, protoIntegrator(settings.Integrator), settings.G, settings.Softening, settings.Dt)
		stepped, merges := physics.DetectAndMerge(stepped)
		// -----------------------------------------------------------------

		pendingMerges = append(pendingMerges, merges...)

		// Write results back, preserving concurrent add/remove mutations.
		st.mu.Lock()

		// Build lookup of physics results by ID.
		updatedByID := make(map[string]physics.Body, len(stepped))
		for _, b := range stepped {
			updatedByID[b.ID] = b
		}
		// IDs that were absorbed (right-hand side of a merge) no longer exist.
		absorbedIDs := make(map[string]struct{}, len(merges))
		for _, me := range merges {
			absorbedIDs[me.RightID] = struct{}{}
		}

		newBodies := make([]physics.Body, 0, len(st.bodies))
		for _, b := range st.bodies {
			if _, absorbed := absorbedIDs[b.ID]; absorbed {
				continue // removed by merge
			}
			if updated, ok := updatedByID[b.ID]; ok {
				newBodies = append(newBodies, updated) // apply physics result
			} else if _, inSnapshot := snapshotIDs[b.ID]; !inSnapshot {
				newBodies = append(newBodies, b) // added mid-tick, keep as-is
			}
			// Body was in snapshot but missing from stepped: shouldn't happen.
		}
		st.bodies = newBodies
		st.tick++
		st.simTime += settings.Dt

		tick := st.tick
		simTime := st.simTime
		sessionID := st.sessionID
		currentStatus := st.status
		bodiesSnap := make([]physics.Body, len(st.bodies))
		copy(bodiesSnap, st.bodies)
		st.mu.Unlock()

		// Publish WorldState at state_hz.
		stateInterval := time.Duration(float64(time.Second) / float64(settings.StateHz))
		if time.Since(lastStateSent) >= stateInterval {
			lastStateSent = time.Now()

			// MergeEvents must arrive before (or with) the WorldState that
			// already shows the merged body. Send them first.
			for _, me := range pendingMerges {
				select {
				case outCh <- buildMerge(sessionID, tick, me):
				case <-ctx.Done():
					return
				}
			}
			pendingMerges = pendingMerges[:0]

			select {
			case outCh <- buildWorldState(sessionID, tick, simTime, currentStatus, bodiesSnap):
			case <-ctx.Done():
				return
			}
		}

		// Sleep for the remainder of dt, waking early on context cancel.
		tickDur := time.Duration(math.Round(float64(time.Second) * settings.Dt))
		if sleep := tickDur - time.Since(tickStart); sleep > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(sleep):
			}
		}
	}
}

// ---------------------------------------------------------------------------
// gRPC server
// ---------------------------------------------------------------------------

type simulationServer struct {
	simpb.UnimplementedSimulationServiceServer
}

func (s *simulationServer) Connect(stream simpb.SimulationService_ConnectServer) error {
	// Root context tied to the stream lifetime.
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()

	// outCh serialises all stream.Send calls through a single goroutine.
	// stream.Send is NOT goroutine-safe; the physics loop and command handler
	// both feed this channel.
	outCh := make(chan *simpb.ServerMessage, 128)
	senderErrCh := make(chan error, 1)

	var senderWG sync.WaitGroup
	senderWG.Add(1)
	go func() {
		defer senderWG.Done()
		var lastErr error
		for msg := range outCh {
			if lastErr == nil {
				if err := stream.Send(msg); err != nil {
					lastErr = err
					cancel() // unblock stream.Recv in the main loop
				}
			}
			// If lastErr != nil keep draining so the channel never blocks.
		}
		senderErrCh <- lastErr
	}()

	// send queues a message; drops silently if ctx is already done.
	send := func(msg *simpb.ServerMessage) {
		select {
		case outCh <- msg:
		case <-ctx.Done():
		}
	}

	st := newSessionRuntime()

	defer func() {
		// Stop physics goroutine if running.
		if st.simCancel != nil {
			st.simCancel()
		}
		close(outCh)
		senderWG.Wait()
	}()

	for {
		cmd, err := stream.Recv()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			// If the sender caused the context cancellation, return its error.
			select {
			case sErr := <-senderErrCh:
				if sErr != nil {
					return sErr
				}
			default:
			}
			return err
		}

		switch c := cmd.Command.(type) {
		// ----------------------------------------------------------------
		case *simpb.ClientCommand_CreateSession:
			if st.created {
				send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "session already created", false))
				continue
			}

			settings := cloneSettings(c.CreateSession.GetSettings())
			if msg := validateSettings(settings); msg != "" {
				send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_VALIDATION, msg, false))
				continue
			}

			// Validate and load initial bodies.
			bodies := make([]physics.Body, 0, len(c.CreateSession.InitialBodies))
			seenIDs := make(map[string]struct{})
			valid := true
			for i, pb := range c.CreateSession.InitialBodies {
				if msg := validateBody(pb); msg != "" {
					send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_VALIDATION,
						fmt.Sprintf("initial_bodies[%d]: %s", i, msg), false))
					valid = false
					break
				}
				id := pb.Id
				if id == "" {
					id = fmt.Sprintf("body-%d", i+1)
					pb.Id = id
				}
				if _, dup := seenIDs[id]; dup {
					send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_CONFLICT,
						fmt.Sprintf("initial_bodies[%d]: duplicate body id %q", i, id), false))
					valid = false
					break
				}
				seenIDs[id] = struct{}{}
				bodies = append(bodies, protoToPhysicsBody(pb))
			}
			if !valid {
				continue
			}

			st.mu.Lock()
			st.created = true
			if cmd.SessionId != "" {
				st.sessionID = cmd.SessionId
			} else {
				st.sessionID = fmt.Sprintf("sess-%d", time.Now().UnixNano())
			}
			st.settings = settings
			st.bodies = bodies
			st.tick = 0
			st.simTime = 0
			sessionID := st.sessionID
			st.mu.Unlock()

			send(&simpb.ServerMessage{
				SessionId:    sessionID,
				SentAtUnixMs: time.Now().UnixMilli(),
				Event: &simpb.ServerMessage_SessionCreated{
					SessionCreated: &simpb.SessionCreatedEvent{
						SessionId: sessionID,
						Status:    st.status,
						Settings:  settings,
						RequestId: cmd.RequestId,
					},
				},
			})

			st.mu.Lock()
			bodiesSnap := make([]physics.Body, len(st.bodies))
			copy(bodiesSnap, st.bodies)
			st.mu.Unlock()
			send(buildWorldState(sessionID, 0, 0, st.status, bodiesSnap))

		// ----------------------------------------------------------------
		case *simpb.ClientCommand_Start:
			if !st.created {
				send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "create_session required first", false))
				continue
			}

			st.mu.Lock()
			curStatus := st.status
			st.mu.Unlock()

			if curStatus == simpb.SimulationStatus_SIMULATION_STATUS_STOPPED {
				send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "session is stopped; create a new session to restart", false))
				continue
			}

			st.mu.Lock()
			st.status = simpb.SimulationStatus_SIMULATION_STATUS_RUNNING
			sessionID := st.sessionID
			bodiesSnap := make([]physics.Body, len(st.bodies))
			copy(bodiesSnap, st.bodies)
			tick := st.tick
			simTime := st.simTime
			st.mu.Unlock()

			// Launch physics goroutine on first Start; resume on subsequent.
			if st.simCancel == nil {
				simCtx, simCancel := context.WithCancel(ctx)
				st.simCancel = simCancel
				go runPhysics(simCtx, st, outCh)
			}

			send(buildAck(sessionID, cmd.RequestId, "started"))
			send(buildWorldState(sessionID, tick, simTime, simpb.SimulationStatus_SIMULATION_STATUS_RUNNING, bodiesSnap))

		// ----------------------------------------------------------------
		case *simpb.ClientCommand_Pause:
			if !st.created {
				send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "create_session required first", false))
				continue
			}

			st.mu.Lock()
			if st.status != simpb.SimulationStatus_SIMULATION_STATUS_RUNNING {
				st.mu.Unlock()
				send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "simulation is not running", false))
				continue
			}
			st.status = simpb.SimulationStatus_SIMULATION_STATUS_PAUSED
			sessionID := st.sessionID
			bodiesSnap := make([]physics.Body, len(st.bodies))
			copy(bodiesSnap, st.bodies)
			tick := st.tick
			simTime := st.simTime
			st.mu.Unlock()

			send(buildAck(sessionID, cmd.RequestId, "paused"))
			send(buildWorldState(sessionID, tick, simTime, simpb.SimulationStatus_SIMULATION_STATUS_PAUSED, bodiesSnap))

		// ----------------------------------------------------------------
		case *simpb.ClientCommand_Stop:
			if !st.created {
				send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "create_session required first", false))
				continue
			}

			st.mu.Lock()
			st.status = simpb.SimulationStatus_SIMULATION_STATUS_STOPPED
			sessionID := st.sessionID
			bodiesSnap := make([]physics.Body, len(st.bodies))
			copy(bodiesSnap, st.bodies)
			tick := st.tick
			simTime := st.simTime
			st.mu.Unlock()

			// Cancel the physics goroutine.
			if st.simCancel != nil {
				st.simCancel()
				st.simCancel = nil
			}

			send(buildAck(sessionID, cmd.RequestId, "stopped"))
			send(buildWorldState(sessionID, tick, simTime, simpb.SimulationStatus_SIMULATION_STATUS_STOPPED, bodiesSnap))

		// ----------------------------------------------------------------
		case *simpb.ClientCommand_UpdateSettings:
			if !st.created {
				send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "create_session required first", false))
				continue
			}
			if c.UpdateSettings.Patch == nil {
				send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_VALIDATION, "settings patch is required", false))
				continue
			}

			st.mu.Lock()
			candidate := cloneSettings(st.settings)
			st.mu.Unlock()

			applySettingsPatch(candidate, c.UpdateSettings.Patch)
			if msg := validateSettings(candidate); msg != "" {
				send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_VALIDATION, msg, false))
				continue
			}

			st.mu.Lock()
			st.settings = candidate
			sessionID := st.sessionID
			st.mu.Unlock()

			send(buildAck(sessionID, cmd.RequestId, "settings updated"))

		// ----------------------------------------------------------------
		case *simpb.ClientCommand_AddBody:
			if !st.created {
				send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "create_session required first", false))
				continue
			}

			pb := c.AddBody.Body
			if msg := validateBody(pb); msg != "" {
				send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_VALIDATION, msg, false))
				continue
			}

			st.mu.Lock()
			// Generate ID after acquiring lock to avoid races on len(bodies).
			if pb.Id == "" {
				pb.Id = fmt.Sprintf("body-%d", time.Now().UnixNano())
			}
			// Check uniqueness.
			conflict := false
			for _, b := range st.bodies {
				if b.ID == pb.Id {
					conflict = true
					break
				}
			}
			if conflict {
				sessionID := st.sessionID
				st.mu.Unlock()
				send(buildError(sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_CONFLICT,
					fmt.Sprintf("body id %q already exists", pb.Id), false))
				continue
			}
			st.bodies = append(st.bodies, protoToPhysicsBody(pb))
			sessionID := st.sessionID
			bodiesSnap := make([]physics.Body, len(st.bodies))
			copy(bodiesSnap, st.bodies)
			tick := st.tick
			simTime := st.simTime
			status := st.status
			st.mu.Unlock()

			send(buildAck(sessionID, cmd.RequestId, "body added"))
			send(buildWorldState(sessionID, tick, simTime, status, bodiesSnap))

		// ----------------------------------------------------------------
		case *simpb.ClientCommand_RemoveBody:
			if !st.created {
				send(buildError("", cmd.RequestId, simpb.ErrorCode_ERROR_CODE_INVALID_STATE, "create_session required first", false))
				continue
			}

			bodyID := c.RemoveBody.BodyId
			if bodyID == "" {
				send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_VALIDATION, "body_id is required", false))
				continue
			}

			st.mu.Lock()
			idx := -1
			for i, b := range st.bodies {
				if b.ID == bodyID {
					idx = i
					break
				}
			}
			if idx == -1 {
				sessionID := st.sessionID
				st.mu.Unlock()
				send(buildError(sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_NOT_FOUND,
					fmt.Sprintf("body %q not found", bodyID), false))
				continue
			}
			st.bodies = append(st.bodies[:idx], st.bodies[idx+1:]...)
			sessionID := st.sessionID
			bodiesSnap := make([]physics.Body, len(st.bodies))
			copy(bodiesSnap, st.bodies)
			tick := st.tick
			simTime := st.simTime
			status := st.status
			st.mu.Unlock()

			send(buildAck(sessionID, cmd.RequestId, "body removed"))
			send(buildWorldState(sessionID, tick, simTime, status, bodiesSnap))

		// ----------------------------------------------------------------
		default:
			send(buildError(st.sessionID, cmd.RequestId, simpb.ErrorCode_ERROR_CODE_VALIDATION, "unknown command", false))
		}
	}
}

// ---------------------------------------------------------------------------
// Entry point
// ---------------------------------------------------------------------------

func main() {
	lis, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}

	grpcServer := grpc.NewServer()
	simpb.RegisterSimulationServiceServer(grpcServer, &simulationServer{})

	log.Println("sim-service gRPC listening on :50051")
	if err := grpcServer.Serve(lis); err != nil {
		log.Fatalf("serve failed: %v", err)
	}
}

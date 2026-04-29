// Package physics implements the N-body simulation engine:
// gravitational force calculation, numerical integrators, and collision merge.
package physics

import "math"

// ---------------------------------------------------------------------------
// Vec2
// ---------------------------------------------------------------------------

// Vec2 is a 2-D vector used for positions and velocities.
type Vec2 struct {
	X, Y float64
}

func (a Vec2) Add(b Vec2) Vec2      { return Vec2{a.X + b.X, a.Y + b.Y} }
func (a Vec2) Sub(b Vec2) Vec2      { return Vec2{a.X - b.X, a.Y - b.Y} }
func (a Vec2) Scale(s float64) Vec2 { return Vec2{a.X * s, a.Y * s} }
func (a Vec2) NormSq() float64      { return a.X*a.X + a.Y*a.Y }
func (a Vec2) Norm() float64        { return math.Sqrt(a.NormSq()) }

// ---------------------------------------------------------------------------
// Body
// ---------------------------------------------------------------------------

// Body represents a physical body in the simulation.
type Body struct {
	ID     string
	Pos    Vec2
	Vel    Vec2
	Mass   float64
	Radius float64
}

// ---------------------------------------------------------------------------
// MergeEvent
// ---------------------------------------------------------------------------

// MergeEvent records a pairwise merge that happened during collision resolution.
// LeftID is the surviving body; RightID is the absorbed body.
type MergeEvent struct {
	LeftID  string // survivor — keeps this ID after merge
	RightID string // absorbed
	Merged  Body   // resulting body (ID == LeftID)
}

// ---------------------------------------------------------------------------
// Integrator selector
// ---------------------------------------------------------------------------

// Integrator selects the numerical integration method.
type Integrator int

const (
	Euler          Integrator = iota // symplectic Euler (first-order)
	VelocityVerlet                   // leapfrog / Velocity Verlet (second-order)
	RK4                              // classic Runge-Kutta (fourth-order)
)

// Step advances bodies by dt simulation seconds using the chosen integrator.
// Collision detection is NOT performed here; call DetectAndMerge separately.
// The input slice is not modified; a new slice is returned.
func Step(bodies []Body, integrator Integrator, G, softening, dt float64) []Body {
	if len(bodies) == 0 {
		return bodies
	}
	switch integrator {
	case Euler:
		return stepEuler(bodies, G, softening, dt)
	case RK4:
		return stepRK4(bodies, G, softening, dt)
	default: // VelocityVerlet
		return stepVelocityVerlet(bodies, G, softening, dt)
	}
}

// ---------------------------------------------------------------------------
// Gravitational accelerations
// ---------------------------------------------------------------------------

// computeAccels returns the net gravitational acceleration vector for each
// body due to all other bodies.
//
// The softening parameter ε prevents singularities at zero distance:
//
//	a_i = Σ_{j≠i}  G·m_j·(r_j − r_i) / (|r_j − r_i|² + ε²)^(3/2)
func computeAccels(bodies []Body, G, softening float64) []Vec2 {
	n := len(bodies)
	accels := make([]Vec2, n)
	eps2 := softening * softening

	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			d := bodies[j].Pos.Sub(bodies[i].Pos) // vector from i → j
			r2 := d.NormSq() + eps2
			// (r2)^(3/2) = sqrt(r2) * r2
			r3 := math.Sqrt(r2) * r2

			// Newton: a_i += G·m_j·d/r3,  a_j -= G·m_i·d/r3
			accels[i] = accels[i].Add(d.Scale(G * bodies[j].Mass / r3))
			accels[j] = accels[j].Add(d.Scale(-G * bodies[i].Mass / r3))
		}
	}
	return accels
}

// ---------------------------------------------------------------------------
// Euler integrator
// ---------------------------------------------------------------------------

func stepEuler(bodies []Body, G, softening, dt float64) []Body {
	accels := computeAccels(bodies, G, softening)
	result := make([]Body, len(bodies))
	for i, b := range bodies {
		result[i] = b
		result[i].Pos = b.Pos.Add(b.Vel.Scale(dt))
		result[i].Vel = b.Vel.Add(accels[i].Scale(dt))
	}
	return result
}

// ---------------------------------------------------------------------------
// Velocity Verlet integrator
// ---------------------------------------------------------------------------

// stepVelocityVerlet implements the leapfrog / Velocity Verlet scheme:
//
//	x(t+dt) = x(t) + v(t)·dt + ½·a(t)·dt²
//	a(t+dt) = f(x(t+dt)) / m
//	v(t+dt) = v(t) + ½·(a(t) + a(t+dt))·dt
func stepVelocityVerlet(bodies []Body, G, softening, dt float64) []Body {
	n := len(bodies)
	a0 := computeAccels(bodies, G, softening)

	// Advance positions
	intermediate := make([]Body, n)
	for i, b := range bodies {
		intermediate[i] = b
		intermediate[i].Pos = b.Pos.
			Add(b.Vel.Scale(dt)).
			Add(a0[i].Scale(0.5 * dt * dt))
	}

	// Recompute accelerations at new positions
	a1 := computeAccels(intermediate, G, softening)

	// Advance velocities with averaged acceleration
	result := make([]Body, n)
	for i := range intermediate {
		result[i] = intermediate[i]
		result[i].Vel = bodies[i].Vel.Add(a0[i].Add(a1[i]).Scale(0.5 * dt))
	}
	return result
}

// ---------------------------------------------------------------------------
// RK4 integrator
// ---------------------------------------------------------------------------

// simState holds the (pos, vel) state vector for all bodies at one RK4 stage.
type simState struct {
	pos []Vec2
	vel []Vec2
}

// derivative computes d(pos)/dt = vel and d(vel)/dt = accel.
// Positions come from s; masses come from the reference bodies slice.
func derivative(s simState, bodies []Body, G, softening float64) simState {
	n := len(bodies)
	// Build a temporary slice with positions from the intermediate state
	// but masses from the original bodies (masses don't change during a step).
	tmp := make([]Body, n)
	for i := range bodies {
		tmp[i] = bodies[i]
		tmp[i].Pos = s.pos[i]
	}
	accels := computeAccels(tmp, G, softening)

	d := simState{pos: make([]Vec2, n), vel: make([]Vec2, n)}
	for i := range n {
		d.pos[i] = s.vel[i]  // d(pos)/dt = vel
		d.vel[i] = accels[i] // d(vel)/dt = accel
	}
	return d
}

// scaleAdd returns s + d·scale (element-wise on all vectors).
func scaleAdd(s, d simState, scale float64) simState {
	n := len(s.pos)
	r := simState{pos: make([]Vec2, n), vel: make([]Vec2, n)}
	for i := range n {
		r.pos[i] = s.pos[i].Add(d.pos[i].Scale(scale))
		r.vel[i] = s.vel[i].Add(d.vel[i].Scale(scale))
	}
	return r
}

// stepRK4 implements the classic 4th-order Runge-Kutta method for N bodies.
func stepRK4(bodies []Body, G, softening, dt float64) []Body {
	n := len(bodies)
	s0 := simState{pos: make([]Vec2, n), vel: make([]Vec2, n)}
	for i, b := range bodies {
		s0.pos[i] = b.Pos
		s0.vel[i] = b.Vel
	}

	k1 := derivative(s0, bodies, G, softening)
	k2 := derivative(scaleAdd(s0, k1, dt/2), bodies, G, softening)
	k3 := derivative(scaleAdd(s0, k2, dt/2), bodies, G, softening)
	k4 := derivative(scaleAdd(s0, k3, dt), bodies, G, softening)

	result := make([]Body, n)
	for i, b := range bodies {
		result[i] = b
		result[i].Pos = s0.pos[i].
			Add(k1.pos[i].Scale(dt / 6)).
			Add(k2.pos[i].Scale(dt / 3)).
			Add(k3.pos[i].Scale(dt / 3)).
			Add(k4.pos[i].Scale(dt / 6))
		result[i].Vel = s0.vel[i].
			Add(k1.vel[i].Scale(dt / 6)).
			Add(k2.vel[i].Scale(dt / 3)).
			Add(k3.vel[i].Scale(dt / 3)).
			Add(k4.vel[i].Scale(dt / 6))
	}
	return result
}

// ---------------------------------------------------------------------------
// Collision detection & merge
// ---------------------------------------------------------------------------

// DetectAndMerge finds all pairwise collisions and applies the merge policy.
//
// Collision criterion: dist(i, j) ≤ radius_i + radius_j.
// Merge rules (spec §6, Model):
//   - mass  = m_i + m_j
//   - vel   = (m_i·v_i + m_j·v_j) / (m_i + m_j)   (momentum conservation)
//   - pos   = (m_i·r_i + m_j·r_j) / (m_i + m_j)   (centre of mass)
//   - radius = √(r_i² + r_j²)                       (disc area conservation)
//
// The surviving body keeps the ID of the first body in each pair (lower index).
// Cascading merges within one tick are handled naturally: if a body already
// absorbed another it may still absorb a third in the same pass.
//
// The input slice is not modified; new slices are returned.
func DetectAndMerge(bodies []Body) ([]Body, []MergeEvent) {
	n := len(bodies)
	if n < 2 {
		return bodies, nil
	}

	current := make([]Body, n)
	copy(current, bodies)
	active := make([]bool, n)
	for i := range active {
		active[i] = true
	}

	var events []MergeEvent

	for i := 0; i < n; i++ {
		if !active[i] {
			continue
		}
		for j := i + 1; j < n; j++ {
			if !active[j] {
				continue
			}
			bi, bj := current[i], current[j]
			if bj.Pos.Sub(bi.Pos).Norm() > bi.Radius+bj.Radius {
				continue
			}

			totalMass := bi.Mass + bj.Mass
			merged := Body{
				ID:     bi.ID, // survivor keeps the first body's ID
				Pos:    bi.Pos.Scale(bi.Mass / totalMass).Add(bj.Pos.Scale(bj.Mass / totalMass)),
				Vel:    bi.Vel.Scale(bi.Mass / totalMass).Add(bj.Vel.Scale(bj.Mass / totalMass)),
				Mass:   totalMass,
				Radius: math.Sqrt(bi.Radius*bi.Radius + bj.Radius*bj.Radius),
			}

			events = append(events, MergeEvent{
				LeftID:  bi.ID,
				RightID: bj.ID,
				Merged:  merged,
			})

			current[i] = merged // i becomes the merged body
			active[j] = false   // j is absorbed
		}
	}

	result := make([]Body, 0, n)
	for i, b := range current {
		if active[i] {
			result = append(result, b)
		}
	}
	return result, events
}

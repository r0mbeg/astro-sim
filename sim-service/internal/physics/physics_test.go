package physics

// White-box tests — same package so unexported helpers are accessible.

import (
	"math"
	"testing"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const (
	testEps  = 1e-9 // strict equality for pure-math checks
	orbitEps = 0.5  // loose tolerance for numerical orbit checks
)

func almostEq(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func vec2Eq(t *testing.T, got, want Vec2, tol float64, label string) {
	t.Helper()
	if !almostEq(got.X, want.X, tol) || !almostEq(got.Y, want.Y, tol) {
		t.Errorf("%s: got (%.6f, %.6f), want (%.6f, %.6f)", label, got.X, got.Y, want.X, want.Y)
	}
}

// ---------------------------------------------------------------------------
// Vec2
// ---------------------------------------------------------------------------

func TestVec2Add(t *testing.T) {
	got := Vec2{1, 2}.Add(Vec2{3, 4})
	vec2Eq(t, got, Vec2{4, 6}, testEps, "Add")
}

func TestVec2Sub(t *testing.T) {
	got := Vec2{5, 3}.Sub(Vec2{2, 1})
	vec2Eq(t, got, Vec2{3, 2}, testEps, "Sub")
}

func TestVec2Scale(t *testing.T) {
	got := Vec2{2, -3}.Scale(4)
	vec2Eq(t, got, Vec2{8, -12}, testEps, "Scale")
}

func TestVec2Norm(t *testing.T) {
	if !almostEq(Vec2{3, 4}.Norm(), 5.0, testEps) {
		t.Errorf("Norm: got %.6f, want 5.0", Vec2{3, 4}.Norm())
	}
}

func TestVec2NormZero(t *testing.T) {
	if !almostEq(Vec2{}.Norm(), 0, testEps) {
		t.Error("zero vector norm should be 0")
	}
}

// ---------------------------------------------------------------------------
// computeAccels
// ---------------------------------------------------------------------------

// Single body — no self-force; acceleration must be zero.
func TestComputeAccelsSingleBody(t *testing.T) {
	bodies := []Body{{ID: "a", Pos: Vec2{0, 0}, Vel: Vec2{1, 0}, Mass: 10, Radius: 1}}
	a := computeAccels(bodies, 1.0, 0.001)
	vec2Eq(t, a[0], Vec2{}, testEps, "single-body accel")
}

// Two bodies on the x-axis, equal mass.
// Body-0 is at (-5, 0), body-1 at (5, 0).
// Force on body-0 must point in +x (toward body-1), and vice-versa.
// Magnitude: G*m / (d² + ε²)^(3/2) ≈ G*m/d² for small ε.
func TestComputeAccelsTwoBodySymmetric(t *testing.T) {
	const G, m, d = 1.0, 10.0, 10.0
	bodies := []Body{
		{Pos: Vec2{-d / 2, 0}, Mass: m},
		{Pos: Vec2{d / 2, 0}, Mass: m},
	}
	a := computeAccels(bodies, G, 0)

	// Accelerations must be equal and opposite.
	vec2Eq(t, a[0], a[1].Scale(-1), testEps, "symmetry")

	// Body-0 must be pulled in +x direction.
	if a[0].X <= 0 {
		t.Errorf("body-0 should accelerate toward +x, got ax=%.6f", a[0].X)
	}
	// y-component must be zero (collinear layout).
	if !almostEq(a[0].Y, 0, testEps) {
		t.Errorf("body-0 ay should be 0, got %.6f", a[0].Y)
	}
}

// Softening must prevent division-by-zero when two bodies are co-located.
func TestComputeAccelsSofteningPreventsInfinity(t *testing.T) {
	bodies := []Body{
		{Pos: Vec2{0, 0}, Mass: 1e10},
		{Pos: Vec2{0, 0}, Mass: 1e10},
	}
	a := computeAccels(bodies, 1.0, 1.0) // ε = 1
	for i, ai := range a {
		if math.IsInf(ai.X, 0) || math.IsNaN(ai.X) ||
			math.IsInf(ai.Y, 0) || math.IsNaN(ai.Y) {
			t.Errorf("body %d: got non-finite accel (%v, %v)", i, ai.X, ai.Y)
		}
	}
}

// ---------------------------------------------------------------------------
// Integrators — straight-line motion (single body, no force)
// ---------------------------------------------------------------------------

// With a single body there are no gravitational forces.
// Each integrator must produce: pos += vel*dt, vel unchanged.
func testStraightLine(t *testing.T, integ Integrator) {
	t.Helper()
	const dt = 0.1
	b := Body{ID: "x", Pos: Vec2{0, 0}, Vel: Vec2{3, 4}, Mass: 1, Radius: 1}
	result := Step([]Body{b}, integ, 1.0, 0.001, dt)

	vec2Eq(t, result[0].Pos, Vec2{0.3, 0.4}, testEps, "pos")
	vec2Eq(t, result[0].Vel, Vec2{3, 4}, testEps, "vel") // unchanged
}

func TestEulerStraightLine(t *testing.T)          { testStraightLine(t, Euler) }
func TestVelocityVerletStraightLine(t *testing.T) { testStraightLine(t, VelocityVerlet) }
func TestRK4StraightLine(t *testing.T)            { testStraightLine(t, RK4) }

// ---------------------------------------------------------------------------
// Integrators — attraction (two bodies at rest must move toward each other)
// ---------------------------------------------------------------------------

func testAttraction(t *testing.T, integ Integrator) {
	t.Helper()
	bodies := []Body{
		{ID: "a", Pos: Vec2{-10, 0}, Vel: Vec2{}, Mass: 100, Radius: 1},
		{ID: "b", Pos: Vec2{10, 0}, Vel: Vec2{}, Mass: 100, Radius: 1},
	}
	result := Step(bodies, integ, 1.0, 0.001, 0.01)

	// Bodies start at rest; after one step each must move toward the other.
	if result[0].Vel.X <= 0 {
		t.Errorf("body-a should gain +x velocity, got vx=%.6f", result[0].Vel.X)
	}
	if result[1].Vel.X >= 0 {
		t.Errorf("body-b should gain -x velocity, got vx=%.6f", result[1].Vel.X)
	}
}

func TestEulerAttraction(t *testing.T)          { testAttraction(t, Euler) }
func TestVelocityVerletAttraction(t *testing.T) { testAttraction(t, VelocityVerlet) }
func TestRK4Attraction(t *testing.T)            { testAttraction(t, RK4) }

// ---------------------------------------------------------------------------
// Integrators — circular orbit stability
//
// Setup: heavy star (M=1000) fixed near origin, light planet in circular orbit.
// Circular orbit: v = sqrt(G*M/r).
// We run for half a period and verify the orbit radius stays bounded.
// VelocityVerlet and RK4 must stay within ±5%; Euler within ±20%.
// ---------------------------------------------------------------------------

func circularOrbitBodies(G, M, r float64) ([]Body, float64) {
	v := math.Sqrt(G * M / r) // circular velocity
	star := Body{ID: "star", Pos: Vec2{0, 0}, Vel: Vec2{}, Mass: M, Radius: 5}
	planet := Body{ID: "planet", Pos: Vec2{r, 0}, Vel: Vec2{0, v}, Mass: 1, Radius: 1}
	period := 2 * math.Pi * r / v
	return []Body{star, planet}, period
}

func runOrbit(bodies []Body, integ Integrator, G, softening, dt float64, steps int) []Body {
	for range steps {
		bodies = Step(bodies, integ, G, softening, dt)
	}
	return bodies
}

func orbitRadiusTolerance(t *testing.T, integ Integrator, tolerancePct float64) {
	t.Helper()
	const (
		G         = 1.0
		M         = 1000.0
		r         = 20.0
		dt        = 0.001
		softening = 0.01
	)
	bodies, period := circularOrbitBodies(G, M, r)
	steps := int(period / 2 / dt) // half orbit

	result := runOrbit(bodies, integ, G, softening, dt, steps)

	// Planet is at index 1.
	planetPos := result[1].Pos
	gotR := planetPos.Norm()
	tol := r * tolerancePct / 100.0
	if math.Abs(gotR-r) > tol {
		t.Errorf("orbit radius drifted: got %.4f, want %.4f ± %.4f (%.0f%%)",
			gotR, r, tol, tolerancePct)
	}
}

func TestVelocityVerletOrbitStability(t *testing.T) { orbitRadiusTolerance(t, VelocityVerlet, 5) }
func TestRK4OrbitStability(t *testing.T)            { orbitRadiusTolerance(t, RK4, 5) }
func TestEulerOrbitStability(t *testing.T)          { orbitRadiusTolerance(t, Euler, 20) }

// ---------------------------------------------------------------------------
// DetectAndMerge
// ---------------------------------------------------------------------------

func TestDetectAndMergeNoCollision(t *testing.T) {
	bodies := []Body{
		{ID: "a", Pos: Vec2{0, 0}, Mass: 1, Radius: 1},
		{ID: "b", Pos: Vec2{100, 0}, Mass: 1, Radius: 1},
	}
	result, events := DetectAndMerge(bodies)

	if len(events) != 0 {
		t.Errorf("expected 0 events, got %d", len(events))
	}
	if len(result) != 2 {
		t.Errorf("expected 2 bodies, got %d", len(result))
	}
}

// Two bodies exactly touching (dist == r1+r2) must merge.
func TestDetectAndMergeTouching(t *testing.T) {
	bodies := []Body{
		{ID: "a", Pos: Vec2{0, 0}, Mass: 1, Radius: 3},
		{ID: "b", Pos: Vec2{5, 0}, Mass: 1, Radius: 2}, // dist=5 == r1+r2=5
	}
	result, events := DetectAndMerge(bodies)

	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 body after merge, got %d", len(result))
	}
}

// Mass must be conserved: m_merged = m1 + m2.
func TestDetectAndMergeMassConservation(t *testing.T) {
	bodies := []Body{
		{ID: "a", Pos: Vec2{0, 0}, Mass: 10, Radius: 5},
		{ID: "b", Pos: Vec2{3, 0}, Mass: 5, Radius: 5},
	}
	result, _ := DetectAndMerge(bodies)
	if !almostEq(result[0].Mass, 15, testEps) {
		t.Errorf("merged mass: got %.6f, want 15", result[0].Mass)
	}
}

// Linear momentum must be conserved: p_merged = p1 + p2.
func TestDetectAndMergeMomentumConservation(t *testing.T) {
	b1 := Body{ID: "a", Pos: Vec2{0, 0}, Vel: Vec2{3, 0}, Mass: 10, Radius: 5}
	b2 := Body{ID: "b", Pos: Vec2{3, 0}, Vel: Vec2{0, 2}, Mass: 5, Radius: 5}

	pxBefore := b1.Mass*b1.Vel.X + b2.Mass*b2.Vel.X // 30
	pyBefore := b1.Mass*b1.Vel.Y + b2.Mass*b2.Vel.Y // 10

	result, _ := DetectAndMerge([]Body{b1, b2})
	m := result[0]
	pxAfter := m.Mass * m.Vel.X
	pyAfter := m.Mass * m.Vel.Y

	if !almostEq(pxAfter, pxBefore, testEps) {
		t.Errorf("px not conserved: got %.6f, want %.6f", pxAfter, pxBefore)
	}
	if !almostEq(pyAfter, pyBefore, testEps) {
		t.Errorf("py not conserved: got %.6f, want %.6f", pyAfter, pyBefore)
	}
}

// Merged position must be the centre of mass.
func TestDetectAndMergePositionCoM(t *testing.T) {
	b1 := Body{ID: "a", Pos: Vec2{0, 0}, Mass: 10, Radius: 5}
	b2 := Body{ID: "b", Pos: Vec2{6, 0}, Mass: 5, Radius: 5}
	// CoM_x = (10*0 + 5*6) / 15 = 2
	result, _ := DetectAndMerge([]Body{b1, b2})
	vec2Eq(t, result[0].Pos, Vec2{2, 0}, testEps, "CoM position")
}

// Merged radius must follow the disc-area rule: sqrt(r1² + r2²).
func TestDetectAndMergeRadius(t *testing.T) {
	b1 := Body{ID: "a", Pos: Vec2{0, 0}, Mass: 1, Radius: 3, Vel: Vec2{}}
	b2 := Body{ID: "b", Pos: Vec2{1, 0}, Mass: 1, Radius: 4, Vel: Vec2{}}
	// sqrt(9 + 16) = 5
	result, _ := DetectAndMerge([]Body{b1, b2})
	if !almostEq(result[0].Radius, 5, testEps) {
		t.Errorf("merged radius: got %.6f, want 5", result[0].Radius)
	}
}

// Survivor must keep the first body's ID; event must record both IDs.
func TestDetectAndMergeSurvivorID(t *testing.T) {
	bodies := []Body{
		{ID: "first", Pos: Vec2{0, 0}, Mass: 1, Radius: 5},
		{ID: "second", Pos: Vec2{1, 0}, Mass: 1, Radius: 5},
	}
	result, events := DetectAndMerge(bodies)

	if result[0].ID != "first" {
		t.Errorf("survivor ID: got %q, want %q", result[0].ID, "first")
	}
	if events[0].LeftID != "first" {
		t.Errorf("event LeftID: got %q, want %q", events[0].LeftID, "first")
	}
	if events[0].RightID != "second" {
		t.Errorf("event RightID: got %q, want %q", events[0].RightID, "second")
	}
}

// MergeEvent.Merged must equal the body actually returned.
func TestDetectAndMergeEventMatchesBody(t *testing.T) {
	bodies := []Body{
		{ID: "a", Pos: Vec2{0, 0}, Vel: Vec2{1, 0}, Mass: 8, Radius: 4},
		{ID: "b", Pos: Vec2{2, 0}, Vel: Vec2{0, 1}, Mass: 2, Radius: 4},
	}
	result, events := DetectAndMerge(bodies)
	if len(events) == 0 || len(result) == 0 {
		t.Fatal("expected a merge")
	}
	ev := events[0]
	got := result[0]
	if !almostEq(ev.Merged.Mass, got.Mass, testEps) {
		t.Errorf("event mass %.6f != body mass %.6f", ev.Merged.Mass, got.Mass)
	}
	vec2Eq(t, ev.Merged.Pos, got.Pos, testEps, "event pos vs body pos")
}

// Three mutually overlapping bodies: A absorbs B, then (A+B) absorbs C.
// Result must be one body; total mass must equal sum of all three.
func TestDetectAndMergeCascading(t *testing.T) {
	bodies := []Body{
		{ID: "a", Pos: Vec2{0, 0}, Mass: 3, Radius: 10},
		{ID: "b", Pos: Vec2{1, 0}, Mass: 5, Radius: 10},
		{ID: "c", Pos: Vec2{2, 0}, Mass: 7, Radius: 10},
	}
	result, events := DetectAndMerge(bodies)

	if len(result) != 1 {
		t.Fatalf("expected 1 body after cascading merge, got %d", len(result))
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 merge events, got %d", len(events))
	}
	if !almostEq(result[0].Mass, 15, testEps) {
		t.Errorf("cascading merged mass: got %.6f, want 15", result[0].Mass)
	}
}

// Total momentum must be conserved across a cascading three-body merge.
func TestDetectAndMergeCascadingMomentumConservation(t *testing.T) {
	bodies := []Body{
		{ID: "a", Pos: Vec2{0, 0}, Vel: Vec2{1, 0}, Mass: 3, Radius: 10},
		{ID: "b", Pos: Vec2{1, 0}, Vel: Vec2{0, 2}, Mass: 5, Radius: 10},
		{ID: "c", Pos: Vec2{2, 0}, Vel: Vec2{-1, 1}, Mass: 7, Radius: 10},
	}
	var pxBefore, pyBefore float64
	for _, b := range bodies {
		pxBefore += b.Mass * b.Vel.X
		pyBefore += b.Mass * b.Vel.Y
	}

	result, _ := DetectAndMerge(bodies)
	pxAfter := result[0].Mass * result[0].Vel.X
	pyAfter := result[0].Mass * result[0].Vel.Y

	if !almostEq(pxAfter, pxBefore, testEps) {
		t.Errorf("cascading px: got %.6f, want %.6f", pxAfter, pxBefore)
	}
	if !almostEq(pyAfter, pyBefore, testEps) {
		t.Errorf("cascading py: got %.6f, want %.6f", pyAfter, pyBefore)
	}
}

// Input slice must not be modified (DetectAndMerge is non-destructive).
func TestDetectAndMergeInputNotModified(t *testing.T) {
	original := []Body{
		{ID: "a", Pos: Vec2{0, 0}, Mass: 1, Radius: 5},
		{ID: "b", Pos: Vec2{1, 0}, Mass: 2, Radius: 5},
	}
	snapshot := make([]Body, len(original))
	copy(snapshot, original)

	DetectAndMerge(original)

	for i := range original {
		if original[i] != snapshot[i] {
			t.Errorf("input body %d was modified", i)
		}
	}
}

// Edge cases: empty and single-body slices must be returned as-is.
func TestDetectAndMergeEdgeCases(t *testing.T) {
	if result, events := DetectAndMerge(nil); len(result) != 0 || len(events) != 0 {
		t.Error("nil input: expected empty result")
	}
	single := []Body{{ID: "lone", Mass: 1, Radius: 1}}
	result, events := DetectAndMerge(single)
	if len(result) != 1 || len(events) != 0 {
		t.Error("single body: expected it returned unchanged with no events")
	}
}

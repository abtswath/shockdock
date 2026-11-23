package app

import (
	"testing"
	"time"

	"shockdock/pkg/ds4"

	"github.com/egoist/mygo/ui"
)

func TestTouchTrails(t *testing.T) {
	a, _ := testApp()
	now := time.Now()
	snapshot := a.state
	snapshot.Input.Touches = [2]ds4.TouchPoint{
		{ID: 1, Active: true, X: 200, Y: 300},
		{ID: 2, Active: true, X: 1400, Y: 600},
	}
	a.applySnapshot(snapshot)
	snapshot.Input.Touches[0].X = 400
	a.applySnapshot(snapshot)
	if len(a.touchTrails[0]) != 2 || len(a.touchTrails[1]) != 1 {
		t.Fatalf("independent finger trails: %+v", a.touchTrails)
	}
	view := ui.NewTester(a.view, 960, 760)
	view.Frame()
	snapshot.Input.Touches[0].Active = false
	a.applySnapshot(snapshot)
	snapshot.Input.Touches[0] = ds4.TouchPoint{ID: 3, Active: true, X: 1700, Y: 800}
	a.applySnapshot(snapshot)
	if len(a.touchTrails[0]) != 1 || a.touchTrails[0][0].ID != 3 {
		t.Fatal("a new contact joined the previous finger's trail")
	}
	if a.pruneTouchTrails(now.Add(2 * touchTrailDuration)) {
		t.Fatal("released/old trails did not expire")
	}
	if !a.state.Input.Touches[0].Active {
		t.Fatal("trail expiration cleared a stationary finger")
	}
	a.applySnapshot(snapshot)
	a.applySnapshot(ControllerSnapshot{})
	if len(a.touchTrails[0]) != 0 || len(a.touchTrails[1]) != 0 {
		t.Fatal("disconnect retained touch trails")
	}
}

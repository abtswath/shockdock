package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"shockdock/pkg/ds4"
	"shockdock/pkg/vigembus"
)

type retryXboxTarget struct {
	reports []vigembus.Report
	err     error
	closed  bool
}

func (x *retryXboxTarget) Submit(_ context.Context, report vigembus.Report) error {
	x.reports = append(x.reports, report)
	return x.err
}

func (*retryXboxTarget) WaitRumble(ctx context.Context) (vigembus.Rumble, error) {
	<-ctx.Done()
	return vigembus.Rumble{}, ctx.Err()
}

func (x *retryXboxTarget) Close() error {
	x.closed = true
	return nil
}

func TestXboxInputRetriesLatestReportWhenUSBQueueIsEmpty(t *testing.T) {
	s, _, _ := idleSession(t)
	target := &retryXboxTarget{err: vigembus.ErrInputNotReady}
	t.Cleanup(func() { s.closeXbox360() })

	first := vigembus.Report{Buttons: vigembus.A}
	latest := vigembus.Report{Buttons: vigembus.B}
	s.input.Buttons = ds4.Cross
	s.changeXbox360(xbox360Change{revision: 1, target: target})
	s.submitXbox360(latest)
	if !s.status.XboxEnabled || s.status.XboxError != "" || target.closed || s.xboxInput != (vigembus.Report{}) || !slices.Equal(target.reports, []vigembus.Report{first}) {
		t.Fatal("an empty USB queue at startup failed to enable the virtual controller or acknowledged an undelivered report")
	}

	waitFor(t, s.xboxRetry)
	target.err = nil
	s.retryXbox360Input()
	if s.xboxInput != latest || s.xboxRetry != nil || !slices.Equal(target.reports, []vigembus.Report{first, latest}) {
		t.Fatal("retry did not send the latest controller state")
	}

	target.err = vigembus.ErrInputNotReady
	if err := s.detach(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s.xboxRetry)
	target.err = nil
	s.retryXbox360Input()
	if s.xboxInput != (vigembus.Report{}) || !s.status.XboxEnabled {
		t.Fatal("retry did not release held buttons after disconnecting the DS4")
	}

	target.err = errors.New("driver disconnected")
	s.submitXbox360(first)
	if s.status.XboxEnabled || s.status.XboxError == "" || !target.closed || s.xboxRetry != nil {
		t.Fatal("fatal driver error did not close the target")
	}
}

func TestXboxInputSkipsUnchangedMappedReport(t *testing.T) {
	s, _, _ := idleSession(t)
	s.input.Buttons = ds4.Cross
	target := &retryXboxTarget{}
	s.changeXbox360(xbox360Change{revision: 1, target: target})
	t.Cleanup(func() { s.closeXbox360() })

	input := s.input
	input.Buttons |= ds4.Touchpad | ds4.L2
	input.BatteryPercent = 15
	input.Touches[0] = ds4.TouchPoint{Active: true, X: 100, Y: 200}
	s.receive(input)
	if !slices.Equal(target.reports, []vigembus.Report{{Buttons: vigembus.A}}) {
		t.Fatalf("unmapped changes submitted reports: %+v", target.reports)
	}

	target.err = vigembus.ErrInputNotReady
	input.Buttons = ds4.Circle
	s.receive(input)
	if s.xboxRetry == nil {
		t.Fatal("missing retry for an undelivered report")
	}

	input.Buttons = ds4.Cross
	s.receive(input)
	if s.xboxRetry != nil || len(target.reports) != 2 {
		t.Fatalf("returning to the acknowledged state did not cancel the retry: %+v", target.reports)
	}

	target.err = nil
	s.detach()
	if got := target.reports[len(target.reports)-1]; got != (vigembus.Report{}) {
		t.Fatalf("disconnect left a button pressed: %+v", got)
	}
}

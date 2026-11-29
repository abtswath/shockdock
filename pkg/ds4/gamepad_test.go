//go:build windows

package ds4

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

type sessionRead struct {
	report []byte
	err    error
}

type fakeSession struct {
	reads   chan sessionRead
	writes  chan []byte
	closed  chan struct{}
	once    sync.Once
	blocked chan struct{}
}

func newFakeSession() *fakeSession {
	return &fakeSession{
		reads:  make(chan sessionRead, 128),
		writes: make(chan []byte, 128),
		closed: make(chan struct{}),
	}
}

func (s *fakeSession) Read(ctx context.Context) ([]byte, error) {
	select {
	case input := <-s.reads:
		return input.report, input.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.closed:
		return nil, ErrClosed
	}
}

func (s *fakeSession) Write(ctx context.Context, report []byte) error {
	s.writes <- slices.Clone(report)
	if s.blocked != nil && (report[4] != 0 || report[5] != 0) {
		close(s.blocked)
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (s *fakeSession) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

func waitFor[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("timed out")
		var zero T
		return zero
	}
}

func TestGamepadInputOrderAndTerminalError(t *testing.T) {
	transport := newFakeSession()
	g := newGamepad(context.Background(), USB, transport)
	t.Cleanup(func() { g.Close() })
	transport.reads <- sessionRead{report: []byte{0xFF}}
	for i := 0; i < 100; i++ {
		report := usbInput()
		if i%2 == 0 {
			report[5] |= 0x20
		}
		transport.reads <- sessionRead{report: report}
	}
	for i := 0; i < 100; i++ {
		input := waitFor(t, g.Inputs())
		if !input.Valid || input.Pressed(Cross) != (i%2 == 0) {
			t.Fatalf("input %d lost or reordered: %+v", i, input)
		}
	}
	disconnected := errors.New("connection lost")
	transport.reads <- sessionRead{err: disconnected}
	select {
	case _, ok := <-g.Inputs():
		if ok {
			t.Fatal("input stream did not close")
		}
	case <-time.After(time.Second):
		t.Fatal("input stream did not close on disconnection")
	}
	if !errors.Is(g.Err(), disconnected) {
		t.Fatalf("terminal error: %v", g.Err())
	}
}

func TestGamepadOutputsAndClose(t *testing.T) {
	for _, connection := range []Connection{USB, Bluetooth} {
		t.Run(string(connection), func(t *testing.T) {
			transport := newFakeSession()
			g := newGamepad(context.Background(), connection, transport)
			t.Cleanup(func() { g.Close() })
			if err := g.Vibrate(context.Background(), 12, 34); err != nil {
				t.Fatal(err)
			}
			if got := waitFor(t, transport.writes); !slices.Equal(got, RumbleReport(connection, 12, 34)) {
				t.Fatalf("vibration: %x", got)
			}
			if err := g.SetLightbar(context.Background(), 56, 78, 90); err != nil {
				t.Fatal(err)
			}
			if got := waitFor(t, transport.writes); !slices.Equal(got, LightbarReport(connection, 56, 78, 90)) {
				t.Fatalf("lightbar: %x", got)
			}
			if err := g.Close(); err != nil {
				t.Fatal(err)
			}
			if stop := waitFor(t, transport.writes); !slices.Equal(stop, RumbleReport(connection, 0, 0)) {
				t.Fatalf("close did not stop the motors: %x", stop)
			}
			if err := g.Vibrate(context.Background(), 1, 1); !errors.Is(err, ErrClosed) {
				t.Fatalf("write after close: %v", err)
			}
			if g.Err() != nil {
				t.Fatalf("explicit close produced a receive error: %v", g.Err())
			}
		})
	}
}

func TestGamepadCloseCancelsPendingOutput(t *testing.T) {
	transport := newFakeSession()
	transport.blocked = make(chan struct{})
	g := newGamepad(context.Background(), USB, transport)
	finished := make(chan error, 1)
	go func() {
		finished <- g.Vibrate(context.Background(), 1, 2)
	}()
	waitFor(t, transport.blocked)
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if err := waitFor(t, finished); !errors.Is(err, context.Canceled) {
		t.Fatalf("pending output was not canceled: %v", err)
	}
}

func TestGamepadLifetimeCancellationWhileInputBufferIsFull(t *testing.T) {
	transport := newFakeSession()
	ctx, cancel := context.WithCancel(context.Background())
	g := newGamepad(ctx, USB, transport)
	for i := 0; i < 100; i++ {
		transport.reads <- sessionRead{report: usbInput()}
	}
	cancel()
	select {
	case <-g.done:
	case <-time.After(time.Second):
		t.Fatal("full input buffer blocked shutdown")
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
}

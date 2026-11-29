//go:build windows

package ds4

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Gamepad struct {
	connection Connection
	session    session
	ctx        context.Context
	cancel     context.CancelFunc
	inputs     chan InputState
	done       chan struct{}
	closeOnce  sync.Once
	closeErr   error

	outputMu sync.Mutex
	rumbling bool
	errMu    sync.Mutex
	err      error
}

func Open(ctx context.Context, info DeviceInfo) (*Gamepad, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	transport, err := newBackend().Open(info)
	if err != nil {
		return nil, err
	}
	return newGamepad(ctx, info.Connection, transport), nil
}

func newGamepad(ctx context.Context, connection Connection, transport session) *Gamepad {
	ctx, cancel := context.WithCancel(ctx)
	g := &Gamepad{
		connection: connection,
		session:    transport,
		ctx:        ctx,
		cancel:     cancel,
		inputs:     make(chan InputState, 64),
		done:       make(chan struct{}),
	}
	go g.receive()
	return g
}

func (g *Gamepad) Inputs() <-chan InputState {
	return g.inputs
}

func (g *Gamepad) Vibrate(ctx context.Context, left, right byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.outputMu.Lock()
	defer g.outputMu.Unlock()
	if g.ctx.Err() != nil {
		return ErrClosed
	}
	if left != 0 || right != 0 {
		g.rumbling = true
	}
	err := g.send(ctx, RumbleReport(g.connection, left, right))
	if err == nil {
		g.rumbling = left != 0 || right != 0
	}
	return err
}

func (g *Gamepad) SetLightbar(ctx context.Context, red, green, blue byte) error {
	g.outputMu.Lock()
	defer g.outputMu.Unlock()
	if g.ctx.Err() != nil {
		return ErrClosed
	}
	return g.send(ctx, LightbarReport(g.connection, red, green, blue))
}

func (g *Gamepad) send(ctx context.Context, report []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(g.ctx, cancel)
	defer stop()
	defer cancel()
	return g.session.Write(ctx, report)
}

func (g *Gamepad) Err() error {
	g.errMu.Lock()
	defer g.errMu.Unlock()
	return g.err
}

func (g *Gamepad) receive() {
	defer close(g.done)
	defer close(g.inputs)
	defer g.shutdown()

	for {
		report, err := g.session.Read(g.ctx)
		if g.ctx.Err() != nil {
			return
		}
		if err != nil {
			g.errMu.Lock()
			g.err = err
			g.errMu.Unlock()
			return
		}
		input, err := ParseInput(g.connection, report)
		if err != nil {
			continue
		}
		select {
		case g.inputs <- input:
		case <-g.ctx.Done():
			return
		}
	}
}

func (g *Gamepad) shutdown() {
	g.closeOnce.Do(func() {
		g.cancel()
		g.outputMu.Lock()
		defer g.outputMu.Unlock()

		var stopErr error
		if g.rumbling {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			stopErr = g.session.Write(ctx, RumbleReport(g.connection, 0, 0))
			cancel()
		}
		g.closeErr = errors.Join(stopErr, g.session.Close())
	})
}

func (g *Gamepad) Close() error {
	g.shutdown()
	<-g.done
	return g.closeErr
}

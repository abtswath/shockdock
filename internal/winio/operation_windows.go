// Package winio manages reusable resources for Windows overlapped I/O.
package winio

import (
	"context"
	"errors"
	"runtime"

	"golang.org/x/sys/windows"
)

var ErrClosing = errors.New("overlapped I/O owner is closing")

// Operation owns one I/O request and its buffer. Its caller serializes use
// and waits for the last transfer before closing it.
type Operation struct {
	overlap windows.Overlapped
	count   uint32
	buffer  []byte
	pinned  runtime.Pinner
	cancel  windows.Handle

	contextDone  <-chan struct{}
	stopContext  func() bool
	callbackDone chan struct{}
}

func NewOperation(size int) (*Operation, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	cancel, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(event)
		return nil, err
	}
	op := &Operation{
		overlap: windows.Overlapped{HEvent: event},
		cancel:  cancel,
		buffer:  make([]byte, size),
	}
	op.pin()
	return op, nil
}

func (op *Operation) pin() {
	op.pinned.Pin(&op.overlap)
	if len(op.buffer) != 0 {
		op.pinned.Pin(&op.buffer[0])
	}
}

func (op *Operation) Buffer(size int) []byte {
	if size > len(op.buffer) {
		op.pinned.Unpin()
		op.buffer = make([]byte, size)
		op.pin()
	}
	return op.buffer[:size]
}

// Transfer starts one request and keeps it alive until completion, including
// when the caller's context or the owning handle is closed.
func (op *Operation) Transfer(ctx context.Context, handle, closing windows.Handle,
	start func(*uint32, *windows.Overlapped) error,
) (uint32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	event := op.overlap.HEvent
	op.overlap = windows.Overlapped{HEvent: event}
	op.count = 0
	err := start(&op.count, &op.overlap)
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return op.count, err
	}

	events := [...]windows.Handle{event, closing, op.cancel}
	count := 2
	if ctx.Done() != nil {
		count = 3
		err = op.watchContext(ctx)
	} else {
		err = nil
	}
	if err == nil {
		var status uint32
		status, err = windows.WaitForMultipleObjects(events[:count], false, windows.INFINITE)
		if err == nil {
			switch status {
			case windows.WAIT_OBJECT_0:
				err = windows.GetOverlappedResult(handle, &op.overlap, &op.count, false)
				return op.count, err
			case windows.WAIT_OBJECT_0 + 1:
				err = ErrClosing
			case windows.WAIT_OBJECT_0 + 2:
				err = ctx.Err()
			default:
				err = windows.ERROR_INVALID_FUNCTION
			}
		}
	}

	windows.CancelIoEx(handle, &op.overlap)
	windows.GetOverlappedResult(handle, &op.overlap, &op.count, true)
	return 0, err
}

func (op *Operation) watchContext(ctx context.Context) error {
	if op.contextDone == ctx.Done() {
		return nil
	}
	op.StopWatching()
	if err := windows.ResetEvent(op.cancel); err != nil {
		return err
	}
	op.contextDone = ctx.Done()
	if op.contextDone != nil {
		callbackDone := make(chan struct{})
		op.callbackDone = callbackDone
		op.stopContext = context.AfterFunc(ctx, func() {
			windows.SetEvent(op.cancel)
			close(callbackDone)
		})
	}
	return nil
}

// StopWatching releases the cancellation callback for short-lived contexts.
func (op *Operation) StopWatching() {
	if op.stopContext != nil {
		if !op.stopContext() {
			<-op.callbackDone
		}
		op.stopContext = nil
		op.callbackDone = nil
	}
	op.contextDone = nil
}

func (op *Operation) Close() error {
	op.StopWatching()
	op.pinned.Unpin()
	return errors.Join(windows.CloseHandle(op.overlap.HEvent), windows.CloseHandle(op.cancel))
}

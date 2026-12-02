package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"shockdock/pkg/ds4"
	"shockdock/pkg/vigembus"
)

type xbox360Target interface {
	Submit(context.Context, vigembus.Report) error
	WaitRumble(context.Context) (vigembus.Rumble, error)
	Close() error
}

type xbox360Change struct {
	revision uint64
	target   xbox360Target
}

type xbox360Feedback struct {
	rumble vigembus.Rumble
	err    error
}

func (s *controllerSession) changeXbox360(change xbox360Change) {
	s.status.XboxRevision = change.revision
	s.status.XboxError = ""
	if err := s.closeXbox360(); err != nil {
		s.status.XboxError = fmt.Sprintf("关闭 Xbox 360 模拟失败：%v", err)
	}
	if change.target != nil {
		s.xboxTarget = change.target
		s.status.XboxEnabled = true
		if s.status.Connected {
			s.submitXbox360(xbox360Report(s.input))
		}
		if s.xboxTarget != nil {
			ctx, cancel := context.WithCancel(s.manager.ctx)
			feedback := make(chan xbox360Feedback)
			s.xboxCancel = cancel
			s.xboxFeedback = feedback
			go readXboxFeedback(ctx, change.target, feedback)
		}
	}
	s.publish()
}

func readXboxFeedback(ctx context.Context, target xbox360Target, feedback chan<- xbox360Feedback) {
	for {
		rumble, err := target.WaitRumble(ctx)
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case feedback <- xbox360Feedback{rumble: rumble, err: err}:
		}
		if err != nil {
			return
		}
	}
}

func (s *controllerSession) closeXbox360() error {
	if s.xboxTarget == nil {
		return nil
	}
	if s.xboxCancel != nil {
		s.xboxCancel()
		s.xboxCancel = nil
	}
	s.xboxFeedback = nil
	s.status.XboxEnabled = false
	s.xboxInput = vigembus.Report{}
	s.xboxSent = false
	s.xboxPending = vigembus.Report{}
	s.stopXboxRetry()
	if s.xboxRumble != (vigembus.Rumble{}) {
		s.xboxRumble = vigembus.Rumble{}
		s.applyGameRumble()
	}
	target := s.xboxTarget
	s.xboxTarget = nil
	return target.Close()
}

func (s *controllerSession) failXbox360(err error) {
	s.status.XboxError = fmt.Sprintf("Xbox 360 模拟通信失败：%v", errors.Join(err, s.closeXbox360()))
}

func (s *controllerSession) submitXbox360(report vigembus.Report) {
	if s.xboxTarget == nil {
		return
	}
	if s.xboxSent && report == s.xboxInput {
		s.stopXboxRetry()
		return
	}
	if s.xboxRetry != nil {
		s.xboxPending = report
		return
	}
	ctx, cancel := context.WithTimeout(s.manager.ctx, 250*time.Millisecond)
	defer cancel()
	if err := s.xboxTarget.Submit(ctx, report); err != nil {
		if errors.Is(err, vigembus.ErrInputNotReady) {
			s.xboxPending = report
			if s.xboxTimer == nil {
				s.xboxTimer = time.NewTimer(4 * time.Millisecond)
			} else {
				s.xboxTimer.Reset(4 * time.Millisecond)
			}
			s.xboxRetry = s.xboxTimer.C
		} else if s.manager.ctx.Err() == nil {
			s.failXbox360(err)
		}
		return
	}
	s.xboxInput = report
	s.xboxSent = true
}

func (s *controllerSession) stopXboxRetry() {
	if s.xboxRetry != nil {
		s.xboxTimer.Stop()
		s.xboxRetry = nil
	}
}

func (s *controllerSession) retryXbox360Input() {
	s.xboxRetry = nil
	s.submitXbox360(s.xboxPending)
	s.publish()
}

func (s *controllerSession) receiveXboxFeedback(feedback xbox360Feedback) {
	if feedback.err != nil {
		s.failXbox360(feedback.err)
	} else if s.gamepad != nil && s.status.Connected && s.xboxRumble != feedback.rumble {
		s.xboxRumble = feedback.rumble
		s.applyGameRumble()
	}
	s.publish()
}

func (s *controllerSession) applyGameRumble() {
	if s.gamepad == nil || s.vibrating {
		return
	}
	if err := s.writeRumble(s.xboxRumble.Large, s.xboxRumble.Small); err != nil {
		s.inputErr = fmt.Sprintf("更新振动失败：%v", err)
		s.stopTimer.Reset(time.Second)
	}
}

var xbox360Buttons = [...]struct {
	ds4  ds4.Button
	xbox vigembus.Button
}{
	{ds4.Cross, vigembus.A}, {ds4.Circle, vigembus.B}, {ds4.Square, vigembus.X}, {ds4.Triangle, vigembus.Y},
	{ds4.Up, vigembus.DPadUp}, {ds4.Down, vigembus.DPadDown}, {ds4.Left, vigembus.DPadLeft}, {ds4.Right, vigembus.DPadRight},
	{ds4.L1, vigembus.LeftShoulder}, {ds4.R1, vigembus.RightShoulder},
	{ds4.L3, vigembus.LeftThumb}, {ds4.R3, vigembus.RightThumb},
	{ds4.Options, vigembus.Start}, {ds4.Share, vigembus.Back}, {ds4.PS, vigembus.Guide},
}

func sameXboxInput(a, b ds4.InputState) bool {
	const unmapped = ds4.L2 | ds4.R2 | ds4.Touchpad
	return a.Buttons&^unmapped == b.Buttons&^unmapped &&
		a.LeftStick == b.LeftStick && a.RightStick == b.RightStick &&
		a.LeftTrigger == b.LeftTrigger && a.RightTrigger == b.RightTrigger
}

func xbox360Report(input ds4.InputState) vigembus.Report {
	var buttons vigembus.Button
	for _, mapping := range xbox360Buttons {
		if input.Pressed(mapping.ds4) {
			buttons |= mapping.xbox
		}
	}
	return vigembus.Report{
		Buttons:      buttons,
		LeftTrigger:  byte(math.Round(input.LeftTrigger * 255)),
		RightTrigger: byte(math.Round(input.RightTrigger * 255)),
		LeftX:        xbox360Axis(input.LeftStick.X),
		LeftY:        xbox360Axis(-input.LeftStick.Y),
		RightX:       xbox360Axis(input.RightStick.X),
		RightY:       xbox360Axis(-input.RightStick.Y),
	}
}

func xbox360Axis(value float64) int16 {
	if value < 0 {
		return int16(math.Round(value * 32768))
	}
	return int16(math.Round(value * 32767))
}

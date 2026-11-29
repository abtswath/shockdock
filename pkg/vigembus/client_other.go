//go:build !windows

package vigembus

import "context"

type Xbox360 struct{}

func OpenXbox360(context.Context) (*Xbox360, error) {
	return nil, ErrUnsupported
}

func (*Xbox360) Submit(context.Context, Report) error {
	return ErrUnsupported
}

func (*Xbox360) WaitRumble(context.Context) (Rumble, error) {
	return Rumble{}, ErrUnsupported
}

func (*Xbox360) Close() error {
	return nil
}

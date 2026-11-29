//go:build windows

package ds4

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"slices"
)

var errInvalidReport = errors.New("无效的 DS4 输入报告")

func ParseInput(connection Connection, report []byte) (InputState, error) {
	if len(report) == 0 {
		return InputState{}, errInvalidReport
	}

	offset := 1
	full := false
	switch {
	case report[0] == 0x01:
		if len(report) < 10 || (len(report) > 10 && len(report) < 64) {
			return InputState{}, errInvalidReport
		}
		full = connection == USB && len(report) >= 64
	case report[0] >= 0x11 && report[0] <= 0x19 && connection == Bluetooth:
		if len(report) < 78 || slices.ContainsFunc(report[78:], func(value byte) bool {
			return value != 0
		}) {
			return InputState{}, errInvalidReport
		}
		report = report[:78]
		if report[1]&0x80 == 0 || reportCRC(0xA1, report[:74]) != binary.LittleEndian.Uint32(report[74:]) {
			return InputState{}, errInvalidReport
		}
		offset = 3
		full = true
	default:
		return InputState{}, errInvalidReport
	}

	data := report[offset:]
	s := InputState{
		Valid:        true,
		LeftStick:    Stick{normalizeAxis(data[0]), normalizeAxis(data[1])},
		RightStick:   Stick{normalizeAxis(data[2]), normalizeAxis(data[3])},
		LeftTrigger:  float64(data[7]) / 255,
		RightTrigger: float64(data[8]) / 255,
	}

	directions := [...]Button{Up, Up | Right, Right, Right | Down, Down, Down | Left, Left, Left | Up}
	hat := data[4] & 0x0F
	if hat < 8 {
		s.Buttons |= directions[hat]
	}

	face := [...]Button{Square, Cross, Circle, Triangle}
	for bit, button := range face {
		if data[4]&(1<<uint(bit+4)) != 0 {
			s.Buttons |= button
		}
	}

	shoulders := [...]Button{L1, R1, L2, R2, Share, Options, L3, R3}
	for bit, button := range shoulders {
		if data[5]&(1<<uint(bit)) != 0 {
			s.Buttons |= button
		}
	}
	if data[6]&0x01 != 0 {
		s.Buttons |= PS
	}
	if data[6]&0x02 != 0 {
		s.Buttons |= Touchpad
	}

	if full {
		count := int(data[32])
		maxReports := 3
		if connection == Bluetooth {
			maxReports = 4
		}
		if count > maxReports {
			return InputState{}, errInvalidReport
		}
		if count > 0 {
			contacts := data[34+(count-1)*9:]
			for i := range s.Touches {
				point := contacts[i*4 : i*4+4]
				x := uint16(point[1]) | uint16(point[2]&0x0F)<<8
				y := uint16(point[2]>>4) | uint16(point[3])<<4
				s.Touches[i] = TouchPoint{
					ID:     point[0] & 0x7F,
					Active: point[0]&0x80 == 0,
					X:      min(x, TouchpadWidth-1),
					Y:      min(y, TouchpadHeight-1),
				}
			}
		}

		level := int(data[29] & 0x0F)
		powered := data[29]&0x10 != 0
		s.PowerConnected = powered
		if level <= 10 {
			s.BatteryKnown = true
			s.BatteryPercent = min(level*10+5, 100)
			s.Charging = powered
		} else if powered && level == 11 {
			s.BatteryKnown = true
			s.BatteryPercent = 100
			s.Full = true
		}
	}

	return s, nil
}

func normalizeAxis(value byte) float64 {
	if value < 128 {
		return float64(int(value)-128) / 128
	}
	return float64(int(value)-128) / 127
}

func RumbleReport(connection Connection, left, right byte) []byte {
	if connection == Bluetooth {
		report := make([]byte, 78)
		report[0] = 0x11
		report[1] = 0xC4
		report[3] = 0x01
		report[6] = right
		report[7] = left
		binary.LittleEndian.PutUint32(report[74:], reportCRC(0xA2, report[:74]))
		return report
	}

	report := make([]byte, 32)
	report[0] = 0x05
	report[1] = 0x01
	report[4] = right
	report[5] = left
	return report
}

func LightbarReport(connection Connection, red, green, blue byte) []byte {
	report := RumbleReport(connection, 0, 0)
	if connection == Bluetooth {
		report[3] = 0x02
		copy(report[8:11], []byte{red, green, blue})
		binary.LittleEndian.PutUint32(report[74:], reportCRC(0xA2, report[:74]))
	} else {
		report[1] = 0x02
		copy(report[6:9], []byte{red, green, blue})
	}
	return report
}

func reportCRC(header byte, data []byte) uint32 {
	crc := crc32.Update(0, crc32.IEEETable, []byte{header})
	return crc32.Update(crc, crc32.IEEETable, data)
}

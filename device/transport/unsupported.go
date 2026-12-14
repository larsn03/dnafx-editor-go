//go:build !linux

// Non-Linux builds compile but offer no transport yet (SPEC §1: Linux tool).
package transport

import "errors"

// ErrUnsupported is returned by Discover/Open on non-Linux platforms.
var ErrUnsupported = errors.New("hidraw transport is Linux-only; build with -tags gousb for libusb")

func Discover(vid, pid uint16) ([]Discovered, error) { return nil, ErrUnsupported }

func Open(d Discovered) (Device, error) { return nil, ErrUnsupported }

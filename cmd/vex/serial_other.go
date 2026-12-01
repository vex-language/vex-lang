//go:build !darwin && !linux && !windows

package main

import (
	"errors"
	"runtime"
)

func openSerial(path string, baud int) (serialPort, error) {
	return nil, errors.New("serial ports aren't supported on " + runtime.GOOS)
}

func makeRaw(fd int) (func(), error) { return nil, errors.ErrUnsupported }

func systemSerialPorts() []string { return nil }

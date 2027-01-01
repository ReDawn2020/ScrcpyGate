//go:build !linux

package framebus

import (
	"errors"
	"image"
	"net"
	"time"
)

var errUnsupported = errors.New("FrameBus requires Linux")

func Dial(string, time.Duration) (net.Conn, error) { return nil, errUnsupported }
func Capture(string) (*image.RGBA, error)          { return nil, errUnsupported }

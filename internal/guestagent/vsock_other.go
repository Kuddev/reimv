//go:build !linux && !darwin

package guestagent

import (
	"errors"
	"net"
)

func ListenVSock() (net.Listener, error) {
	return nil, errors.New("vsock guest requires Linux or macOS")
}

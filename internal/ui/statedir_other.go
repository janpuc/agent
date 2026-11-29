//go:build !linux

package ui

import (
	"errors"
	"net"
	"os"
)

// The live cockpit binds a peer-authenticated socket and pins its state by descriptor, which
// this build supports on Linux only. Fixture mode works everywhere.
var errLiveUnsupported = errors.New("the live cockpit and pairing need Linux")

type stateDir struct{}

type socketListener struct{ net.Listener }

// SetTrustOwnGroup has no effect without live mode.
func SetTrustOwnGroup(bool) {}

func openStateDir(string, bool) (*stateDir, error)             { return nil, errLiveUnsupported }
func (d *stateDir) Close() error                               { return nil }
func (d *stateDir) readFile(string, int64) ([]byte, error)     { return nil, errLiveUnsupported }
func (d *stateDir) writeFile(string, []byte) error             { return errLiveUnsupported }
func (d *stateDir) appendLine(string, []byte) error            { return errLiveUnsupported }
func (d *stateDir) lock() (*os.File, error)                    { return nil, errLiveUnsupported }
func (d *stateDir) listenUnix(string) (*socketListener, error) { return nil, errLiveUnsupported }
func peerAuth(net.Conn, int) error                             { return errLiveUnsupported }

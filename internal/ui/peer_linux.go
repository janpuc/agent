//go:build linux

package ui

import (
	"errors"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// peerAuth checks that the connection is from a Unix socket and the peer UID matches
// the trusted UID or root (0). The trusted UID is configured explicitly or defaults to 0
// (root, the UID tailscaled runs as on aether). The credentials are read through
// SyscallConn, never File and Fd, which would switch the shared socket to blocking mode
// and silently disable every read and write deadline on the connection.
func peerAuth(conn net.Conn, trustedUID int) error {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("not a unix connection")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return err
	}
	var ucred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		ucred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if credErr != nil {
		return credErr
	}
	if ucred.Uid != uint32(trustedUID) && ucred.Uid != 0 {
		return fmt.Errorf("peer uid %d is not trusted (%d) or root", ucred.Uid, trustedUID)
	}
	return nil
}

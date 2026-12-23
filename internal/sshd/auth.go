package sshd

import (
	"net"
	"net/netip"

	"charm.land/ssh"
	gossh "golang.org/x/crypto/ssh"
)

type Identity struct {
	Fingerprint string
	LoginName   string
	Remote      netip.Addr
}

func (i Identity) Guest() bool {
	return i.Fingerprint == ""
}

func acceptAnyKey(ssh.Context, ssh.PublicKey) bool {
	return true
}

func acceptGuest(ssh.Context, gossh.KeyboardInteractiveChallenge) bool {
	return true
}

func identify(sess ssh.Session) Identity {
	return Identity{
		Fingerprint: fingerprint(sess.PublicKey()),
		LoginName:   sess.User(),
		Remote:      address(sess.RemoteAddr()),
	}
}

func fingerprint(key ssh.PublicKey) string {
	if key == nil {
		return ""
	}
	if cert, ok := key.(*gossh.Certificate); ok {
		key = cert.Key
	}
	return gossh.FingerprintSHA256(key)
}

func address(addr net.Addr) netip.Addr {
	parsed, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return netip.Addr{}
	}
	return parsed.Addr().Unmap()
}

package sshd

import (
	"crypto/rand"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	gossh "golang.org/x/crypto/ssh"
)

func onlyIdentity(t *testing.T, p *probe) Identity {
	t.Helper()
	built := p.built()
	if len(built) != 1 {
		t.Fatalf("built %d screens", len(built))
	}
	return built[0]
}

func TestKeyBecomesIdentity(t *testing.T) {
	p := newProbe()
	_, addr := start(t, DefaultLimits(), p.screen)
	signer := newSigner(t)
	mustOpen(t, dial(t, addr, gossh.PublicKeys(signer)))
	id := onlyIdentity(t, p)
	if id.Fingerprint != gossh.FingerprintSHA256(signer.PublicKey()) || id.Guest() {
		t.Errorf("identity = %+v", id)
	}
	if id.LoginName != "mina" || id.Remote.String() != "127.0.0.1" {
		t.Errorf("identity = %+v", id)
	}
}

func writeKeyFiles(t *testing.T, name string, withPrivate bool) (path, fingerprint string) {
	t.Helper()
	pem := hostKey(t)
	signer, err := gossh.ParsePrivateKey(pem)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path+".pub", gossh.MarshalAuthorizedKey(signer.PublicKey()), 0o600); err != nil {
		t.Fatal(err)
	}
	if withPrivate {
		if err := os.WriteFile(path, pem, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path, gossh.FingerprintSHA256(signer.PublicKey())
}

func TestIdentityIsTheKeyThatSigned(t *testing.T) {
	client, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no OpenSSH client")
	}
	p := newProbe()
	_, addr := start(t, DefaultLimits(), p.screen)
	_, port, _ := net.SplitHostPort(addr)
	offered, offeredPrint := writeKeyFiles(t, "offered", false)
	used, usedPrint := writeKeyFiles(t, "used", true)

	log := &output{}
	cmd := exec.CommandContext(t.Context(), client, "-v", "-tt", "-F", "none", "-p", port,
		"-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile="+filepath.Join(t.TempDir(), "hosts"),
		"-i", offered+".pub", "-i", used, "mina@127.0.0.1")
	cmd.Stdout, cmd.Stderr = io.Discard, log
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	eventually(t, "OpenSSH connected", func() bool { return len(p.built()) == 1 })
	if !regexp.MustCompile("Server accepts key:.*" + regexp.QuoteMeta(offeredPrint)).MatchString(log.text()) {
		t.Errorf("the first key was never accepted as an offer:\n%s", log.text())
	}
	if got := onlyIdentity(t, p).Fingerprint; got != usedPrint || got == offeredPrint {
		t.Errorf("fingerprint = %s, want %s", got, usedPrint)
	}
}

func TestCertificateCountsAsItsKey(t *testing.T) {
	p := newProbe()
	_, addr := start(t, DefaultLimits(), p.screen)
	key, authority := newSigner(t), newSigner(t)
	cert := &gossh.Certificate{Key: key.PublicKey(), CertType: gossh.UserCert, ValidPrincipals: []string{"mina"}, ValidBefore: gossh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, authority); err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewCertSigner(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	mustOpen(t, dial(t, addr, gossh.PublicKeys(signer)))
	if id := onlyIdentity(t, p); id.Fingerprint != gossh.FingerprintSHA256(key.PublicKey()) {
		t.Errorf("fingerprint = %s", id.Fingerprint)
	}
}

func TestNoKeyIsGuest(t *testing.T) {
	p := newProbe()
	_, addr := start(t, DefaultLimits(), p.screen)
	mustOpen(t, dial(t, addr, gossh.KeyboardInteractive(noPrompts)))
	if id := onlyIdentity(t, p); !id.Guest() || id.Fingerprint != "" {
		t.Errorf("identity = %+v", id)
	}
}

func TestNoneAuthIsRefused(t *testing.T) {
	_, addr := start(t, DefaultLimits(), newProbe().screen)
	if client, err := gossh.Dial("tcp", addr, clientConfig()); err == nil {
		_ = client.Close()
		t.Fatal("connected without authentication")
	}
}

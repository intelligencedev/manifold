package browser

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func identity(t *testing.T) tls.Certificate {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, e)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"manifold-browser.local"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	raw, e := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	require.NoError(t, e)
	leaf, e := x509.ParseCertificate(raw)
	require.NoError(t, e)
	return tls.Certificate{Certificate: [][]byte{raw}, Leaf: leaf, PrivateKey: key}
}
func TestNativeConnections(t *testing.T) {
	l := fixture(t)
	p, e := l.svc.Pairings(l.ctx)
	require.NoError(t, e)
	now := time.Now()
	p.now = func() time.Time { return now }
	local, remote := identity(t), identity(t)
	pc := Peer{1, "safari", rand.Text(), rand.Text(), fmt.Sprintf("%x", sha256.Sum256(remote.Leaf.Raw))}
	token, code, e := p.Begin(pc)
	require.NoError(t, e)
	now = now.Add(time.Minute)
	require.Error(t, p.Confirm(l.ctx, pc, token, code))
	token, code, e = p.Begin(pc)
	require.NoError(t, e)
	require.NoError(t, p.Confirm(l.ctx, pc, token, code))
	require.Error(t, p.Confirm(l.ctx, pc, token, code))
	server, e := PinnedTLS(local, remote.Leaf, true)
	require.NoError(t, e)
	client, e := PinnedTLS(remote, local.Leaf, false)
	require.NoError(t, e)
	connect := func(who Peer) (*Channel, error) {
		a, b := net.Pipe()
		t.Cleanup(func() { a.Close(); b.Close() })
		a.SetDeadline(time.Now().Add(3 * time.Second))
		b.SetDeadline(time.Now().Add(3 * time.Second))
		wait := make(chan error, 1)
		go func() { wait <- tls.Client(b, client).HandshakeContext(l.ctx) }()
		c, e := p.Connect(l.ctx, who, tls.Server(a, server))
		require.NoError(t, <-wait)
		return c, e
	}
	wrong := pc
	wrong.Profile = rand.Text()
	_, e = connect(wrong)
	require.ErrorIs(t, e, Denied)
	a, e := connect(pc)
	require.NoError(t, e)
	require.NoError(t, a.Accept(l.ctx, 1, a.Epoch(), 1))
	require.Error(t, a.Accept(l.ctx, 1, a.Epoch(), 1))
	require.Error(t, a.Accept(l.ctx, 1, a.Epoch(), 3))
	b, e := connect(pc)
	require.NoError(t, e)
	require.Error(t, a.Accept(l.ctx, 1, a.Epoch(), 2))
	require.NoError(t, b.Accept(l.ctx, 1, b.Epoch(), 1))
	now = now.Add(46 * time.Second)
	require.Error(t, b.Accept(l.ctx, 1, b.Epoch(), 2))
	c, e := connect(pc)
	require.NoError(t, e)
	require.NoError(t, p.Revoke(l.ctx, pc))
	require.Error(t, c.Accept(l.ctx, 1, c.Epoch(), 1))
	_, e = connect(pc)
	require.Error(t, e)
}

package browser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// Peer is populated by the local pairing UI and native host. Neither keys nor
// profile names go into the database. Pin is SHA-256 over certificate DER.
type Peer struct {
	User                                 int64
	Platform, Installation, Profile, Pin string
}

func (p Peer) key() string { return digest([]any{p.User, p.Platform, p.Installation, p.Profile}) }

type challenge struct {
	peer    Peer
	expires time.Time
}
type Pairings struct {
	db      *sql.DB
	mu      sync.Mutex
	pending map[string]challenge
	now     func() time.Time
}

func (s *Service) Pairings(ctx context.Context) (*Pairings, error) {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS browser_connections(
 peer TEXT PRIMARY KEY, pin TEXT NOT NULL, epoch TEXT NOT NULL, sequence INTEGER NOT NULL, updated INTEGER NOT NULL)`)
	if err != nil {
		return nil, err
	}
	return &Pairings{s.db, sync.Mutex{}, map[string]challenge{}, time.Now}, nil
}
func (p *Pairings) Begin(peer Peer) (string, string, error) {
	pin, err := hex.DecodeString(peer.Pin)
	if peer.User < 0 || peer.Platform != "chrome" && peer.Platform != "safari" || len(peer.Installation) < 16 || len(peer.Profile) < 16 || err != nil || len(pin) != 32 {
		return "", "", Denied
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for id, c := range p.pending {
		if !now.Before(c.expires) || c.peer.key() == peer.key() {
			delete(p.pending, id)
		}
	}
	if len(p.pending) >= 16 {
		return "", "", Unavailable
	}
	token := rand.Text()
	p.pending[token] = challenge{peer, now.Add(time.Minute)}
	return token, digest([]any{token, peer})[:8], nil
}

// Confirm is a trusted UI action. Require the native peer to return the full
// token over its authenticated channel. The short display code cannot pair.
func (p *Pairings) Confirm(ctx context.Context, peer Peer, token, display string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.pending[token]
	delete(p.pending, token)
	if !ok || c.peer != peer || display != digest([]any{token, peer})[:8] || !p.now().Before(c.expires) {
		return Denied
	}
	_, err := p.db.ExecContext(ctx, `INSERT INTO browser_connections VALUES(?,?,'',0,?)
 ON CONFLICT(peer) DO UPDATE SET pin=excluded.pin,epoch='',sequence=0,updated=excluded.updated`, peer.key(), peer.Pin, p.now().Unix())
	return err
}
func (p *Pairings) Revoke(ctx context.Context, peer Peer) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, c := range p.pending {
		if c.peer.key() == peer.key() {
			delete(p.pending, k)
		}
	}
	_, err := p.db.ExecContext(ctx, "DELETE FROM browser_connections WHERE peer=?", peer.key())
	return err
}

// PinnedTLS is for local IPC only. Credentials are supplied by the host's
// secure store. Require both standard chain/EKU verification and an exact pin.
func PinnedTLS(identity tls.Certificate, remote *x509.Certificate, server bool) (*tls.Config, error) {
	if remote == nil || identity.PrivateKey == nil || len(identity.Certificate) == 0 {
		return nil, Denied
	}
	roots := x509.NewCertPool()
	roots.AddCert(remote)
	pin := sha256.Sum256(remote.Raw)
	c := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{identity}, SessionTicketsDisabled: true, NextProtos: []string{"manifold-browser/1"}}
	if server {
		c.ClientCAs = roots
		c.ClientAuth = tls.RequireAndVerifyClientCert
	} else {
		c.RootCAs = roots
		c.ServerName = "manifold-browser.local"
	}
	c.VerifyConnection = func(s tls.ConnectionState) error {
		if s.NegotiatedProtocol != "manifold-browser/1" || len(s.VerifiedChains) == 0 || len(s.PeerCertificates) == 0 || sha256.Sum256(s.PeerCertificates[0].Raw) != pin {
			return Denied
		}
		return nil
	}
	return c, nil
}

type Channel struct {
	pairings *Pairings
	peer     Peer
	epoch    string
}

func (p *Pairings) Connect(ctx context.Context, peer Peer, conn *tls.Conn) (*Channel, error) {
	if conn == nil || conn.HandshakeContext(ctx) != nil {
		return nil, Denied
	}
	state := conn.ConnectionState()
	if state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "manifold-browser/1" || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 || fmt.Sprintf("%x", sha256.Sum256(state.PeerCertificates[0].Raw)) != peer.Pin {
		return nil, Denied
	}
	epoch := rand.Text()
	r, err := p.db.ExecContext(ctx, "UPDATE browser_connections SET epoch=?,sequence=0,updated=? WHERE peer=? AND pin=?", digest(epoch), p.now().Unix(), peer.key(), peer.Pin)
	if err != nil {
		return nil, err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return nil, Denied
	}
	return &Channel{p, peer, epoch}, nil
}
func (c *Channel) Epoch() string { return c.epoch }

// Accept advances exactly one sequence number. A new TLS connection takes
// ownership of the epoch, invalidating results from older workers.
func (c *Channel) Accept(ctx context.Context, v int, epoch string, seq int64) error {
	if v != 1 || epoch != c.epoch || seq < 1 {
		return Stale
	}
	p := c.pairings
	now := p.now().Unix()
	r, err := p.db.ExecContext(ctx, `UPDATE browser_connections SET sequence=?,updated=? WHERE peer=? AND pin=? AND epoch=? AND sequence=? AND updated>?`, seq, now, c.peer.key(), c.peer.Pin, digest(epoch), seq-1, now-45)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return Stale
	}
	return nil
}

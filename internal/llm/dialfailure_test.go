package llm

import (
	"errors"
	"net"
	"net/url"
	"os"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/signals"
)

func dialError(ip string, errno syscall.Errno) error {
	return &url.Error{Op: "Post", URL: "http://" + ip, Err: &net.OpError{
		Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP(ip), Port: 80},
		Err: os.NewSyscallError("connect", errno),
	}}
}

func TestTransportErrorCode(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err  error
		want signals.ErrorCode
	}{
		"refused":     {dialError("192.168.1.7", syscall.ECONNREFUSED), signals.ErrProviderUnavailable},
		"timed out":   {dialError("192.168.1.7", syscall.ETIMEDOUT), signals.ErrProviderTimeout},
		"no route":    {dialError("192.168.1.7", syscall.EHOSTUNREACH), signals.ErrNetworkUnreachable},
		"dns":         {&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host"}}, signals.ErrNetworkUnreachable},
		"not network": {errors.New("boom"), ""},
		"nil":         {nil, ""},
	} {
		assert.Equal(t, tc.want, TransportErrorCode(tc.err), name)
	}
}

func TestLocalNetworkBlocked(t *testing.T) {
	t.Parallel()
	blocked := dialError("192.168.1.7", syscall.EHOSTUNREACH)
	for name, tc := range map[string]struct {
		goos string
		err  error
		want bool
	}{
		"private":    {"darwin", blocked, true},
		"link local": {"darwin", dialError("169.254.1.2", syscall.EHOSTUNREACH), true},
		"public":     {"darwin", dialError("8.8.8.8", syscall.EHOSTUNREACH), false},
		"refused":    {"darwin", dialError("192.168.1.7", syscall.ECONNREFUSED), false},
		"linux":      {"linux", blocked, false},
		"untyped":    {"darwin", errors.New("no route to host"), false},
	} {
		assert.Equal(t, tc.want, localNetworkBlocked(tc.goos, tc.err), name)
	}
	assert.Equal(t, runtime.GOOS == "darwin", LocalNetworkBlocked(blocked))
}

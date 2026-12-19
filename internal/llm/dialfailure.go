package llm

import (
	"errors"
	"net"
	"runtime"
	"syscall"

	"manifold/internal/signals"
)

// LocalNetworkAdvice tells the user how to clear a macOS Local Network block.
// It carries no address or error text, so it is safe to show anywhere.
const LocalNetworkAdvice = "macOS may be blocking Manifold from your local network. In System Settings > Privacy & Security > Local Network, turn Manifold off and on again, then reopen it."

// TransportErrorCode classifies a request that failed without an HTTP
// response. It returns "" when err is not a recognized network failure.
func TransportErrorCode(err error) signals.ErrorCode {
	var ne net.Error
	var op *net.OpError
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return signals.ErrProviderUnavailable
	case errors.As(err, &ne) && ne.Timeout():
		return signals.ErrProviderTimeout
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return signals.ErrNetworkUnreachable
	case errors.As(err, &op) && op.Op == "dial":
		return signals.ErrNetworkUnreachable
	}
	return ""
}

// LocalNetworkBlocked reports whether err looks like macOS refusing the app
// access to a host on the local network. macOS reports that as "no route to
// host", so a host that is really offline can match too.
func LocalNetworkBlocked(err error) bool {
	return localNetworkBlocked(runtime.GOOS, err)
}

func localNetworkBlocked(goos string, err error) bool {
	var op *net.OpError
	if goos != "darwin" || !errors.Is(err, syscall.EHOSTUNREACH) || !errors.As(err, &op) {
		return false
	}
	addr, ok := op.Addr.(*net.TCPAddr)
	return ok && (addr.IP.IsPrivate() || addr.IP.IsLinkLocalUnicast())
}

package desktopauth

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
)

// BackendURL confines an authenticated bridge to the private listener. The
// legacy external backend never receives the host credential.
func BackendURL(raw string, authenticated bool) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, errors.New("invalid desktop backend address")
	}
	if !authenticated {
		return target, nil
	}
	ip, ipErr := netip.ParseAddr(target.Hostname())
	port, portErr := strconv.ParseUint(target.Port(), 10, 16)
	if ipErr != nil || ip.Zone() != "" || !ip.IsLoopback() || portErr != nil || port == 0 || target.Scheme != "http" || target.RawQuery != "" || target.ForceQuery || target.Fragment != "" || target.RawPath != "" || (target.Path != "" && target.Path != "/") {
		return nil, errors.New("private desktop backend requires a loopback HTTP origin and port")
	}
	return target, nil
}

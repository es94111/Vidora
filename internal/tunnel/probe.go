package tunnel

import "net"

// ReadinessURL builds the local /readyz probe URL for the address the
// HTTP server actually bound. A wildcard bind (0.0.0.0 / [::]) is
// normalized to the matching loopback address: the probe is local by
// definition, and an unspecified address is not treated as local by
// HTTP proxy handling — with HTTP_PROXY set, the default transport
// would ship the "local" probe to the outbound proxy and a healthy
// instance would look dead. A specific bind address is kept as-is.
func ReadinessURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr + "/readyz"
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		if ip.To4() != nil {
			host = "127.0.0.1"
		} else {
			host = "::1"
		}
	}
	return "http://" + net.JoinHostPort(host, port) + "/readyz"
}

package downloader

import (
	"net/netip"
	"strings"
)

// The address policy mirrors CPython's `ipaddress.is_global`, because the
// Python service decided whether a URL was importable with it. The ranges are
// the IANA special-purpose registries as CPython 3.12 spells them, so a Python
// upgrade that changes a range shows up as a fixture diff rather than as a
// silently widened hole.
var (
	privateV4 = prefixes(
		"0.0.0.0/8",
		"10.0.0.0/8",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.0.170/31",
		"192.0.2.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"240.0.0.0/4",
		"255.255.255.255/32",
	)

	privateV4Exceptions = prefixes(
		"192.0.0.9/32",
		"192.0.0.10/32",
	)

	sharedV4    = prefixes("100.64.0.0/10")
	loopbackV4  = prefixes("127.0.0.0/8")
	linkLocalV4 = prefixes("169.254.0.0/16")
	multicastV4 = prefixes("224.0.0.0/4")
	reservedV4  = prefixes("240.0.0.0/4")

	privateV6 = prefixes(
		"::1/128",
		"::/128",
		"::ffff:0:0/96",
		"64:ff9b:1::/48",
		"100::/64",
		"2001::/23",
		"2001:db8::/32",
		"2002::/16",
		"3fff::/20",
		"fc00::/7",
		"fe80::/10",
	)

	privateV6Exceptions = prefixes(
		"2001:1::1/128",
		"2001:1::2/128",
		"2001:3::/32",
		"2001:4:112::/48",
		"2001:20::/28",
		"2001:30::/28",
	)

	loopbackV6  = prefixes("::1/128")
	linkLocalV6 = prefixes("fe80::/10")
	multicastV6 = prefixes("ff00::/8")
	reservedV6  = prefixes(
		"::/8",
		"100::/8",
		"200::/7",
		"400::/6",
		"800::/5",
		"1000::/4",
		"4000::/3",
		"6000::/3",
		"8000::/3",
		"A000::/3",
		"C000::/3",
		"E000::/4",
		"F000::/5",
		"F800::/6",
		"FE00::/9",
	)
)

func prefixes(values ...string) []netip.Prefix {
	result := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		result = append(result, netip.MustParsePrefix(value))
	}
	return result
}

// IsPublicAddress reports whether address is globally routable, so the importer
// never fetches a local host, a metadata endpoint or a carrier-grade NAT peer.
//
// The zone suffix is dropped first: "fe80::1%en0" is a link-local address, and
// Python decided it the same way.
func IsPublicAddress(address string) bool {
	if index := strings.IndexByte(address, '%'); index >= 0 {
		address = address[:index]
	}
	parsed, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	// An IPv4-mapped IPv6 address takes all of its flags from the address it
	// maps to, so "::ffff:93.184.216.34" is public while "::ffff:127.0.0.1" is
	// not.
	if parsed.Is4In6() {
		parsed = parsed.Unmap()
	}
	if parsed.Is4() {
		return publicV4(parsed)
	}
	return publicV6(parsed)
}

func publicV4(address netip.Addr) bool {
	if matchesAny(address, privateV4) && !matchesAny(address, privateV4Exceptions) {
		return false
	}
	if matchesAny(address, loopbackV4) || matchesAny(address, linkLocalV4) ||
		matchesAny(address, reservedV4) || matchesAny(address, multicastV4) {
		return false
	}
	// 100.64.0.0/10 is neither private nor global, so Python rejected it too.
	return !matchesAny(address, sharedV4)
}

func publicV6(address netip.Addr) bool {
	if matchesAny(address, privateV6) && !matchesAny(address, privateV6Exceptions) {
		return false
	}
	return !(matchesAny(address, loopbackV6) || matchesAny(address, linkLocalV6) ||
		matchesAny(address, reservedV6) || matchesAny(address, multicastV6))
}

func matchesAny(address netip.Addr, table []netip.Prefix) bool {
	for _, prefix := range table {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

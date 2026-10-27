"""Canonical-origin transport policy; TLS terminates at an explicitly trusted proxy."""
import ipaddress
import os
import urllib.parse
from dataclasses import dataclass


LOOPBACK_HOSTS = {"localhost", "127.0.0.1", "::1"}


def _origin(value):
    if any(char.isspace() or ord(char) < 32 for char in value) or "\\" in value:
        raise ValueError("Invalid origin characters.")
    parsed = urllib.parse.urlsplit(value)
    try:
        port = parsed.port
    except ValueError:
        raise ValueError("Invalid origin port.") from None
    if port == 0:
        raise ValueError("Invalid origin port.")
    if (parsed.scheme not in {"http", "https"} or not parsed.hostname
            or parsed.username or parsed.password or parsed.path not in {"", "/"}
            or parsed.query or parsed.fragment):
        raise ValueError("Origin must contain only scheme, host and optional port.")
    hostname = parsed.hostname.lower()
    host = f"[{hostname}]" if ":" in hostname else hostname
    if port and port != (443 if parsed.scheme == "https" else 80):
        host += f":{port}"
    return f"{parsed.scheme}://{host}"


@dataclass(frozen=True)
class Policy:
    origin: str
    proxies: tuple
    trust_client_ip: bool = False

    def client_ip(self, headers, peer):
        """Resolve the rate-limit IP using the explicit forwarding opt-in."""
        address = ipaddress.ip_address(peer)
        if self.trust_client_ip:
            address = self._forwarded_ip(headers, address)
        return str(getattr(address, "ipv4_mapped", None) or address)

    def activity_ip(self, headers, peer):
        """Resolve sign-in/device metadata independently of the rate-limit key."""
        address = ipaddress.ip_address(peer)
        try:
            address = self._forwarded_ip(headers, address)
        except ValueError:
            # Older proxies need not forward a client IP unless strict mode is on.
            pass
        return str(getattr(address, "ipv4_mapped", None) or address)

    def _forwarded_ip(self, headers, peer):
        if not self.secure or not any(peer in network for network in self.proxies):
            raise ValueError("Client IP forwarding requires a trusted HTTPS proxy.")
        values = headers.get_all("X-Forwarded-For", [])
        if len(values) != 1 or not values[0] or values[0] != values[0].strip() or "%" in values[0]:
            raise ValueError("Exactly one canonical client IP header is required.")
        return ipaddress.ip_address(values[0])

    @property
    def secure(self):
        return self.origin.startswith("https://")

    def request_origin(self, headers, peer):
        forwarded = any(headers.get_all(name) for name in (
            "Forwarded", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Forwarded-For", "X-Real-IP",
        ))
        hosts = headers.get_all("Host", [])
        if len(hosts) != 1:
            raise ValueError("Exactly one Host header is required.")
        host = hosts[0]
        if any(char in host for char in "/?#"):
            raise ValueError("Invalid Host authority.")
        if self.origin:
            address = ipaddress.ip_address(peer)
            if not any(address in network for network in self.proxies):
                raise ValueError("Requests must arrive through the trusted TLS proxy.")
            if (headers.get_all("X-Forwarded-Proto", []) != ["https"]
                    or headers.get("Forwarded") is not None
                    or headers.get_all("X-Forwarded-Host", [host]) != [host]
                    or _origin("https://" + host) != self.origin):
                raise ValueError("Invalid proxy protocol or public host.")
            self.client_ip(headers, peer)
            return self.origin
        if forwarded:
            raise ValueError("Forwarded headers from an untrusted peer are forbidden.")
        if not ipaddress.ip_address(peer).is_loopback:
            raise ValueError("HTTP development access is limited to loopback.")
        origin = _origin("http://" + host)
        if urllib.parse.urlsplit(origin).hostname not in LOOPBACK_HOSTS:
            raise ValueError("HTTP development Host must be localhost or a loopback literal.")
        return origin


def policy():
    raw = os.environ.get("VIDORA_PUBLIC_ORIGIN", "").strip()
    proxy_values = os.environ.get("VIDORA_TRUSTED_PROXIES", "").strip()
    origin = _origin(raw) if raw else ""
    if origin and not origin.startswith("https://"):
        raise ValueError("VIDORA_PUBLIC_ORIGIN must use HTTPS; omit it for localhost HTTP.")
    networks = tuple(ipaddress.ip_network(value.strip(), strict=True)
                     for value in proxy_values.split(",") if value.strip())
    if any(network.prefixlen == 0 for network in networks):
        raise ValueError("Trust specific proxy addresses, never all peers.")
    if bool(origin) != bool(networks):
        raise ValueError("VIDORA_PUBLIC_ORIGIN and VIDORA_TRUSTED_PROXIES must be configured together.")
    trust_client_ip = os.environ.get("VIDORA_TRUST_PROXY_CLIENT_IP", "0")
    if trust_client_ip not in {"0", "1"}:
        raise ValueError("VIDORA_TRUST_PROXY_CLIENT_IP must be 0 or 1.")
    if trust_client_ip == "1" and not origin:
        raise ValueError("Client IP forwarding requires the trusted HTTPS proxy deployment configuration.")
    return Policy(origin, networks, trust_client_ip == "1")


def validate_config(host, auth_enabled, turnstile_enabled):
    configured = policy()
    if not configured.origin and host not in LOOPBACK_HOSTS:
        raise ValueError("Non-loopback binds require the trusted HTTPS proxy deployment configuration.")
    callback = urllib.parse.urlsplit(os.environ.get("VIDORA_GOOGLE_REDIRECT_URI", ""))
    if not configured.origin and auth_enabled and (callback.scheme != "http" or callback.hostname not in LOOPBACK_HOSTS):
        raise ValueError("External or HTTPS callbacks require the trusted HTTPS proxy deployment configuration.")
    if configured.origin:
        if not auth_enabled:
            raise ValueError("Public deployment requires Google OAuth.")
        if (callback.path != "/auth/callback" or callback.query or callback.fragment
                or _origin(urllib.parse.urlunsplit((callback.scheme, callback.netloc, "", "", ""))) != configured.origin):
            raise ValueError("Google callback must be VIDORA_PUBLIC_ORIGIN/auth/callback.")
    return configured


def same_origin(headers, origin):
    if headers.get("Sec-Fetch-Site") not in {None, "same-origin", "none"}:
        return False
    supplied = headers.get_all("Origin", [])
    if not supplied:
        return True  # Non-browser clients; browser mutations send Origin / Fetch Metadata.
    try:
        return len(supplied) == 1 and _origin(supplied[0]) == origin
    except ValueError:
        return False

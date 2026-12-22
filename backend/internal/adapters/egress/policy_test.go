package egress

import (
	"errors"
	"net/netip"
	"testing"
)

func TestPolicyCheck(t *testing.T) {
	tests := []struct {
		name, addr string
		allowed    bool
	}{
		// Públicas.
		{"public IPv4", "8.8.8.8:443", true},
		{"public IPv4 next to a private range", "172.32.0.1:443", true},
		{"public IPv4 next to CGNAT", "100.128.0.1:80", true},
		{"public IPv6", "[2606:4700:4700::1111]:443", true},
		{"allowed port 8080", "8.8.8.8:8080", true},
		{"allowed port 8443", "8.8.8.8:8443", true},

		// Puertos.
		{"SSH port", "8.8.8.8:22", false},
		{"SMTP port", "8.8.8.8:25", false},
		{"database port", "8.8.8.8:5432", false},

		// Loopback y "esta red".
		{"loopback", "127.0.0.1:80", false},
		{"loopback range", "127.255.255.254:80", false},
		{"IPv6 loopback", "[::1]:80", false},
		{"unspecified IPv4", "0.0.0.0:80", false},
		{"this network", "0.1.2.3:80", false},
		{"unspecified IPv6", "[::]:80", false},

		// Redes privadas.
		{"10/8", "10.0.0.1:80", false},
		{"172.16/12 start", "172.16.0.1:80", false},
		{"172.16/12 end", "172.31.255.255:80", false},
		{"192.168/16", "192.168.1.1:80", false},
		{"IPv6 unique local", "[fc00::1]:80", false},
		{"AWS IPv6 metadata", "[fd00:ec2::254]:80", false},
		{"CGNAT", "100.64.0.1:80", false},
		{"Alibaba metadata", "100.100.100.200:80", false},

		// Link-local y metadata.
		{"cloud metadata", "169.254.169.254:80", false},
		{"IPv6 link-local", "[fe80::1]:80", false},
		{"IPv6 link-local with zone", "[fe80::1%eth0]:80", false},
		{"Oracle metadata", "192.0.0.192:80", false},

		// Multicast, broadcast y reservados.
		{"multicast", "224.0.0.1:80", false},
		{"IPv6 multicast", "[ff02::1]:80", false},
		{"broadcast", "255.255.255.255:80", false},
		{"reserved", "240.0.0.1:80", false},
		{"benchmark", "198.18.0.1:80", false},
		{"documentation", "192.0.2.1:80", false},
		{"IPv6 documentation", "[2001:db8::1]:80", false},

		// Una IPv4 privada escrita dentro de una IPv6.
		{"IPv4-mapped loopback", "[::ffff:127.0.0.1]:80", false},
		{"IPv4-mapped metadata", "[::ffff:169.254.169.254]:80", false},
		{"IPv4-compatible loopback", "[::127.0.0.1]:80", false},
		{"NAT64 of loopback", "[64:ff9b::7f00:1]:80", false},
		{"6to4 of loopback", "[2002:7f00:1::1]:80", false},
		{"Teredo", "[2001:0:4136:e378::1]:80", false},
		{"IPv6 outside 2000::/3", "[4000::1]:80", false},
	}
	policy := NewPolicy(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := policy.Check(netip.MustParseAddrPort(tt.addr))
			if tt.allowed && err != nil {
				t.Errorf("Check(%s) = %v, want allowed", tt.addr, err)
			}
			if !tt.allowed && !errors.Is(err, ErrDestinationBlocked) {
				t.Errorf("Check(%s) = %v, want ErrDestinationBlocked", tt.addr, err)
			}
		})
	}
}

// Las excepciones abren solo su rango y nunca los puertos.
func TestPolicyExceptions(t *testing.T) {
	policy := NewPolicy([]netip.Prefix{
		netip.MustParsePrefix("172.18.0.0/16"),
		netip.MustParsePrefix("10.1.2.3/8"), // con bits de host: vale como 10.0.0.0/8
	})
	for addr, allowed := range map[string]bool{
		"172.18.0.5:8080":          true,
		"[::ffff:172.18.0.5]:8080": true, // la misma IPv4 escrita como IPv6
		"10.200.0.1:80":            true,
		"172.19.0.1:8080":          false,
		"127.0.0.1:8080":           false,
		"169.254.169.254:80":       false,
		"172.18.0.5:5432":          false,
	} {
		err := policy.Check(netip.MustParseAddrPort(addr))
		if allowed != (err == nil) {
			t.Errorf("Check(%s) = %v, want allowed=%v", addr, err, allowed)
		}
	}
}

// El motivo llega a los logs: tiene que nombrar el caso que importa, no un
// genérico, sobre todo con la metadata de la nube.
func TestPolicyCheckReasons(t *testing.T) {
	policy := NewPolicy(nil)
	for addr, want := range map[string]string{
		"169.254.169.254:80": "link-local (includes cloud metadata)",
		"127.0.0.1:80":       "loopback",
		"10.0.0.1:80":        "private network",
		"100.64.0.1:80":      "reserved range 100.64.0.0/10",
		"8.8.8.8:22":         "port not allowed",
	} {
		var blocked *BlockedError
		if err := policy.Check(netip.MustParseAddrPort(addr)); !errors.As(err, &blocked) || blocked.Reason != want {
			t.Errorf("Check(%s) = %v, want reason %q", addr, err, want)
		}
	}
}

func TestPolicyControl(t *testing.T) {
	policy := NewPolicy(nil)
	for _, tt := range []struct{ network, address string }{
		{"udp4", "8.8.8.8:443"},
		{"tcp4", "not-an-address"},
		{"tcp4", "127.0.0.1:443"},
	} {
		if err := policy.control(tt.network, tt.address, nil); !errors.Is(err, ErrDestinationBlocked) {
			t.Errorf("control(%s, %s) = %v, want blocked", tt.network, tt.address, err)
		}
	}
	if err := policy.control("tcp6", "[2606:4700:4700::1111]:443", nil); err != nil {
		t.Errorf("control on a public address = %v", err)
	}
}

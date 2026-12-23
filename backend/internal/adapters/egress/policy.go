// Package egress es el adaptador de salida HTTP de los nodos action.http
// (ADR-010): un cliente que solo se conecta a destinos públicos, sin proxy ni
// redirects. La URL la elige el usuario, así que sin esta política un
// workflow podría usar al servidor para llegar a la red interna, a la base o
// al servicio de metadata de la nube (SSRF).
package egress

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"syscall"
)

// ErrDestinationBlocked es la causa de todo error por un destino no permitido.
// Llega envuelto en los errores de net/http: se detecta con errors.Is.
var ErrDestinationBlocked = errors.New("destination is not allowed")

// BlockedError nombra el destino rechazado, para los logs.
type BlockedError struct {
	Address string
	Reason  string
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("%v: %s (%s)", ErrDestinationBlocked, e.Address, e.Reason)
}

func (e *BlockedError) Unwrap() error { return ErrDestinationBlocked }

// defaultPorts son los puertos permitidos. Acotarlos evita usar el servidor
// para hablar con otros protocolos (SMTP, SSH, bases de datos) en hosts
// públicos; los cuatro cubren las APIs HTTP habituales.
var defaultPorts = map[uint16]bool{80: true, 443: true, 8080: true, 8443: true}

// blockedPrefixes son los rangos que no son internet pública y que los
// métodos de netip.Addr no cubren. Los que sí cubren (loopback, privados,
// link-local, multicast, no especificada) se chequean aparte.
var blockedPrefixes = mustPrefixes(
	// IPv4
	"0.0.0.0/8",       // "esta red"
	"100.64.0.0/10",   // CGNAT; incluye la metadata de Alibaba (100.100.100.200)
	"192.0.0.0/24",    // asignaciones del IETF; incluye la metadata de Oracle (192.0.0.192)
	"192.0.2.0/24",    // documentación (TEST-NET-1)
	"192.88.99.0/24",  // relay 6to4 (obsoleto)
	"198.18.0.0/15",   // benchmarks
	"198.51.100.0/24", // documentación (TEST-NET-2)
	"203.0.113.0/24",  // documentación (TEST-NET-3)
	"240.0.0.0/4",     // reservado, incluye el broadcast 255.255.255.255
	// IPv6: las tres primeras llevan una IPv4 adentro y podrían apuntar a
	// una privada a través de un traductor.
	"::/96",          // IPv4-compatible (obsoleto), por ejemplo ::127.0.0.1
	"64:ff9b::/96",   // NAT64
	"64:ff9b:1::/48", // NAT64 de uso local
	"2002::/16",      // 6to4
	"2001::/32",      // Teredo
	"2001:db8::/32",  // documentación
	"100::/64",       // descarte
)

// globalIPv6 es el único rango de IPv6 asignado a direcciones públicas.
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

// Policy decide a qué direcciones se puede conectar el cliente.
type Policy struct {
	// allowed son excepciones explícitas a los rangos bloqueados, para
	// desarrollo (por ejemplo la red de Docker Compose). Nunca vacían el
	// bloqueo entero: solo abren esos rangos.
	allowed []netip.Prefix
	ports   map[uint16]bool
}

// NewPolicy arma la política por defecto con las excepciones dadas. Un
// prefijo con bits de host (10.1.2.3/8) vale como su red: Contains los ignora.
func NewPolicy(allowed []netip.Prefix) Policy {
	return Policy{allowed: slices.Clone(allowed), ports: defaultPorts}
}

// Check devuelve nil si se puede conectar a addr, o un *BlockedError.
func (p Policy) Check(addr netip.AddrPort) error {
	if !p.ports[addr.Port()] {
		return &BlockedError{Address: addr.String(), Reason: "port not allowed"}
	}
	// Una IPv4 escrita como IPv6 (::ffff:127.0.0.1) se evalúa como IPv4:
	// si no, esquivaría los rangos IPv4.
	ip := addr.Addr().Unmap()
	for _, a := range p.allowed {
		if a.Contains(ip) {
			return nil
		}
	}
	if reason := nonPublic(ip); reason != "" {
		return &BlockedError{Address: addr.String(), Reason: reason}
	}
	return nil
}

// nonPublic dice por qué ip no es una dirección pública, o "" si lo es.
func nonPublic(ip netip.Addr) string {
	switch {
	case !ip.IsValid():
		return "invalid address"
	case ip.IsUnspecified():
		return "unspecified address"
	case ip.IsLoopback():
		return "loopback"
	case ip.IsPrivate():
		return "private network"
	case ip.IsLinkLocalUnicast():
		return "link-local (includes cloud metadata)"
	case ip.IsMulticast(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast():
		return "multicast"
	case !ip.IsGlobalUnicast():
		return "not a global unicast address"
	case ip.Is6() && !globalIPv6.Contains(ip):
		return "IPv6 outside the global unicast range"
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return "reserved range " + p.String()
		}
	}
	return ""
}

// control se engancha en net.Dialer: corre después de resolver el DNS y antes
// de cada conexión, con la IP real. Chequear acá, y no la URL antes del
// request, es lo que evita el DNS rebinding (un nombre que resuelve a una IP
// pública al validar y a una privada al conectar) y cubre todas las IPs de un
// nombre y cada reintento de conexión.
func (p Policy) control(network, address string, _ syscall.RawConn) error {
	if network != "tcp4" && network != "tcp6" {
		return &BlockedError{Address: address, Reason: "network " + network + " not allowed"}
	}
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return &BlockedError{Address: address, Reason: "unparseable address"}
	}
	return p.Check(addr)
}

package httpapi

import (
	"context"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// Límites del login (spec §11). Son inferencias para el MVP: dejan pasar a
// una persona que se equivoca varias veces y frenan un ataque de diccionario.
const (
	// Cada IP arranca con loginBurst intentos y recupera uno cada loginRefill
	// (≈5 por minuto sostenidos).
	loginBurst  = 10
	loginRefill = 12 * time.Second
	// Argon2id usa ~19 MiB por hash: maxConcurrentLogins acota la memoria que
	// puede consumir una ráfaga de logins (≈76 MiB), venga de donde venga.
	maxConcurrentLogins = 4
	loginQueueWait      = 3 * time.Second
	// Cada cuánto se descartan los buckets que ya se recargaron por completo.
	limiterSweepInterval = time.Minute
)

// ipRateLimiter es un token bucket por IP, en memoria. Alcanza para una sola
// instancia del API; con varias réplicas habría que moverlo a un almacén
// compartido.
type ipRateLimiter struct {
	mu        sync.Mutex
	buckets   map[netip.Prefix]*bucket
	burst     float64
	refill    time.Duration
	now       func() time.Time
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newIPRateLimiter(burst int, refill time.Duration, now func() time.Time) *ipRateLimiter {
	return &ipRateLimiter{
		buckets:   make(map[netip.Prefix]*bucket),
		burst:     float64(burst),
		refill:    refill,
		now:       now,
		lastSweep: now(),
	}
}

// allow consume un intento de la IP. Si no quedan, devuelve cuánto falta para
// el próximo (para el header Retry-After).
func (l *ipRateLimiter) allow(ip netip.Addr) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.sweep(now)
	key := clientKey(ip)
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = l.refilled(b, now)
	b.last = now
	if b.tokens < 1 {
		wait := time.Duration((1 - b.tokens) * float64(l.refill))
		return false, wait
	}
	b.tokens--
	return true, 0
}

// rateLimited responde 429 con Retry-After en segundos enteros, redondeando
// hacia arriba: reintentar antes volvería a fallar.
func (a *api) rateLimited(w http.ResponseWriter, r *http.Request, wait time.Duration, message string) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	a.fail(w, r, errorf(http.StatusTooManyRequests, codeRateLimited, message))
}

func (l *ipRateLimiter) refilled(b *bucket, now time.Time) float64 {
	elapsed := now.Sub(b.last)
	return math.Min(l.burst, b.tokens+float64(elapsed)/float64(l.refill))
}

// sweep borra los buckets llenos: equivalen a una IP que nunca intentó, así
// que olvidarlos no cambia el resultado y la memoria no crece sin límite.
func (l *ipRateLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < limiterSweepInterval {
		return
	}
	l.lastSweep = now
	for key, b := range l.buckets {
		if l.refilled(b, now) >= l.burst {
			delete(l.buckets, key)
		}
	}
}

// clientKey agrupa IPv6 por /64: es lo que suele recibir un solo cliente, y
// sin agruparlas un atacante tendría millones de direcciones (y de buckets).
func clientKey(ip netip.Addr) netip.Prefix {
	ip = ip.Unmap()
	bits := 32
	if ip.Is6() {
		bits = 64
	}
	prefix, _ := ip.Prefix(bits) // solo falla con bits fuera de rango
	return prefix
}

// remoteIP es la IP de la conexión. No se usa X-Forwarded-For: sin un proxy
// de confianza delante, el cliente podría falsearlo para evadir el límite.
func remoteIP(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	return ip, err == nil
}

// concurrencyGate limita cuántas operaciones costosas corren a la vez.
type concurrencyGate struct {
	slots chan struct{}
	wait  time.Duration
}

func newConcurrencyGate(size int, wait time.Duration) *concurrencyGate {
	return &concurrencyGate{slots: make(chan struct{}, size), wait: wait}
}

// acquire espera un lugar como máximo g.wait. Si lo obtiene, quien llama
// debe llamar a release.
func (g *concurrencyGate) acquire(ctx context.Context) bool {
	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	select {
	case g.slots <- struct{}{}:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (g *concurrencyGate) release() { <-g.slots }

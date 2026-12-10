package httpapi

import (
	"context"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// fakeClock es un reloj que avanza solo cuando el test lo pide.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestIPRateLimiterRefillsOverTime(t *testing.T) {
	clock := &fakeClock{t: testNow}
	l := newIPRateLimiter(2, 10*time.Second, clock.now)
	ip := netip.MustParseAddr("192.0.2.1")

	for range 2 {
		if ok, _ := l.allow(ip); !ok {
			t.Fatal("burst should be allowed")
		}
	}
	ok, wait := l.allow(ip)
	if ok || wait != 10*time.Second {
		t.Fatalf("allow = %v, %v; want false, 10s", ok, wait)
	}
	clock.advance(4 * time.Second)
	if ok, wait := l.allow(ip); ok || wait != 6*time.Second {
		t.Fatalf("after 4s: allow = %v, %v; want false, 6s", ok, wait)
	}
	clock.advance(6 * time.Second)
	if ok, _ := l.allow(ip); !ok {
		t.Fatal("one attempt should be back after the refill period")
	}
}

func TestIPRateLimiterGroupsIPv6By64(t *testing.T) {
	l := newIPRateLimiter(1, time.Minute, (&fakeClock{t: testNow}).now)
	if ok, _ := l.allow(netip.MustParseAddr("2001:db8:1:2::1")); !ok {
		t.Fatal("first attempt should be allowed")
	}
	if ok, _ := l.allow(netip.MustParseAddr("2001:db8:1:2:ffff::9")); ok {
		t.Error("another address in the same /64 must share the bucket")
	}
	if ok, _ := l.allow(netip.MustParseAddr("2001:db8:1:3::1")); !ok {
		t.Error("a different /64 must have its own bucket")
	}
	// Una IPv4 mapeada en IPv6 es la misma IPv4.
	if ok, _ := l.allow(netip.MustParseAddr("192.0.2.1")); !ok {
		t.Fatal("first IPv4 attempt should be allowed")
	}
	if ok, _ := l.allow(netip.MustParseAddr("::ffff:192.0.2.1")); ok {
		t.Error("IPv4-mapped address must share the IPv4 bucket")
	}
}

func TestIPRateLimiterForgetsRefilledClients(t *testing.T) {
	clock := &fakeClock{t: testNow}
	l := newIPRateLimiter(2, time.Second, clock.now)
	l.allow(netip.MustParseAddr("192.0.2.1"))
	l.allow(netip.MustParseAddr("192.0.2.2"))

	clock.advance(limiterSweepInterval)
	l.allow(netip.MustParseAddr("192.0.2.3"))
	if len(l.buckets) != 1 {
		t.Errorf("buckets = %d, want only the latest client", len(l.buckets))
	}
}

func TestRemoteIP(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "[2001:db8::1]:443"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if ip, ok := remoteIP(req); !ok || ip != netip.MustParseAddr("2001:db8::1") {
		t.Errorf("remoteIP = %v, %v; want the connection address, ignoring X-Forwarded-For", ip, ok)
	}
	req.RemoteAddr = "not an address"
	if _, ok := remoteIP(req); ok {
		t.Error("unparsable address must be rejected")
	}
}

func TestConcurrencyGate(t *testing.T) {
	g := newConcurrencyGate(1, 20*time.Millisecond)
	if !g.acquire(context.Background()) {
		t.Fatal("first acquire should succeed")
	}
	if g.acquire(context.Background()) {
		t.Fatal("second acquire must time out while the slot is taken")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if g.acquire(ctx) {
		t.Fatal("acquire must give up when the request is cancelled")
	}
	g.release()
	if !g.acquire(context.Background()) {
		t.Fatal("acquire should succeed after release")
	}
}

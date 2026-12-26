package main

import (
	"errors"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	guessWindow       = 15 * time.Minute
	maxWrongPasswords = 20
)

var ErrTooManyPasswords = errors.New("too many wrong passwords, try again in 15 minutes")

// guesses limits how often someone can try in 15 minutes.
type guesses struct {
	sync.Mutex
	max   int
	times map[string][]time.Time
}

func newGuesses(max int) *guesses {
	return &guesses{max: max, times: map[string][]time.Time{}}
}

// allow counts a guess, unless there were too many already.
func (g *guesses) allow(who string) bool {
	g.Lock()
	defer g.Unlock()
	maps.DeleteFunc(g.times, func(_ string, times []time.Time) bool {
		return time.Since(times[len(times)-1]) > guessWindow
	})
	recent := []time.Time{}
	for _, at := range g.times[who] {
		if time.Since(at) < guessWindow {
			recent = append(recent, at)
		}
	}
	if len(recent) >= g.max {
		return false
	}
	g.times[who] = append(recent, time.Now())
	return true
}

// forgive takes back the last guess, because it was right.
func (g *guesses) forgive(who string) {
	g.Lock()
	defer g.Unlock()
	if times := g.times[who]; len(times) > 1 {
		g.times[who] = times[:len(times)-1]
	} else {
		delete(g.times, who)
	}
}

func (g *guesses) clear(who string) {
	g.Lock()
	defer g.Unlock()
	delete(g.times, who)
}

// visitor is the address someone comes from. Only a proxy on a private network is believed about it.
func visitor(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	address, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if address.IsPrivate() || address.IsLoopback() {
		forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if original, err := netip.ParseAddr(strings.TrimSpace(forwarded[len(forwarded)-1])); err == nil {
			address = original
		}
	}
	address = address.Unmap()
	if address.Is6() {
		network, _ := address.Prefix(64) // one home has many IPv6 addresses
		return network.String()
	}
	return address.String()
}

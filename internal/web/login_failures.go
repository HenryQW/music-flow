package web

import (
	"net/netip"
	"time"
)

// The aggregate failure limit also bounds the number of stored peers.
const maxLoginFailures = 100
const maxPeerLoginFailures = 10

type loginFailures struct {
	until time.Time
	total int
	peers map[netip.Addr]int
}

// limited runs under the server lock. Only the transport peer identifies the
// client. Group IPv6 addresses by subnet and unknown peers under one key.
func (f *loginFailures) limited(remote string, now time.Time, failed bool) bool {
	if !now.Before(f.until) {
		*f = loginFailures{until: now.Add(time.Minute), peers: make(map[netip.Addr]int)}
	}
	peer, _ := netip.ParseAddrPort(remote)
	addr := peer.Addr().Unmap()
	if addr.Is6() {
		addr = netip.PrefixFrom(addr, 64).Masked().Addr()
	}
	if f.total >= maxLoginFailures || f.peers[addr] >= maxPeerLoginFailures {
		return true
	}
	if failed {
		f.peers[addr]++
		f.total++
	}
	return false
}

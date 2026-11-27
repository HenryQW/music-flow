package web

import (
	"fmt"
	"testing"
	"time"
)

func TestLoginFailureIsolationAndExpiry(t *testing.T) {
	var f loginFailures
	now := time.Now()
	for range maxPeerLoginFailures {
		if f.limited("[2001:db8::1]:3000", now, true) {
			t.Fatal("blocked before the peer limit")
		}
	}
	if !f.limited("[2001:db8::2]:4000", now, false) {
		t.Fatal("a second address in the same subnet has a separate budget")
	}
	for range maxLoginFailures {
		if f.limited("192.0.2.1:3000", now, false) {
			t.Fatal("one peer or successful sign-ins blocked another peer")
		}
	}
	for i := 0; i < maxLoginFailures-maxPeerLoginFailures; i++ {
		if f.limited(fmt.Sprintf("192.0.2.%d:3000", i+1), now, true) {
			t.Fatal("blocked before the aggregate limit")
		}
	}
	if !f.limited("198.51.100.1:4000", now, false) || f.limited("[2001:db8::1]:4000", now.Add(time.Minute), false) {
		t.Fatal("aggregate or peer limit has the wrong expiry")
	}
}

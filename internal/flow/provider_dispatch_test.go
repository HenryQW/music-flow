package flow

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type dispatchTransport func(*http.Request) (*http.Response, error)

func (f dispatchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Virtual time and an in-memory transport make request timing deterministic.
// A delayed check must not consume the interval before the request is sent.
func TestProviderDispatchDelayedCheck(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes", "AcoustID"} {
		for _, cancel := range []bool{false, true} {
			name := "spacing"
			if cancel {
				name = "cancellation"
			}
			t.Run(provider+"/"+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					sent := make(chan time.Time, 2)
					client := &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
						sent <- time.Now()
						return &http.Response{StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
					})}
					interval := time.Second
					var ask func(context.Context) error
					if provider == "MusicBrainz" {
						c := newMusicBrainz(nil)
						c.client = client
						ask = func(ctx context.Context) error { _, err := c.get(ctx, "/release"); return err }
					} else if provider == "iTunes" {
						c := newITunes(nil)
						c.client, c.limit = client, 1
						interval = c.window
						ask = func(ctx context.Context) error { _, err := c.get(ctx, "/lookup", url.Values{}, true); return err }
					} else {
						c := newAcoustID()
						c.client = client
						interval = c.interval
						ask = func(ctx context.Context) error { _, err := c.Lookup(ctx, 1, "synthetic"); return err }
					}
					entered, release := make(chan struct{}), make(chan struct{})
					first, stopFirst := context.WithCancel(t.Context())
					defer stopFirst()
					first = context.WithValue(first, providerRequestCheckKey{}, func() error {
						close(entered)
						<-release
						return nil
					})
					firstDone, secondDone := make(chan error, 1), make(chan error, 1)
					go func() { firstDone <- ask(first) }()
					<-entered
					second := context.WithValue(t.Context(), providerRequestCheckKey{}, func() error { return nil })
					if cancel {
						var stop context.CancelFunc
						second, stop = context.WithTimeout(second, interval/2)
						defer stop()
					}
					go func() { secondDone <- ask(second) }()
					synctest.Wait()
					time.Sleep(interval + interval/2)
					if cancel {
						if err := <-secondDone; !errors.Is(err, context.DeadlineExceeded) {
							t.Fatalf("queued request did not stop at its deadline: %v", err)
						}
						stopFirst()
					}
					close(release)
					firstErr := <-firstDone
					if cancel {
						if !errors.Is(firstErr, context.Canceled) || len(sent) != 0 {
							t.Fatal("cancelled check sent a request", firstErr)
						}
						ask(t.Context())
						if len(sent) != 1 {
							t.Fatal("cancelled request kept dispatch locked")
						}
						return
					}
					<-secondDone
					firstAt, secondAt := <-sent, <-sent
					if gap := secondAt.Sub(firstAt); gap < interval {
						t.Fatalf("requests sent %v apart; require at least %v", gap, interval)
					}
				})
			})
		}
	}
}

func TestProviderDispatchUnusedCapacity(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes", "AcoustID"} {
		for _, stop := range []string{"rejected check", "cancelled check", "cancelled wait"} {
			t.Run(provider+"/"+stop, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var sent []time.Time
					client := &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
						sent = append(sent, time.Now())
						return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(""))}, nil
					})}
					interval := time.Second
					var ask func(context.Context) error
					if provider == "MusicBrainz" {
						c := newMusicBrainz(nil)
						c.client = client
						ask = func(ctx context.Context) error { _, err := c.get(ctx, "/release"); return err }
					} else if provider == "iTunes" {
						c := newITunes(nil)
						c.client, c.limit = client, 1
						interval = c.window
						ask = func(ctx context.Context) error { _, err := c.get(ctx, "/lookup", url.Values{}, true); return err }
					} else {
						c := newAcoustID()
						c.client = client
						interval = c.interval
						ask = func(ctx context.Context) error { _, err := c.Lookup(ctx, 1, "synthetic"); return err }
					}
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					want := errors.New("the reviewed identity changed")
					ready := time.Now().Add(interval / 4)
					if stop == "cancelled wait" {
						ask(t.Context())
						ready = time.Now().Add(interval)
						want = context.Canceled
						go func() { time.Sleep(interval / 4); cancel() }()
					} else {
						ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
							time.Sleep(interval / 4)
							if stop == "cancelled check" {
								cancel()
								return nil
							}
							return want
						})
						if stop == "cancelled check" {
							want = context.Canceled
						}
					}
					before := len(sent)
					if err := ask(ctx); !errors.Is(err, want) || len(sent) != before {
						t.Fatalf("stopped request sent or lost its error: sent %d, error %v", len(sent)-before, err)
					}
					ask(t.Context())
					if len(sent) != before+1 || !sent[before].Equal(ready) {
						t.Fatalf("unused reservation delayed the next send: %v; want %v", sent, ready)
					}
					ask(t.Context())
					if len(sent) != before+2 || sent[before+1].Sub(sent[before]) < interval {
						t.Fatalf("sent requests were not paced: %v", sent)
					}
				})
			})
		}
	}
}

func TestITunesRetryAfterDelaysOtherLookups(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sent []time.Time
				c := newITunes(nil)
				c.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
					sent = append(sent, time.Now())
					if len(sent) == 1 {
						return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"120"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
					}
					return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(""))}, nil
				})}
				if _, err := c.get(t.Context(), "/search", url.Values{}, true); err == nil || len(sent) != 1 {
					t.Fatalf("rate-limited search was accepted or retried: %v, %d requests", err, len(sent))
				}
				short, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if _, err := c.get(short, "/lookup", url.Values{}, true); err == nil || !strings.Contains(err.Error(), "asked for a pause") || len(sent) != 1 {
					t.Fatalf("lookup did not honor the pause: %v, %d requests", err, len(sent))
				}
				_, _ = c.get(t.Context(), "/lookup", url.Values{}, true)
				if len(sent) != 2 || sent[1].Sub(sent[0]) != 2*time.Minute {
					t.Fatalf("lookup did not resume at the end of the pause: %v", sent)
				}
			})
		})
	}
}

func TestAcoustIDBusyRetryChecksSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent []time.Time
		checks := 0
		admitted := false
		c := newAcoustID()
		c.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
			sent = append(sent, time.Now())
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"2"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		ctx := context.WithValue(t.Context(), automationDispatchKey{}, func(context.Context) (func(), error) {
			admitted = true
			return func() { admitted = false }, nil
		})
		ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
			if !admitted {
				t.Error("checked the source before policy admission")
			}
			checks++
			return nil
		})
		_, _ = c.Lookup(ctx, 1, "synthetic")
		if len(sent) != 2 || sent[1].Sub(sent[0]) < 2*time.Second || checks != 2 {
			t.Fatalf("busy retry sent at %v with %d source checks", sent, checks)
		}
	})
}

func TestProviderTransportCancellation(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes", "AcoustID"} {
		for _, phase := range []string{"transport", "body"} {
			for _, stop := range []string{"cancel", "deadline"} {
				t.Run(provider+"/"+phase+"/"+stop, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						ctx, cancel := context.WithTimeout(t.Context(), time.Second)
						defer cancel()
						want := context.DeadlineExceeded
						if stop == "cancel" {
							want = context.Canceled
							go func() { time.Sleep(time.Millisecond); cancel() }()
						}
						sent := 0
						client := &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
							sent++
							if phase == "transport" {
								<-r.Context().Done()
								return nil, r.Context().Err()
							}
							body, writer := io.Pipe()
							go func() {
								<-r.Context().Done()
								writer.CloseWithError(r.Context().Err())
							}()
							return &http.Response{StatusCode: 200, Body: body}, nil
						})}
						var err error
						if provider == "MusicBrainz" {
							c := newMusicBrainz(nil)
							c.client = client
							_, err = c.get(ctx, "/release")
						} else if provider == "iTunes" {
							c := newITunes(nil)
							c.client = client
							_, err = c.get(ctx, "/lookup", url.Values{}, true)
						} else {
							c := newAcoustID()
							c.client = client
							_, err = c.Lookup(ctx, 1, "synthetic")
						}
						var failure *ProviderError
						if !errors.Is(err, want) || errors.As(err, &failure) || sent != 1 {
							t.Fatalf("cancellation lost or retried: sent %d, error %v", sent, err)
						}
					})
				})
			}
		}
	}
}

// Requests are one second apart; a busy answer is retried once after the pause
// it asks for, and a wait beyond the caller's deadline fails at once.
func TestMusicBrainzRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent []time.Duration
		start, busy := time.Now(), 2
		c := newMusicBrainz(nil)
		c.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
			sent = append(sent, time.Since(start))
			response := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}
			if len(sent) == busy+1 {
				time.Sleep(200 * time.Millisecond)
				response.StatusCode = 503
				response.Header.Set("Retry-After", "2")
			}
			return response, nil
		})}
		ask := func() {
			if _, err := c.get(t.Context(), "/release"); err != nil {
				t.Error(err)
			}
		}
		ask()
		ask()
		// The pause delays the request that already waits as well as the retry.
		var wg sync.WaitGroup
		wg.Go(ask)
		wg.Go(ask)
		wg.Wait()
		want := []time.Duration{0, time.Second, 2 * time.Second, 4200 * time.Millisecond, 5200 * time.Millisecond}
		if !slices.Equal(sent, want) {
			t.Fatalf("requests at %v, want %v", sent, want)
		}
		short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, err := c.get(short, "/release")
		var provider *ProviderError
		if !errors.As(err, &provider) || !strings.Contains(err.Error(), "one request per second") || len(sent) != 5 {
			t.Fatalf("a request inside the pause was not refused: %v", err)
		}
	})
}

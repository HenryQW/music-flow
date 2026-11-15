package flow

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type dispatchTransport func(*http.Request) (*http.Response, error)

func (f dispatchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Virtual time and an in-memory transport make request timing deterministic.
// A delayed check must not consume the interval before the request is sent.
func TestProviderDispatchDelayedCheck(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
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
					} else {
						c := newITunes(nil)
						c.client, c.limit = client, 1
						interval = c.window
						ask = func(ctx context.Context) error { _, err := c.get(ctx, "/lookup", url.Values{}, true); return err }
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
					second := t.Context()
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
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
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
					} else {
						c := newITunes(nil)
						c.client, c.limit = client, 1
						interval = c.window
						ask = func(ctx context.Context) error { _, err := c.get(ctx, "/lookup", url.Values{}, true); return err }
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

func TestProviderTransportCancellation(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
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
						} else {
							c := newITunes(nil)
							c.client = client
							_, err = c.get(ctx, "/lookup", url.Values{}, true)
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

package flow

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.senan.xyz/taglib"
)

func TestAcoustIDFetchCancellation(t *testing.T) {
	for _, tc := range []struct{ phase, stop string }{{"transport", "cancel"}, {"body", "deadline"}} {
		phase, stop := tc.phase, tc.stop
		t.Run(phase+"/"+stop, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				want := error(context.DeadlineExceeded)
				if stop == "cancel" {
					want = context.Canceled
					go func() { time.Sleep(time.Millisecond); cancel() }()
				}
				c := newAcoustID()
				c.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
					if phase == "transport" {
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					body, writer := io.Pipe()
					go func() { <-r.Context().Done(); writer.CloseWithError(r.Context().Err()) }()
					return &http.Response{StatusCode: 200, Body: body}, nil
				})}
				_, retry, err := c.fetch(ctx, "")
				if !errors.Is(err, want) || retry {
					t.Fatalf("cancelled %s: retry=%v error=%v", phase, retry, err)
				}
			})
		})
	}
}

func TestAcoustIDLiveContextFailures(t *testing.T) {
	for _, phase := range []string{"timeout", "body"} {
		t.Run(phase, func(t *testing.T) {
			c := newAcoustID()
			c.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
				if phase == "timeout" {
					return nil, context.DeadlineExceeded
				}
				body, writer := io.Pipe()
				writer.CloseWithError(errors.New("synthetic body failure"))
				return &http.Response{StatusCode: 200, Body: body}, nil
			})}
			_, retry, err := c.fetch(t.Context(), "")
			var failure *ProviderError
			want := "did not answer in time"
			if phase == "body" {
				want = "response was interrupted"
			}
			if !retry || !errors.As(err, &failure) || !strings.Contains(failure.Message, want) {
				t.Fatalf("live context %s: retry=%v error=%v", phase, retry, err)
			}
		})
	}
}

func TestCheckFingerprintCancellationKeepsEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	short := source(t, s, "flac")
	src := filepath.Join(filepath.Dir(short), "synthetic-noise.flac")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "anoisesrc=d=10:c=pink:r=48000:seed=7", src); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(src, metadata().Tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(short); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.AcoustID.SetKey("synthetic-key"); err != nil {
		t.Fatal(err)
	}
	s.AcoustID.interval = 0
	s.AcoustID.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"ok","results":[]}`))}, nil
	})}
	j := mustJob(t, s)
	if err := s.CheckFingerprint(t.Context(), j.ID, j.Revision, nil); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"transport", "body"} {
		t.Run(phase, func(t *testing.T) {
			before := mustJob(t, s)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.AcoustID.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
				if phase == "transport" {
					cancel()
					return nil, r.Context().Err()
				}
				body, writer := io.Pipe()
				go func() { cancel(); writer.CloseWithError(context.Canceled) }()
				return &http.Response{StatusCode: 200, Body: body}, nil
			})}
			err := s.CheckFingerprint(ctx, before.ID, before.Revision, nil)
			after := mustJob(t, s)
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(before.AcoustID, after.AcoustID) {
				t.Fatalf("cancelled %s changed evidence or lost cancellation: error=%v before=%+v after=%+v", phase, err, before.AcoustID, after.AcoustID)
			}
		})
	}
}

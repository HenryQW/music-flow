package web

import (
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReviewDetailDoesNotRetainUnrelatedJobs(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	// Large, valid skipped jobs amplify the difference between streaming and
	// retaining the entire decoded list. No media or provider is involved.
	body := `{"State":"skipped","Message":"` + strings.Repeat("x", 128<<10) + `"}`
	_, err := f.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(2) UNION ALL SELECT i+1 FROM n WHERE i<1001)
		INSERT INTO jobs(id,source,body) SELECT i,printf('synthetic-%d',i),? FROM n`, body)
	if err != nil {
		t.Fatal(err)
	}
	body = ""
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	stop := make(chan struct{})
	peak := make(chan uint64, 1)
	go func() {
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		var high uint64
		for {
			var current runtime.MemStats
			runtime.ReadMemStats(&current)
			if current.HeapAlloc > high {
				high = current.HeapAlloc
			}
			select {
			case <-stop:
				peak <- high
				return
			case <-ticker.C:
			}
		}
	}()
	w := f.request("GET", "/review?id=1", "", "")
	close(stop)
	high := <-peak
	if w.Code != http.StatusOK {
		t.Fatalf("detail status=%d", w.Code)
	}
	growth := uint64(0)
	if high > before.HeapAlloc {
		growth = high - before.HeapAlloc
	}
	t.Logf("1,000 jobs: heap growth %d bytes", growth)
	if growth > 90<<20 {
		t.Fatalf("detail retained unrelated full job bodies: heap growth %d bytes", growth)
	}
}

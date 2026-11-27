package flow

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	syntheticLidarrKey = "synthetic-lidarr-key-0123456789"
	queueGroup         = "11111111-2222-4333-8444-555555555555"
	otherGroup         = "66666666-7777-4888-8999-aaaaaaaaaaaa"
)

// queueItem is one synthetic queue record. An empty group has no album. The
// record identifier follows the title, so a moved item keeps its identifier.
type queueItem struct{ title, group string }

func lidarrKeyFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lidarr-key")
	if err := os.WriteFile(path, []byte(syntheticLidarrKey+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// syntheticLidarr serves the requested slice of items as Lidarr's paged queue
// under the /lidarr base path, and fails the test on any request a read-only
// queue client must not send.
func syntheticLidarr(t *testing.T, items []queueItem, requests *atomic.Int32) *httptest.Server {
	return changingLidarr(t, func(int32) []queueItem { return items }, requests)
}

// changingLidarr serves the queue that items returns for the nth request,
// so a test can change the queue between page reads.
func changingLidarr(t *testing.T, queue func(n int32) []queueItem, requests *atomic.Int32) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		items := queue(requests.Add(1))
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/lidarr/api/v1/queue" || r.Header.Get("X-Api-Key") != syntheticLidarrKey || strings.Contains(r.URL.String(), syntheticLidarrKey) || q.Has("apikey") || q.Get("includeAlbum") != "true" || q.Get("includeUnknownArtistItems") != "true" {
			t.Errorf("unexpected Lidarr request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("pageSize"))
		start := min(max(page-1, 0)*size, len(items))
		records := []map[string]any{}
		for _, item := range items[start:min(start+size, len(items))] {
			id := fnv.New32a()
			id.Write([]byte(item.title))
			record := map[string]any{"id": id.Sum32(), "albumId": 0, "title": item.title, "status": "completed", "trackedDownloadState": "importPending", "outputPath": "/synthetic/" + item.title}
			if item.group != "" {
				record["albumId"], record["album"] = 7, map[string]any{"foreignAlbumId": item.group}
			}
			records = append(records, record)
		}
		json.NewEncoder(w).Encode(map[string]any{"page": page, "pageSize": size, "totalRecords": len(items), "records": records})
	}))
	t.Cleanup(server.Close)
	return server
}

func TestLidarrQueueBusy(t *testing.T) {
	many := make([]queueItem, 250)
	for i := range many {
		many[i] = queueItem{"Other " + strconv.Itoa(i), otherGroup}
	}
	matchLast := append(append([]queueItem{}, many...), queueItem{"Wanted release", strings.ToUpper(queueGroup)})
	for _, c := range []struct {
		name     string
		items    []queueItem
		busy     bool
		titles   []string
		requests int32
	}{
		{"empty queue", nil, false, nil, 1},
		{"other release group", []queueItem{{"Other", otherGroup}}, false, nil, 1},
		{"same release group in any case", []queueItem{{"Other", otherGroup}, {"Wanted release", strings.ToUpper(queueGroup)}}, true, []string{"Wanted release"}, 1},
		{"unknown artist item", []queueItem{{"Unknown import", ""}}, true, []string{"Unknown import"}, 1},
		{"invalid release group", []queueItem{{"Odd import", "not-an-identifier"}}, true, []string{"Odd import"}, 1},
		// More than one page is read twice: 11 and 10 pages.
		{"match on the last page", matchLast, true, []string{"Wanted release"}, 22},
		{"many pages without a match", many, false, nil, 20},
	} {
		t.Run(c.name, func(t *testing.T) {
			var requests atomic.Int32
			server := syntheticLidarr(t, c.items, &requests)
			q, err := NewLidarrQueue(server.URL+"/lidarr/", lidarrKeyFile(t))
			if err != nil {
				t.Fatal(err)
			}
			got, err := q.Check(context.Background(), queueGroup)
			if err != nil {
				t.Fatal(err)
			}
			if got.Busy != c.busy || strings.Join(got.Titles, "|") != strings.Join(c.titles, "|") || requests.Load() != c.requests {
				t.Fatalf("check = %+v after %d requests, want busy %v titles %q after %d", got, requests.Load(), c.busy, c.titles, c.requests)
			}
		})
	}
}

func TestLidarrQueueFailures(t *testing.T) {
	page := func(total int, records string) string {
		return `{"page":1,"pageSize":` + strconv.Itoa(lidarrQueuePageSize) + `,"totalRecords":` + strconv.Itoa(total) + `,"records":` + records + `}`
	}
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.Write([]byte(page(0, "[]")))
	}))
	defer target.Close()
	for _, c := range []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"unauthorized", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }, "refused the API key (HTTP 401)"},
		{"server error", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, "unexpected response (HTTP 500)"},
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/api/v1/queue", http.StatusFound)
		}, "Redirects are not followed"},
		{"oversized page", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"pad":"` + strings.Repeat("x", lidarrQueueBody) + `",` + page(0, "[]")[1:]))
		}, "exceeded 1 MiB"},
		{"malformed JSON", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"page":1,`)) }, "could not be read"},
		{"missing total", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"page":1,"pageSize":` + strconv.Itoa(lidarrQueuePageSize) + `,"records":[]}`))
		}, "could not be read"},
		{"paging ignored", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(page(150, `[`+strings.Repeat(`{"title":"x","album":{"foreignAlbumId":"`+otherGroup+`"}},`, 149)+`{"title":"x"}]`)))
		}, "do not add up"},
		{"too many pages", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(page(lidarrQueuePages*lidarrQueuePageSize+1, "[]")))
		}, "more than the " + strconv.Itoa(lidarrQueuePages*lidarrQueuePageSize)},
		{"timeout", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, "did not answer in time"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				c.handler(w, r)
			}))
			defer server.Close()
			q, err := NewLidarrQueue(server.URL, lidarrKeyFile(t))
			if err != nil {
				t.Fatal(err)
			}
			q.timeout = 200 * time.Millisecond
			got, err := q.Check(context.Background(), queueGroup)
			var provider *ProviderError
			if !errors.As(err, &provider) || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), syntheticLidarrKey) || got.Busy || requests.Load() != 1 {
				t.Fatalf("check = %+v, %v after %d requests, want a provider error containing %q after one request", got, err, requests.Load(), c.want)
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("a redirect was followed")
	}
}

// Lidarr re-sorts the queue for each page request. An item that moves to an
// earlier page between reads, or a total that changes, must fail the check,
// never read as a clear queue.
func TestLidarrQueueChangesDuringRead(t *testing.T) {
	n := lidarrQueuePageSize + 5
	before := make([]queueItem, n)
	for i := range before {
		before[i] = queueItem{"Other " + strconv.Itoa(i), otherGroup}
	}
	before[n-1] = queueItem{"Wanted release", queueGroup}
	// The wanted item moves to the first page after the first page was read.
	after := append([]queueItem{before[n-1]}, before[:n-1]...)
	grown := append(append([]queueItem{}, before...), queueItem{"New", otherGroup})
	duplicate := append(append([]queueItem{}, before[:n-1]...), before[0])
	for _, c := range []struct {
		name  string
		queue func(int32) []queueItem
	}{
		{"item moves to an earlier page", func(r int32) []queueItem {
			if r == 1 {
				return before
			}
			return after
		}},
		{"a later page repeats an item", func(int32) []queueItem { return duplicate }},
		{"total changes on a later page", func(r int32) []queueItem {
			if r == 1 {
				return before
			}
			return grown
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var requests atomic.Int32
			server := changingLidarr(t, c.queue, &requests)
			q, err := NewLidarrQueue(server.URL+"/lidarr", lidarrKeyFile(t))
			if err != nil {
				t.Fatal(err)
			}
			got, err := q.Check(context.Background(), queueGroup)
			var provider *ProviderError
			if !errors.As(err, &provider) || !strings.Contains(err.Error(), "changed while it was read") || got.Busy {
				t.Fatalf("check = %+v, %v, want a changed-queue provider error", got, err)
			}
		})
	}
}

func TestLidarrQueueKeepsBlockingEvidenceFromEitherRead(t *testing.T) {
	var requests atomic.Int32
	before := make([]queueItem, lidarrQueuePageSize+1)
	for i := range before {
		before[i] = queueItem{"Import " + strconv.Itoa(i), otherGroup}
	}
	before[0].group = queueGroup
	before[1].group = queueGroup
	after := append([]queueItem(nil), before...)
	after[0].group = otherGroup
	after[len(after)-1].group = queueGroup
	server := changingLidarr(t, func(n int32) []queueItem {
		if n <= 2 {
			return before
		}
		return after
	}, &requests)
	q, err := NewLidarrQueue(server.URL+"/lidarr", lidarrKeyFile(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := q.Check(t.Context(), queueGroup)
	if err != nil || !got.Busy || got.Blocking != 3 || strings.Join(got.Titles, ", ") != "Import 0, Import 1, Import 25" || requests.Load() != 4 {
		t.Fatalf("check %+v after %d requests: %v", got, requests.Load(), err)
	}
}

func TestLidarrQueueSetupAndCancellation(t *testing.T) {
	keyFile := lidarrKeyFile(t)
	if q, err := NewLidarrQueue("", ""); q != nil || err != nil {
		t.Fatalf("unconfigured = %v, %v, want not set up without error", q, err)
	}
	if _, err := (*LidarrQueue)(nil).Check(context.Background(), queueGroup); err == nil || !strings.Contains(err.Error(), "not set up") {
		t.Fatalf("unconfigured check error = %v", err)
	}
	for _, c := range []struct{ address, keyFile string }{
		{"http://lidarr:8686", ""},
		{"", keyFile},
		{"http://user:secret-part@lidarr:8686", keyFile},
		{"http://lidarr:8686?apikey=secret-part", keyFile},
		{"http://lidarr:8686#secret-part", keyFile},
		{"ftp://lidarr:8686", keyFile},
		{"lidarr:8686", keyFile},
		{"http://lidarr:8686", filepath.Join(t.TempDir(), "missing")},
	} {
		if q, err := NewLidarrQueue(c.address, c.keyFile); q != nil || err == nil || strings.Contains(err.Error(), "secret-part") {
			t.Errorf("NewLidarrQueue(%q) = %v, %v, want an error without the address", c.address, q, err)
		}
	}

	var requests atomic.Int32
	server := syntheticLidarr(t, nil, &requests)
	q, err := NewLidarrQueue(server.URL+"/lidarr", keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Check(context.Background(), "not-a-release-group"); err == nil {
		t.Fatal("an invalid release group was checked")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := q.Check(ctx, queueGroup); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled check error = %v", err)
	}
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Check(context.Background(), queueGroup); err == nil || !strings.Contains(err.Error(), "API key file") {
		t.Fatalf("check without its key file error = %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("%d requests sent by checks that must fail first", requests.Load())
	}
}

package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// These fixtures are opaque synthetic bytes, not audio. No media tools or
// worker are needed to exercise discovery, selection and independent review.
func collectionNullReview(t *testing.T, s *Store) Job {
	t.Helper()
	source := "synthetic-source.flac"
	if err := os.WriteFile(filepath.Join(s.InputPath, source), []byte("synthetic source bytes, not media"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(filepath.Join(s.InputPath, source))
	if err != nil {
		t.Fatal(err)
	}
	j := Job{Source: source, SourceHash: hash, State: "review", Duration: 1, Proposed: Metadata{Tags: releaseTags("1/1", "1/1", "Imported")}, Draft: map[string]string{"TITLE": "Manual title", "ARTIST": "Manual artist"}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return j
}

func collectionNullSelected(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Independent original artist", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestCollectionNullRetainsEvidence(t *testing.T) {
	for _, field := range []string{"collection trackCount", "resultCount"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			body := collectionBody
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.RequestURI() != "/lookup?country=HK&entity=song&id=20&limit=200" {
					t.Errorf("unexpected provider request %s", r.URL)
				}
				fmt.Fprint(w, body)
			})
			before := collectionNullSelected(t, s, j)
			if calls.Load() != 1 {
				t.Fatal("native selection did not reuse the successful guarded cache")
			}
			history, _ := s.History(j.ID)
			sourcePath := filepath.Join(s.InputPath, j.Source)
			source, _ := os.ReadFile(sourcePath)
			outputPath := filepath.Join(s.OutputPath, "unrelated.bin")
			if err := os.WriteFile(outputPath, []byte("synthetic unchanged output"), 0600); err != nil {
				t.Fatal(err)
			}
			if field == "resultCount" {
				body = strings.Replace(collectionBody, `"resultCount":2`, `"resultCount":null`, 1)
			} else {
				body = strings.Replace(collectionBody, `"trackCount":1`, `"trackCount":null`, 1)
			}
			body = strings.Replace(body, "Candidate <title>", "Unaccepted null response", 1)
			err := discover(t, s, before, true)
			if err == nil {
				t.Error("explicit null was accepted as zero or absence")
			}
			got := mustJob(t, s)
			oldLookup, newLookup := *before.Lookup, *got.Lookup
			oldLookup.Collection, newLookup.Collection = nil, nil
			oldLookup.CollectionIntegrity, newLookup.CollectionIntegrity = "", ""
			if !reflect.DeepEqual(oldLookup, newLookup) {
				t.Error("null response replaced earlier successful candidates or their origin")
			}
			if !reflect.DeepEqual(before.Selected, got.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, got.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, got.DraftITunesArtist) || !reflect.DeepEqual(before.DraftResolution, got.DraftResolution) || !reflect.DeepEqual(before.DraftArtistResolution, got.DraftArtistResolution) || !reflect.DeepEqual(before.Draft, got.Draft) || !reflect.DeepEqual(before.Proposed, got.Proposed) || got.Approved != nil || got.State != "review" || got.Pending != nil || !reflect.DeepEqual(before.Owned, got.Owned) {
				t.Error("null response changed independent decisions, metadata, queue or ownership")
			}
			attempt := got.Lookup.Collection
			if attempt.Status != "failed" || attempt.Failure != "iTunes returned ambiguous, noncanonical or unsupported collection data." || attempt.Number != before.Lookup.Collection.Number+1 || attempt.Store != "HK" || attempt.ID != 20 || attempt.Source != before.Source || attempt.SourceHash != before.SourceHash || attempt.At.IsZero() || !attempt.At.After(before.Lookup.Collection.At) || !attempt.Fresh || attempt.Listed != 0 || attempt.Reported != 0 {
				t.Error("null response did not retain an exact truthful failed attempt", attempt)
			}
			if calls.Load() != 2 {
				t.Error("malformed response retried or skipped dispatch", calls.Load())
			}
			var cached int
			if err := s.db.QueryRow("SELECT count(*) FROM itunes_cache").Scan(&cached); err != nil {
				t.Fatal(err)
			}
			if cached != 0 {
				t.Error("null response left a reusable strict-cache success", cached)
			}
			afterHistory, _ := s.History(j.ID)
			if len(afterHistory) != len(history)+2 || !reflect.DeepEqual(history, afterHistory[:len(history)]) {
				t.Fatal("attempt History lost earlier events or failed atomic recording")
			}
			for _, event := range afterHistory[len(history):] {
				if strings.Contains(event.Message, "Unaccepted null") || strings.Contains(event.Message, "Independent original") || strings.Contains(event.Message, "unsupported collection data") {
					t.Error("provider or private evidence leaked into History")
				}
			}
			body = collectionBody
			if err := discover(t, s, got, false); err != nil {
				t.Fatal("same identifier could not recover without bypass", err)
			}
			recovered := mustJob(t, s)
			if calls.Load() != 3 || recovered.Lookup.Collection.Status != "candidates observed; completeness not established" || recovered.Lookup.Collection.Failure != "" || recovered.Lookup.Collection.Fresh || recovered.Lookup.Collection.Number != before.Lookup.Collection.Number+2 {
				t.Error("same-identifier recovery reused malformed cache or lost the true latest outcome", calls.Load())
			}
			if !reflect.DeepEqual(before.Selected, recovered.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, recovered.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, recovered.DraftITunesArtist) {
				t.Error("recovery silently replaced earlier selection or field consent")
			}
			afterSource, _ := os.ReadFile(sourcePath)
			afterOutput, _ := os.ReadFile(outputPath)
			if !bytes.Equal(source, afterSource) || string(afterOutput) != "synthetic unchanged output" {
				t.Fatal("provider boundary changed source/output bytes")
			}
		})
	}
}

func TestCollectionNullNumericBoundaries(t *testing.T) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(collectionBody), &envelope); err != nil {
		t.Fatal(err)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(envelope["results"], &entries); err != nil {
		t.Fatal(err)
	}
	fields := []string{"trackId", "collectionId", "discNumber", "discCount", "trackNumber", "trackCount", "trackTimeMillis"}
	for index, context := range []string{"wrapper", "song"} {
		for _, field := range fields {
			t.Run(context+"/"+field, func(t *testing.T) {
				var originalFields map[string]json.RawMessage
				if err := json.Unmarshal(entries[index], &originalFields); err != nil {
					t.Fatal(err)
				}
				encode := func(key string, value json.RawMessage) []byte {
					var entry map[string]json.RawMessage
					if err := json.Unmarshal(entries[index], &entry); err != nil {
						t.Fatal(err)
					}
					delete(entry, field)
					if value != nil {
						entry[key] = value
					}
					encoded, _ := json.Marshal(entry)
					copyEntries := append([]json.RawMessage{}, entries...)
					copyEntries[index] = encoded
					body, _ := json.Marshal(map[string]any{"resultCount": 2, "results": copyEntries})
					return body
				}
				names := []string{field, strings.ToUpper(field)}
				if strings.Contains(field, "s") {
					names = append(names, strings.Replace(field, "s", "ſ", 1))
				}
				for _, key := range names {
					if _, err := collectionResponse(encode(key, json.RawMessage(" null ")), 20); err == nil {
						t.Errorf("explicit null accepted for modeled field %s", key)
					}
				}
				permitted := field != "collectionId" && (context == "wrapper" || field != "trackId")
				for _, value := range []json.RawMessage{nil, json.RawMessage("0")} {
					results, err := collectionResponse(encode(field, value), 20)
					if (err == nil) != permitted {
						t.Errorf("omission/zero behavior changed for %s: %s, error %v", field, value, err)
						continue
					}
					if permitted {
						raw, _ := json.Marshal(results[index])
						var observed map[string]json.RawMessage
						_ = json.Unmarshal(raw, &observed)
						if string(observed[field]) != "0" {
							t.Error("allowed omission/zero did not remain numeric zero", field)
						}
					}
				}
				for _, bad := range []string{"-1", "1.0", "1e0", `"1"`} {
					if _, err := collectionResponse(encode(field, json.RawMessage(bad)), 20); err == nil {
						t.Errorf("existing integer/negative rejection changed: %s=%s", field, bad)
					}
				}
				duplicate := strings.TrimSuffix(string(entries[index]), "}") + `,"` + strings.ToUpper(field) + `":null}`
				copyEntries := append([]json.RawMessage{}, entries...)
				copyEntries[index] = json.RawMessage(duplicate)
				if _, present := originalFields[field]; present {
					body, _ := json.Marshal(map[string]any{"results": copyEntries})
					if _, err := collectionResponse(body, 20); err == nil {
						t.Error("duplicate alias hid an explicit null")
					}
				}
			})
		}
	}
	for _, key := range []string{"resultCount", "RESULTCOUNT", "reſultCount"} {
		t.Run(key, func(t *testing.T) {
			for _, results := range []json.RawMessage{envelope["results"], json.RawMessage("[]")} {
				body, _ := json.Marshal(map[string]any{key: json.RawMessage("null"), "results": results})
				if _, err := collectionResponse(body, 20); err == nil {
					t.Error("explicit null resultCount accepted")
				}
			}
		})
	}
	for _, raw := range []string{`{"results":[]}`, `{"resultCount":0,"results":[]}`, `{"results":` + string(envelope["results"]) + `}`} {
		if _, err := collectionResponse([]byte(raw), 20); err != nil {
			t.Error("allowed resultCount omission/zero rejected", err)
		}
	}
	for _, raw := range []string{`{"resultCount":0,"results":` + string(envelope["results"]) + `}`, `{"resultCount":-1,"results":[]}`, `{"resultCount":0.0,"results":[]}`, `{"resultCount":0e0,"results":[]}`, `{"resultCount":"0","results":[]}`, `{"resultCount":2,"RESULTCOUNT":null,"results":` + string(envelope["results"]) + `}`} {
		if _, err := collectionResponse([]byte(raw), 20); err == nil {
			t.Error("invalid or duplicate resultCount accepted", raw)
		}
	}
}

func TestCollectionNullEarlierCacheCannotSupplySuccess(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	// Earlier strict-cache entries retained typed results, losing the difference
	// between an omitted count and an explicit null. They cannot prove presence.
	var earlier struct{ Results []itunesResult }
	if err := json.Unmarshal([]byte(strings.Replace(collectionBody, `"trackCount":1`, `"trackCount":null`, 1)), &earlier); err != nil {
		t.Fatal(err)
	}
	if err := keep(s.db, "itunes_cache", "numeric-collection:/lookup?"+albumQuery("HK", 20).Encode(), time.Hour, earlier.Results); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	if calls.Load() != 1 || got.Lookup.Collection.Reported != 1 || got.Lookup.Collection.Status != "candidates observed; completeness not established" {
		t.Fatal("earlier normalized null cache supplied a strict success without a fresh validated response", calls.Load())
	}
}

func TestCollectionNullFailureAuditRollback(t *testing.T) {
	for _, table := range []string{"jobs", "history"} {
		t.Run(table, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			type auditSnapshot struct {
				job     Job
				history []Event
				raw     string
			}
			snapshot := make(chan auditSnapshot, 1)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					fmt.Fprint(w, collectionBody)
					return
				}
				started := mustJob(t, s)
				history, _ := s.History(j.ID)
				var raw string
				if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
					t.Error(err)
				}
				op := "UPDATE"
				if table == "history" {
					op = "INSERT"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_null_audit BEFORE %s ON %s BEGIN SELECT RAISE(ABORT,'synthetic null audit failure'); END", op, table)); err != nil {
					t.Error(err)
				}
				snapshot <- auditSnapshot{started, history, raw}
				fmt.Fprint(w, strings.Replace(collectionBody, `"resultCount":2`, `"resultCount":null`, 1))
			})
			before := collectionNullSelected(t, s, j)
			err := discover(t, s, before, true)
			if err == nil || !strings.Contains(err.Error(), "synthetic null audit failure") {
				t.Fatal("failure audit did not exercise transaction rollback", err)
			}
			started := <-snapshot
			got := mustJob(t, s)
			history, _ := s.History(j.ID)
			var raw string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(started.job, got) || !reflect.DeepEqual(started.history, history) || started.raw != raw || got.Lookup.Collection.Status != "incomplete: request started; no result saved" {
				t.Fatal("failed audit changed exact job/History or hid its durable incomplete attempt")
			}
			if !reflect.DeepEqual(before.Selected, got.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, got.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, got.DraftITunesArtist) {
				t.Fatal("failed audit discarded independent evidence")
			}
			var cached int
			if err := s.db.QueryRow("SELECT count(*) FROM itunes_cache").Scan(&cached); err != nil {
				t.Fatal(err)
			}
			if cached != 0 {
				t.Fatal("null response entered strict cache despite failed audit", cached)
			}
		})
	}
}

func TestCollectionNullLegacyAlbumAndSearchUnchanged(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	body := strings.Replace(collectionBody, `"resultCount":2`, `"resultCount":null`, 1)
	body = strings.Replace(body, `"trackCount":1`, `"trackCount":null`, 1)
	body = strings.Replace(body, `"discCount":1`, `"discCount":null`, 1)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	album, err := s.Catalogue.Album(t.Context(), "HK", 20, false)
	if err != nil || album.Tracks != 0 || len(album.Songs) != 1 || album.Songs[0].Discs != 0 {
		t.Fatal("numeric-only null rule changed legacy Album behavior", err)
	}
	songs, skipped, err := s.Catalogue.Search(t.Context(), "HK", "literal title artist", false)
	if err != nil || skipped != 0 || len(songs) != 1 || songs[0].Discs != 0 {
		t.Fatal("numeric-only null rule changed ordinary search behavior", err)
	}
}

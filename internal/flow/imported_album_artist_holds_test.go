package flow

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// A held malformed imported credit must not hide or damage valid genre history.
func TestImportedHeldGenreRestartAndPublication(t *testing.T) {
	s, _ := testStore(t)
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	path := source(t, s, "flac")
	tags := metadata().Tags
	tags["ALBUMARTIST"] = []string{"First unchanged", "繁體藝人", "Last unchanged"}
	tags["GENRE"] = []string{"搖滾"}
	if err := taglib.WriteTags(path, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := previewImportedAlbumArtist(t, s, mustJob(t, s))
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, jobAt(t, s, j.Source), false)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("publish synthetic source: %v %v", ran, err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewPublishedChineseGenreConversion(t.Context(), j.ID, j.Revision, 0, "Synthetic sleeve names the genre in Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(j.PublishedChineseGenreHistory) != 1 || j.AcceptedChineseAlbumArtist == nil {
		t.Fatal("fixture lacks independent valid genre history or imported credit")
	}
	putSource(t, s, "independent/track.m4a", releaseTags("1/1", "1/1", "Independent synthetic track"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	other := jobAt(t, s, "independent/track.m4a")
	if err := s.Approve(other.ID, other.Revision, shownMetadata(other), "Independent synthetic identity", false, false, false, true, other.Profile); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if found, err := checkPublishedGenreWire([]byte(raw)); err != nil || !found {
		t.Fatalf("genre history is not valid: %v", err)
	}
	needle := `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`
	if !strings.Contains(raw, needle) {
		t.Fatal("missing imported evidence")
	}
	raw = strings.Replace(raw, needle, `"OriginalEvidence":null`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)", j.ID, editionBodyDigest(raw)); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(s.InputPath)
	s.Close()
	s = nil
	var err error
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatalf("valid genre history and held imported credit blocked restart: %v", err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart rewrote held evidence")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated publication blocked: %v %v", ran, err)
	}
	other, err = s.Get(other.ID)
	if err != nil || other.State != "published" {
		t.Fatalf("unrelated publication did not finish: %s %v", other.State, err)
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("publication rewrote held evidence")
	}
	// A held imported credit must not mask independently unsafe genre or root data.
	for _, kind := range []string{"unknown-root", "unknown-genre", "duplicate-path", "duplicate-id", "wrong-id", "duplicate-pending"} {
		bad := raw
		switch kind {
		case "unknown-root":
			bad = strings.Replace(bad, `"ID":`, `"UnrelatedFutureEvidence":true,"ID":`, 1)
		case "unknown-genre":
			bad = strings.Replace(bad, `"PublishedChineseGenreHistory":[{`, `"PublishedChineseGenreHistory":[{"FutureGenreEvidence":true,`, 1)
		case "duplicate-path":
			bad = strings.Replace(bad, `"AcceptedChineseAlbumArtist":`, `"AcceptedChineseAlbumArtist":null,"AcceptedChineseAlbumArtist":`, 1)
		case "duplicate-id":
			value := fmt.Sprintf(`"ID":%d`, j.ID)
			bad = strings.Replace(bad, value, value+","+value, 1)
		case "wrong-id":
			bad = strings.Replace(bad, fmt.Sprintf(`"ID":%d`, j.ID), `"ID":999`, 1)
		case "duplicate-pending":
			bad = strings.Replace(bad, `"Pending":null`, `"Pending":null,"Pending":null`, 1)
		}
		if bad == raw {
			t.Fatalf("missing %s fixture", kind)
		}
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", editionBodyDigest(bad), j.ID); err != nil {
			t.Fatal(err)
		}
		s.Close()
		s = nil
		unsafeStore, openErr := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
		if openErr == nil {
			unsafeStore.Close()
			t.Fatalf("restart accepted %s", kind)
		}
		db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		var after string
		if err = db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != bad {
			db.Close()
			t.Fatalf("restart changed %s: %v", kind, err)
		}
		if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", editionBodyDigest(raw), j.ID); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
		if err != nil {
			t.Fatalf("restore after %s: %v", kind, err)
		}
	}
}

func TestImportedHeldFoldedPathPublication(t *testing.T) {
	for _, field := range []string{"preview", "history", "linked"} {
		t.Run(field, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
			putSource(t, s, "independent/track.m4a", releaseTags("1/1", "1/1", "Independent synthetic track"))
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			other := jobAt(t, s, "independent/track.m4a")
			if err := s.Approve(other.ID, other.Revision, shownMetadata(other), "Independent synthetic identity", false, false, false, true, other.Profile); err != nil {
				t.Fatal(err)
			}
			if field == "linked" {
				_, target := linkPair(t, s)
				if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Same synthetic recording"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			raw := recoveryBody(t, s, j.ID)
			needle := `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`
			if strings.Count(raw, needle) < 2 {
				t.Fatal("fixture needs preview and history")
			}
			if field == "preview" {
				raw = strings.Replace(raw, `"FirstChineseAlbumArtistPreview":`, `"firstchinesealbumartistpreview":`, 1)
				raw = strings.Replace(raw, needle, `"OriginalEvidence":null`, 1)
			} else if field == "history" {
				raw = strings.Replace(raw, `"HistoricalAlbumArtists":`, `"historicalalbumartists":`, 1)
				i := strings.LastIndex(raw, needle)
				raw = raw[:i] + `"OriginalEvidence":null` + raw[i+len(needle):]
				raw = strings.Replace(raw, `"Conversion":`, `"conversion":`, 1)
			} else {
				raw = strings.Replace(raw, `"LinkPrior":`, `"linkprior":`, 1)
				raw = strings.Replace(raw, `"Review":`, `"review":`, 1)
				raw = strings.Replace(raw, `"FirstChineseAlbumArtistPreview":`, `"firstchinesealbumartistpreview":`, 1)
				i := strings.Index(raw, `"firstchinesealbumartistpreview":`)
				if i < 0 {
					t.Fatal("missing linked preview")
				}
				k := strings.Index(raw[i:], needle)
				if k < 0 {
					t.Fatal("missing linked credit")
				}
				i += k
				raw = raw[:i] + `"OriginalEvidence":null` + raw[i+len(needle):]
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)", j.ID, editionBodyDigest(raw)); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			if err := s.checkOtherPublications(other.ID); err != nil {
				t.Fatalf("folded %s path blocked unrelated publication: %v", field, err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatalf("unrelated publication blocked: %v %v", ran, err)
			}
			other, err := s.Get(other.ID)
			if err != nil || other.State != "published" {
				t.Fatalf("independent publication: %s %v", other.State, err)
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("held raw changed")
			}
			// Duplicate folded paths and ambiguous journals must remain blocked.
			for _, kind := range []string{"duplicate-path", "duplicate-id", "wrong-id", "duplicate-pending", "journal", "unknown", "noncanonical-credit"} {
				unsafe := raw
				switch kind {
				case "duplicate-path":
					if field == "preview" {
						unsafe = strings.Replace(unsafe, `"firstchinesealbumartistpreview":`, `"FirstChineseAlbumArtistPreview":null,"firstchinesealbumartistpreview":`, 1)
					} else if field == "history" {
						unsafe = strings.Replace(unsafe, `"historicalalbumartists":`, `"HistoricalAlbumArtists":[],"historicalalbumartists":`, 1)
					} else {
						unsafe = strings.Replace(unsafe, `"linkprior":`, `"LinkPrior":null,"linkprior":`, 1)
					}
				case "duplicate-id":
					needle := fmt.Sprintf(`"ID":%d`, j.ID)
					unsafe = strings.Replace(unsafe, needle, needle+","+needle, 1)
				case "wrong-id":
					unsafe = strings.Replace(unsafe, fmt.Sprintf(`"ID":%d`, j.ID), `"ID":999`, 1)
				case "duplicate-pending":
					unsafe = strings.Replace(unsafe, `"Pending":null`, `"Pending":null,"Pending":null`, 1)
				case "journal":
					unsafe = strings.Replace(unsafe, `"Pending":null`, `"Pending":{"Directory":".staging/other"}`, 1)
				case "unknown":
					unsafe = strings.Replace(unsafe, `"ID":`, `"UnrelatedFutureEvidence":true,"ID":`, 1)
				case "noncanonical-credit":
					unsafe = strings.Replace(unsafe, `"Imported":`, `"imported":`, 1)
				}
				if unsafe == raw {
					t.Fatalf("missing fixture %s", kind)
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", unsafe, j.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", editionBodyDigest(unsafe), j.ID); err != nil {
					t.Fatal(err)
				}
				if err := s.checkOtherPublications(other.ID); err == nil {
					t.Fatalf("accepted %s", kind)
				}
				if recoveryBody(t, s, j.ID) != unsafe {
					t.Fatalf("rewrote %s", kind)
				}
			}
		})
	}
}

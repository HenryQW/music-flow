package flow

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func TestSQLiteConnectionReplacementKeepsDurability(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for _, tc := range []struct {
		name string
		db   *sql.DB
		busy string
	}{
		{"store", s.db, "5000"},
		{"scan recovery", s.scanRecoveryDB, "1000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Close idle connections so the next checkout needs a new one.
			tc.db.SetMaxIdleConns(0)
			conn, err := tc.db.Conn(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			for pragma, want := range map[string]string{"busy_timeout": tc.busy, "synchronous": "2", "journal_mode": "wal"} {
				var got string
				if err := conn.QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
					t.Fatalf("%s: got %q, want %q: %v", pragma, got, want, err)
				}
			}
		})
	}
}

func TestReleaseLookupsUseIndexWithoutSorting(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for _, table := range []string{
		"release_previews", "release_date_applications", "release_album_observations",
		"release_album_previews", "release_album_applications", "release_itunes_album_observations",
		"release_itunes_album_previews", "release_itunes_album_applications",
		"release_album_artist_previews", "release_album_artist_applications",
	} {
		t.Run(table, func(t *testing.T) {
			query := "SELECT id, CASE WHEN octet_length(body) <= ? THEN body END FROM " + table + " WHERE release=? ORDER BY id LIMIT ?"
			args := []any{4096, 1, 1001}
			if table == "release_previews" {
				query = "SELECT id, body FROM release_previews WHERE release=? ORDER BY id DESC LIMIT 1"
				args = []any{1}
			}
			rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			indexed := false
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(detail, "SCAN ") || strings.Contains(detail, "TEMP B-TREE") {
					t.Fatal(detail)
				}
				indexed = indexed || strings.Contains(detail, "SEARCH "+table+" USING INDEX "+table+"_release (release=?)")
			}
			if err := rows.Err(); err != nil || !indexed {
				t.Fatalf("missing indexed lookup: %v", err)
			}
		})
	}
}

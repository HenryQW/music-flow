package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// Interleave a second writer after the approval reads authority and before its writer transaction.
func TestApprovalComposerAuthorityTransactionGap(t *testing.T) {
	for _, change := range []string{"unchanged", "removed", "changed credit"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			authority := acceptMappingAuthority(t, s, j)
			j = saveMapping(t, s, j)
			beforeBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			beforeHistory, err := s.History(j.ID)
			if err != nil {
				t.Fatal(err)
			}

			// Change an actual outgoing composer credit while retaining a complete,
			// accepted authority. Whitespace-only changes are not this regression.
			changed := authority
			changed.Shared = append([]ComposerCredit(nil), authority.Shared...)
			changed.Shared[0].Name = "Different composer credit"
			if err := completeComposers(changed); err != nil {
				t.Fatal(err)
			}
			if changed.Shared[0].Name == authority.Shared[0].Name {
				t.Fatal("fixture did not change the outgoing credit")
			}
			changedMapping := *j.DraftClassical
			changedMapping.AuthorityHash = authorityHash(changed)
			changedTags, err := mappingTags(changed, changedMapping)
			if err != nil || reflect.DeepEqual(changedTags["ALBUMARTIST"], j.DraftClassical.Tags["ALBUMARTIST"]) {
				t.Fatalf("changed authority did not change the mapped album artist: %v", err)
			}
			changedBody, err := json.Marshal(changed)
			if err != nil {
				t.Fatal(err)
			}

			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			begins := 0
			interleaved := false
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				begins++
				if begins == 1 {
					return nil
				}
				if begins != 2 {
					return fmt.Errorf("unexpected transaction %d", begins)
				}
				interleaved = true
				var result sql.Result
				var err error
				switch change {
				case "removed":
					result, err = other.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID)
				case "changed credit":
					result, err = other.Exec("UPDATE release_composers SET body=? WHERE release=?", string(changedBody), j.Release.ID)
				default:
					return nil
				}
				if err != nil {
					return err
				}
				n, err := result.RowsAffected()
				if err != nil || n != 1 {
					return fmt.Errorf("authority mutation affected %d rows: %v", n, err)
				}
				return nil
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped

			err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent current-source identity and import review", false, false, false, true, j.Profile)
			if !interleaved {
				t.Fatalf("writer transaction boundary not reached: %v", err)
			}
			if change == "unchanged" {
				if err != nil {
					t.Fatalf("unchanged authority refused: %v", err)
				}
				got := jobAt(t, s, j.Source)
				if got.State != "queued" || got.Approved == nil || got.Classical == nil || !reflect.DeepEqual(got.Approved.Tags["COMPOSER"], j.DraftClassical.Tags["COMPOSER"]) {
					t.Fatal("unchanged authority did not queue the mapped composer credits")
				}
				t.Log("unchanged accepted authority: mapped approval queued")
				return
			}
			if err == nil || !strings.Contains(err.Error(), "accepted composer authority changed or is unsupported; mapping is refused") {
				t.Fatalf("authority %s: expected mapping guard refusal, got %v", change, err)
			}
			if after := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); after != beforeBody {
				t.Fatal("refused approval changed job")
			}
			afterHistory, historyErr := s.History(j.ID)
			if historyErr != nil || !reflect.DeepEqual(afterHistory, beforeHistory) {
				t.Fatalf("refused approval changed history: %v", historyErr)
			}
			t.Logf("%s authority: %v; job and history unchanged", change, err)
		})
	}
}

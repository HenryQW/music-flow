package flow

import (
	"fmt"
	"strings"
	"testing"
)

func TestImportedAlbumFrozenDuplicateMembers(t *testing.T) {
	for _, linked := range []bool{false, true} {
		for _, folded := range []bool{false, true} {
			for _, albumFirst := range []bool{true, false} {
				t.Run(fmt.Sprintf("linked=%v/folded=%v/albumFirst=%v", linked, folded, albumFirst), func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
					j = prepareInitial(t, s, j, initialInput(j))
					if _, err := s.PreviewInitial(revisions(j)); err != nil {
						t.Fatal(err)
					}
					if _, err := s.PreviewInitial(revisions(j)); err != nil {
						t.Fatalf("valid album preview could not be replaced: %v", err)
					}
					var raw, decision string
					if err := s.db.QueryRow("SELECT body, json_extract(body, '$.Members[0].Before.FirstChineseAlbumTitle') FROM initial_previews").Scan(&raw, &decision); err != nil {
						t.Fatal(err)
					}
					if linked {
						var modified string
						err := s.db.QueryRow(`SELECT json_set(json_remove(?,
							'$.Members[0].Before.FirstChineseAlbumTitle', '$.Members[0].After.AcceptedChineseAlbumTitle'),
							'$.Members[0].Before.LinkPrior.Review.FirstChineseAlbumTitle', json(?))`, raw, decision).Scan(&modified)
						if err != nil {
							t.Fatal(err)
						}
						raw = modified
					}
					var members, rest string
					if err := s.db.QueryRow("SELECT json_extract(?, '$.Members'), json_remove(?, '$.Members')", raw, raw).Scan(&members, &rest); err != nil {
						t.Fatal(err)
					}
					var otherPaths, albumPaths [][]string
					for _, paths := range [][][]string{firstChineseTitleWirePaths(), importedArtistPaths()} {
						for _, path := range paths {
							for _, side := range []string{"Before", "After"} {
								otherPaths = append(otherPaths, append([]string{side}, path...))
							}
						}
					}
					for _, path := range importedAlbumPaths() {
						for _, side := range []string{"Before", "After"} {
							albumPaths = append(albumPaths, append([]string{side}, path...))
						}
					}
					if hasInspectionNative([]byte(members), otherPaths) || !hasInspectionNative([]byte(members), albumPaths) {
						t.Fatal("fixture must contain album conversion evidence but no title or artist conversion marker")
					}
					key := "Members"
					if folded {
						key = "members"
					}
					albumField := `"Members":` + members
					emptyField := `"` + key + `":[]`
					if !albumFirst {
						albumField, emptyField = emptyField, albumField
					}
					bad := "{" + albumField + "," + emptyField + "," + strings.TrimPrefix(rest, "{")
					assertFrozenTitleRefused(t, s, j, raw, bad)
				})
			}
		}
	}
}

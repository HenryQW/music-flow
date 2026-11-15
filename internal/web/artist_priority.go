package web

import "net/http"

var artistOrdinaryFields = []string{"artist_order", "track_artist_note", "track_artist_accept", "track_artist_representation_accept", "track_artist_discard_accept", "track_artist_applicability_note", "track_artist_applicability_accept"}

func artistRequestPresent(r *http.Request) bool {
	for _, key := range append([]string{"track_artist_save", "track_artist_discard", "artist_resolve"}, artistOrdinaryFields[1:]...) {
		if _, ok := r.PostForm[key]; ok {
			return true
		}
	}
	return false
}

package web

import "net/http"

// These controls travel with the ordinary form. Only the dedicated named
// buttons can consume a selection or its separate original-credit consent.
var recordingRelationshipOrdinaryFields = []string{
	"conditional_relationship_field", "conditional_relationship_note", "conditional_relationship_accept", "conditional_relationship_discard_accept",
}

func recordingRelationshipRequestPresent(r *http.Request) bool {
	for _, key := range []string{"recording_relationship_select", "recording_relationship_discard", "conditional_relationship_field", "conditional_relationship_note", "conditional_relationship_accept", "conditional_relationship_discard_accept"} {
		if _, ok := r.PostForm[key]; ok {
			return true
		}
	}
	return false
}

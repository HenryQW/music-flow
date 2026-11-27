package web

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// A historical edition decision must expose its own identity and original
// provider evidence, even after the current source or identity has changed.
func TestITunesEditionEvidenceDisplaysOriginalIdentity(t *testing.T) {
	templates, err := template.New("test").Funcs(template.FuncMap{"jobURL": jobURL}).ParseFS(assets, "templates/recording_identity.html", "templates/itunes_edition.html", "templates/itunes_album_artist.html", "templates/itunes_date.html")
	if err != nil {
		t.Fatal(err)
	}
	evidence := flow.ITunesEditionEligibility{
		Identity: flow.AcceptedRecordingIdentity{
			RecordingIdentityDraft: flow.RecordingIdentityDraft{
				Binding:       flow.RecordingIdentityBinding{Recording: "earlier-recording", ReleaseTrack: "earlier-track"},
				RecordingNote: "earlier recording evidence", EditionReference: "earlier edition evidence", InventoryNote: "earlier inventory evidence",
			},
			Inspection: flow.RecordingInspection{Preview: &flow.RecordingReleaseObservation{
				Native: &flow.ReleaseInspectionNativeEvidence{Response: []byte(`{"title":"<script>bad</script>"}`)},
			}},
		},
	}
	var out bytes.Buffer
	if err = templates.ExecuteTemplate(&out, "itunes-edition-evidence", evidence); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"earlier-recording", "earlier-track", "earlier recording evidence", "earlier edition evidence", "earlier inventory evidence", "Original MusicBrainz release response", "&lt;script&gt;bad&lt;/script&gt;"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing original identity evidence %q", want)
		}
	}
	if strings.Contains(out.String(), "<script>bad</script>") {
		t.Fatal("provider evidence was rendered as markup")
	}
}

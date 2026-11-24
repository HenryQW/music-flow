package flow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ITunesEditionEligibility is a separate evidence decision, not field authority.
// Its snapshot keeps the exact provider responses and prior identity consents.
type ITunesEditionEligibility struct {
	AlbumReview              *ITunesAlbumReview       `json:",omitempty"`
	DateReview               *ITunesDateReview        `json:",omitempty"`
	GenreReview              *ITunesGenreReview       `json:",omitempty"`
	AlbumArtistReview        *ITunesAlbumArtistReview `json:",omitempty"`
	Identity                 AcceptedRecordingIdentity
	Formats                  MediumFormatObservation
	Links                    RecordingReleaseLinks
	Collection               ITunesCollectionObservation
	Members                  []eligibilityMember
	Reference, Note, Binding string
	ReviewRevision           int
	ConsentAt                time.Time
}
type eligibilityMember struct {
	ID      int64
	Release Membership
}

type ITunesEditionDraft struct {
	Binding, Reference, Note string
	ReviewRevision           int
	ConsentAt                time.Time
}

func (d *ITunesEditionDraft) UnmarshalJSON(raw []byte) error {
	type plain ITunesEditionDraft
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ITunesEditionDraft{}), 0) != nil {
		return ErrEditionUnsupported
	}
	return readSavedMediumFormat(raw, []string{"Binding", "Reference", "Note", "ReviewRevision", "ConsentAt"}, "", (*plain)(d))
}
func (e *ITunesEditionEligibility) UnmarshalJSON(raw []byte) error {
	type plain ITunesEditionEligibility
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ErrEditionUnsupported
	}
	for k, v := range fields {
		if (strings.EqualFold(k, "AlbumReview") || strings.EqualFold(k, "AlbumArtistReview") || strings.EqualFold(k, "GenreReview") || strings.EqualFold(k, "DateReview")) && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return ErrEditionUnsupported
		}
	}
	if len(raw) > MaxInitialRecordBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ITunesEditionEligibility{}), 0) != nil {
		return ErrEditionUnsupported
	}
	if err := readSavedMediumFormat(raw, []string{"Identity", "Formats", "Links", "Collection", "Members", "Reference", "Note", "Binding", "ReviewRevision", "ConsentAt"}, "Members", (*plain)(e)); err != nil {
		return err
	}
	if r := e.DateReview; r != nil {
		if err := validateITunesDateForEdition(r, e); err != nil || r.Resolution == nil {
			return ErrEditionUnsupported
		}
	}
	if r := e.AlbumReview; r != nil {
		title, err := itunesAlbumWrapper(e)
		if err != nil || r.Edition != e.Binding || r.Source != e.Identity.Binding.Source || r.SourceHash != e.Identity.Binding.SourceHash || r.Title != title || r.ReviewRevision <= e.ReviewRevision {
			return ErrEditionUnsupported
		}
	}
	if r := e.AlbumArtistReview; r != nil {
		artist, err := itunesAlbumArtistWrapper(e)
		if err != nil || r.Edition != e.Binding || r.Source != e.Identity.Binding.Source || r.SourceHash != e.Identity.Binding.SourceHash || r.Artist != artist || r.ReviewRevision <= e.ReviewRevision {
			return ErrEditionUnsupported
		}
	}
	if r := e.GenreReview; r != nil {
		genre, err := itunesSelectedGenre(e)
		if err != nil || r.Edition != e.Binding || r.Source != e.Identity.Binding.Source || r.SourceHash != e.Identity.Binding.SourceHash || r.Genre != genre || r.ReviewRevision <= e.ReviewRevision || strings.EqualFold(strings.TrimSpace(r.Note), strings.TrimSpace(e.Note)) || strings.EqualFold(strings.TrimSpace(r.Note), strings.TrimSpace(e.Reference)) {
			return ErrEditionUnsupported
		}
	}
	if e.Binding == "" || e.Binding != eligibilityBinding(*e) || e.ConsentAt.IsZero() || e.ReviewRevision < 1 || originalRecordingTitleNote(e.Reference) != nil || originalRecordingTitleNote(e.Note) != nil {
		return ErrEditionUnsupported
	}
	return nil
}

func (j Job) ITunesEditionDraft() *ITunesEditionDraft {
	if j.RecordingSearch == nil || j.RecordingSearch.Selected == nil {
		return nil
	}
	return j.RecordingSearch.Selected.ITunesEditionDraft
}
func eligibilityMembers(j Job, jobs []Job) []eligibilityMember {
	var out []eligibilityMember
	if j.Release == nil {
		return nil
	}
	for _, member := range jobs {
		if member.Release != nil && member.Release.ID == j.Release.ID {
			out = append(out, eligibilityMember{member.ID, *member.Release})
		}
	}
	slices.SortFunc(out, func(a, b eligibilityMember) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}
func eligibilityBinding(e ITunesEditionEligibility) string {
	e.Binding, e.Reference, e.Note, e.ReviewRevision, e.ConsentAt = "", "", "", 0, time.Time{}
	e.AlbumReview = nil
	e.DateReview = nil
	e.GenreReview = nil
	e.AlbumArtistReview = nil
	b, err := json.Marshal(e)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func eligibilityWireField(fields map[string]json.RawMessage, name string) json.RawMessage {
	for key, value := range fields {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return nil
}

// A release-to-URL purchase relationship is required. Uninterpreted or
// contradictory qualifiers cannot establish the relationship.
func eligibilityLink(body []byte, release, store string, collection int64) error {
	if _, _, err := readReleaseLinks(body, release); err != nil {
		return err
	}
	if rejectWireDuplicates(body, 0) != nil {
		return errors.New("ambiguous release URL response")
	}
	var root struct {
		Relations []json.RawMessage `json:"relations"`
	}
	if json.Unmarshal(body, &root) != nil {
		return errors.New("invalid release URL response")
	}
	found := 0
	for _, raw := range root.Relations {
		var r struct {
			Type      string `json:"type"`
			TypeID    string `json:"type-id"`
			Direction string `json:"direction"`
			URL       struct {
				Resource string `json:"resource"`
			} `json:"url"`
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &r) != nil || json.Unmarshal(raw, &fields) != nil {
			return errors.New("invalid release relationship")
		}
		parts := albumShareLink.FindStringSubmatch(r.URL.Resource)
		if parts == nil {
			u, err := url.Parse(r.URL.Resource)
			if err == nil {
				host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
				if host == "music.apple.com" || host == "itunes.apple.com" {
					return errors.New("unsupported Apple relationship requires further review")
				}
			}
			continue
		}
		if strings.ToUpper(parts[1]) != store {
			continue
		}
		if parts[3] != fmt.Sprint(collection) {
			return errors.New("Apple collection relationships contradict the selected collection")
		}
		u, err := url.Parse(r.URL.Resource)
		if err == nil && !u.Query().Has("i") && r.Type == "streaming" && r.TypeID == "320adf26-96fa-4183-9045-1f5f32f833cb" && r.Direction == "forward" {
			continue
		}
		if err != nil || u.Query().Has("i") || r.Type != "purchase for download" || (r.TypeID != "" && r.TypeID != "98e08c20-8402-4163-8970-53504bb6a1e4") || r.Direction != "forward" {
			return errors.New("Apple collection relationship is ambiguous or contradictory")
		}
		for _, key := range []string{"begin", "end"} {
			if v := eligibilityWireField(fields, key); len(v) != 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
				return errors.New("dated Apple relationship requires further review")
			}
		}
		if v := eligibilityWireField(fields, "type-id"); len(v) != 0 && (bytes.Equal(bytes.TrimSpace(v), []byte("null")) || r.TypeID == "") {
			return errors.New("Apple relationship type identifier is ambiguous")
		}
		if v := eligibilityWireField(fields, "ended"); len(v) != 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("false")) {
			return errors.New("Apple relationship has ended or is ambiguous")
		}
		for _, key := range []string{"attributes", "attribute-values", "attribute-ids"} {
			if v := eligibilityWireField(fields, key); len(v) != 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("[]")) && !bytes.Equal(bytes.TrimSpace(v), []byte("{}")) {
				return errors.New("Apple relationship qualifiers require further review")
			}
		}
		found++
	}
	if found != 1 {
		return errors.New("one unambiguous release-level Apple collection relationship is required")
	}
	return nil
}

func eligibilityDigital(p *RecordingObservation) error {
	formats := p.ObservedMediumFormats()
	if formats == nil || p.Inspection.Preview == nil || p.Inspection.Preview.Native == nil {
		return errors.New("current native digital medium evidence is required")
	}
	// Validate the native wire and its derived layout/format fields together.
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var checked RecordingObservation
	if err = json.Unmarshal(raw, &checked); err != nil {
		return err
	}
	for _, medium := range formats.Media {
		if medium.Format.Status != "supplied" || len(medium.Format.Fields) != 1 {
			return errors.New("every medium needs an unambiguous digital format")
		}
		var name string
		if json.Unmarshal([]byte(medium.Format.Fields[0].Value), &name) != nil || name != "Digital Media" {
			return errors.New("every medium must be Digital Media")
		}
		id := medium.FormatID
		if id.Status != "missing" {
			var value string
			if id.Status != "supplied" || len(id.Fields) != 1 || json.Unmarshal([]byte(id.Fields[0].Value), &value) != nil || value != "907a28d9-b3b2-3ef6-89a8-7b18d91d4794" {
				return errors.New("medium format identifier is ambiguous or contradicts Digital Media")
			}
		}
	}
	return nil
}

// Positions must correspond exactly. Durations are compared when supplied;
// absent or null values remain unknown, never evidence of a match.
func eligibilityTracklist(j Job, identity *AcceptedRecordingIdentity) error {
	if _, err := tracklistEvidence(j); err != nil {
		return err
	}
	p, snap := j.RecordingObservation(), j.CollectionObservation.Retained
	if rejectWireDuplicates(p.Inspection.Preview.Native.Response, 0) != nil {
		return errors.New("ambiguous MusicBrainz track evidence")
	}
	var native struct {
		Media []struct {
			Position int `json:"position"`
			Tracks   []struct {
				ID        string          `json:"id"`
				Length    json.RawMessage `json:"length"`
				Recording struct {
					Length json.RawMessage `json:"length"`
				} `json:"recording"`
			} `json:"tracks"`
		} `json:"media"`
	}
	if json.Unmarshal(p.Inspection.Preview.Native.Response, &native) != nil {
		return errors.New("invalid native track evidence")
	}
	type durationPair struct{ track, recording int64 }
	lengths := map[string]durationPair{}
	parse := func(raw json.RawMessage) (int64, error) {
		if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return 0, nil
		}
		var n int64
		if json.Unmarshal(raw, &n) != nil || n <= 0 {
			return 0, errors.New("invalid supplied duration")
		}
		return n, nil
	}
	for _, medium := range native.Media {
		for _, track := range medium.Tracks {
			a, e := parse(track.Length)
			if e != nil {
				return e
			}
			b, e := parse(track.Recording.Length)
			if e != nil {
				return e
			}
			if a > 0 && b > 0 && absMillis(a, b) > 3000 {
				return errors.New("MusicBrainz supplied durations contradict")
			}
			lengths[track.ID] = durationPair{a, b}
		}
	}
	var body struct {
		Results []json.RawMessage `json:"results"`
	}
	if json.Unmarshal(snap.Wire, &body) != nil {
		return errors.New("invalid iTunes tracks")
	}
	positions := map[[2]int]LayoutPosition{}
	for _, pos := range p.Inspection.Preview.Layout.Positions {
		positions[[2]int{pos.Disc, pos.Track}] = pos
	}
	songs := 0
	for _, raw := range body.Results {
		var row itunesResult
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &row) != nil || json.Unmarshal(raw, &fields) != nil {
			return errors.New("invalid iTunes song")
		}
		if row.WrapperType != "track" {
			continue
		}
		pos, ok := positions[[2]int{row.DiscNumber, row.TrackNumber}]
		if !ok || row.DiscCount != p.Inspection.Preview.Layout.Media || row.TrackCount != pos.Tracks {
			return errors.New("track positions or counts contradict")
		}
		if row.TrackID == snap.Selection.TrackID && (pos.ReleaseTrack != identity.Binding.ReleaseTrack || pos.Recording != identity.Binding.Recording) {
			return errors.New("selected iTunes song contradicts reviewed recording position")
		}
		if conflictingTrackVersions(pos.Title, row.TrackName) {
			return errors.New("explicit live and studio track versions contradict; review the edition")
		}
		d, err := parse(eligibilityWireField(fields, "trackTimeMillis"))
		if err != nil {
			return err
		}
		v := lengths[pos.ReleaseTrack]
		for _, n := range []int64{v.track, v.recording} {
			if n > 0 && d > 0 && absMillis(n, d) > 3000 {
				return errors.New("supplied song durations contradict")
			}
		}
		if row.TrackID == snap.Selection.TrackID && d > 0 && !durationWithin(d, j.Duration, 3000) {
			return errors.New("selected song duration contradicts source")
		}
		songs++
	}
	if songs != len(positions) {
		return errors.New("complete track positions do not correspond")
	}
	return nil
}

// Only explicit trailing version labels establish this conflict. Other title
// differences still require independent human tracklist evidence.
func conflictingTrackVersions(a, b string) bool {
	version := func(title string) string {
		title = strings.ToLower(strings.TrimSpace(title))
		qualifier := ""
		if strings.HasSuffix(title, ")") {
			if i := strings.LastIndex(title, "("); i >= 0 {
				qualifier = strings.TrimSpace(title[i+1 : len(title)-1])
			}
		} else if strings.HasSuffix(title, "]") {
			if i := strings.LastIndex(title, "["); i >= 0 {
				qualifier = strings.TrimSpace(title[i+1 : len(title)-1])
			}
		} else if i := strings.LastIndex(title, " - "); i >= 0 {
			qualifier = strings.TrimSpace(title[i+3:])
		}
		switch {
		case qualifier == "live", qualifier == "live version", qualifier == "live recording",
			strings.HasPrefix(qualifier, "live at "), strings.HasPrefix(qualifier, "live in "), strings.HasPrefix(qualifier, "live from "):
			return "live"
		case qualifier == "studio", qualifier == "studio version", qualifier == "studio recording":
			return "studio"
		default:
			return ""
		}
	}
	x, y := version(a), version(b)
	return x != "" && y != "" && x != y
}

func absMillis(a, b int64) int64 {
	if a > b {
		return a - b
	}
	return b - a
}

func eligibilityEvidence(j Job, m Metadata, jobs []Job) (*ITunesEditionEligibility, error) {
	if j.Approved != nil || !j.CanLookup() || j.RecordingIdentityDraft() == nil {
		return nil, errors.New("first approval and separately reviewed recording and edition identity are required")
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil || a == nil {
		if err == nil {
			err = errors.New("recording identity is missing")
		}
		return nil, err
	}
	p := j.RecordingObservation()
	if p == nil {
		return nil, errors.New("recording observation is missing")
	}
	if err = eligibilityDigital(p); err != nil {
		return nil, err
	}
	if err = eligibilityTracklist(j, a); err != nil {
		return nil, err
	}
	links := p.ReleaseLinks
	if links == nil || links.Status != "observed" || links.Failure != "" || links.Preview == nil || links.Preview.Native == nil || links.Number < 1 || links.AttemptedAt.IsZero() {
		return nil, errors.New("latest successful native release URL observation is required")
	}
	q, n := links.Preview, links.Preview.Native
	prior := *p
	prior.ReleaseLinks = &RecordingReleaseLinks{Number: links.Number - 1}
	if links.Release != a.Binding.Release || q.Release != links.Release || links.InspectionToken != q.InspectionToken || q.InspectionToken != prior.ReleaseLinksToken() || q.InspectionNumber != p.Inspection.Number || !q.InspectionAt.Equal(p.Inspection.Preview.At) || n.Source != j.Source || n.SourceHash != j.SourceHash || n.Selection != p.token() || n.Attempt != links.Number || !n.ConsentedAt.Equal(links.AttemptedAt) || n.RequestRevision <= p.Revision || q.At.Before(n.ConsentedAt) {
		return nil, errors.New("release URL observation is stale")
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	var checked RecordingReleaseLinkPreview
	if err = json.Unmarshal(raw, &checked); err != nil {
		return nil, err
	}
	if err = eligibilityLink(n.Response, a.Binding.Release, j.CollectionObservation.Retained.Selection.Store, j.CollectionObservation.Retained.Selection.CollectionID); err != nil {
		return nil, err
	}
	if j.Release != nil && len(eligibilityMembers(j, jobs)) == 0 {
		return nil, errors.New("release membership changed")
	}
	e := &ITunesEditionEligibility{Identity: *a, Formats: *p.ObservedMediumFormats(), Links: *links, Collection: *j.CollectionObservation, Members: eligibilityMembers(j, jobs)}
	e.Binding = eligibilityBinding(*e)
	return e, nil
}

func (s *Store) ITunesEditionReview(id int64) (Job, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, "", err
	}
	if err = s.checkTitleSource(j); err != nil {
		return j, "", err
	}
	jobs, err := s.list()
	if err != nil {
		return j, "", err
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	e, err := eligibilityEvidence(j, m, jobs)
	if err != nil {
		return j, "", err
	}
	if err = s.recordingIdentityRelease(j, e.Identity.Binding); err != nil {
		return j, "", err
	}
	return j, e.Binding, nil
}

func (s *Store) SetITunesEditionDraft(id int64, rev int, token, reference, note string, consent bool) error {
	if !consent {
		return errors.New("separate iTunes edition eligibility consent is required")
	}
	if err := originalRecordingTitleNote(reference); err != nil {
		return errors.New("record an independent tracklist reference")
	}
	if err := originalRecordingTitleNote(note); err != nil {
		return errors.New("describe the independent evidence of complete tracklist correspondence")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesEditionDraft() != nil {
		return errors.New("review changed, is frozen, or already has an eligibility decision")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	jobs, err := s.list()
	if err != nil {
		return err
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	e, err := eligibilityEvidence(j, m, jobs)
	if err != nil {
		return err
	}
	if token == "" || token != e.Binding {
		return errors.New("eligibility evidence changed; reload")
	}
	if err = s.recordingIdentityRelease(j, e.Identity.Binding); err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesEditionDraft = &ITunesEditionDraft{Binding: token, Reference: reference, Note: note, ReviewRevision: rev, ConsentAt: time.Now().UTC()}
	j.decision = "iTunes digital-edition eligibility reviewed, unapproved; no field or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func prospectiveITunesEdition(j Job, m Metadata, jobs []Job) (*ITunesEditionEligibility, error) {
	d := j.ITunesEditionDraft()
	if d == nil {
		return nil, nil
	}
	if d.ConsentAt.IsZero() || d.ReviewRevision < 1 || d.ReviewRevision >= j.Revision || originalRecordingTitleNote(d.Reference) != nil || originalRecordingTitleNote(d.Note) != nil {
		return nil, errors.New("eligibility decision or consent is invalid")
	}
	e, err := eligibilityEvidence(j, m, jobs)
	if err != nil {
		return nil, err
	}
	if e.Binding != d.Binding {
		return nil, errors.New("eligibility evidence, identity or membership changed; discard and review again")
	}
	e.Reference, e.Note, e.ReviewRevision, e.ConsentAt = d.Reference, d.Note, d.ReviewRevision, d.ConsentAt
	return e, nil
}

package web

import "fmt"

type autoCandidateLink struct {
	Label, Target string
}

// AutoCandidate links only to a choice already available in this review.
func (p Page) AutoCandidate(key string) autoCandidateLink {
	fallback := autoCandidateLink{Label: key}
	if name := p.AutoMatch.Names[key]; name != "" {
		fallback.Label = fmt.Sprintf("%s (%s)", name, key)
	}
	j := p.Job
	if !j.CanLookup() {
		return fallback
	}
	if l := j.Lookup; l != nil && j.SourceHash != "" && l.SourceHash == j.SourceHash && !l.At.IsZero() {
		for _, c := range l.Candidates {
			if c.Store == "" || c.CollectionID < 1 || c.TrackID < 1 || key != fmt.Sprintf("iTunes:%s:%d:%d", c.Store, c.CollectionID, c.TrackID) {
				continue
			}
			count := 0
			for _, other := range l.Candidates {
				if other.TrackID == c.TrackID {
					count++
				}
			}
			if count != 1 || (j.CandidateChosen(c) && j.Selection().UniqueTrack) {
				return fallback
			}
			title := c.Title
			if title == "" {
				title = "Title unavailable"
			}
			return autoCandidateLink{Label: fmt.Sprintf("iTunes: %s · %s", title, c.Artist), Target: fmt.Sprintf("choose-%d", c.TrackID)}
		}
	}
	if search := j.RecordingSearch; search != nil {
		for _, r := range search.Results {
			if key == "MusicBrainz:"+r.ID && j.RecordingPickCurrent(search.ResultToken()+":"+r.ID) {
				label := "MusicBrainz: " + r.Title
				if r.Artist != "" {
					label += " · " + r.Artist
				}
				return autoCandidateLink{Label: label, Target: "recording-pick-" + r.ID}
			}
		}
	}
	return fallback
}

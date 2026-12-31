package flow

import (
	"context"
	"maps"
	"slices"
	"strings"
)

// OpenChoice is one song of the list that is open in Review: of iTunes or of
// MusicBrainz.
type OpenChoice struct {
	AutoMatchChoice
	Candidate Candidate
	Recording RecordingSearchResult
}

// OpenList is an open list with the comparison and the order of the candidates
// of the automatic search. Others have another title or another singer, but a
// chosen song always stays in Near.
type OpenList struct {
	Near, Others []OpenChoice
	// Releases counts the releases with the title and the singer of the file.
	Releases int
}

// OpenITunes arranges the open iTunes list. The songs of one collection keep the
// order of the provider.
func (j Job) OpenITunes(ctx context.Context) OpenList {
	if j.Lookup == nil {
		return OpenList{}
	}
	list := make([]OpenChoice, len(j.Lookup.Candidates))
	for i, c := range j.Lookup.Candidates {
		list[i].Candidate = c
		list[i].ofITunes(c.Store, c)
		list[i].Chosen = j.Selection().Is(c)
	}
	if j.Lookup.CollectionID != 0 {
		return OpenList{Near: list}
	}
	return j.arrange(ctx, list)
}

// OpenRecordings arranges the open MusicBrainz list.
func (j Job) OpenRecordings(ctx context.Context) OpenList {
	if j.RecordingSearch == nil {
		return OpenList{}
	}
	list, chosen := make([]OpenChoice, len(j.RecordingSearch.Results)), j.RecordingObservation()
	for i, r := range j.RecordingSearch.Results {
		list[i].Recording = r
		list[i].ofRecording(r)
		list[i].Chosen = chosen != nil && chosen.Result.ID == r.ID
	}
	return j.arrange(ctx, list)
}

func (j Job) arrange(ctx context.Context, list []OpenChoice) (out OpenList) {
	// A person can correct a field before the search, so compare with the fields.
	j.Proposed.Tags = maps.Clone(j.Proposed.Tags)
	if j.Proposed.Tags == nil {
		j.Proposed.Tags = map[string][]string{}
	}
	for _, k := range []string{"TITLE", "ARTIST", "ALBUM"} {
		if _, edited := j.Draft[k]; edited || len(j.Proposed.Tags[k]) == 0 {
			j.Proposed.Tags[k] = strings.Split(j.Shown(k), "\n")
		}
	}
	choices := make([]AutoMatchChoice, len(list))
	for i := range list {
		choices[i] = list[i].AutoMatchChoice
	}
	compareChoices(ctx, j, choices)
	releases := map[int64]bool{}
	for i := range list {
		c := &choices[i]
		if c.TitleState == matchFieldSame && c.ArtistState == matchFieldSame && list[i].Candidate.CollectionID != 0 {
			releases[list[i].Candidate.CollectionID] = true
		}
		list[i].AutoMatchChoice = *c
	}
	out.Releases = len(releases)
	sortChoices(j, list, func(c OpenChoice) AutoMatchChoice { return c.AutoMatchChoice })
	for _, c := range list {
		differs := c.TitleState == matchFieldDiffers && !j.MatchExcluded("TITLE") || c.ArtistState == matchFieldDiffers && !j.MatchExcluded("ARTIST")
		if differs && !c.Chosen {
			out.Others = append(out.Others, c)
		} else {
			out.Near = append(out.Near, c)
		}
	}
	if len(out.Near) == 0 { // The search can have used other terms than the fields.
		out.Near, out.Others = slices.Clone(out.Others), nil
	}
	return out
}

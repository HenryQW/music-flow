package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) trackVersions(w http.ResponseWriter, r *http.Request, csrf string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || query.Has("version") && (!query.Has("id") || query.Has("before")) {
		http.Error(w, "Invalid version search.", 400)
		return
	}
	for k, values := range query {
		if (k != "q" && k != "id" && k != "before" && k != "version" && k != "from") || len(values) != 1 {
			http.Error(w, "Invalid version search.", 400)
			return
		}
	}
	var before int64
	if query.Has("before") {
		before, err = strconv.ParseInt(query.Get("before"), 10, 64)
		if err != nil || before == 0 || before < 0 && query.Has("id") {
			http.Error(w, "Invalid version cursor.", 400)
			return
		}
	}
	p := Page{Title: "Song versions", CSRF: csrf, VersionTerm: strings.TrimSpace(query.Get("q"))}
	if len(p.VersionTerm) > 256 {
		http.Error(w, "Search text exceeds 256 bytes.", 400)
		return
	}
	if query.Has("from") && (!query.Has("id") || p.VersionTerm == "") || query.Has("id") && query.Has("q") && p.VersionTerm == "" {
		http.Error(w, "Invalid version search.", 400)
		return
	}
	if query.Has("from") {
		p.VersionSearchBefore, err = strconv.ParseInt(query.Get("from"), 10, 64)
		if err != nil || p.VersionSearchBefore == 0 {
			http.Error(w, "Invalid version cursor.", 400)
			return
		}
	} else if !query.Has("id") {
		p.VersionSearchBefore = before
	}
	if query.Has("id") {
		n, err := id(r)
		if err != nil {
			http.Error(w, "Invalid track.", 400)
			return
		}
		p.Job, err = s.store.Get(n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.OutputCorrectTrack = p.Job.CanCorrectTrack() == nil
		if query.Has("version") {
			version, err := number(r, "version")
			if err != nil {
				http.Error(w, "Invalid song version.", 400)
				return
			}
			v, err := s.store.TrackVersionByID(r.Context(), n, version)
			if err != nil {
				jobReadError(w, r, err)
				return
			}
			p.Versions = []flow.TrackVersion{v}
			p.NextVersion = v.ID
		} else {
			p.Versions, err = s.store.TrackVersions(n, before)
			if err == nil && before == 0 && len(p.Versions) == 0 {
				p.Versions = []flow.TrackVersion{p.Job.CurrentTrackVersion()}
			}
		}
		if err != nil {
			http.Error(w, "Cannot read song versions.", 500)
			return
		}
		if len(p.Versions) == 50 {
			p.NextVersion = p.Versions[len(p.Versions)-1].ID
		}
	} else if p.VersionTerm != "" {
		p.VersionHits, p.NextVersion, err = s.store.SearchTrackVersions(r.Context(), p.VersionTerm, before)
		if err != nil {
			http.Error(w, "Cannot search song versions.", 500)
			return
		}
	}
	s.render(w, p, 200, "")
}

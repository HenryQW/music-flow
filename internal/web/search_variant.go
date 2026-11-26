package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

var searchVariantOrdinaryFields = []string{"variant_direction", "variant_title", "variant_title_chinese", "variant_title_evidence", "variant_artist", "variant_artist_chinese", "variant_artist_evidence", "variant_album", "variant_album_chinese", "variant_album_evidence"}

// The preview starts in the ordinary review form, which also contains other
// review controls. Only its own controls and the submitted draft are read.
func searchVariantPreviewRequest(path string) bool {
	return path == "/review/search-variant/preview"
}

const searchVariantPreviewWarning = "An earlier preview may remain active; reload and check its terms before you search."
const searchVariantSavedReviewRefusal = "A saved complete review is current. Reload to see its choices before using search."

func variantPreviewFields(r *http.Request) error {
	// The same review controls are submitted by other review actions. Reuse
	// their strict allowlist, including its explicit multi-select exceptions.
	if err := recordingObservationFields(r, ""); err != nil {
		return err
	}
	for _, key := range []string{"store", "by"} {
		if len(r.PostForm[key]) != 1 {
			return errors.New("search preview fields are missing or repeated")
		}
	}
	return nil
}

func (s *Server) previewSearchVariant(w http.ResponseWriter, r *http.Request, csrf string) {
	if err := variantPreviewFields(r); err != nil {
		http.Error(w, err.Error()+" "+searchVariantPreviewWarning, http.StatusBadRequest)
		return
	}
	s.reviewStep(w, r, csrf, "/review?id=%d#search-variant-preview", func(n int64, rev int, draft map[string]string) error {
		by := r.PostForm.Get("by")
		fields := make(map[string]flow.SearchVariantField)
		for _, name := range []string{"title", "artist", "album"} {
			selected, chinese, evidence := r.PostForm.Get("variant_"+name), r.PostForm.Get("variant_"+name+"_chinese"), r.PostForm.Get("variant_"+name+"_evidence")
			if selected != "" && selected != "yes" || chinese != "" && chinese != "yes" {
				return errors.New("invalid search field confirmation")
			}
			if selected == "" {
				if chinese != "" || strings.TrimSpace(evidence) != "" {
					return errors.New("select each field with language evidence and confirmation")
				}
				continue
			}
			if name != "title" && name != by {
				return errors.New("select only the fields used by this search")
			}
			fields[strings.ToUpper(name)] = flow.SearchVariantField{Chinese: chinese == "yes", Evidence: evidence}
		}
		return s.store.PreviewSearchVariant(r.Context(), n, rev, draft, flow.SearchVariantRequest{Store: r.PostForm.Get("store"), By: by, Direction: r.PostForm.Get("variant_direction"), Fields: fields})
	})
}

// Consent is a separate, strictly bounded form containing the previewed draft.
func (s *Server) searchVariant(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.URL.RawQuery != "" {
		http.Error(w, "search consent must not include query fields", http.StatusBadRequest)
		return
	}
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "store": true, "by": true, "consent": true, flow.NoteField: true}
	for _, key := range flow.Core {
		allowed[key] = true
	}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			http.Error(w, "search consent contains unexpected or repeated fields", http.StatusBadRequest)
			return
		}
	}
	for _, key := range append([]string{"csrf", "id", "revision", "store", "by", "consent", flow.NoteField}, flow.Core...) {
		if len(r.PostForm[key]) != 1 {
			http.Error(w, "search consent fields are incomplete", http.StatusBadRequest)
			return
		}
	}
	if r.PostForm.Get("consent") != "yes" {
		http.Error(w, "confirm the displayed terms before searching", http.StatusBadRequest)
		return
	}
	n, err := id(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err == nil {
		err = s.store.LookupSearchVariant(r.Context(), n, rev, submitted(r), flow.Query{Store: r.PostForm.Get("store"), By: r.PostForm.Get("by"), Fresh: true}, true)
	}
	if err != nil {
		j, e := s.store.ReviewJob(n)
		if e != nil {
			jobReadError(w, r, e)
			return
		}
		if j.InitialReview != nil {
			http.Error(w, searchVariantSavedReviewRefusal, http.StatusBadRequest)
			return
		}
		p := s.reviewPage(Page{Title: "Review", CSRF: csrf, Job: j, Error: err.Error(), Note: r.PostForm.Get("note")}, submitted(r))
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, "/review?id="+strconv.FormatInt(n, 10)+"#lookup", http.StatusSeeOther)
}

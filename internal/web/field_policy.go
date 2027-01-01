package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

// PolicyField supplies the same controls beside a single-field correction.
func (p Page) PolicyField(key string) Field {
	return Field{Key: key, Label: key, Policy: p.Job.FieldPolicies[key]}
}

// extraPolicyFields are the fields with controls that the values of the page do not show.
func extraPolicyFields(j flow.Job) (list []Field) {
	for _, key := range j.PolicyFields() {
		if !slices.Contains(flow.Core, key) {
			list = append(list, Field{Key: key, Label: key, Policy: j.FieldPolicies[key]})
		}
	}
	return list
}

// Busy songs and replaced sources cannot change field policies.
func canEditFieldPolicies(j flow.Job) bool {
	return (j.State == "review" || j.Approved != nil) && j.State != "queued" && j.State != "active" && j.ReplacedBy == 0 && j.Pending == nil && !j.CapacityHold
}

func (s *Server) fieldPolicyPage(w http.ResponseWriter, r *http.Request, csrf string) {
	query := r.URL.Query()
	if len(query) != 1 || len(query["id"]) != 1 {
		http.Error(w, "Choose one track.", http.StatusBadRequest)
		return
	}
	songID, err := id(r)
	if err != nil {
		http.Error(w, "Invalid track.", http.StatusBadRequest)
		return
	}
	j, err := s.store.ReviewJob(songID)
	if err != nil {
		jobReadError(w, r, err)
		return
	}
	if !canEditFieldPolicies(j) {
		http.Error(w, "This song is busy or cannot change field controls.", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.templates.ExecuteTemplate(w, "native-field-policy", Page{Job: j, CSRF: csrf})
}

func (s *Server) setFieldPolicy(w http.ResponseWriter, r *http.Request, _ string) {
	form := r.PostForm
	key, flag, enabled := form.Get("field"), form.Get("flag"), form.Get("enabled")
	required := []string{"csrf", "id", "revision", "field", "flag", "enabled"}
	native := form.Has("native")
	if native {
		required = append(required, "native")
		if form.Get("native") != "saved" {
			http.Error(w, "Choose the saved value.", http.StatusBadRequest)
			return
		}
	}
	if !native && slices.Contains(flow.Core, key) && flag == "lock" && enabled == "true" && form.Has(key) {
		required = append(required, key)
	}
	if r.URL.RawQuery != "" || len(form) != len(required) || (flag != "lock" && flag != "exclude") || (enabled != "true" && enabled != "false") {
		http.Error(w, "Choose one field and one control.", http.StatusBadRequest)
		return
	}
	for _, name := range required {
		if len(form[name]) != 1 || !utf8.ValidString(form.Get(name)) {
			http.Error(w, "A field is missing, repeated or invalid.", http.StatusBadRequest)
			return
		}
	}
	songID, err := id(r)
	rev, revErr := strconv.Atoi(form.Get("revision"))
	if err != nil || revErr != nil || rev < 0 {
		http.Error(w, "Invalid song or revision.", http.StatusBadRequest)
		return
	}
	j, err := s.store.ReviewJob(songID)
	if err != nil {
		jobReadError(w, r, err)
		return
	}
	if j.Revision != rev || !canEditFieldPolicies(j) {
		http.Error(w, "This song changed or is busy. Copy your unsaved edits before reloading.", http.StatusConflict)
		return
	}
	if !slices.Contains(j.PolicyFields(), key) {
		http.Error(w, "Unknown song field.", http.StatusBadRequest)
		return
	}
	if j.FieldPolicies == nil {
		j.FieldPolicies = make(map[string]flow.FieldPolicy)
	}
	policy := j.FieldPolicies[key]
	if flag == "lock" {
		policy.Locked = enabled == "true"
	} else {
		policy.ExcludeMatch = enabled == "true"
	}
	j.FieldPolicies[key] = policy
	if err := s.store.SetFieldPolicies(songID, rev, j.FieldPolicies, submitted(r)); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if native {
		http.Redirect(w, r, "/review/field-policy?id="+strconv.FormatInt(songID, 10), http.StatusSeeOther)
		return
	}
	// Return this write's revision. A fresh read could bind the open form to a later writer.
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Revision int    `json:"revision"`
		Excluded bool   `json:"excluded"`
		Set      string `json:"set"`
	}{rev + 1, j.MatchExcluded(key), Page{Fields: fields(j, nil), ExtraPolicyFields: extraPolicyFields(j)}.ControlsSet()})
}

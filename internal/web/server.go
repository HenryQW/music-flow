package web

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

type session struct {
	Token, CSRF string
	Expires     time.Time
}
type Server struct {
	store     *flow.Store
	templates *template.Template
	password  [32]byte
	origin    string
	secure    bool
	mu        sync.Mutex
	session   session
	attempts  int
	window    time.Time
}
type Field struct {
	Key, Label, Hint, Current, Proposed string
	Changed                             bool
	Rows                                int
	// Origin says where an unapproved proposal came from; Catalogue is the
	// chosen candidate's value when a manual edit replaces it.
	Origin, Catalogue string
}

// Readable labels and entry hints for the six editable core tags.
var fieldText = map[string][2]string{
	"TITLE":       {"Title", ""},
	"ARTIST":      {"Artists", "One credit per line."},
	"ALBUM":       {"Album", "Must match approved tracks in this folder."},
	"ALBUMARTIST": {"Album artists", "One credit per line. Must match approved tracks in this folder."},
	"DISCNUMBER":  {"Disc", "Number or number/total, such as 1/2."},
	"TRACKNUMBER": {"Track", "Number or number/total, such as 3/12."},
}

func field(k, current, proposed string) Field {
	return Field{Key: k, Label: fieldText[k][0], Hint: fieldText[k][1], Current: current, Proposed: proposed, Changed: current != proposed, Rows: strings.Count(proposed, "\n") + 1}
}

// Errors name core tags by key; show the readable label and a capital letter.
func humanize(message string) string {
	for _, k := range flow.Core {
		if rest, ok := strings.CutPrefix(message, k+" "); ok {
			return fieldText[k][0] + " " + rest
		}
	}
	if r, n := utf8.DecodeRuneInString(message); n > 0 {
		return string(unicode.ToUpper(r)) + message[n:]
	}
	return message
}

var stateLabels = map[string]string{"held": "Held", "failed": "Failed", "review": "Needs review", "active": "Processing", "queued": "Queued", "published": "Published", "skipped": "Skipped"}
var stateOrder = []string{"held", "failed", "review", "active", "queued", "published", "skipped"}

type jobGroup struct {
	State string
	Jobs  []flow.Job
}

// Jobs that need a decision come first. Unknown states still appear, last.
func groups(jobs []flow.Job) []jobGroup {
	byState := map[string][]flow.Job{}
	var order []string
	for _, j := range jobs {
		if byState[j.State] == nil && !slices.Contains(stateOrder, j.State) {
			order = append(order, j.State)
		}
		byState[j.State] = append(byState[j.State], j)
	}
	var out []jobGroup
	for _, s := range append(slices.Clone(stateOrder), order...) {
		if len(byState[s]) > 0 {
			out = append(out, jobGroup{s, byState[s]})
		}
	}
	return out
}

// Track is the display identity of a job: approved metadata when saved,
// otherwise the imported tags, with the filename when no title exists.
type Track struct{ Title, Artists, Album, Position, File string }

func track(j flow.Job) Track {
	m := j.Proposed
	if j.Approved != nil {
		m = *j.Approved
	}
	t := Track{Title: strings.Join(m.Tags["TITLE"], " / "), Artists: strings.Join(m.Tags["ARTIST"], ", "), Album: strings.Join(m.Tags["ALBUM"], " / "), File: path.Base(j.Source)}
	if t.Title == "" {
		t.Title = strings.TrimSuffix(t.File, path.Ext(t.File))
	}
	if n := m.Value("TRACKNUMBER"); n != "" {
		t.Position = "Track " + n
		if d := m.Value("DISCNUMBER"); d != "" {
			t.Position = "Disc " + d + " · " + t.Position
		}
	}
	return t
}

func profileSummary(i int) string { return flow.Profiles[i].Summary() }

type profileGroup struct {
	Label   string
	Indexes []int
}

// profileGroups lists profiles by format and quality. Option values remain the
// stored profile indexes, which never change.
func profileGroups() []profileGroup {
	var indexes []int
	for i := range flow.Profiles {
		indexes = append(indexes, i)
	}
	slices.SortFunc(indexes, func(a, b int) int {
		x, y := flow.Profiles[a], flow.Profiles[b]
		return cmp.Or(cmp.Compare(x.Codec(), y.Codec()), cmp.Compare(x.Bitrate, y.Bitrate), cmp.Compare(x.Rate, y.Rate))
	})
	var groups []profileGroup
	for _, i := range indexes {
		label := flow.Profiles[i].Codec() + " (." + flow.Profiles[i].Format + ")"
		if len(groups) == 0 || groups[len(groups)-1].Label != label {
			groups = append(groups, profileGroup{Label: label})
		}
		groups[len(groups)-1].Indexes = append(groups[len(groups)-1].Indexes, i)
	}
	return groups
}

// Entry is a history event with its profile, source version and outputs shown
// only where they differ from the previous event. Start marks the first event
// of a worker attempt.
type Entry struct {
	flow.Event
	Start   bool
	Details []Detail
}
type Detail struct {
	Label, Value string
	Code         bool
}

func entries(events []flow.Event) []Entry {
	var out []Entry
	for i, v := range events {
		var last flow.Event
		if i > 0 {
			last = events[i-1]
		}
		e := Entry{Event: v, Start: v.State == "active" && (i == 0 || v.Attempt != last.Attempt)}
		if i == 0 || v.Profile != last.Profile {
			e.Details = append(e.Details, Detail{"Profile", profileSummary(v.Profile), false})
		}
		if i == 0 || v.SourceHash != last.SourceHash {
			e.Details = append(e.Details, Detail{"Source version", v.SourceHash[:min(12, len(v.SourceHash))], true})
		}
		if !slices.Equal(v.Outputs, last.Outputs) {
			e.Details = append(e.Details, Detail{"Output", strings.Join(v.Outputs, ", "), true})
		}
		out = append(out, e)
	}
	return out
}

type Page struct {
	Title, CSRF, Error, Notice string
	Store, By                  string
	Missing                    []string
	Jobs                       []flow.Job
	Job                        flow.Job
	Fields                     []Field
	Note                       string
	SameIdentity               bool
	Active, Queued             int
	Polling                    bool
	Settings                   flow.Settings
	Input, Output              string
	History                    []Entry
	PriorityError              string
}

func New(store *flow.Store, password, origin string) (http.Handler, error) {
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("origin must be an exact http or https origin without a trailing slash")
	}
	if len(password) < 16 {
		return nil, fmt.Errorf("administrator password must have at least 16 characters")
	}
	t, e := template.New("pages").Funcs(template.FuncMap{"join": strings.Join, "fieldError": func(message, key string) string {
		if strings.HasPrefix(message, key+" ") {
			return humanize(message)
		}
		return ""
	}, "humanize": humanize, "profileSummary": profileSummary, "profileGroups": profileGroups, "groups": groups, "slug": slug, "position": func(i int) int { return i + 1 }, "track": track, "stateLabel": func(s string) string {
		if l, ok := stateLabels[s]; ok {
			return l
		}
		return s
	},
		"stores": func() any { return flow.Stores }, "clock": clock, "gap": gap, "placement": placement, "releases": releases,
		"seconds": func(f float64) int64 { return int64(f * 1000) },
		"dict":    func(p Page, c flow.Candidate) candidateView { return candidateView{p, c} },
		"first":   func(n int, c []flow.Candidate) []flow.Candidate { return c[:min(n, len(c))] },
		"rest":    func(n int, c []flow.Candidate) []flow.Candidate { return c[min(n, len(c)):] },
	}).ParseFS(assets, "templates/*.html")
	if e != nil {
		return nil, e
	}
	s := &Server{store: store, templates: t, password: sha256.Sum256([]byte(password)), origin: origin, secure: u.Scheme == "https"}
	static, e := fs.Sub(assets, "static")
	if e != nil {
		return nil, e
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /{$}", s.auth(s.jobs))
	mux.HandleFunc("GET /jobs", s.auth(s.jobs))
	mux.HandleFunc("GET /review", s.auth(s.review))
	mux.HandleFunc("GET /settings", s.auth(s.settings))
	mux.HandleFunc("GET /history", s.auth(s.history))
	mux.HandleFunc("POST /scan", s.auth(s.scan))
	mux.HandleFunc("POST /approve", s.auth(s.approve))
	mux.HandleFunc("POST /review/lookup", s.auth(s.lookup))
	mux.HandleFunc("POST /review/select", s.auth(s.choose))
	mux.HandleFunc("POST /action", s.auth(s.action))
	mux.HandleFunc("POST /settings", s.auth(s.saveSettings))
	mux.HandleFunc("POST /settings/priority", s.auth(s.savePriority))
	mux.HandleFunc("POST /logout", s.auth(s.logout))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == "POST" {
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.origin) {
				http.Error(w, "Request origin is not allowed.", http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
			if e := r.ParseForm(); e != nil {
				http.Error(w, "Form is too large or invalid.", http.StatusBadRequest)
				return
			}
		}
		mux.ServeHTTP(w, r)
	}), nil
}
func token() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func equal(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func (s *Server) cookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func partial(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Request-Type") == "partial"
}

// render writes the full page, or the named fragment for an enhanced request.
func (s *Server) render(w http.ResponseWriter, p Page, status int, fragment string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Vary", "HX-Request, HX-Request-Type")
	name := "page"
	if fragment != "" {
		name = fragment
	}
	w.WriteHeader(status)
	if e := s.templates.ExecuteTemplate(w, name, p); e != nil {
		fmt.Println("page rendering failed")
	}
}
func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	t := token()
	s.cookie(w, "login_csrf", t, 600)
	s.render(w, Page{Title: "Sign in", CSRF: t}, 200, "")
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	c, e := r.Cookie("login_csrf")
	if e != nil || c.Value == "" || !equal(c.Value, r.FormValue("csrf")) {
		http.Error(w, "Sign-in form expired. Reload the sign-in page.", 403)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.Sub(s.window) > time.Minute {
		s.window = now
		s.attempts = 0
	}
	s.attempts++
	if s.attempts > 10 {
		s.render(w, Page{Title: "Sign in", CSRF: c.Value, Error: "Too many sign-in attempts. Wait one minute."}, 429, "")
		return
	}
	hash := sha256.Sum256([]byte(r.FormValue("password")))
	if subtle.ConstantTimeCompare(hash[:], s.password[:]) != 1 {
		s.render(w, Page{Title: "Sign in", CSRF: c.Value, Error: "The password is not correct."}, 401, "")
		return
	}
	s.session = session{token(), token(), now.Add(8 * time.Hour)}
	s.cookie(w, "session", s.session.Token, 8*3600)
	s.cookie(w, "login_csrf", "", -1)
	http.Redirect(w, r, "/jobs", http.StatusSeeOther)
}
func (s *Server) auth(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		ss := s.session
		s.mu.Unlock()
		c, e := r.Cookie("session")
		if e != nil || ss.Token == "" || time.Now().After(ss.Expires) || !equal(c.Value, ss.Token) {
			if r.Method == "GET" {
				w.Header().Set("HX-Redirect", "/login")
				http.Redirect(w, r, "/login", 303)
			} else {
				http.Error(w, "Sign in before changing jobs or settings.", 401)
			}
			return
		}
		if r.Method == "POST" && !equal(r.FormValue("csrf"), ss.CSRF) {
			http.Error(w, "Form expired. Reload the page before trying again.", 403)
			return
		}
		next(w, r, ss.CSRF)
	}
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request, csrf string) {
	s.mu.Lock()
	s.session = session{}
	s.mu.Unlock()
	s.cookie(w, "session", "", -1)
	http.Redirect(w, r, "/login", 303)
}
func (s *Server) jobPage(csrf string) (Page, error) {
	jobs, e := s.store.List()
	p := Page{Title: "Jobs", CSRF: csrf, Jobs: jobs, Settings: s.store.Settings()}
	for _, j := range jobs {
		if j.State == "active" {
			p.Active++
		}
		if j.State == "queued" {
			p.Queued++
		}
	}
	p.Polling = p.Active > 0 || (p.Queued > 0 && !p.Settings.Paused)
	return p, e
}
func (s *Server) jobs(w http.ResponseWriter, r *http.Request, csrf string) {
	p, e := s.jobPage(csrf)
	if e != nil {
		http.Error(w, "Cannot read jobs.", 500)
		return
	}
	p.Notice = r.URL.Query().Get("notice")
	fragment := ""
	if partial(r) {
		fragment = "job-list"
	}
	s.render(w, p, 200, fragment)
}
func (s *Server) scan(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.FormValue("complete") != "yes" {
		p, _ := s.jobPage(csrf)
		p.Error = "Confirm that the input files have completed importing. Scanning does not approve processing."
		s.render(w, p, 400, "")
		return
	}
	n, e := s.store.Scan(r.Context())
	if e != nil {
		p, _ := s.jobPage(csrf)
		p.Error = fmt.Sprintf("Scan stopped after %d new or changed files: %v", n, e)
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/review?notice="+url.QueryEscape(fmt.Sprintf("%d new or changed files need review. Nothing has been approved by this scan.", n)), 303)
}
func id(r *http.Request) (int64, error) {
	v := r.FormValue("id")
	n, e := strconv.ParseInt(v, 10, 64)
	if e != nil || n < 1 {
		return 0, fmt.Errorf("invalid job number")
	}
	return n, nil
}

// fields lists the six core fields for review, with submitted values when a
// rejected request is shown again.
func fields(j flow.Job, submitted map[string]string) []Field {
	chosen := j.Selection()
	var out []Field
	for _, k := range flow.Core {
		shown, ok := submitted[k]
		if !ok {
			shown = j.Shown(k)
		}
		f := field(k, j.Proposed.Value(k), shown)
		drafted, ok := j.Draft[k]
		if j.Approved == nil {
			switch {
			case ok && shown == drafted:
				f.Origin = "Your edit"
				if chosen != nil {
					f.Catalogue = chosen.Value(k)
				}
			case chosen != nil && shown == chosen.Value(k):
				f.Origin = "iTunes"
			case shown == "":
			case shown == j.Proposed.Value(k):
				f.Origin = "Imported"
			default:
				f.Origin = "Your edit"
				if chosen != nil {
					f.Catalogue = chosen.Value(k)
				}
			}
		}
		out = append(out, f)
	}
	return out
}

// submitted reads the core fields sent with a review form, normalized as
// approval does, and the identity note as typed.
func submitted(r *http.Request) map[string]string {
	values := map[string]string{}
	for _, k := range flow.Core {
		if _, ok := r.PostForm[k]; ok {
			values[k] = strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get(k), "\r\n", "\n"))
		}
	}
	if _, ok := r.PostForm[flow.NoteField]; ok {
		values[flow.NoteField] = strings.ReplaceAll(r.PostForm.Get(flow.NoteField), "\r\n", "\n")
	}
	return values
}

// reviewPage prepares the review of one job. The search controls show the
// latest lookup attempt, else a hint from the script of the title and artist;
// the kept candidates name their own storefront separately.
func reviewPage(p Page, submitted map[string]string) Page {
	j := p.Job
	p.Fields = fields(j, submitted)
	for _, f := range p.Fields {
		if f.Proposed == "" {
			p.Missing = append(p.Missing, f.Label)
		}
	}
	p.Store, p.By = flow.SuggestStore(j.Shown("TITLE")+j.Shown("ARTIST")), "artist"
	if j.Query != nil {
		p.Store, p.By = j.Query.Store, j.Query.By
	}
	return p
}
func (s *Server) review(w http.ResponseWriter, r *http.Request, csrf string) {
	jobs, e := s.store.List()
	if e != nil {
		http.Error(w, "Cannot read review jobs.", 500)
		return
	}
	p := Page{Title: "Review", CSRF: csrf, Notice: r.URL.Query().Get("notice")}
	for _, j := range jobs {
		if j.State == "review" {
			p.Jobs = append(p.Jobs, j)
		}
	}
	if r.URL.Query().Get("id") != "" {
		n, e := id(r)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		p.Job, e = s.store.Get(n)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		p = reviewPage(p, nil)
		p.Note = cmp.Or(p.Job.DraftNote, p.Job.ApprovalNote)
	}
	s.render(w, p, 200, "")
}
func (s *Server) approve(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	j, e := s.store.Get(n)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	values := submitted(r)
	p := reviewPage(Page{Title: "Review", CSRF: csrf, Job: j, Note: r.FormValue("note"), SameIdentity: r.FormValue("same_identity") == "yes"}, values)
	m := flow.Metadata{Tags: map[string][]string{}}
	for _, k := range flow.Core {
		m.Tags[k] = strings.Split(values[k], "\n")
	}
	rev, revErr := strconv.Atoi(r.FormValue("revision"))
	if revErr != nil {
		e = fmt.Errorf("invalid review version")
	} else if r.FormValue("accept") != "yes" {
		e = fmt.Errorf("confirm the identity, original credits and output profile before processing")
	} else {
		e = s.store.Approve(n, rev, m, p.Note, p.SameIdentity)
	}
	if e != nil {
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/jobs", 303)
}

// lookup searches iTunes with the fields as submitted, which are saved first
// as manual corrections. Retry bypasses cached results.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "lookup", func(n int64, rev int, draft map[string]string) error {
		q := flow.Query{Store: r.PostForm.Get("store"), By: r.PostForm.Get("by"), Fresh: r.PostForm.Get("lookup") == "retry"}
		return s.store.Lookup(r.Context(), n, rev, draft, q)
	})
}

// choose proposes a listed candidate after confirming it with its release.
func (s *Server) choose(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "metadata", func(n int64, rev int, draft map[string]string) error {
		track, e := strconv.ParseInt(r.PostForm.Get("candidate"), 10, 64)
		if e != nil || track < 1 {
			return errors.New("choose one of the listed candidates")
		}
		return s.store.Select(r.Context(), n, rev, draft, track)
	})
}

// reviewStep returns to the review after a lookup step. A provider failure is
// saved on the job and shown there; a rejected request is shown with the
// submitted values.
func (s *Server) reviewStep(w http.ResponseWriter, r *http.Request, csrf, anchor string, step func(int64, int, map[string]string) error) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if _, e = s.store.Get(n); e != nil {
		http.NotFound(w, r)
		return
	}
	draft := submitted(r)
	rev, e := strconv.Atoi(r.PostForm.Get("revision"))
	if e != nil {
		e = errors.New("invalid review version")
	} else {
		e = step(n, rev, draft)
	}
	if e == nil {
		http.Redirect(w, r, fmt.Sprintf("/review?id=%d#%s", n, anchor), 303)
		return
	}
	j, err := s.store.Get(n)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := reviewPage(Page{Title: "Review", CSRF: csrf, Job: j, Note: r.PostForm.Get("note"), Error: e.Error()}, draft)
	if store := r.PostForm.Get("store"); store != "" {
		p.Store, p.By = store, r.PostForm.Get("by")
	}
	s.render(w, p, 400, "")
}

// candidateView gives the candidate template its page.
type candidateView struct {
	P Page
	C flow.Candidate
}

// clock formats milliseconds as minutes and seconds.
func clock(ms int64) string {
	return fmt.Sprintf("%d:%02d", ms/60000, ms/1000%60)
}

// gap is the duration difference from the source, shown when above 10 seconds.
func gap(ms int64, seconds float64) string {
	d := int64(math.Abs(float64(ms) - seconds*1000))
	if seconds <= 0 || ms <= 0 || d <= 10000 {
		return ""
	}
	return clock(d)
}

// placement is the store's disc and track position for a candidate.
func placement(c flow.Candidate) string {
	var parts []string
	for _, p := range [][3]any{{"Disc", c.Disc, c.Discs}, {"Track", c.Track, c.Tracks}} {
		if n := p[1].(int); n > 0 {
			text := fmt.Sprintf("%s %d", p[0], n)
			if total := p[2].(int); total >= n {
				text += fmt.Sprintf(" of %d", total)
			}
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " · ")
}

// releases counts distinct releases whose song matches both title and artist.
func releases(c []flow.Candidate) int {
	seen := map[int64]bool{}
	for _, x := range c {
		if x.TitleMatch && x.ArtistMatch {
			seen[x.CollectionID] = true
		}
	}
	return len(seen)
}

func (s *Server) action(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e == nil {
		e = s.store.Action(n, r.FormValue("action"))
	}
	if e != nil {
		p, _ := s.jobPage(csrf)
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/jobs", 303)
}
func (s *Server) settingsPage(csrf string) Page {
	return Page{Title: "Settings", CSRF: csrf, Settings: s.store.Settings(), Input: s.store.InputPath, Output: s.store.OutputPath}
}
func (s *Server) settings(w http.ResponseWriter, r *http.Request, csrf string) {
	s.render(w, s.settingsPage(csrf), 200, "")
}
func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request, csrf string) {
	profile, e := strconv.Atoi(r.FormValue("profile"))
	if e == nil {
		e = s.store.SetSettings(profile, r.FormValue("paused") == "yes")
	}
	if e != nil {
		p := s.settingsPage(csrf)
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/settings", 303)
}

// savePriority saves the complete submitted order. Dragging submits the
// reordered list; without JavaScript, the form moves one source to a position.
// An enhanced request receives the saved list, including after a rejected order.
func (s *Server) savePriority(w http.ResponseWriter, r *http.Request, csrf string) {
	order, e := place(slices.Clone(r.Form["order"]), r.FormValue("move"), r.FormValue("to"))
	if e == nil {
		e = s.store.SetPriority(order)
	}
	if e == nil && !partial(r) {
		http.Redirect(w, r, "/settings", 303)
		return
	}
	p, status, fragment := s.settingsPage(csrf), 200, ""
	if partial(r) {
		fragment = "priority"
	}
	if e != nil {
		status = 400
		if partial(r) {
			p.PriorityError = e.Error()
		} else {
			p.Error = e.Error()
		}
	}
	s.render(w, p, status, fragment)
}

// place moves one named source to a position counted from 1. SetPriority
// still validates the complete result.
func place(order []string, name, to string) ([]string, error) {
	if name == "" {
		return order, nil
	}
	i := slices.Index(order, name)
	k, e := strconv.Atoi(to)
	if i < 0 || e != nil || k < 1 || k > len(order) {
		return nil, errors.New("choose a listed source and a position in the list")
	}
	return slices.Insert(slices.Delete(order, i, i+1), k-1, name), nil
}

// slug makes a stable element id from a source name, so focus survives a swap.
func slug(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return '-'
	}, name)
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	j, e := s.store.Get(n)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	events, e := s.store.History(n)
	if e != nil {
		http.Error(w, "Cannot read job history.", 500)
		return
	}
	s.render(w, Page{Title: "History", CSRF: csrf, Job: j, History: entries(events)}, 200, "")
}

package web

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
	"modernc.org/sqlite"
)

type session struct {
	Token, CSRF string
	Expires     time.Time
}
type Server struct {
	store                             *flow.Store
	routes                            *http.ServeMux
	templates                         *template.Template
	password                          [32]byte
	lidarr                            LidarrConfig
	origin                            string
	secure                            bool
	noSignIn                          bool
	mu                                sync.Mutex
	initialMu                         sync.Mutex // Held through the complete initial-library response.
	session                           session
	scanPreview                       *flow.ScanIntentPreview
	reportPreview                     *flow.InvalidLidarrReportPreview
	scanPreviewToken, scanPreviewCSRF string
	loginFailures                     loginFailures
}
type Field struct {
	Key, Label, Hint, Current, Proposed string
	Changed                             bool
	Rows, MaxLength                     int
	// Origin says where an unapproved proposal came from; Catalogue is the
	// chosen candidate's value when a manual edit replaces it.
	Origin, Catalogue, SearchValue                       string
	SavedValue, SavedOrigin, DefaultValue, DefaultOrigin string
	Comparison                                           string
	Policy                                               flow.FieldPolicy
}

// Readable labels and entry hints for the six editable core tags.
var fieldText = map[string][2]string{
	"TITLE":               {"Title", ""},
	"COMPOSER":            {"Composer", ""},
	"CONDUCTOR":           {"Conductor", ""},
	"WORK":                {"Work", ""},
	"CLASSICAL_HIERARCHY": {"Work and movement hierarchy", ""},
	"ARTIST":              {"Artists", "One credit per line."},
	"ALBUM":               {"Album", "Must match approved members of its release, or approved songs in this folder that are in no release."},
	"ALBUMARTIST":         {"Album artists", "One credit per line. Must match approved members of its release, or approved songs in this folder that are in no release."},
	"DISCNUMBER":          {"Disc", "Number or number/total, such as 1/2."},
	"TRACKNUMBER":         {"Track", "Number or number/total, such as 3/12."},
}

func field(k, current, proposed string) Field {
	return Field{Key: k, Label: fieldText[k][0], Hint: fieldText[k][1], Current: current, Proposed: proposed, Changed: current != proposed, Rows: strings.Count(proposed, "\n") + 1, MaxLength: 4096}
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

var stateLabels = map[string]string{"held": "On hold", "failed": "Failed", "review": "Needs review", "searching": "Searching", "active": "Working", "queued": "Queued", "published": "Published", "skipped": "Skipped", "replaced": "Replaced"}
var stateOrder = []string{"held", "failed", "review", "searching", "active", "queued", "published", "skipped", "replaced"}

type jobGroup struct {
	State string
	Jobs  []jobRow
}

func (g jobGroup) CanRetry() bool {
	return slices.ContainsFunc(g.Jobs, func(r jobRow) bool { return r.CanRetry })
}

func (g jobGroup) CapacityHold() bool {
	return slices.ContainsFunc(g.Jobs, func(r jobRow) bool { return r.CapacityHold })
}

// Jobs that need a decision come first. Unknown states still appear, last.
func groups(jobs []jobRow) []jobGroup {
	byState := map[string][]jobRow{}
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
	t.Title = trackTitle(t.Title, j.Source)
	if n := m.Value("TRACKNUMBER"); n != "" {
		t.Position = "Track " + n
		if d := m.Value("DISCNUMBER"); d != "" {
			t.Position = "Disc " + d + " · " + t.Position
		}
	}
	return t
}

func trackTitle(title, source string) string {
	if title != "" {
		return title
	}
	file := path.Base(source)
	return strings.TrimSuffix(file, path.Ext(file))
}

func profileSummary(i int) string {
	if i < 0 || i >= len(flow.Profiles) {
		return fmt.Sprintf("Unknown saved profile (%d)", i)
	}
	return flow.Profiles[i].Summary()
}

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

// lookupMessage removes unsealed ordinals from saved lookup and selection messages.
// The returned string is only a display view; saved evidence stays unchanged.
func lookupMessage(message string) string {
	const selection = "Candidate chosen from lookup "
	if strings.HasPrefix(message, selection) {
		i := len(selection)
		if i < len(message) && message[i] == '-' {
			i++
		}
		start := i
		for i < len(message) && message[i] >= '0' && message[i] <= '9' {
			i++
		}
		if i > start && strings.HasPrefix(message[i:], ": ") {
			return "Candidate chosen from the saved lookup" + message[i:]
		}
	}
	const prefix = "Lookup "
	if !strings.HasPrefix(message, prefix) {
		return message
	}
	i := len(prefix)
	if i < len(message) && message[i] == '-' {
		i++
	}
	start := i
	for i < len(message) && message[i] >= '0' && message[i] <= '9' {
		i++
	}
	if i == start || !strings.HasPrefix(message[i:], " in the iTunes ") {
		return message
	}
	return "Lookup" + message[i:]
}

// lookupRecord identifies saved lookup and selection messages for display.
func lookupRecord(message string) bool {
	return lookupMessage(message) != message || strings.HasPrefix(message, "Lookup in the iTunes ") ||
		strings.HasPrefix(message, "Choosing iTunes track ") || strings.HasPrefix(message, "Candidate chosen from lookup ") ||
		strings.HasPrefix(message, "Candidate chosen from the saved numeric collection:") || strings.HasPrefix(message, "Candidate chosen from the saved search:")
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
		if len(v.Outputs) == 0 && len(last.Outputs) > 0 {
			e.Details = append(e.Details, Detail{"Output", "None", false})
		} else if !slices.Equal(v.Outputs, last.Outputs) {
			e.Details = append(e.Details, Detail{"Output", strings.Join(v.Outputs, ", "), true})
		}
		out = append(out, e)
	}
	return out
}

type Page struct {
	AppliedIntake                                                                             *flow.AutomationResult
	AppliedIntakeError                                                                        string
	Versions                                                                                  []flow.TrackVersion
	VersionHits                                                                               []flow.TrackVersionHit
	VersionTerm                                                                               string
	NextVersion, VersionSearchBefore                                                          int64
	NoSignIn                                                                                  bool
	CapacityHold                                                                              flow.CapacityHoldReview
	HoldFinal                                                                                 bool
	Refusals                                                                                  []flow.ScanRefusal
	RefusalCount                                                                              int
	Links                                                                                     []flow.ScanRefusal
	LinkCount                                                                                 int
	Title, CSRF, Error, Notice                                                                string
	InitialNote                                                                               string
	Store, By                                                                                 string
	Missing                                                                                   []string
	Jobs                                                                                      []flow.Job
	ReviewTotal, ReviewMatching                                                               int
	JobRows                                                                                   []jobRow
	Job                                                                                       flow.Job
	Collision                                                                                 *flow.OutputCheck
	CollisionBlocked                                                                          string
	UnlinkTarget                                                                              *flow.Job
	UnlinkBlocked                                                                             string
	OutputCorrectTrack, OutputCorrectGenre, OutputRefresh                                     bool
	TracklistEvidence                                                                         flow.TracklistEvidence
	ITunesEditionToken                                                                        string
	ITunesDateTimestamp, ITunesDateDay, ITunesDateNote, ITunesDateOrder                       string
	AlbumTitle, AlbumArtist, AlbumOrder, AlbumNote, AlbumLanguageNote, AlbumApplicabilityNote string
	ExtraPolicyFields                                                                         []Field
	CanEditFieldPolicies                                                                      bool
	Fields                                                                                    []Field
	SourceSummary, SourceOrigins                                                              string
	MatchTerms                                                                                map[string]string
	MatchResult                                                                               string
	Note                                                                                      string
	GenreValue, GenreReviewNote                                                               string
	ITunesGenre, ITunesGenreOrder                                                             string
	ITunesGenreAvailable                                                                      bool
	DateValue                                                                                 string
	TitleNote                                                                                 string
	ITunesTitleNote                                                                           string
	ITunesArtistNote                                                                          string
	ClassificationResult                                                                      string
	ClassificationReference                                                                   string
	ClassificationNote                                                                        string
	ClassificationAcceptProblem                                                               string
	RelationshipNote                                                                          string
	RecordingRelease                                                                          string
	PartialIdentifierCandidates                                                               *flow.PartialIdentifierCandidates
	RecordingTrack                                                                            string
	RecordingIdentityNote                                                                     string
	RecordingEditionReference                                                                 string
	RecordingInventoryNote                                                                    string
	ReviewNext                                                                                string
	RelationshipInputs                                                                        map[string][]string
	Initial                                                                                   flow.InitialPage
	InitialInputs                                                                             map[string][]string
	InitialMember                                                                             *flow.InitialMember
	InitialIndex, InitialNumber                                                               int64
	ReleaseValues                                                                             flow.ReleaseReusePage
	EditionReuse                                                                              flow.EditionReusePage
	EditionRecovery                                                                           flow.EditionDiscardRecovery
	KeepEvidence                                                                              bool
	KeepFingerprint                                                                           bool
	ImportComplete                                                                            bool
	ApprovalProfile                                                                           string
	JobsProgress                                                                              flow.JobsProgress
	JobsGeneration                                                                            uint64
	RefreshJobs                                                                               bool
	ScanStaging                                                                               flow.ScanStagingStatus
	PublicationBlock                                                                          *flow.PublicationBlock
	ScanRecovery                                                                              flow.ScanRecovery
	ScanPreview                                                                               *flow.ScanIntent
	ScanPreviewToken                                                                          string
	InvalidLidarrAfter                                                                        *int64
	InvalidLidarrReports                                                                      []flow.InvalidLidarrReport
	InvalidLidarrNext                                                                         *int64
	InvalidLidarrError                                                                        bool
	InvalidLidarrPreview                                                                      *flow.InvalidLidarrReport
	ProviderHolds                                                                             []flow.ProviderHold
	Lidarr                                                                                    flow.LidarrStatus
	LidarrPrefix                                                                              string
	LidarrHints                                                                               []flow.LidarrHint
	LidarrError                                                                               string
	HintPage, HintPrevious, HintNext                                                          int
	JobCursor, JobNext                                                                        int64
	JobFilter                                                                                 flow.JobFilter
	SingersAdded                                                                              bool // the redirect after "Add ... to the artist field"
	Counts                                                                                    flow.SongCounts
	HasCounts                                                                                 bool
	Matching                                                                                  int // the songs that the filter selects, on all pages
	Overview                                                                                  Overview
	StagedCopies                                                                              []flow.StagedCopy
	StagedBytes                                                                               int64
	StagedUnread                                                                              bool
	Back                                                                                      string
	Submitted                                                                                 bool
	MatchWarning, FutureDate                                                                  string
	MatchRefused                                                                              bool
	MissingSingers                                                                            []string // of the match, not in the artist field
	OtherRefusals                                                                             []string // refused recordings that are not the shown match
	FileIdentifiers                                                                           []string // MusicBrainz identifiers in the tags of the file
	NamesRefused                                                                              bool     // the file has the identifier of the refused recording
	ReviewWarned                                                                              int      // tracks with a match warning
	OnlyWarnings                                                                              bool
	ITunesFieldLabels                                                                         []string
	Settings                                                                                  flow.Settings
	SettingsUnavailable                                                                       bool
	Input, Output                                                                             string
	History                                                                                   []Entry
	CorrectionNotes                                                                           flow.CorrectionNotes
	CorrectionNotesError                                                                      string
	HistoryJobUnavailable                                                                     bool
	PriorityError                                                                             string
	// Automation is the saved automatic-intake policy. AutomationError says why
	// it cannot be read or why a change was refused.
	AutoMatch             flow.AutoMatchResult
	AutoChoices           []flow.AutoMatchChoice // the candidates of AutoMatch, nearest length first
	CandidateAction       bool
	FailedCandidate       string
	UnsavedEdits          bool
	AutoMatchOff          bool
	AutoMatchEnabled      bool
	AutoMatchRevision     int64
	AutoMatchUnavailable  bool
	Automation            flow.AutomationPolicy
	AutomationError       string
	AutomationUnavailable bool
	// DryRun is the latest automatic-intake dry-run result of each job.
	DryRun flow.AutomationDryRunReport
	// Outputs are the owned files as observed for the retain decision;
	// Blocked says why they cannot be retained.
	Outputs      []flow.OutputCheck
	Blocked      string
	RecoveryTags []string
	LyricPolicy  flow.LyricPolicyPreview
	// LinkTargets are the published songs that a reviewed song can be linked to;
	// Target is the one compared on the link page.
	LinkTargets flow.LinkTargetPage
	Target      flow.Job
	DamagedRows []jobRow
	// BlockingRecords are the damaged records that make the app refuse an approval.
	BlockingRecords []flow.LinkTarget
	// FolderValues are what the approved songs beside this one ask of its approval.
	FolderValues []flow.FolderValue
	// Identity compares the saved approval with a changed source; Corrections
	// are the saved manual corrections that can carry to a different identity,
	// and Carry the ones selected in a rejected request.
	Identity, Corrections []Field
	Carry                 []string
	IdentityNote          string
	// Chosen are the refresh values selected in a rejected request, or the
	// track numbers compared for a release association.
	Chosen []string
	// Lyrics are the same-stem lyric files beside the source, as found when
	// the lyrics page loaded.
	Lyrics []flow.LyricFile
	// Decisions are the submitted identifier choices, verify or omit, and
	// EvidenceNote is their unsaved evidence in the returned form.
	Decisions    map[string]string
	Designations map[string]string
	EvidenceNote string
	// ReleaseList is one Releases page and ReleaseGroups its shown tracks;
	// Association is the chosen tracks compared before an association, and
	// Chosen their numbers.
	ReleasesBack                string
	ReleaseList                 flow.ReleaseListing
	ReleaseGroups               []releaseGroup
	ProviderDateReleases        []int64
	ProviderAlbumReleases       []int64
	ITunesAlbumRefreshReleases  []int64
	AlbumTitleFallbackReleases  []int64
	ITunesArtistRefreshReleases []int64
	ReleasesUnavailable         bool
	Association                 flow.Association
	// Correction is a release with its latest correction preview; Proposed
	// holds the values of a rejected preview request.
	ClassicalMapping        flow.ClassicalMappingPage
	MappingSubmitted        url.Values
	ReleaseComposers        flow.ReleaseComposerPage
	ComposerSubmitted       url.Values
	ReleaseLayout           flow.ReleaseLayoutPage
	Correction              flow.CorrectionPage
	ProviderDate            flow.ProviderDatePage
	ProviderDateApplication flow.ProviderDateApplicationPage
	ProviderAlbum           flow.ProviderAlbumPage
	ITunesReleaseArtist     flow.ITunesReleaseArtistPage
	ITunesAlbumRefresh      flow.ITunesAlbumRefreshPage
	AlbumTitleFallback      flow.AlbumTitleFallbackPage
	ProviderAlbumArtist     flow.ProviderAlbumArtistPage
	Proposed                map[string]string
	CorrectionInputs        map[string][]string
	ArtistRefreshSubmitted  url.Values
	CoverArtRefreshError    bool
	CollectionSubmitted     url.Values
}

func optionalWarning(message string) string {
	for _, saved := range []string{"Provider and language checks have not run.", "This warning does not establish provider or language eligibility."} {
		if strings.HasPrefix(message, "No optional fields are missing. "+saved) || strings.HasPrefix(message, "Optional fields missing: ") && strings.Contains(message, ". "+saved) {
			return strings.Replace(message, saved, "This note does not say if a service or a language is suitable for this song.", 1)
		}
	}
	return message
}

func New(store *flow.Store, password, origin string, lidarr LidarrConfig) (http.Handler, error) {
	return NewWithAnonymousAccess(store, password, origin, lidarr, false)
}

// NewWithAnonymousAccess permits explicit operation without interactive sign-in.
func NewWithAnonymousAccess(store *flow.Store, password, origin string, lidarr LidarrConfig, noSignIn bool) (http.Handler, error) {
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("origin must be an exact http or https origin without a trailing slash")
	}
	if !noSignIn && len(password) < 16 {
		return nil, fmt.Errorf("administrator password must have at least 16 characters")
	}
	var t *template.Template
	t, e = template.New("pages").Funcs(choiceFuncs).Funcs(template.FuncMap{"searchTerm": flow.NormalizedSearchTerm, "lookupMessage": lookupMessage, "lookupRecord": lookupRecord, "optionalWarning": optionalWarning, "fieldError": func(message, key string) string {
		if strings.HasPrefix(message, key+" ") ||
			(key == "DISCNUMBER" && strings.HasPrefix(message, "Proposed disc ")) ||
			(key == "TRACKNUMBER" && strings.HasPrefix(message, "Proposed track ")) {
			return humanize(message)
		}
		return ""
	}, "humanize": humanize, "fileSize": fileSize, "lyricFileName": lyricFileName, "profileSummary": profileSummary, "profileGroups": profileGroups, "groups": groups, "songView": newSongView, "approvalMode": approvalMode, "jobURL": jobURL, "slug": slug, "linkTarget": func(job int64, t flow.LinkTarget) any {
		return struct {
			Job int64
			flow.LinkTarget
		}{job, t}
	}, "position": func(i int) int { return i + 1 }, "track": track, "trackTitle": trackTitle, "stateLabel": stateLabel, "pageName": pageName, "sum": func(a, b int) int { return a + b },
		"stores": func() any { return flow.Stores }, "acoustid": store.AcoustID.Ready, "automationConsent": func() string { return flow.AutomationDryRunConsent }, "automationActiveConsent": func() string { return flow.AutomationActiveConsent }, "automationRules": func() int { return flow.AutomationRuleVersion }, "gap": gap, "placement": placement, "originSign": originSign, "earlierRecords": func(p Page) (template.HTML, error) {
			var b strings.Builder
			err := t.ExecuteTemplate(&b, "earlier-records", p)
			return template.HTML(strings.TrimSpace(b.String())), err
		}, "lyricsNote": func(j flow.Job) string { return lyricsNote(j, store.Settings().Priority) }, "lyricsOf": lyricsOf, "releaseOf": releaseOf, "completeness": flow.Completeness, "correctable": func() []string { return flow.Correctable },
		"short":   func(h string) string { return h[:min(12, len(h))] },
		"carried": func(keys []string, k string) bool { return slices.Contains(keys, k) },
		"label":   func(k string) string { return fieldText[k][0] },
		"reviewField": func(f Field, p Page) any {
			return struct {
				Field
				Page Page
			}{f, p}
		},
		"dict": func(p Page, c flow.OpenChoice) candidateView { return candidateView{p, c.Candidate, c} },
	}).ParseFS(assets, "templates/*.html")
	if e != nil {
		return nil, e
	}
	s := &Server{store: store, templates: t, password: sha256.Sum256([]byte(password)), origin: origin, secure: u.Scheme == "https", lidarr: lidarr}
	if !noSignIn && lidarr.prefix != "" && subtle.ConstantTimeCompare(s.password[:], lidarr.password[:]) == 1 {
		return nil, errors.New("Lidarr notification password must differ from the administrator password")
	}
	s.noSignIn = noSignIn
	if noSignIn {
		s.session.CSRF = token()
	}
	static, e := fs.Sub(assets, "static")
	if e != nil {
		return nil, e
	}
	mux := http.NewServeMux()
	s.routes = mux
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /{$}", s.auth(s.overview))
	mux.HandleFunc("GET /overview/status", s.auth(s.overviewStatus))
	mux.HandleFunc("GET /repair", s.auth(s.repair))
	mux.HandleFunc("GET /jobs", s.auth(s.jobs))
	mux.HandleFunc("GET /jobs/status", s.auth(s.jobsStatus))
	mux.HandleFunc("GET /jobs/capacity-hold", s.auth(s.capacityHold))
	mux.HandleFunc("POST /jobs/capacity-hold", s.auth(s.capacityHold))
	mux.HandleFunc("GET /review", s.auth(s.review))
	mux.HandleFunc("GET /review/next", s.auth(s.nextReview))
	mux.HandleFunc("GET /review/cover", s.auth(s.sourceCover))
	mux.HandleFunc("POST /review/itunes-fields", s.auth(s.useITunesFields))
	mux.HandleFunc("GET /review/edition", s.auth(s.editionReuse))
	mux.HandleFunc("POST /review/edition", s.auth(s.editionReuse))
	mux.HandleFunc("GET /settings", s.auth(s.settings))
	mux.HandleFunc("GET /automation", s.auth(s.automation))
	mux.HandleFunc("GET /versions", s.auth(s.trackVersions))
	mux.HandleFunc("GET /history", s.auth(s.history))
	mux.HandleFunc("GET /match-history", s.auth(s.matchHistory))
	mux.HandleFunc("POST /match-history", s.auth(s.reuseMatchHistory))
	mux.HandleFunc("GET /outputs", s.auth(s.outputs))
	mux.HandleFunc("POST /outputs/retain", s.auth(s.retain))
	mux.HandleFunc("POST /outputs/release", s.auth(s.releaseOutputs))
	mux.HandleFunc("POST /outputs/adopt", s.auth(s.adoptCollision))
	mux.HandleFunc("POST /outputs/unlink-source", s.auth(s.unlinkSource))
	mux.HandleFunc("GET /lyrics/policy", s.auth(s.lyricPolicyPage))
	mux.HandleFunc("POST /lyrics/policy", s.auth(s.lyricPolicyPage))
	mux.HandleFunc("POST /lyrics/policy/withdraw-instrumental", s.auth(s.lyricPolicyPage))
	mux.HandleFunc("GET /journal/archive", s.auth(s.journalRecoveryPage))
	mux.HandleFunc("POST /journal/archive", s.auth(s.archiveJournal))
	mux.HandleFunc("GET /scan-recovery", s.auth(s.scanRecovery))
	mux.HandleFunc("POST /scan-recovery", s.auth(s.acknowledgeScanRecovery))
	mux.HandleFunc("GET /link", s.auth(s.linkPage))
	mux.HandleFunc("GET /link/choose", s.auth(s.linkChoosePage))
	mux.HandleFunc("POST /link", s.auth(s.link))
	mux.HandleFunc("GET /link/cancel", s.auth(s.cancelLinkPage))
	mux.HandleFunc("POST /link/cancel", s.auth(s.cancelLink))
	mux.HandleFunc("GET /releases", s.auth(s.releases))
	mux.HandleFunc("GET /release", s.auth(s.releasePage))
	mux.HandleFunc("GET /release/composers", s.auth(s.releaseComposers))
	mux.HandleFunc("POST /release/composers", s.auth(s.releaseComposers))
	mux.HandleFunc("GET /review/classical", s.auth(s.classicalMapping))
	mux.HandleFunc("POST /review/classical", s.auth(s.classicalMapping))
	mux.HandleFunc("GET /release/layout", s.auth(s.releaseLayout))
	mux.HandleFunc("POST /release/layout", s.auth(s.releaseLayout))
	mux.HandleFunc("POST /release/layout/position", s.auth(s.releaseLayout))
	mux.HandleFunc("POST /release", s.auth(s.associate))
	mux.HandleFunc("GET /release/date-observation", s.auth(s.providerDate))
	mux.HandleFunc("POST /release/date-observation", s.auth(s.providerDate))
	mux.HandleFunc("GET /release/date-application", s.auth(s.providerDateApplication))
	mux.HandleFunc("POST /release/date-application/preview", s.auth(s.previewProviderDate))
	mux.HandleFunc("POST /release/date-application/apply", s.auth(s.applyProviderDate))
	mux.HandleFunc("GET /release/album-refresh", s.auth(s.providerAlbum))
	mux.HandleFunc("POST /release/album-refresh/observe", s.auth(s.observeProviderAlbum))
	mux.HandleFunc("POST /release/album-refresh/preview", s.auth(s.previewProviderAlbum))
	mux.HandleFunc("POST /release/album-refresh/apply", s.auth(s.applyProviderAlbum))
	mux.HandleFunc("GET /release/itunes-album-artist-refresh", s.auth(s.itunesReleaseArtist))
	mux.HandleFunc("POST /release/itunes-album-artist-refresh/observe", s.auth(s.itunesReleaseArtist))
	mux.HandleFunc("POST /release/itunes-album-artist-refresh/preview", s.auth(s.itunesReleaseArtist))
	mux.HandleFunc("POST /release/itunes-album-artist-refresh/apply", s.auth(s.itunesReleaseArtist))
	mux.HandleFunc("GET /release/itunes-album-refresh", s.auth(s.itunesAlbumRefresh))
	mux.HandleFunc("POST /release/itunes-album-refresh/observe", s.auth(s.observeITunesAlbumRefresh))
	mux.HandleFunc("POST /release/itunes-album-refresh/preview", s.auth(s.previewITunesAlbumRefresh))
	mux.HandleFunc("POST /release/itunes-album-refresh/apply", s.auth(s.applyITunesAlbumRefresh))
	mux.HandleFunc("GET /release/album-title-fallback", s.auth(s.albumTitleFallback))
	mux.HandleFunc("POST /release/album-title-fallback/observe", s.auth(s.observeAlbumTitleFallback))
	mux.HandleFunc("POST /release/album-title-fallback/preview", s.auth(s.previewAlbumTitleFallback))
	mux.HandleFunc("POST /release/album-title-fallback/apply", s.auth(s.applyAlbumTitleFallback))
	mux.HandleFunc("GET /release/album-artist-refresh", s.auth(s.providerAlbumArtist))
	mux.HandleFunc("POST /release/album-artist-refresh/preview", s.auth(s.previewProviderAlbumArtist))
	mux.HandleFunc("POST /release/album-artist-refresh/apply", s.auth(s.applyProviderAlbumArtist))
	mux.HandleFunc("GET /release/correct", s.auth(s.correctionPage))
	mux.HandleFunc("POST /release/correct", s.auth(s.previewCorrection))
	mux.HandleFunc("POST /release/correct/apply", s.auth(s.applyCorrection))
	mux.HandleFunc("POST /release/correct-date", s.auth(s.previewDateCorrection))
	mux.HandleFunc("POST /release/correct-date/apply", s.auth(s.applyDateCorrection))
	mux.HandleFunc("POST /release/convert-album", s.auth(s.previewChineseAlbum))
	mux.HandleFunc("POST /release/convert-album/apply", s.auth(s.applyChineseAlbum))
	mux.HandleFunc("POST /release/convert-album-artist", s.auth(s.previewChineseAlbumArtist))
	mux.HandleFunc("POST /release/convert-album-artist/apply", s.auth(s.applyChineseAlbumArtist))
	mux.HandleFunc("GET /release/leave", s.auth(s.leavePage))
	mux.HandleFunc("POST /release/leave", s.auth(s.leave))
	mux.HandleFunc("GET /convert-genre", s.auth(s.publishedChineseGenrePage))
	mux.HandleFunc("POST /convert-genre", s.auth(s.publishedChineseGenrePage))
	mux.HandleFunc("GET /convert-artist", s.auth(s.chineseArtistPage))
	mux.HandleFunc("POST /convert-artist", s.auth(s.chineseArtistPage))
	mux.HandleFunc("GET /convert-title", s.auth(s.chineseTitlePage))
	mux.HandleFunc("GET /review/convert-genre", s.auth(s.firstChineseGenrePage))
	mux.HandleFunc("POST /review/convert-genre", s.auth(s.firstChineseGenrePage))
	mux.HandleFunc("GET /review/convert-album-title", s.auth(s.firstChineseAlbumTitlePage))
	mux.HandleFunc("POST /review/convert-album-title", s.auth(s.firstChineseAlbumTitlePage))
	mux.HandleFunc("GET /review/convert-album-artist", s.auth(s.firstChineseAlbumArtistPage))
	mux.HandleFunc("POST /review/convert-album-artist", s.auth(s.firstChineseAlbumArtistPage))
	mux.HandleFunc("GET /review/convert-artist", s.auth(s.firstChineseArtistPage))
	mux.HandleFunc("POST /review/convert-artist", s.auth(s.firstChineseArtistPage))
	mux.HandleFunc("GET /review/convert-title", s.auth(s.firstChineseTitlePage))
	mux.HandleFunc("POST /review/convert-title", s.auth(s.firstChineseTitlePage))
	mux.HandleFunc("POST /convert-title", s.auth(s.chineseTitlePage))
	mux.HandleFunc("GET /wrong-match", s.auth(s.wrongMatchPage))
	mux.HandleFunc("POST /wrong-match", s.auth(s.wrongMatchPage))
	mux.HandleFunc("GET /correct-track", s.auth(s.trackCorrectionPage))
	mux.HandleFunc("POST /correct-track", s.auth(s.trackCorrectionPage))
	mux.HandleFunc("GET /correct-genre", s.auth(s.genreCorrectionPage))
	mux.HandleFunc("POST /correct-genre", s.auth(s.genreCorrectionPage))
	mux.HandleFunc("GET /instrumental", s.auth(s.instrumentalPage))
	mux.HandleFunc("POST /instrumental", s.auth(s.instrumentalPage))
	mux.HandleFunc("GET /lyrics", s.auth(s.lyricsPage))
	mux.HandleFunc("POST /lyrics", s.auth(s.chooseLyrics))
	mux.HandleFunc("GET /lyrics/timed", s.auth(s.timedLyrics))
	mux.HandleFunc("POST /lyrics/apply", s.auth(s.applyLyrics))
	mux.HandleFunc("POST /lyrics/lrclib", s.auth(s.publishedLRCLIBLyrics))
	mux.HandleFunc("GET /identifiers", s.auth(s.identifiersPage))
	mux.HandleFunc("POST /identifiers", s.auth(s.verifyIdentifiers))
	mux.HandleFunc("GET /refresh", s.auth(s.refreshPage))
	mux.HandleFunc("POST /refresh", s.auth(s.refresh))
	mux.HandleFunc("POST /refresh/apply", s.auth(s.applyRefresh))
	mux.HandleFunc("POST /refresh/cover-art/preview", s.auth(s.publishedCoverArtRefresh))
	mux.HandleFunc("POST /refresh/cover-art/apply", s.auth(s.publishedCoverArtRefresh))
	mux.HandleFunc("GET /refresh/cover-art/old", s.auth(s.publishedCoverArtImage))
	mux.HandleFunc("GET /refresh/cover-art/new", s.auth(s.publishedCoverArtImage))
	mux.HandleFunc("POST /scan", s.auth(s.scan))
	mux.HandleFunc("POST /jobs/retry-failed", s.auth(s.retryFailed))
	mux.HandleFunc("POST /providers/cooldown/recover", s.auth(s.recoverProviderCooldown))
	mux.HandleFunc("POST /notifications/lidarr/action", s.auth(s.lidarrAction))
	mux.HandleFunc("POST /approve", s.auth(s.approve))
	mux.HandleFunc("POST /approve/next", s.auth(s.approve))
	mux.HandleFunc("POST /review/initial", s.auth(s.initialRequest(s.prepareInitial)))
	// A copied POST address has no track ID. Reopen Review without repeating the action.
	for _, path := range []string{"/review/save-primary", "/review/select", "/review/candidate", "/review/match"} {
		mux.HandleFunc("GET "+path, s.auth(func(w http.ResponseWriter, r *http.Request, _ string) {
			http.Redirect(w, r, "/review", http.StatusSeeOther)
		}))
	}
	mux.HandleFunc("POST /review/save-primary", s.auth(s.savePrimary))
	mux.HandleFunc("GET /initial", s.auth(s.initialRequest(s.initialPage)))
	mux.HandleFunc("GET /initial/member", s.auth(s.initialRequest(s.initialPage)))
	mux.HandleFunc("POST /initial/preview", s.auth(s.initialRequest(s.previewInitial)))
	mux.HandleFunc("POST /initial/apply", s.auth(s.initialRequest(s.applyInitial)))
	mux.HandleFunc("GET /review/collection", s.auth(s.collectionDiscovery))
	mux.HandleFunc("POST /review/collection", s.auth(s.collectionDiscovery))
	mux.HandleFunc("GET /review/collection-observation", s.auth(s.itunesCollectionObservation))
	mux.HandleFunc("GET /review/tracklists", s.auth(s.tracklistReview))
	mux.HandleFunc("GET /review/itunes-date", s.auth(s.itunesDate))
	mux.HandleFunc("POST /review/itunes-date", s.auth(s.itunesDate))
	mux.HandleFunc("GET /review/itunes-album", s.auth(s.itunesAlbum))
	mux.HandleFunc("POST /review/itunes-album", s.auth(s.itunesAlbum))
	mux.HandleFunc("GET /review/itunes-album-artist", s.auth(s.itunesAlbumArtist))
	mux.HandleFunc("POST /review/itunes-album-artist", s.auth(s.itunesAlbumArtist))
	mux.HandleFunc("GET /review/itunes-edition", s.auth(s.itunesEdition))
	mux.HandleFunc("POST /review/itunes-edition", s.auth(s.itunesEdition))
	mux.HandleFunc("POST /review/collection-observation", s.auth(s.itunesCollectionObservation))
	mux.HandleFunc("POST /review/lookup", s.auth(s.lookup))
	mux.HandleFunc("POST /review/search-variant/preview", s.auth(s.previewSearchVariant))
	mux.HandleFunc("GET /review/field-policy", s.auth(s.fieldPolicyPage))
	mux.HandleFunc("POST /review/field-policy", s.auth(s.setFieldPolicy))
	mux.HandleFunc("POST /review/match-term", s.auth(s.matchTerm))
	mux.HandleFunc("POST /review/search-variant/search", s.auth(s.searchVariant))
	mux.HandleFunc("POST /review/select", s.auth(s.choose))
	mux.HandleFunc("POST /review/candidate", s.auth(s.useAutoCandidate))
	mux.HandleFunc("POST /review/match", s.auth(s.decideMatch))
	mux.HandleFunc("POST /review/musicbrainz", s.auth(s.musicBrainz))
	mux.HandleFunc("POST /review/recordings", s.auth(s.recordingSearch))
	mux.HandleFunc("GET /review/recordings/identifiers", s.auth(s.partialIdentifierReview))
	mux.HandleFunc("POST /review/recordings/identifiers", s.auth(s.partialIdentifierReview))
	mux.HandleFunc("POST /review/lrclib", s.auth(s.lrclibSearch))
	mux.HandleFunc("POST /review/lrclib/lyrics", s.auth(s.lrclibLyrics))
	mux.HandleFunc("POST /review/qqmusic", s.auth(s.qqmusicSearch))
	mux.HandleFunc("POST /review/qqmusic/select", s.auth(s.qqmusicSelect))
	mux.HandleFunc("POST /review/recordings/select", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/release", s.auth(s.recordingObservation))
	mux.HandleFunc("GET /review/recordings/links", s.auth(s.recordingReleaseLinks))
	mux.HandleFunc("POST /review/recordings/links", s.auth(s.recordingReleaseLinks))
	mux.HandleFunc("GET /review/recordings/genres", s.auth(s.recordingGenres))
	mux.HandleFunc("POST /review/recordings/genres", s.auth(s.recordingGenres))
	mux.HandleFunc("GET /review/recordings/cover-art", s.auth(s.recordingCoverArt))
	mux.HandleFunc("POST /review/recordings/cover-art", s.auth(s.recordingCoverArt))
	mux.HandleFunc("POST /review/recordings/cover-art/selected", s.auth(s.selectedCoverArt))
	mux.HandleFunc("GET /review/recordings/cover-art/image", s.auth(s.selectedCoverArtImage))
	mux.HandleFunc("POST /review/recordings/identity", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/title", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/album-title", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/date", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/album-artist", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/relationships", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/track-credit", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/artists", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/artists/resolve", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/recordings/relationship-fields", s.auth(s.recordingObservation))
	mux.HandleFunc("POST /review/title", s.auth(s.reviewTitle))
	mux.HandleFunc("POST /review/itunes-title", s.auth(s.reviewITunesTitle))
	mux.HandleFunc("POST /review/itunes-artist", s.auth(s.reviewITunesArtist))
	mux.HandleFunc("POST /review/itunes-artist/discard", s.auth(s.discardITunesArtist))
	mux.HandleFunc("POST /refresh/artist", s.auth(s.applyArtistRefresh))
	mux.HandleFunc("POST /refresh/artists/preview", s.auth(s.publishedArtistRefresh))
	mux.HandleFunc("POST /refresh/artists/apply", s.auth(s.publishedArtistRefresh))
	mux.HandleFunc("POST /review/resolve-titles", s.auth(s.resolveTitles))
	mux.HandleFunc("POST /review/acoustid", s.auth(s.acoustID))
	mux.HandleFunc("POST /review/identity", s.auth(s.identity))
	mux.HandleFunc("POST /review/lyrics", s.auth(s.openLyrics))
	mux.HandleFunc("GET /review/date", s.auth(s.firstDatePage))
	mux.HandleFunc("POST /review/date", s.auth(s.firstDatePage))
	mux.HandleFunc("GET /review/genre", s.auth(s.firstGenrePage))
	mux.HandleFunc("POST /review/genre", s.auth(s.firstGenrePage))
	mux.HandleFunc("POST /review/instrumental/discard", s.auth(s.discardInstrumentalDraft))
	mux.HandleFunc("POST /review/relationships", s.auth(s.relationshipDraft))
	mux.HandleFunc("POST /review/classification", s.auth(s.classificationDraft))
	mux.HandleFunc("POST /review/release-values", s.auth(s.releaseValues))
	mux.HandleFunc("POST /action", s.auth(s.action))
	mux.HandleFunc("POST /settings", s.auth(s.saveSettings))
	mux.HandleFunc("POST /settings/profile", s.auth(s.saveProfile))
	mux.HandleFunc("POST /settings/worker", s.auth(s.saveWorker))
	mux.HandleFunc("POST /settings/priority", s.auth(s.savePriority))
	mux.HandleFunc("POST /settings/auto-match", s.auth(s.saveAutoMatch))
	mux.HandleFunc("POST /settings/automation", s.auth(s.saveAutomation))
	mux.HandleFunc("POST /logout", s.auth(s.logout))
	mux.HandleFunc(unknownPage, s.unknown)
	return startupGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-store")
		// Dispatch before form parsing and ServeMux path cleaning. Only this
		// exact path uses the separate notification credential.
		if r.URL.EscapedPath() == "/notifications/lidarr" {
			s.lidarrNotification(w, r)
			return
		}
		if r.Method == "POST" {
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.origin) {
				message := "Request origin is not allowed."
				if releasePreviewRequest(r.URL.Path) {
					message += " " + releasePreviewWarning
				} else if searchVariantPreviewRequest(r.URL.Path) {
					message += " " + searchVariantPreviewWarning
				}
				http.Error(w, message, http.StatusForbidden)
				return
			}
			limit := int64(128 << 10)
			switch r.URL.Path {
			case "/review/field-policy":
				limit = 3*(64*1024+63) + 4096 // One percent-encoded artist field and control keys.
			case "/review/itunes-edition", "/review/itunes-date":
				limit = 3*2000 + 4096
			case "/review/itunes-album":
				limit = 3*(2*2000) + 4096
			case "/review/itunes-album-artist":
				limit = 3*(3*2000) + 4096
			case "/review/recordings/cover-art/selected":
				limit = 3*(2*1024) + 4096
			case "/review/instrumental/discard", "/review/collection", "/review/collection-observation", "/review/recordings/links", "/review/recordings/cover-art":
				limit = 4096
			case "/correct-genre", "/review/genre":
				// Percent encoding can triple each genre and rationale byte.
				// Keep a bounded allowance for the other ordinary controls.
				limit = 3*(65536+2000) + 4096
			case "/release/composers":
				limit = 64 << 10
			case "/review/classical":
				// Each decoded principal byte can need three encoded bytes.
				// The remaining exact fields fit within 4096 encoded bytes.
				limit = 3*32768 + 4096
			case "/review/search-variant/preview", "/approve", "/approve/next", "/review/lookup", "/review/select", "/review/musicbrainz", "/review/recordings", "/review/recordings/select", "/review/recordings/release", "/review/recordings/identity", "/review/recordings/title", "/review/recordings/album-title", "/review/recordings/album-artist", "/review/recordings/date", "/review/recordings/relationships", "/review/recordings/relationship-fields", "/review/recordings/track-credit", "/review/recordings/artists", "/review/artists/resolve",
				"/review/title", "/review/itunes-title", "/review/itunes-artist", "/review/itunes-artist/discard", "/review/resolve-titles",
				"/review/acoustid", "/review/lyrics", "/review/release-values", "/review/relationships",
				"/review/classification", "/review/initial", "/review/save-primary", "/review/itunes-fields", "/review/candidate", "/review/match", "/review/qqmusic":
				limit = (128 << 10) + 2*3*(64*512+2*63)
			case "/review/qqmusic/select":
				// Every button sends the ordinary fields and up to 64 KiB of lyric text.
				limit = (128 << 10) + 2*3*(64*512+2*63) + 3*(64<<10)
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			if recordingObservationRequest(r.URL.Path) && r.URL.RawQuery != "" {
				// Parse the bounded body separately so a malformed body or
				// an oversized request keeps its ordinary plain-text refusal.
				body := *r
				body.URL = nil
				if e := body.ParseForm(); e != nil {
					http.Error(w, "Form is too large or invalid.", http.StatusBadRequest)
					return
				}
				r.PostForm = body.PostForm
			}
			if e := r.ParseForm(); e != nil {
				if recordingObservationRequest(r.URL.Path) && r.URL.RawQuery != "" {
					// Only query parsing failed. Authenticate with body fields
					// alone before showing them without editable controls.
					r.Form = r.PostForm
					s.auth(func(w http.ResponseWriter, r *http.Request, _ string) {
						s.recordingObservationRefusal(w, r, "The query string is invalid. Submitted fields remain read-only.", http.StatusBadRequest)
					})(w, r)
				} else if releasePreviewRequest(r.URL.Path) {
					http.Error(w, "Form is too large or invalid. "+releasePreviewWarning, http.StatusBadRequest)
				} else if searchVariantPreviewRequest(r.URL.Path) {
					http.Error(w, "Form is too large or invalid. "+searchVariantPreviewWarning, http.StatusBadRequest)
				} else {
					http.Error(w, "Form is too large or invalid.", http.StatusBadRequest)
				}
				return
			}
		}
		mux.ServeHTTP(w, r)
	}), store.StartupValidationError), nil
}

// Block every service route except sign-in and scan recovery until the saved
// jobs and published output have completed startup validation.
func startupGate(next http.Handler, check func() error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		if path != "/login" && path != "/logout" && path != "/scan-recovery" && path != "/healthz" && !strings.HasPrefix(path, "/static/") {
			if err := check(); err != nil {
				w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Header().Set("Referrer-Policy", "same-origin")
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "Startup validation is incomplete. Open /scan-recovery.", http.StatusServiceUnavailable)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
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
	p.NoSignIn = s.noSignIn
	if len(p.Job.ChineseAlbumHistory) != 0 {
		if err := s.store.ResolveChineseAlbumHistory(&p.Job); err != nil {
			http.Error(w, "Cannot read album conversion history.", http.StatusInternalServerError)
			return
		}
	}
	if fragment == "" && p.Title != "Sign in" && !p.HasCounts {
		p.Counts, p.HasCounts = s.navigationCounts()
	}
	w.Header().Set("Vary", "HX-Request, HX-Request-Type")
	name := "page"
	if fragment != "" {
		name = fragment
	}
	var page bytes.Buffer
	if e := s.templates.ExecuteTemplate(&page, name, p); e != nil {
		fmt.Println("page rendering failed")
		http.Error(w, "Cannot render page.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(page.Bytes())
}
func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if s.noSignIn {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	t := token()
	s.cookie(w, "login_csrf", t, 600)
	s.render(w, Page{Title: "Sign in", CSRF: t}, 200, "")
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.noSignIn {
		http.NotFound(w, r)
		return
	}
	c, e := r.Cookie("login_csrf")
	csrf := r.PostForm["csrf"]
	if e != nil || c.Value == "" || len(csrf) != 1 || !equal(c.Value, csrf[0]) {
		http.Error(w, "Sign-in form expired. Reload the sign-in page.", 403)
		return
	}
	hash := sha256.Sum256([]byte(r.PostForm.Get("password")))
	invalid := len(r.PostForm["password"]) != 1 || subtle.ConstantTimeCompare(hash[:], s.password[:]) != 1
	s.mu.Lock()
	now := time.Now()
	if s.loginFailures.limited(r.RemoteAddr, now, invalid) {
		s.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		s.render(w, Page{Title: "Sign in", CSRF: c.Value, Error: "Too many sign-in attempts. Wait one minute."}, http.StatusTooManyRequests, "")
		return
	}
	if invalid {
		s.mu.Unlock()
		s.render(w, Page{Title: "Sign in", CSRF: c.Value, Error: "The password is not correct."}, 401, "")
		return
	}
	s.scanPreview, s.reportPreview, s.scanPreviewToken, s.scanPreviewCSRF = nil, nil, "", ""
	s.session = session{token(), token(), now.Add(8 * time.Hour)}
	sessionToken := s.session.Token
	s.mu.Unlock()
	s.cookie(w, "session", sessionToken, 8*3600)
	s.cookie(w, "login_csrf", "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
func (s *Server) auth(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		ss := s.session
		s.mu.Unlock()
		c, e := r.Cookie("session")
		warning := ""
		if r.Method == "POST" && releasePreviewRequest(r.URL.Path) {
			warning = " " + releasePreviewWarning
		} else if r.Method == "POST" && searchVariantPreviewRequest(r.URL.Path) {
			warning = " " + searchVariantPreviewWarning
		}
		if !s.noSignIn && (e != nil || ss.Token == "" || time.Now().After(ss.Expires) || !equal(c.Value, ss.Token)) {
			if r.Method == "GET" {
				if r.Header.Get("HX-Request") == "true" {
					w.Header().Set("HX-Redirect", "/login")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			} else {
				http.Error(w, "Sign in before changing jobs or settings."+warning, 401)
			}
			return
		}
		if r.Method == "POST" && !equal(r.FormValue("csrf"), ss.CSRF) {
			s.withProblemPage(w, r, ss.CSRF, func(w http.ResponseWriter, _ *http.Request, _ string) {
				http.Error(w, "Form expired. Reload the page before trying again."+warning, 403)
			})
			return
		}
		s.withProblemPage(w, r, ss.CSRF, next)
	}
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request, csrf string) {
	if s.noSignIn {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	s.session = session{}
	s.scanPreview, s.reportPreview, s.scanPreviewToken, s.scanPreviewCSRF = nil, nil, "", ""
	s.mu.Unlock()
	s.cookie(w, "session", "", -1)
	http.Redirect(w, r, "/login", 303)
}
func jobURL(id int64) string {
	return jobURLWithNotice(id, "")
}

func jobURLWithNotice(id int64, notice string) string {
	query := "at=" + strconv.FormatInt(id, 10)
	if notice != "" {
		query += "&notice=" + url.QueryEscape(notice)
	}
	return (&url.URL{Path: "/jobs", RawQuery: query, Fragment: fmt.Sprintf("job-%d", id)}).String()
}

func jobContextURL(id int64, notice string) string {
	query := "around=" + strconv.FormatInt(id, 10)
	if notice != "" {
		query += "&notice=" + url.QueryEscape(notice)
	}
	return (&url.URL{Path: "/jobs", RawQuery: query, Fragment: fmt.Sprintf("job-%d", id)}).String()
}

func jobsCursor(values url.Values) (int64, error) {
	raw, ok := values["at"]
	if !ok {
		return 0, nil
	}
	if len(raw) == 1 {
		if at, err := strconv.ParseInt(raw[0], 10, 64); err == nil && at > 0 {
			return at, nil
		}
	}
	return 0, errors.New("Invalid Songs page cursor.")
}

func (s *Server) jobPage(csrf string, at int64) (Page, error) {
	return s.jobPageFiltered(context.Background(), csrf, at, flow.JobFilter{})
}

func (s *Server) jobPageFiltered(ctx context.Context, csrf string, at int64, filter flow.JobFilter) (Page, error) {
	// A completion during the list read must remain visible to the next poll.
	progress := s.store.JobsProgress()
	settings := s.store.Settings()
	var rows []jobRow
	next, matching, counts, e := s.store.VisitSongs(ctx, at, filter, func(j flow.Job, stage, matchState, state, reason string) {
		row := compactJob(j, settings.Profile)
		row.MatchState, row.State, row.Reason = matchState, state, reason
		if reason == flow.ReasonManual && (matchState == "matched" || matchState == "kept") && len(j.RefusedRecordings()) > 0 {
			row.MatchState = "refused"
		}
		if row.State == "active" && stage != "" {
			row.Message = stage
		}
		rows = append(rows, row)
	})
	p := Page{Title: "Jobs", CSRF: csrf, JobCursor: at, JobFilter: filter, Settings: settings, JobsProgress: progress, JobsGeneration: progress.Generation, ProviderHolds: s.store.ProviderHolds()}
	if e != nil {
		p.ScanStaging = s.store.ScanStaging()
		return p, e
	}
	p.JobRows, p.JobNext, p.Matching, p.Counts, p.HasCounts = rows, next, matching, counts, true
	p.publicationBlock(s.store)
	if p.Refusals, p.RefusalCount, e = s.store.ScanRefusals(500); e != nil {
		return p, e
	}
	if p.Links, p.LinkCount, e = s.store.ScanLinks(500); e != nil {
		return p, e
	}
	p.HintPage = 1
	p.Lidarr, e = s.store.LidarrStatus()
	p.LidarrHints = p.Lidarr.Hints[:min(50, len(p.Lidarr.Hints))]
	if len(p.Lidarr.Hints) > 50 {
		p.HintNext = 2
	}
	return p, e
}

func (s *Server) jobsStatus(w http.ResponseWriter, r *http.Request, csrf string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid Songs query.", http.StatusBadRequest)
		return
	}
	generation, err := strconv.ParseUint(query.Get("generation"), 10, 64)
	if err != nil {
		http.Error(w, "Invalid Songs list version.", http.StatusBadRequest)
		return
	}
	at, err := jobsCursor(query)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	filter, err := jobFilter(query)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	page, _ := strconv.Atoi(query.Get("reports"))
	progress := s.store.JobsProgress()
	p := Page{CSRF: csrf, HintPage: max(1, page), JobCursor: at, JobFilter: filter, JobsProgress: progress, JobsGeneration: generation,
		RefreshJobs: progress.Generation != generation}
	if progress.Discovery.Problem != "" && filter.State == "" && !filter.Lyrics {
		if p.Refusals, _, err = s.store.ScanRefusals(500); err != nil {
			log.Printf("list of refused files failed: %v", err) // The status then says the problem.
		}
	}
	s.render(w, p, http.StatusOK, "jobs-status")
}

func (s *Server) jobs(w http.ResponseWriter, r *http.Request, csrf string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid Songs query.", http.StatusBadRequest)
		return
	}
	at, err := jobsCursor(query)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	filter, err := jobFilter(query)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var aroundID int64
	if around, ok := query["around"]; ok {
		if len(around) != 1 || at != 0 || len(query["at"]) != 0 {
			http.Error(w, "Invalid Songs context.", http.StatusBadRequest)
			return
		}
		id, parseErr := strconv.ParseInt(around[0], 10, 64)
		if parseErr != nil || id < 1 {
			http.Error(w, "Invalid Songs context.", http.StatusBadRequest)
			return
		}
		aroundID = id
		at, err = s.store.JobsContextCursor(id)
		if err != nil {
			http.Error(w, "Cannot read Songs context.", http.StatusInternalServerError)
			return
		}
	}
	if aroundID != 0 {
		filter = flow.JobFilter{} // The page must show the track of the action.
	}
	p, e := s.jobPageFiltered(r.Context(), csrf, at, filter)
	if e != nil {
		p.JobFilter = filter
		s.jobPageError(w, r, p, "Cannot read jobs.")
		return
	}
	p.Notice = query.Get("notice")
	// The link goes to the track of the action, so its message stands there too.
	// In a filtered list, at is only the first track of the page.
	acted := aroundID
	if acted == 0 && filter == (flow.JobFilter{}) {
		acted = at
	} else if filter != (flow.JobFilter{}) {
		if id, err := strconv.ParseInt(query.Get("acted"), 10, 64); err == nil && id > 0 && len(query["acted"]) == 1 {
			acted = id
		}
	}
	if acted != 0 && p.Notice != "" {
		for i := range p.JobRows {
			if p.JobRows[i].ID == acted {
				p.JobRows[i].Notice, p.Notice = p.Notice, ""
				break
			}
		}
		if p.Notice != "" && filter != (flow.JobFilter{}) {
			if j, err := s.store.Get(acted); err == nil {
				p.Notice = fmt.Sprintf("%s (song %d). %s", track(j).Title, acted, p.Notice)
			}
		}
	}
	page, _ := strconv.Atoi(query.Get("reports"))
	if page > 1 && page <= (len(p.Lidarr.Hints)+49)/50 {
		p.HintPage = page
		start := (page - 1) * 50
		p.LidarrHints = p.Lidarr.Hints[start:min(start+50, len(p.Lidarr.Hints))]
		p.HintPrevious, p.HintNext = page-1, 0
		if start+50 < len(p.Lidarr.Hints) {
			p.HintNext = page + 1
		}
	}
	fragment := ""
	if partial(r) {
		fragment = "job-list"
	}
	s.render(w, p, 200, fragment)
}
func (s *Server) jobPageError(w http.ResponseWriter, r *http.Request, p Page, message string) {
	if partial(r) {
		p.Error = message
		p.HintPage = 1
		if page, err := strconv.Atoi(r.URL.Query().Get("reports")); err == nil && page > 1 {
			p.HintPage = page
		}
		s.render(w, p, http.StatusInternalServerError, "job-list-error")
		return
	}
	if len(p.ProviderHolds) != 0 {
		var names []string
		for _, hold := range p.ProviderHolds {
			names = append(names, hold.Name)
		}
		message += fmt.Sprintf(" Providers: %s. A provider may be paused, or its status could not be checked. Stop the service before inspecting the database. Preserve the database and its companion files together. No automatic recovery is available.", strings.Join(names, ", "))
	}
	http.Error(w, fmt.Sprintf("%s Private staging check: %d immediate scan-*, check-*, lookup-* or fingerprint-* names; %d job-* names; incomplete: %t. Entries may be active or left over; ownership is unknown. Publication entries may also be held or archived. Do not remove publication staging; it may contain journal or retained evidence. No matching names do not prove staging is clear; renamed or unidentified leftovers may exist. Stop the service before inspection. Nothing was removed.", message, p.ScanStaging.Matches, p.ScanStaging.Publication, p.ScanStaging.Incomplete), http.StatusInternalServerError)
}

// skippedLinks names the links that a finished scan skipped. A saved answer
// goes into an address, so it holds one short name.
func skippedLinks(list []flow.ScanRefusal, total int) string {
	if total == 0 {
		return ""
	}
	name := list[0].Path
	if len(name) > 200 {
		name = strings.ToValidUTF8(name[:200], "") + " [truncated]"
	}
	if total == 1 {
		return fmt.Sprintf(" It skipped 1 link: %s. Songs shows the reason.", name)
	}
	return fmt.Sprintf(" It skipped %d links: %s and %d more. Songs shows all with their reasons.", total, name, total-1)
}

func (s *Server) scan(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := s.store.Scan(r.Context())
	refused, isRefused := e.(flow.ScanRefused)
	skipped := ""
	if e == nil || isRefused {
		list, total, err := s.store.ScanLinks(1)
		if err != nil {
			e, isRefused = err, false
		}
		skipped = skippedLinks(list, total)
	}
	if isRefused {
		files := "1 file"
		if refused.Files != 1 {
			files = fmt.Sprintf("%d files", refused.Files)
		}
		http.Redirect(w, r, "/jobs?notice="+url.QueryEscape(fmt.Sprintf("The scan finished. It found %d new or changed files and refused %s.%s The list below shows refused files with their reasons. Nothing has been approved by this scan.", n, files, skipped)), 303)
		return
	}
	if e != nil {
		p, pageErr := s.overviewPage(csrf)
		message := fmt.Sprintf("Scan stopped after %d new or changed files: %v", n, e)
		if pageErr != nil {
			p.ScanStaging = s.store.ScanStaging()
			s.jobPageError(w, r, p, message+" Cannot read jobs.")
			return
		}
		p.Error = message
		status := http.StatusBadRequest
		var dbErr *sqlite.Error
		if errors.As(e, &dbErr) {
			status = http.StatusInternalServerError
		}
		s.render(w, p, status, "")
		return
	}
	http.Redirect(w, r, "/review?notice="+url.QueryEscape(fmt.Sprintf("Directory discovery found %d new or changed files.%s Lidarr path observations are shown in Songs. Nothing has been approved by this scan.", n, skipped)), 303)
}

// retryFailed runs Check and retry for each failed track, on all pages.
func (s *Server) retryFailed(w http.ResponseWriter, r *http.Request, csrf string) {
	// A closed or reloaded page does not stop the retry. The end of the service does.
	done, e := s.store.RetryFailed(context.WithoutCancel(r.Context()))
	if e != nil {
		p, pageErr := s.jobPage(csrf, 0)
		message := fmt.Sprintf("The retry of the failed songs stopped after %d queued songs: %v", done.Queued, e)
		if errors.Is(e, flow.ErrRetryRunning) {
			message = humanize(e.Error()) + "."
		}
		if pageErr != nil {
			s.jobPageError(w, r, p, message+" Cannot read jobs.")
			return
		}
		p.Error = message
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, "/jobs?notice="+url.QueryEscape(retriedNotice(done)), http.StatusSeeOther)
}

func retriedNotice(done flow.RetriedJobs) string {
	if done == (flow.RetriedJobs{}) {
		return "No failed song needs a retry."
	}
	notice := fmt.Sprintf("Failed songs checked. Queued again with the saved approval: %d.", done.Queued)
	if done.Review > 0 {
		notice += fmt.Sprintf(" Back in review, because the source or its approval changed: %d.", done.Review)
	}
	if done.Held > 0 {
		notice += fmt.Sprintf(" On hold, because a published copy or its record changed: %d.", done.Held)
	}
	if done.Refused > 0 {
		notice += fmt.Sprintf(" Not retried: %d.", done.Refused)
	}
	if done.Review+done.Held+done.Refused > 0 {
		notice += " Each of these songs shows its reason."
	}
	if done.Unusable > 0 {
		notice += fmt.Sprintf(" Saved records that the app cannot read: %d. The service log names them.", done.Unusable)
	}
	if done.Left > 0 {
		notice += fmt.Sprintf(" Not checked before the time limit: %d. Select Retry all failed songs again.", done.Left)
	}
	return notice
}
func id(r *http.Request) (int64, error) { return number(r, "id") }
func number(r *http.Request, key string) (int64, error) {
	v := r.FormValue(key)
	n, e := strconv.ParseInt(v, 10, 64)
	if e != nil || n < 1 {
		return 0, fmt.Errorf("invalid job number")
	}
	return n, nil
}

// fields lists the six core fields for review, with submitted values when a
// rejected request is shown again.
func fields(j flow.Job, submitted map[string]string) []Field {
	saved := reviewFieldValues(j, nil)
	defaultsJob := j
	defaultsJob.Draft = nil
	defaults := make(map[string]string, len(flow.Core))
	for _, k := range flow.Core {
		defaults[k] = j.Default(k)
	}
	base := reviewFieldValues(defaultsJob, defaults)
	out := reviewFieldValues(j, submitted)
	for i := range out {
		f := &out[i]
		f.SavedValue, f.SavedOrigin = saved[i].Proposed, saved[i].Origin
		f.DefaultValue, f.DefaultOrigin = base[i].Proposed, base[i].Origin
		// An explicitly cleared lookup title is saved as a manual correction.
		if f.Key == "TITLE" && f.DefaultValue == "" && j.CanLookup() {
			f.DefaultOrigin = originHand
			if f.SavedValue != j.Shown(f.Key) {
				f.SavedValue, f.SavedOrigin = j.Shown(f.Key), originHand
			}
		}
		if _, ok := submitted[f.Key]; ok {
			switch f.Proposed {
			case f.SavedValue:
				f.Origin = f.SavedOrigin
			case f.DefaultValue:
				f.Origin = f.DefaultOrigin
			default:
				f.Origin = originHand
			}
		}
		if f.missing() {
			f.Origin = originMissing
		}
	}
	return out
}

func reviewFieldValues(j flow.Job, submitted map[string]string) []Field {
	chosen := j.Selection()
	var out []Field
	for _, k := range flow.Core {
		shown, ok := submitted[k]
		if !ok {
			shown = j.Shown(k)
		}
		drafted, hasDraft := j.Draft[k]
		filenameTitle := false
		if k == "TITLE" && shown == "" && !ok && !hasDraft && !j.FieldPolicies[k].Locked && j.CanLookup() && j.Source != "" {
			name := strings.TrimSpace(trackTitle("", j.Source))
			if name != "" && len(name) <= 4096 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0 {
				shown, filenameTitle = name, true
			}
		}
		f := field(k, j.Proposed.Value(k), shown)
		f.Policy = j.FieldPolicies[k]
		if strings.TrimSpace(f.Current) == "" {
			f.Comparison = "File tag missing"
		}
		if chosen != nil {
			f.Catalogue = chosen.Value(k)
			if (k == "DISCNUMBER" && chosen.Disc <= 0) || (k == "TRACKNUMBER" && chosen.Track <= 0) {
				f.Catalogue = ""
			}
			switch {
			case strings.TrimSpace(f.Current) == "" && strings.TrimSpace(f.Catalogue) == "":
				f.Comparison = "File tag and iTunes value missing"
			case strings.TrimSpace(f.Current) == "":
				f.Comparison = "File tag missing"
			case strings.TrimSpace(f.Catalogue) == "":
				f.Comparison = "iTunes value missing"
			case f.Current != f.Catalogue:
				f.Comparison = "File and iTunes differ"
			}
		}
		f.SearchValue = shown
		if _, searchable := matchInputs[k]; searchable && !ok && !hasDraft && (shown == "" || filenameTitle) {
			hint := f.Catalogue
			if observed := j.RecordingObservation(); hint == "" && observed != nil {
				switch k {
				case "TITLE":
					hint = observed.Result.Title
				case "ARTIST":
					hint = observed.Result.Artist
				}
			}
			if hint != "" && len(hint) <= 1024 {
				f.SearchValue = hint
			}
		}
		var mapping *flow.ClassicalMapping
		if k == "ARTIST" || k == "ALBUMARTIST" {
			if !j.Fresh() {
				mapping = j.Classical
			} else if d := j.DraftClassical; d != nil && d.Source == j.Source && d.SourceHash == j.SourceHash {
				mapping = d
			}
		}
		if k == "ARTIST" && j.DraftArtistResolution != nil {
			f.MaxLength = 64*1024 + 63
		}
		if mapping != nil {
			f.MaxLength = 64*512 + 63 // Names and one textarea line break per separator.
		}
		if j.Fresh() {
			switch {
			case filenameTitle:
				f.Origin = "From the file name"
			case hasDraft && shown == drafted:
				f.Origin = originHand
			case mapping != nil && shown == strings.Join(mapping.Tags[k], "\n"):
				f.Origin = "Classical mapping — unapproved"
			case j.DraftRelease != nil && slices.Contains(j.DraftRelease.Keys, k) && shown == j.Default(k):
				f.Origin = "Release member — unapproved"
			case k == "ALBUM" && j.Approved == nil && j.FirstChineseAlbumTitle != nil && shown == j.Default(k):
				f.Origin = "Chinese conversion — unapproved"
			case k == "ALBUMARTIST" && j.Approved == nil && j.FirstChineseAlbumArtist != nil && j.FirstChineseAlbumArtist.Preview.Index >= 0 && j.FirstChineseAlbumArtist.Preview.Index < len(j.FirstChineseAlbumArtist.Preview.Originals) && shown == j.Default(k):
				f.Origin = "Chinese conversion — unapproved"
			case k == "ALBUM" && j.Approved == nil && j.ITunesAlbumReview() != nil && shown == j.Default(k):
				f.Origin = j.ITunesAlbumReview().Provider + " — unapproved"
			case k == "ALBUMARTIST" && j.Approved == nil && j.ITunesAlbumArtistReview() != nil && shown == j.Default(k):
				f.Origin = j.ITunesAlbumArtistReview().Provider + " — unapproved"
			case k == "ALBUM" && j.Approved == nil && j.RecordingAlbumTitleChoice() != nil && shown == j.Default(k):
				f.Origin = "MusicBrainz — unapproved"
			case k == "ALBUMARTIST" && j.Approved == nil && j.RecordingAlbumArtistChoice() != nil && shown == j.Default(k):
				f.Origin = "MusicBrainz — unapproved"
			case k == "TITLE" && j.FirstChineseTitle != nil && shown == j.Default(k):
				f.Origin = "Chinese conversion — unapproved"
			case k == "ARTIST" && j.FirstChineseArtist != nil && j.FirstChineseArtist.Preview.Index >= 0 && j.FirstChineseArtist.Preview.Index < len(j.FirstChineseArtist.Preview.Originals) && shown == j.Default(k):
				f.Origin = "Chinese conversion — unapproved"
			case k == "TITLE" && j.DraftResolution != nil && shown == j.Default(k):
				f.Origin = j.DraftResolution.Provider
			case k == "TITLE" && j.DraftTitle != nil && shown == j.Default(k) && shown == j.DraftTitle.Evidence.TrackTitle:
				f.Origin = "MusicBrainz"
			case k == "ARTIST" && j.DraftArtistResolution != nil && j.Approved == nil && shown == j.Default(k):
				f.Origin = j.DraftArtistResolution.Provider
			case k == "ARTIST" && j.DraftArtistResolution != nil && j.Approved == nil:
				f.Origin = originHand
			case k == "ARTIST" && j.DraftITunesArtist != nil && shown == j.DraftITunesArtist.Selection.Artist:
				f.Origin = "iTunes"
			case k == "ARTIST" && j.DraftITunesArtist != nil:
				f.Origin = originHand
			case shown == "":
			case shown == j.Proposed.Value(k):
				f.Origin = originFile
			default:
				f.Origin = originHand
			}
		}
		if !j.Fresh() {
			switch j.FieldSources[k] {
			case "manual":
				f.Origin = originHand
			case "":
				f.Origin = "Saved approval, origin unknown"
			default:
				f.Origin = "Saved approval: " + j.FieldSources[k]
			}
		}
		if (!j.Fresh() && hasDraft && shown == drafted) || (ok && shown != j.Shown(k)) {
			f.Origin = originHand
		}
		if f.Origin == "" || f.missing() {
			f.Origin = originMissing
		}
		out = append(out, f)
	}
	return out
}

// sourceSummary describes the final displayed fields and the retained selection.
func (p *Page) sourceSummary() {
	p.SourceOrigins = ""
	if p.Job.Selection() == nil {
		p.SourceSummary = "No iTunes candidate"
	} else {
		agree, comparable := 0, 0
		for _, f := range p.Fields {
			if strings.TrimSpace(f.Current) != "" && strings.TrimSpace(f.Catalogue) != "" {
				comparable++
				if f.Current == f.Catalogue {
					agree++
				}
			}
		}
		p.SourceSummary = fmt.Sprintf("iTunes: %d of %d comparable values agree (saved selection)", agree, comparable)
	}
	origins := map[string]bool{}
	for _, f := range p.Fields {
		origins[f.Origin] = true
	}
	if len(origins) > 1 {
		p.SourceOrigins = "Mixed proposal origins"
	} else {
		for origin := range origins {
			if origin != originFile {
				p.SourceOrigins = origin
			}
		}
	}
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
func (s *Server) reviewPage(p Page, submitted map[string]string) Page {
	j := p.Job
	if j.State == "review" {
		var err error
		if p.BlockingRecords, err = s.store.DamagedRecords(); err != nil {
			log.Printf("read damaged records: %v", err) // The approval itself refuses.
		}
		if p.FolderValues, err = s.store.FolderValues(j); err != nil {
			log.Printf("read the approved songs in the folder: %v", err) // So does this rule.
		}
	}
	if j.State == "review" && j.Approved == nil && j.Pending == nil {
		var err error
		p.AutoMatch, err = s.store.AutoMatchStatus(j.ID)
		if err == nil {
			p.AutoChoices, err = s.store.AutoMatchChoices(context.Background(), j, p.AutoMatch)
		}
		if err == nil && p.AutoMatch.Status != "" {
			var enabled bool
			enabled, _, err = s.store.AutoMatchPolicy()
			p.AutoMatchOff = !enabled
		}
		p.AutoMatchUnavailable = err != nil
	}
	if selected := j.RecordingObservation(); selected != nil {
		p.RecordingRelease = selected.Inspection.Release
	}
	if j.State == "review" && j.Approved == nil && j.Pending == nil && (j.Release != nil || j.DraftRelease != nil) {
		var err error
		p.ReleaseValues, err = s.store.ReviewReleaseValuesForJob(j)
		if err != nil {
			p.ReleaseValues.Problem = "Accepted release comparison incomplete. Cannot read all saved jobs safely; reload before selecting."
		}
	}
	if song := p.AutoMatch.Song; song != nil {
		p.MatchWarning, p.MatchRefused = j.MatchWarning(song), j.MatchRefused(song)
		if !p.AutoMatch.Changed && !j.FieldPolicies["ARTIST"].Locked {
			p.MissingSingers = j.MissingSingers(song)
		}
	}
	if j.CanLookup() {
		p.OtherRefusals = j.RefusedRecordings()
		if p.MatchRefused {
			id := p.AutoMatch.Song.ID
			p.OtherRefusals = slices.DeleteFunc(p.OtherRefusals, func(v string) bool { return v == id })
			p.FileIdentifiers, p.NamesRefused = j.FileIdentifiers(id)
		}
	}
	if j.State == "review" {
		p.FutureDate = j.FutureDate(time.Now())
		values := j.ITunesFields()
		for _, k := range flow.Core {
			if _, ok := values[k]; ok {
				p.ITunesFieldLabels = append(p.ITunesFieldLabels, fieldText[k][0])
			}
		}
	}
	return s.reviewFields(p, submitted)
}

// reviewFields uses the supplied job and release view without reloading them.
func (s *Server) reviewFields(p Page, submitted map[string]string) Page {
	j := p.Job
	status, e := s.store.ReviewLidarrStatus(j.Source)
	if e != nil {
		p.LidarrError = "Cannot read Lidarr reports for this track safely."
	} else if status.ReceiptProblem != "" {
		p.LidarrError = status.ReceiptProblem
	}
	p.LidarrHints = status.Hints
	p.Settings = s.store.Settings()
	profile := p.Settings.Profile
	if j.Approved != nil {
		profile = j.Profile
	}
	p.ApprovalProfile = strconv.Itoa(profile)
	if d := j.DraftClassification; d != nil && d.AcceptConsent.IsZero() && j.CanLookup() {
		// The consent button follows the same authority rules as the server.
		p.ClassificationAcceptProblem = s.store.ClassificationAcceptProblem(j)
	}
	p.Fields = fields(j, submitted)
	p.sourceSummary()
	p.CanEditFieldPolicies = canEditFieldPolicies(j)
	if p.CanEditFieldPolicies {
		p.ExtraPolicyFields = extraPolicyFields(j)
	}
	for _, f := range p.Fields {
		if f.Proposed == "" {
			p.Missing = append(p.Missing, f.Label)
		}
	}
	p.Store, p.By = flow.SuggestStore(j.Shown("TITLE")+j.Shown("ARTIST")), "artist"
	if j.Query != nil {
		p.Store, p.By = j.Query.Store, j.Query.By
	}
	if j.SourceChanged() && !j.Fresh() {
		p.Identity = identity(*j.Approved, j.Proposed)
		for _, k := range j.Corrections() {
			p.Corrections = append(p.Corrections, field(k, j.Approved.Value(k), j.Proposed.Value(k)))
		}
	}
	if submitted == nil {
		p.Note = currentReviewNote(j)
		savedInitialInputs(j, &p)
	}
	return p
}

func currentReviewNote(j flow.Job) string {
	if j.DraftNote != "" && !j.LegacyBatchDraftNote() {
		return j.DraftNote
	}
	if !j.Fresh() && !j.WrongMatch && j.ApprovedSourceHash != "" && j.ApprovedSourceHash == j.SourceHash {
		return j.ApprovalNote
	}
	return ""
}

// Restore evidence only for the exact source and decision shown on this form.
func prefillReviewEvidence(p *Page) {
	j := p.Job
	if d := j.DraftTitle; d != nil && j.MusicBrainz != nil && d.Evidence.SourceHash == j.SourceHash && d.Evidence == *j.MusicBrainz {
		p.TitleNote = d.Note
	}
	if c := j.Selection(); c != nil {
		if d := j.DraftITunesTitle; d != nil && reflect.DeepEqual(d.Selection, *c) {
			p.ITunesTitleNote = d.Note
		}
		if d := j.DraftITunesArtist; d != nil && reflect.DeepEqual(d.Selection, *c) {
			p.ITunesArtistNote = d.Note
		}
	}
	if d := j.DraftClassification; d != nil && d.Source == j.Source && d.SourceHash == j.SourceHash && j.DraftTitle != nil && d.Identity == *j.DraftTitle {
		p.ClassificationResult, p.ClassificationReference, p.ClassificationNote = d.Result, d.Reference, d.Note
	}
	if d := j.DraftRelationships; d != nil && d.Source == j.Source && d.SourceHash == j.SourceHash && j.DraftTitle != nil && d.Identity == *j.DraftTitle && j.RecordingIdentityDraft() == nil && j.RecordingRelationshipObservation() == nil {
		p.RelationshipNote = d.Note
	}
}

// identity compares the saved approval with a changed source: the core
// fields, the MusicBrainz identifiers, artwork and lyrics.
func identity(saved, next flow.Metadata) []Field {
	var out []Field
	for _, k := range flow.Core {
		out = append(out, field(k, saved.Value(k), next.Value(k)))
	}
	for _, f := range [][2]string{{"MUSICBRAINZ_ALBUMID", "MusicBrainz release"}, {"MUSICBRAINZ_RELEASETRACKID", "MusicBrainz release track"}, {"MUSICBRAINZ_TRACKID", "MusicBrainz recording"}} {
		out = append(out, Field{Key: f[0], Label: f[1], Current: saved.Value(f[0]), Proposed: next.Value(f[0]), Changed: saved.Value(f[0]) != next.Value(f[0])})
	}
	art := func(m flow.Metadata) string {
		if m.ArtworkBytes == 0 {
			return ""
		}
		return fmt.Sprintf("Embedded, %d KiB", (m.ArtworkBytes+1023)/1024)
	}
	out = append(out, Field{Key: "artwork", Label: "Artwork", Current: art(saved), Proposed: art(next), Changed: saved.ArtworkSHA256 != next.ArtworkSHA256})
	a, x := saved.LyricSidecar()
	b, y := next.LyricSidecar()
	out = append(out, Field{Key: "lyrics", Label: "Lyrics", Current: lyricKind(saved), Proposed: lyricKind(next), Changed: a != b || x != y})
	return out
}

func lyricKind(m flow.Metadata) string {
	switch text, ext := m.LyricSidecar(); {
	case text == "":
		return ""
	case ext == ".lrc":
		return "Timed"
	default:
		return "Plain"
	}
}

// lyricText is the lyric sidecar type and text and the embedded lyrics of
// metadata; Ext is empty when it has no lyrics.
type lyricText struct{ Ext, Sidecar, Embedded string }

func lyricsOf(m *flow.Metadata) lyricText {
	if m == nil {
		return lyricText{}
	}
	text, ext := m.LyricSidecar()
	if text == "" {
		return lyricText{}
	}
	return lyricText{ext, text, m.Value("LYRICS")}
}

// lyricsNote describes the lyrics that approval of this review would save.
func lyricsNote(j flow.Job, order []string) string {
	if c := j.PriorityLyricChoice(order); c != nil {
		kind := "plain"
		if c.Ext == ".lrc" {
			kind = "timed"
		}
		if c.Path == "QQ Music" && c.Hash == "" {
			return fmt.Sprintf("Reviewed QQ Music %s lyrics. Approval saves this text.", kind)
		}
		return fmt.Sprintf("Chosen lyric file %s, version %s. Approval saves its text as the %s lyrics; the file is not read again.", c.Path, c.Hash[:12], kind)
	}
	m, from := j.Proposed, "imported with the source"
	if !j.Fresh() {
		m, from = *j.Approved, "of the saved approval"
	}
	if kind := lyricKind(m); kind != "" {
		return kind + " lyrics " + from + "."
	}
	return "No lyrics " + from + "."
}
func (s *Server) review(w http.ResponseWriter, r *http.Request, csrf string) {
	p := Page{Title: "Review", CSRF: csrf, Notice: r.URL.Query().Get("notice")}
	if r.URL.Query().Get("id") == "" {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			http.Error(w, "Invalid Review query.", http.StatusBadRequest)
			return
		}
		p.JobCursor, err = jobsCursor(query)
		if err != nil {
			http.Error(w, "Invalid Review page cursor.", http.StatusBadRequest)
			return
		}
		p.OnlyWarnings = query.Get("warnings") == "1"
		p.JobNext, p.ReviewTotal, p.ReviewMatching, p.ReviewWarned, err = s.store.VisitReviewWarnings(p.JobCursor, p.OnlyWarnings, func(item flow.ReviewListItem) {
			if item.Damaged {
				p.DamagedRows = append(p.DamagedRows, jobRow{ID: item.ID, Source: item.Source})
				return
			}
			row := jobRow{
				ID: item.ID, State: "review", Reason: item.Reason, Source: item.Source, SavedInitial: item.SavedInitial, MatchState: item.MatchState, ShowMessage: item.Message != nil,
				Track: Track{Title: trackTitle(item.Title, item.Source), Artists: item.Artists, Album: item.Album}, MatchDiffers: item.MatchDiffers,
				SearchCandidates: item.SearchCandidates, Choice: item.Choice, Missing: item.Missing,
			}
			if item.Message != nil {
				row.Message = *item.Message
			}
			p.JobRows = append(p.JobRows, row)
		})
		if err != nil {
			http.Error(w, "Cannot read review jobs.", http.StatusInternalServerError)
			return
		}
		if !p.OnlyWarnings { // Then the total holds only the songs with a warning.
			p.Counts.Review, p.HasCounts = p.ReviewTotal, true
		}
	} else {
		n, e := id(r)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		p.Job, e = s.store.ReviewJob(n)
		if e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if p.Job, e = s.store.ListedSong(n); e == nil && (p.Job.Damaged || p.Job.CapacityHold) {
				s.render(w, p, http.StatusInternalServerError, "")
				return
			}
			http.Error(w, "The app cannot read this song or the history of its album conversions. It changed nothing. The service log can name the cause.", http.StatusInternalServerError)
			return
		}
		var previewDraft map[string]string
		if p.Job.SearchVariantPreview != nil {
			previewDraft = p.Job.SearchVariantPreview.Draft
		}
		p.SingersAdded = r.URL.Query().Get("added") == "singers"
		p = s.reviewPage(p, previewDraft)
		p.FailedCandidate = p.Job.FailedITunesChoice()
		if p.Job.CanLookup() && previewDraft == nil {
			prefillReviewEvidence(&p)
		}
		if previewDraft != nil {
			p.Note = previewDraft[flow.NoteField]
			p.Store, p.By = p.Job.SearchVariantPreview.Store, p.Job.SearchVariantPreview.By
		}
	}
	s.render(w, p, 200, "")
}
func (s *Server) approve(w http.ResponseWriter, r *http.Request, csrf string) {
	for _, key := range []string{"id", "initial_source", "initial_note"} {
		if len(r.PostForm[key]) > 1 {
			s.initialError(w, r, fmt.Sprintf("review field %s is repeated", key), http.StatusBadRequest)
			return
		}
	}
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	j, e := s.store.ApprovalJob(n)
	if e != nil {
		if errors.Is(e, flow.ErrEditionRecipientCapacity) {
			s.recordingObservationRefusal(w, r, e.Error(), http.StatusBadRequest)
			return
		}
		jobReadError(w, r, e)
		return
	}
	if len(r.PostForm["revision"]) > 1 {
		p := s.reviewPage(Page{Title: "Review", CSRF: csrf, Job: j, Error: "review field revision is repeated", RelationshipInputs: initialSubmitted(r)}, nil)
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	// Promotion consumes only an exact protected ordinary approval request.
	// Keep legacy no-draft manual approval behavior unchanged.
	_, relationshipAction := r.PostForm["recording_relationship_observe"]
	_, creditAction := r.PostForm["recording_track_credit_observe"]
	acceptClassification := j.DraftClassification != nil && !j.DraftClassification.AcceptConsent.IsZero()
	if acceptClassification && r.PostForm.Get("classification_source") != j.SourceHash {
		s.recordingObservationRefusal(w, r, "Classification source changed. Reload Review before approval.", http.StatusBadRequest)
		return
	}
	if acceptClassification || len(j.DraftEditionReuse) > 0 || j.RecordingIdentityDraft() != nil || j.RecordingRelationshipChoice() != nil || relationshipAction || creditAction || recordingRelationshipRequestPresent(r) || artistRequestPresent(r) || j.DraftArtistResolution != nil {
		if err := recordingObservationFields(r, ""); err != nil {
			s.recordingObservationRefusal(w, r, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if len(r.PostForm[flow.NoteField]) > 1 {
		http.Error(w, "review field note is repeated", http.StatusBadRequest)
		return
	}
	values := submitted(r)
	note, present := values[flow.NoteField]
	if !present {
		note = currentReviewNote(j)
	}
	p := s.reviewPage(Page{Title: "Review", CSRF: csrf, Job: j, Note: note, RelationshipNote: r.PostForm.Get("relationship_note"), ImportComplete: len(r.PostForm["complete"]) == 1 && r.PostForm.Get("complete") == "yes", KeepEvidence: r.FormValue("keep_musicbrainz") == "yes", KeepFingerprint: r.FormValue("keep_acoustid") == "yes"}, values)
	p.ApprovalProfile = r.PostForm.Get("profile")
	if r.PostForm.Get("revision") == strconv.Itoa(j.Revision) {
		p.MatchTerms = matchTerms(r)
		p.TitleNote, p.ITunesTitleNote, p.ITunesArtistNote = r.PostForm.Get("title_note"), r.PostForm.Get("itunes_title_note"), r.PostForm.Get("itunes_artist_note")
	}
	p.ClassificationResult, p.ClassificationReference, p.ClassificationNote = r.PostForm.Get("classification_result"), r.PostForm.Get("classification_reference"), r.PostForm.Get("classification_note")
	profile, profileErr := strconv.Atoi(p.ApprovalProfile)
	m := flow.Metadata{Tags: map[string][]string{}}
	for _, k := range flow.Core {
		m.Tags[k] = strings.Split(values[k], "\n")
	}
	var idErr error
	m.Verified, m.Designated, idErr = decisions(r, j, &p)
	rev, revErr := strconv.Atoi(r.FormValue("revision"))
	s.recordingIdentityInputs(r, j, &p, rev)
	recordingTitleInputs(r, &p)
	release := r.PostForm["recording_release"]
	pendingRelease := len(release) > 1 || (len(release) == 1 && release[0] != "" && release[0] != p.RecordingRelease)
	if releases, ok := r.PostForm["recording_release"]; ok {
		if len(releases) == 1 && len(r.PostForm["id"]) == 1 && len(r.PostForm["revision"]) == 1 &&
			revErr == nil && rev == j.Revision && j.RecordingObservation() != nil {
			p.RecordingRelease = releases[0]
		} else {
			if p.RelationshipInputs == nil {
				p.RelationshipInputs = map[string][]string{}
			}
			p.RelationshipInputs["recording_release"] = releases
		}
	}
	reviewNext, group := r.URL.Path == "/approve/next", ""
	if revErr != nil {
		e = fmt.Errorf("invalid review version")
	} else if profileErr != nil || len(r.PostForm["profile"]) != 1 {
		e = fmt.Errorf("select a supported output profile")
	} else if j.Fresh() && j.DraftResolution != nil && (len(r.PostForm[flow.TitleOrderField]) != 1 || r.PostForm.Get(flow.TitleOrderField) != strings.Join(j.DraftResolution.Order, "|")) {
		e = errors.New("source order changed or is missing; reload and explicitly resolve titles before approval")
	} else if j.Approved == nil && j.DraftArtistResolution != nil && (len(r.PostForm[flow.ArtistOrderField]) != 1 || r.PostForm.Get(flow.ArtistOrderField) != strings.Join(j.DraftArtistResolution.Order, "|")) {
		e = errors.New("artist source order changed or is missing; explicitly resolve artists before approval")
	} else if idErr != nil {
		e = idErr
	} else {
		if reviewNext { // The approval takes the song out of its group.
			if group, e = s.store.ReviewReason(n); e != nil {
				log.Printf("cannot read the group of song %d: %v", n, e)
			}
		}
		e = s.store.Approve(n, rev, m, p.Note, !j.Fresh(), p.KeepEvidence, p.KeepFingerprint, p.ImportComplete, profile)
	}
	if e != nil {
		p.Error = approvalRefusal(e)
		if notes := r.PostForm["initial_note"]; len(notes) == 1 {
			if len(r.PostForm["id"]) == 1 && len(r.PostForm["revision"]) == 1 && revErr == nil && rev == j.Revision && len(r.PostForm["initial_source"]) == 1 && r.PostForm.Get("initial_source") == j.SourceHash {
				p.InitialNote = notes[0]
			} else {
				p.InitialInputs = map[string][]string{"initial_note": notes}
			}
		}
		s.render(w, p, 400, "")
		return
	}
	if pendingRelease || recordingIdentityPending(r, j) {
		inputs := map[string][]string{}
		for _, key := range recordingPendingTextFields() {
			if values, ok := r.PostForm[key]; ok {
				inputs[key] = values
			}
		}
		if pendingRelease {
			inputs["recording_release"] = release
		}
		// Approval already committed. Retain text without reloading a review,
		// restoring consent or suggesting that processing approval failed.
		receipt := Page{Job: j, RelationshipInputs: inputs}
		if reviewNext {
			receipt.ReviewNext = fmt.Sprintf("/review/next?id=%d&group=%s", n, group)
		} else {
			receipt.ReviewNext = jobContextURL(n, "")
		}
		s.render(w, receipt, 200, "recording-identity-approved")
		return
	}
	notice := fmt.Sprintf("Approved and queued song %d.", n)
	if reviewNext {
		next, now, err := s.store.NextInGroup(r.Context(), n, group, false)
		s.redirectToReview(w, r, n, next, err, strings.TrimSpace(notice+" "+nextGroup(group, now)))
		return
	}
	http.Redirect(w, r, jobContextURL(n, notice), http.StatusSeeOther)
}

// Resolve a receipt's continuation when followed, since the queue can change.
func (s *Server) nextReview(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	group, skip := r.URL.Query().Get("group"), r.URL.Query().Get("skip") == "1"
	if skip {
		group, err = s.store.ReviewReason(n)
	}
	var next int64
	var now string
	if err == nil {
		next, now, err = s.store.NextInGroup(r.Context(), n, group, skip)
	}
	s.redirectToReview(w, r, n, next, err, nextGroup(group, now))
}

// nextGroup says that the next song waits for another reason than the one before.
func nextGroup(before, now string) string {
	title := reviewGroupNames[now][1]
	if before == now || title == "" || reviewGroupNames[before][1] == "" {
		return ""
	}
	return "Next group: " + title + "."
}

func (s *Server) redirectToReview(w http.ResponseWriter, r *http.Request, n, next int64, err error, notice string) {
	if err != nil || next == 0 {
		message := "No other song can be opened for review now."
		if err != nil {
			message = "Could not read the next review."
		}
		http.Redirect(w, r, jobContextURL(n, strings.TrimSpace(notice+" "+message)), http.StatusSeeOther)
		return
	}
	path := fmt.Sprintf("/review?id=%d", next)
	if notice != "" {
		path += "&notice=" + url.QueryEscape(notice)
	}
	http.Redirect(w, r, path, http.StatusSeeOther)
}

// decisions reads one explicit choice, verify or omit, for each identifier
// tag, and the identifier evidence, which every newly verified tag records.
// The choices are kept on p for a rejected request.
func decisions(r *http.Request, j flow.Job, p *Page) (map[string]flow.Verification, map[string]string, error) {
	p.EvidenceNote = strings.ReplaceAll(r.PostForm.Get("identifier_note"), "\r\n", "\n")
	p.Decisions = map[string]string{}
	p.Designations = map[string]string{}
	chosen := map[string]flow.Verification{}
	designated := map[string]string{}
	allowed := map[string]bool{}
	var missing []string
	for _, t := range j.IdentifierTags() {
		if t.Designated != "" {
			continue
		}
		allowed["identifier:"+t.Key] = true
		switch v := r.PostForm.Get("identifier:" + t.Key); v {
		case "verify":
			chosen[t.Key] = flow.Verification{Evidence: p.EvidenceNote}
			p.Decisions[t.Key] = v
		case "omit":
			p.Decisions[t.Key] = v
		default:
			missing = append(missing, t.Key)
		}
	}
	for _, t := range j.OptionalTags() {
		if t.Blocked != "" {
			continue
		}
		allowed["designation:"+t.Key] = true
		v := r.PostForm.Get("designation:" + t.Key)
		p.Designations[t.Key] = v
		switch v {
		case "": // No new decision: retain an applicable saved verification.
			if t.Verified != nil && t.Designated == "identifier" {
				chosen[t.Key] = flow.Verification{}
			}
		case "keep":
			if t.Designated != "" {
				return nil, nil, fmt.Errorf("%s already has an explicit decision; choose verification or whole-tag omission", t.Key)
			}
		case "identifier", "uncertain":
			designated[t.Key] = v
		case "verify":
			designated[t.Key] = "identifier"
			chosen[t.Key] = flow.Verification{Evidence: p.EvidenceNote}
		default:
			return nil, nil, fmt.Errorf("invalid optional-tag decision for %s", t.Key)
		}
	}
	for k, values := range r.PostForm {
		if strings.HasPrefix(k, "identifier:") || strings.HasPrefix(k, "designation:") {
			if !allowed[k] || len(values) != 1 {
				return nil, nil, fmt.Errorf("tag decision %s is not offered by this outgoing snapshot or was submitted more than once; required fields, lyrics, fingerprints and rights fields cannot use this whole-tag action", k)
			}
		}
	}
	if missing != nil {
		return nil, nil, fmt.Errorf("choose to verify or omit each identifier: %s", strings.Join(missing, ", "))
	}
	return chosen, designated, nil
}

// identifiersView shows the identifier decisions of an approved track, or
// why they cannot change.
func (s *Server) identifiersView(csrf string, n int64) (Page, error) {
	j, e := s.store.Get(n)
	p := Page{Title: "Identifiers", CSRF: csrf, Job: j}
	if e == nil {
		if err := j.CanVerify(); err != nil {
			p.Blocked = humanize(err.Error())
		}
	}
	return p, e
}
func (s *Server) identifiersPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	p, e := s.identifiersView(csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

// verifyIdentifiers saves the identifier decisions of an approved track. A
// rejected request shows the track as it is now with the submitted choices.
func (s *Server) verifyIdentifiers(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	p, e := s.identifiersView(csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	chosen, designated, e := decisions(r, p.Job, &p)
	if rev, err := strconv.Atoi(r.FormValue("revision")); err != nil {
		e = errors.New("invalid track version")
	} else if e == nil {
		e = s.store.VerifyIdentifiers(n, rev, chosen, designated)
	}
	if e != nil {
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	j, e := s.store.Get(n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	http.Redirect(w, r, jobURLWithNotice(n, j.Message), 303)
}

// identity records the identity decision for a changed source. A different
// identity needs explicit consent and written evidence; neither choice
// approves anything. A rejected request shows the track as it is now.
func (s *Server) identity(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	different := r.FormValue("decision") == "different"
	if rev, err := strconv.Atoi(r.FormValue("revision")); err != nil {
		e = errors.New("invalid review version")
	} else {
		e = s.store.DecideIdentity(n, rev, different, r.PostForm["carry"], r.FormValue("note"))
	}
	if e != nil {
		j, err := s.store.ReviewJob(n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p := s.reviewPage(Page{Title: "Review", CSRF: csrf, Job: j, Error: e.Error(), Carry: r.PostForm["carry"], IdentityNote: r.FormValue("note")}, nil)
		s.render(w, p, 400, "")
		return
	}
	anchor := "identity"
	if different {
		anchor = "metadata"
	}
	http.Redirect(w, r, fmt.Sprintf("/review?id=%d#%s", n, anchor), 303)
}

// lookup searches iTunes with the fields as submitted, which are saved first
// as manual corrections. Retry bypasses cached results.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request, csrf string) {
	if _, ok := r.URL.Query()["id"]; ok {
		http.Error(w, "submit the job identifier in the form only", http.StatusBadRequest)
		return
	}
	for _, key := range append([]string{"csrf", "id", "revision", "store", "by", "lookup"}, flow.Core...) {
		if len(r.PostForm[key]) != 1 {
			http.Error(w, "lookup fields are missing or repeated; reload the review", http.StatusBadRequest)
			return
		}
	}
	if len(r.PostForm[flow.NoteField]) > 1 {
		http.Error(w, "review field note is repeated", http.StatusBadRequest)
		return
	}
	s.reviewStep(w, r, csrf, "/review?id=%d#lookup", func(n int64, rev int, draft map[string]string) error {
		if hasMatchInputs(r) {
			if err := recordingObservationFields(r, "lookup"); err != nil {
				return err
			}
		}
		if r.PostForm.Get("lookup") != "find" && r.PostForm.Get("lookup") != "retry" {
			return errors.New("choose one storefront, search field and lookup action")
		}
		q := flow.Query{Store: r.PostForm.Get("store"), By: r.PostForm.Get("by"), Fresh: r.PostForm.Get("lookup") == "retry"}
		return s.store.Lookup(r.Context(), n, rev, draft, q, matchTerms(r))
	})
}

// choose proposes a listed candidate after confirming it with its release.
func (s *Server) choose(w http.ResponseWriter, r *http.Request, csrf string) {
	if _, ok := r.URL.Query()["id"]; ok {
		http.Error(w, "submit the job identifier in the form only", http.StatusBadRequest)
		return
	}
	for _, key := range append([]string{"csrf", "id", "revision", "candidate"}, flow.Core...) {
		if len(r.PostForm[key]) != 1 {
			http.Error(w, "candidate fields are missing or repeated; reload the review", http.StatusBadRequest)
			return
		}
	}
	if len(r.PostForm[flow.NoteField]) > 1 {
		http.Error(w, "review field note is repeated", http.StatusBadRequest)
		return
	}
	s.reviewStep(w, r, csrf, "/review?id=%d#auto-match-outcome", func(n int64, rev int, draft map[string]string) error {
		track, e := strconv.ParseInt(r.PostForm.Get("candidate"), 10, 64)
		if e != nil || track < 1 {
			return errors.New("choose one of the listed candidates")
		}
		return s.store.Select(r.Context(), n, rev, draft, track)
	})
}

// useITunesFields copies the chosen candidate into the fields as manual edits.
// recordingCandidate reports a choice that answers as the MusicBrainz list does:
// with the page itself, so that the other unsaved fields stay.
func recordingCandidate(r *http.Request) bool {
	return r.URL.Path == "/review/candidate" && strings.HasPrefix(r.PostForm.Get("auto_candidate"), "MusicBrainz:")
}

// useAutoCandidate takes one candidate of the automatic search.
func (s *Server) useAutoCandidate(w http.ResponseWriter, r *http.Request, csrf string) {
	key := r.PostForm.Get("auto_candidate")
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#auto-match-outcome", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, "auto_candidate"); err != nil {
			return rev, err
		}
		return s.store.UseAutoMatchCandidate(r.Context(), id, rev, key, draft)
	})
}

// decideMatch answers a match in Review: take its missing singers, refuse it, or
// take the refusal back.
func (s *Server) decideMatch(w http.ResponseWriter, r *http.Request, csrf string) {
	action, recording, _ := strings.Cut(r.PostForm.Get("match_decision"), ":")
	next := "/review?id=%d#auto-match-outcome"
	if action == "singers" {
		next = "/review?id=%d&added=singers#singers-added"
	}
	s.reviewStep(w, r, csrf, next, func(id int64, rev int, draft map[string]string) error {
		if err := recordingObservationFields(r, "match_decision"); err != nil {
			return err
		}
		switch action {
		case "singers":
			return s.store.UseMatchSingers(id, rev, draft, recording)
		case "again":
			return s.store.SearchMatchAgain(id, rev, draft)
		case "refuse", "accept":
			return s.store.RefuseMatch(id, rev, draft, recording, action == "refuse")
		}
		return errors.New("choose one action for the match")
	})
}

func (s *Server) useITunesFields(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/review?id=%d#metadata", s.store.UseITunesFields)
}

// musicBrainz checks the imported identifiers; Check again bypasses the cache.
func (s *Server) musicBrainz(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/review?id=%d#musicbrainz", func(n int64, rev int, draft map[string]string) error {
		return s.store.CheckMusicBrainz(r.Context(), n, rev, draft, r.PostForm.Get("musicbrainz") == "retry")
	})
}

// reviewTitle makes an explicit title decision without a provider request.
func (s *Server) reviewTitle(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/review?id=%d#metadata", func(n int64, rev int, draft map[string]string) error {
		if len(r.PostForm[flow.TitleOrderField]) != 1 {
			return errors.New("source order is missing or repeated; reload the review")
		}
		draft[flow.TitleOrderField] = r.PostForm.Get(flow.TitleOrderField)
		return s.store.ReviewTitle(n, rev, draft, r.PostForm.Get("title_note"), true)
	})
}

func (s *Server) reviewITunesTitle(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/review?id=%d#title-priority", func(n int64, rev int, draft map[string]string) error {
		if len(r.PostForm[flow.TitleOrderField]) != 1 {
			return errors.New("source order is missing or repeated; reload the review")
		}
		return s.store.ReviewITunesTitle(n, rev, draft, r.PostForm.Get(flow.TitleOrderField), r.PostForm.Get("itunes_title_note"), true)
	})
}

func (s *Server) reviewITunesArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/review?id=%d#itunes-artist-review", func(n int64, rev int, draft map[string]string) error {
		if len(r.PostForm["itunes_artist_note"]) != 1 {
			return errors.New("iTunes artist evidence is missing or repeated")
		}
		j, err := s.store.Get(n)
		if err != nil {
			return err
		}
		if j.Approved == nil && len(r.PostForm[flow.ArtistOrderField]) != 1 {
			return errors.New("artist source order is missing or repeated; reload the review")
		}
		draft[flow.ArtistOrderField] = r.PostForm.Get(flow.ArtistOrderField)
		return s.store.ReviewITunesArtist(n, rev, draft, r.PostForm.Get("itunes_artist_note"), true)
	})
}

func (s *Server) resolveTitles(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/review?id=%d#title-priority", func(n int64, rev int, draft map[string]string) error {
		if len(r.PostForm[flow.TitleOrderField]) != 1 {
			return errors.New("source order is missing or repeated; reload the review")
		}
		return s.store.ResolveTitles(n, rev, draft, r.PostForm.Get(flow.TitleOrderField))
	})
}

// acoustID sends the source's audio fingerprint to AcoustID.
func (s *Server) acoustID(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/review?id=%d#acoustid", func(n int64, rev int, draft map[string]string) error {
		return s.store.CheckFingerprint(r.Context(), n, rev, draft)
	})
}

// openLyrics saves the review form as an unapproved draft, then shows the
// lyric files, so leaving the review keeps its edits and note.
func (s *Server) openLyrics(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewStep(w, r, csrf, "/lyrics?id=%d", s.store.SaveDraft)
}

// reviewStep goes to next, formatted with the job number, after a lookup step.
// A provider failure is saved on the job and shown on the review; a rejected
// request is shown with the submitted values.
func (s *Server) reviewStep(w http.ResponseWriter, r *http.Request, csrf, next string, step func(int64, int, map[string]string) error) {
	s.reviewRevisionStep(w, r, csrf, next, func(n int64, rev int, draft map[string]string) (int, error) {
		return rev, step(n, rev, draft)
	})
}

// reviewRevisionStep also receives the last revision saved by the action, so
// relationship form inputs cannot move to a concurrent review after a failure.
func (s *Server) reviewRevisionStep(w http.ResponseWriter, r *http.Request, csrf, next string, step func(int64, int, map[string]string) (int, error)) {
	n, e := id(r)
	if e != nil {
		if recordingObservationRequest(r.URL.Path) {
			s.recordingObservationRefusal(w, r, "Choose one current track. Submitted fields remain read-only.", 400)
		} else {
			http.Error(w, e.Error(), 400)
		}
		return
	}
	read := s.store.ReviewJob
	if r.URL.Path == "/review/qqmusic" || r.URL.Path == "/review/qqmusic/select" {
		read = s.store.QQMusicReviewJob
	}
	before, e := read(n)
	if e != nil {
		if r.URL.Path == "/review/qqmusic" || r.URL.Path == "/review/qqmusic/select" {
			if !s.qqMusicBoundedReadRefusal(w, r, e) {
				s.qqMusicReadRefusal(w, r, "Cannot read job or album conversion history. Check the service before retrying.", jobReadStatus(e))
			}
			return
		}
		if recordingObservationRequest(r.URL.Path) {
			s.recordingObservationRefusal(w, r, "The track could not be read. Submitted fields remain read-only.", jobReadStatus(e))
		} else {
			jobReadError(w, r, e)
		}
		return
	}
	draft := submitted(r)
	rev, e := strconv.Atoi(r.PostForm.Get("revision"))
	resultRevision := rev
	if e != nil {
		e = errors.New("invalid review version")
	} else if e = recordingTitleReviewFields(r, before); e == nil {
		resultRevision, e = step(n, rev, draft)
	}
	var qqReadErr *qqMusicReviewReadError
	if errors.As(e, &qqReadErr) {
		if !s.qqMusicBoundedReadRefusal(w, r, qqReadErr) {
			s.qqMusicReadRefusal(w, r, "Cannot read job or album conversion history. Check the service before retrying.", jobReadStatus(qqReadErr))
		}
		return
	}
	relationship := r.URL.Path == "/review/relationships"
	release := r.URL.Path == "/review/release-values"
	classification := r.URL.Path == "/review/classification"
	artistDiscard := r.URL.Path == "/review/itunes-artist/discard"
	matchResult := map[string]string{"/review/lookup": "itunes", "/review/recordings": "recording", "/review/lrclib": "lrclib", "/review/qqmusic": "qqmusic"}[r.URL.Path]
	queryLookup := false
	if r.URL.Path == "/review/lookup" {
		for tag, input := range matchInputs {
			if r.PostForm.Has(input) && r.PostForm.Get(input) != r.PostForm.Get(tag) {
				queryLookup = true
				break
			}
		}
	}
	recordingSearch := r.URL.Path == "/review/recordings" || r.URL.Path == "/review/lrclib" || r.URL.Path == "/review/qqmusic" || r.URL.Path == "/review/qqmusic/select" || recordingObservationRequest(r.URL.Path) || recordingCandidate(r)
	retainIdentity := recordingIdentityPending(r, before)
	if e == nil && r.URL.Path != "/review/select" && !relationship && !release && !classification && !artistDiscard && !recordingSearch && !queryLookup && !retainIdentity {
		http.Redirect(w, r, fmt.Sprintf(next, n), 303)
		return
	}
	j, err := read(n)
	if err != nil {
		var recovery *flow.QQMusicRecoveryError
		if r.URL.Path == "/review/qqmusic" && errors.As(e, &recovery) {
			message := "Cannot read job or album conversion history."
			status := jobReadStatus(err)
			if flow.IsQQMusicBoundedRead(err) {
				message = qqMusicBoundedReadMessage
				status = http.StatusBadRequest
			}
			if errors.Is(e, context.Canceled) {
				message = "Context canceled. " + message
			} else if errors.Is(e, context.DeadlineExceeded) {
				message = "Context deadline exceeded. " + message
			}
			s.qqMusicReadRefusal(w, r, message+" QQ Music cooldown needs manual recovery. The search or other changes may already have been saved; check the service and reload the review before retrying.", status)
			return
		}
		if r.URL.Path == "/review/qqmusic" || r.URL.Path == "/review/qqmusic/select" {
			message := "Cannot read job or album conversion history."
			status := jobReadStatus(err)
			if flow.IsQQMusicBoundedRead(err) {
				message = qqMusicBoundedReadMessage
				status = http.StatusBadRequest
			}
			s.qqMusicReadRefusal(w, r, message+" The QQ Music action or other changes may already have been saved. Check the service and reload the review before retrying.", status)
			return
		}
		jobReadError(w, r, err)
		return
	}
	if r.URL.Path == "/review/select" && e == nil && !retainIdentity {
		if j.FailedITunesChoice() != "" {
			next = "/review?id=%d#candidate-result"
		}
		http.Redirect(w, r, fmt.Sprintf(next, n), http.StatusSeeOther)
		return
	}
	if searchVariantPreviewRequest(r.URL.Path) && j.InitialReview != nil {
		http.Error(w, searchVariantSavedReviewRefusal, http.StatusBadRequest)
		return
	}
	// Keep saved initial inputs for GET. These POST responses use the saved
	// core fields without replacing the rest of the submitted form.
	if e == nil && (release || artistDiscard || recordingSearch || queryLookup) {
		draft = map[string]string{}
	}
	candidate := r.URL.Path == "/review/candidate" || r.URL.Path == "/review/select"
	// A retry can be active between attempts. Report a refused submission
	// once, on this response, without putting either its text or notice in a URL.
	again := r.URL.Path == "/review/match" && r.PostForm.Get("match_decision") == "again:"
	stale := e != nil && (again || candidate && rev != before.Revision)
	if stale || candidate && e != nil && before.SourceHash != j.SourceHash {
		// Do not put edits from a stale tab into a new review.
		draft = nil
	}
	p := s.reviewPage(Page{Title: "Review", CSRF: csrf, Job: j, Note: r.PostForm.Get("note"), TitleNote: r.PostForm.Get("title_note"), ITunesTitleNote: r.PostForm.Get("itunes_title_note"), ITunesArtistNote: r.PostForm.Get("itunes_artist_note"), RelationshipNote: r.PostForm.Get("relationship_note")}, draft)
	if matchResult != "" {
		p.MatchTerms, p.MatchResult = matchTerms(r), matchResult
	}
	p.ClassificationResult, p.ClassificationReference, p.ClassificationNote = r.PostForm.Get("classification_result"), r.PostForm.Get("classification_reference"), r.PostForm.Get("classification_note")
	p.RecordingRelease = r.PostForm.Get("recording_release")
	s.recordingIdentityInputs(r, before, &p, resultRevision)
	p.CandidateAction = r.URL.Path == "/review/candidate" || candidate && e != nil
	p.UnsavedEdits = stale
	status := http.StatusBadRequest
	if e != nil {
		p.Error = e.Error()
		if errors.Is(e, flow.ErrSearchRunning) {
			p.Error = "Another request already started this search."
		}
		if r.URL.Path == "/review/select" && j.CanLookup() && j.Lookup != nil && j.Lookup.SourceHash == j.SourceHash && !j.Lookup.At.IsZero() {
			key := r.PostForm.Get("candidate")
			matches := 0
			for _, c := range j.Lookup.Candidates {
				if strconv.FormatInt(c.TrackID, 10) == key {
					matches++
				}
			}
			if matches == 1 {
				p.FailedCandidate = key
			}
		}
		if r.URL.Path == "/review/candidate" && !p.AutoMatchUnavailable && p.AutoMatch.Status != "" {
			key := r.PostForm.Get("auto_candidate")
			if slices.ContainsFunc(p.AutoChoices, func(c flow.AutoMatchChoice) bool { return c.Key == key }) {
				p.FailedCandidate = key
			}
		}
	} else {
		status = http.StatusOK
		if r.URL.Path == "/review/select" {
			p.FailedCandidate = j.FailedITunesChoice()
		}
		p.Notice = "Relationship action saved. Tag decisions remain unapproved; review the inputs below before final approval."
		if retainIdentity && !relationship && !release && !classification && !artistDiscard && !recordingSearch {
			p.Notice = "Review action saved unapproved. Submitted identity draft choices remain unsaved and read-only below. Continuing can lose unsaved fields."
			p.ReviewNext = fmt.Sprintf(next, n)
		}
		if classification {
			p.Notice = "Manual classification draft action saved UNAPPROVED. No metadata, files or queue changed. Other form edits remain unsaved below."
		}
		if release {
			p.Notice = "Release action saved UNAPPROVED. Tag decisions remain unsaved; review the inputs below before final approval."
		}
		if artistDiscard {
			p.Notice = "Unapproved iTunes artist decision discarded. Core edits saved unapproved. Other form choices remain unsaved below; review the current proposal before separate approval."
		}
		if queryLookup {
			p.Notice = "iTunes search attempt saved. Results remain unapproved."
		}
		if recordingSearch {
			p.Notice = "MusicBrainz recording search attempt saved. Results are unapproved discovery evidence only. Other form choices remain unsaved below."
			if r.URL.Path == "/review/lrclib" {
				p.Notice = "LRCLIB search attempt saved for review. No identity, metadata or processing approved. Other form choices remain unsaved."
			}
			if r.URL.Path == "/review/qqmusic" {
				p.Notice = "QQ Music search attempt saved for review. No identity, metadata or processing approved. Other form choices remain unsaved."
			}
			if r.URL.Path == "/review/qqmusic/select" {
				p.Notice = "QQ Music selection saved unapproved. Other form choices remain unsaved."
			}
			if recordingObservationRequest(r.URL.Path) || recordingCandidate(r) {
				p.Notice = "Recording observation action saved UNAPPROVED. No identity, metadata, files or queue changed. Other form choices remain unsaved below."
			}
			if recordingCandidate(r) {
				p.Notice = "Your MusicBrainz choice is saved. Nothing is approved, and no value, file or queue changed. Other text that you entered on this page is not saved yet."
			}
			if r.URL.Path == "/review/recordings/artists" || r.URL.Path == "/review/artists/resolve" {
				p.Notice = "Artist decision saved UNAPPROVED. Review the exact saved proposal and current order before separate final approval. Other pending inputs remain unsaved."
			}
			if r.URL.Path == "/review/recordings/relationship-fields" {
				p.Notice = "Conditional relationship action saved UNAPPROVED. Only separate processing approval can promote valid selected fields. Other form choices remain unsaved."
			}
			if r.URL.Path == "/review/recordings/identity" {
				p.Notice = "Unapproved recording identity draft action saved. Both processing approval paths revalidate and promote a valid saved draft. Review or explicitly discard an invalid draft. Other form choices remain unsaved."
			}
		}
	}
	if _, submitted := r.PostForm["profile"]; submitted || release || classification || artistDiscard || recordingSearch {
		p.ApprovalProfile = r.PostForm.Get("profile")
	}
	if relationship || release || classification || artistDiscard || recordingSearch || retainIdentity || stale {
		s.relationshipInputs(r, before, &p, resultRevision, e == nil)
	}
	recordingTitleInputs(r, &p)
	if store := r.PostForm.Get("store"); store != "" {
		p.Store, p.By = store, r.PostForm.Get("by")
	}
	s.render(w, p, status, "")
}

// candidateView gives the candidate template its page.
type candidateView struct {
	P      Page
	C      flow.Candidate
	Choice flow.OpenChoice
}

// OpenITunes and OpenRecordings are the lists that are open in Review, in the
// order of the candidates of the automatic search.
func (p Page) OpenITunes() flow.OpenList { return p.Job.OpenITunes(context.Background()) }

func (p Page) OpenRecordings() flow.OpenList { return p.Job.OpenRecordings(context.Background()) }

// HasMatch reports a match that can belong to the file, so that the search for
// another recording is not the first thing to do.
func (p Page) HasMatch() bool {
	m := p.AutoMatch
	return !p.MatchRefused && (m.Status == "matched" || m.Status == "kept" && !m.Changed)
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

// shownChoices is the number of candidates that are open at first.
const shownChoices = 8

// pageName is the word on the page for a place whose address and code have an
// earlier name.
func pageName(title string) string {
	switch title {
	case "Jobs":
		return "Songs"
	case "Releases":
		return "Albums"
	case "Automatic-intake dry-run":
		return "Automatic approval: test results"
	case "Active intake results":
		return "Automatic approval: results"
	}
	return title
}

// stateLabel is the name of a job state on the pages.
func stateLabel(s string) string {
	if l, ok := stateLabels[s]; ok {
		return l
	}
	return s
}

// choiceFuncs are the functions of the candidate list.
var choiceFuncs = template.FuncMap{
	"join":         strings.Join,
	"clock":        clock,
	"lengthNote":   lengthNote,
	"seconds":      func(f float64) int64 { return int64(f * 1000) },
	"tagText":      func(j flow.Job, k string) string { return strings.Join(j.Proposed.Tags[k], " / ") },
	"firstChoices": func(c []flow.AutoMatchChoice) []flow.AutoMatchChoice { return c[:min(shownChoices, len(c))] },
	"moreChoices":  func(c []flow.AutoMatchChoice) []flow.AutoMatchChoice { return c[min(shownChoices, len(c)):] },
	"firstOpen":    func(c []flow.OpenChoice) []flow.OpenChoice { return c[:min(shownChoices, len(c))] },
	"moreOpen":     func(c []flow.OpenChoice) []flow.OpenChoice { return c[min(shownChoices, len(c)):] },
	// choiceTags compares a candidate with the file, the same in each list.
	"choiceTags": func(c flow.AutoMatchChoice, seconds float64) any {
		return struct {
			flow.AutoMatchChoice
			Seconds float64
		}{c, seconds}
	},
	"autoChoice": func(p Page, c flow.AutoMatchChoice) any {
		return struct {
			Page   Page
			Choice flow.AutoMatchChoice
		}{p, c}
	},
}

// lengthDifference compares the length of a candidate with the file.
type lengthDifference struct {
	Text  string
	Close bool // at most three seconds
}

func lengthNote(ms int64, seconds float64) *lengthDifference {
	if seconds <= 0 || ms <= 0 {
		return nil
	}
	d := ms - int64(seconds*1000)
	note := &lengthDifference{"Same length", max(d, -d) <= 3000}
	if d >= 1000 {
		note.Text = clock(d) + " longer"
	} else if d <= -1000 {
		note.Text = clock(-d) + " shorter"
	}
	return note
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

// actionNotice says what an action in Songs did, because the row can be in another
// group then. A retry of a skipped source queues nothing.
func actionNotice(action, state string) string {
	switch action {
	case "skip":
		return "Song skipped. Return to review takes the skip back."
	case "review":
		return "Song returned to Review."
	case "cancel":
		return "Queued work cancelled. The song moved to Skipped."
	case "retry", "rebuild":
		if state == "skipped" {
			return "Checks passed. The saved skip stays, and no work was queued."
		}
		if action == "rebuild" {
			return "Rebuild queued. The published copy stays until the new one is validated."
		}
		return "Checks passed. The song is queued again."
	}
	return ""
}

func (s *Server) action(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	at, cursorErr := jobsCursor(r.PostForm)
	filter, filterErr := jobFilter(r.PostForm)
	if e == nil {
		e = cmp.Or(cursorErr, filterErr)
	}
	if e == nil {
		rev, err := strconv.Atoi(r.PostForm.Get("revision"))
		if err != nil || rev < 1 {
			e = errors.New("invalid job revision; reload Songs before choosing an action")
		} else {
			e = s.store.Action(n, rev, r.FormValue("action"))
		}
	}
	if e != nil {
		p, _ := s.jobPageFiltered(r.Context(), csrf, at, filter)
		p.Error = e.Error()
		if song, err := s.store.ListedSong(n); err == nil && song.Damaged {
			p.Error = flow.DamagedMessage
		}
		s.render(w, p, 400, "")
		return
	}
	notice := ""
	j, err := s.store.Get(n)
	if err == nil {
		notice = actionNotice(r.FormValue("action"), j.State)
	}
	if filter != (flow.JobFilter{}) {
		// The filtered list stays. A track that left it needs a word.
		if err == nil && !filter.Shows(j) {
			notice += " The song is no longer in this list."
		}
		target := "/jobs?" + strings.TrimPrefix(string(Page{JobFilter: filter}.FilterQuery()), "&")
		if at != 0 {
			target += "&at=" + strconv.FormatInt(at, 10)
		}
		if notice != "" {
			target += "&acted=" + strconv.FormatInt(n, 10) + "&notice=" + url.QueryEscape(notice)
		}
		http.Redirect(w, r, target+fmt.Sprintf("#job-%d", n), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, jobContextURL(n, notice), http.StatusSeeOther)
}
func (s *Server) settingsPage(csrf string) Page {
	settings, err := s.store.ValidatedSettings()
	p := Page{Title: "Settings", CSRF: csrf, Settings: settings, Input: s.store.InputPath, Output: s.store.OutputPath, LidarrPrefix: s.lidarr.prefix}
	if err != nil {
		p.Error = err.Error()
		p.SettingsUnavailable = true
	}
	p.AutoMatchEnabled, p.AutoMatchRevision, err = s.store.AutoMatchPolicy()
	p.AutoMatchUnavailable = err != nil
	if p.Automation, err = s.store.AutomationPolicy(); err != nil {
		p.AutomationError = err.Error()
		p.AutomationUnavailable = true
	}
	return p
}
func (s *Server) settings(w http.ResponseWriter, r *http.Request, csrf string) {
	s.render(w, s.settingsPage(csrf), 200, "")
}
func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request, csrf string) {
	profile, e := strconv.Atoi(r.FormValue("profile"))
	if len(r.PostForm["settings_version"]) != 1 || r.PostForm.Get("settings_version") == "" {
		e = errors.New("settings version missing or ambiguous; reload before saving")
	}
	if e == nil {
		e = s.store.SetSettingsReviewed(profile, r.FormValue("paused") == "yes", r.PostForm.Get("settings_version"))
	}
	if e != nil {
		p := s.settingsPage(csrf)
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/settings", 303)
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request, csrf string) {
	profile, err := strconv.Atoi(r.PostForm.Get("profile"))
	if len(r.PostForm["profile"]) != 1 || len(r.PostForm["settings_version"]) != 1 || r.PostForm.Get("settings_version") == "" {
		err = errors.New("settings form is incomplete or ambiguous; reload before saving")
	}
	if err == nil {
		err = s.store.SetProfileReviewed(profile, r.PostForm.Get("settings_version"))
	}
	if err != nil {
		p := s.settingsPage(csrf)
		p.Error = err.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

func (s *Server) saveWorker(w http.ResponseWriter, r *http.Request, csrf string) {
	var err error
	action := r.PostForm.Get("worker")
	if len(r.PostForm["worker"]) != 1 || (action != "pause" && action != "resume") || len(r.PostForm["settings_version"]) != 1 || r.PostForm.Get("settings_version") == "" {
		err = errors.New("settings form is incomplete or ambiguous; reload before saving")
	} else {
		err = s.store.SetPausedReviewed(action == "pause", r.PostForm.Get("settings_version"))
	}
	if err != nil {
		p := s.settingsPage(csrf)
		p.Error = err.Error()
		s.render(w, p, 400, "")
		return
	}
	if to, ok := map[string]string{"jobs": "/jobs", "overview": "/"}[r.PostForm.Get("return")]; ok {
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// saveAutoMatch records consent for the provider requests shown in Settings.
func (s *Server) saveAutoMatch(w http.ResponseWriter, r *http.Request, _ string) {
	mode := r.PostForm.Get("mode")
	revision, err := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if err != nil || revision < 0 || len(r.PostForm["revision"]) != 1 || r.URL.RawQuery != "" || len(r.PostForm) != 3 || len(r.PostForm["csrf"]) != 1 || len(r.PostForm["mode"]) != 1 || (mode != "start" && mode != "stop") {
		http.Error(w, "Invalid catalogue matching form. Reload Settings.", http.StatusBadRequest)
		return
	}
	if err := s.store.SetAutoMatchEnabled(mode == "start", revision); err != nil {
		if errors.Is(err, flow.ErrAutoMatchPolicyChanged) {
			http.Error(w, "The matching setting changed. Reload Settings before trying again.", http.StatusConflict)
			return
		}
		log.Printf("change automatic catalogue matching: %v", err)
		http.Error(w, "Cannot save the catalogue matching setting.", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/settings#auto-match-title", http.StatusSeeOther)
}

// saveAutomation changes the automatic-intake mode. The form names the policy
// revision it showed, so a stale page cannot overwrite a newer decision.
func (s *Server) saveAutomation(w http.ResponseWriter, r *http.Request, csrf string) {
	var e error
	var revision int64
	if len(r.PostForm["automation_revision"]) != 1 || len(r.PostForm["automation_rules"]) != 1 || len(r.PostForm["mode"]) != 1 {
		e = errors.New("automation form is incomplete or ambiguous; reload before saving")
	} else if r.PostForm.Get("automation_rules") != strconv.Itoa(flow.AutomationRuleVersion) {
		e = errors.New("the automatic-intake rules changed since this page was shown; reload before saving")
	} else if revision, e = strconv.ParseInt(r.PostForm.Get("automation_revision"), 10, 64); e != nil || revision < 0 {
		e = errors.New("automation form is incomplete or ambiguous; reload before saving")
	}
	if e == nil {
		mode := r.PostForm.Get("mode")
		consent := mode == flow.AutomationDryRun || (mode == flow.AutomationActive && len(r.PostForm["consent"]) == 1 && r.PostForm.Get("consent") == "yes")
		_, e = s.store.SetAutomationPolicy(mode, revision, consent)
	}
	if e != nil {
		p := s.settingsPage(csrf)
		if !p.AutomationUnavailable {
			p.AutomationError = e.Error()
		}
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/settings", 303)
}

// automation shows one page of the latest dry-run results.
func (s *Server) automation(w http.ResponseWriter, r *http.Request, csrf string) {
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		http.Error(w, "Invalid dry-run query.", http.StatusBadRequest)
		return
	}
	var after *int64
	if values, ok := q["after"]; ok {
		if len(values) != 1 {
			http.Error(w, "Invalid dry-run page cursor.", http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil {
			http.Error(w, "Invalid dry-run page cursor.", http.StatusBadRequest)
			return
		}
		after = &id
	}
	p := Page{Title: "Automatic-intake dry-run", CSRF: csrf}
	p.DryRun, e = s.store.AutomationDryRuns(after)
	if p.DryRun.Policy.Active() {
		p.Title = "Active intake results"
	}
	if e != nil {
		p.Error = "Cannot read the intake results: " + e.Error()
		s.render(w, p, 500, "")
		return
	}
	s.render(w, p, 200, "")
}

// savePriority saves the complete submitted order. Dragging submits the
// reordered list; without JavaScript, the form moves one source to a position.
// An enhanced request receives the saved list, including after a rejected order.
func (s *Server) savePriority(w http.ResponseWriter, r *http.Request, csrf string) {
	order, e := place(slices.Clone(r.Form["order"]), r.FormValue("move"), r.FormValue("to"))
	if len(r.PostForm["priority_version"]) != 1 || r.PostForm.Get("priority_version") == "" {
		e = errors.New("source order version missing or ambiguous; reload before saving")
	}
	if e == nil {
		e = s.store.SetPriorityReviewed(order, r.PostForm.Get("priority_version"))
	}
	if e == nil && !partial(r) {
		http.Redirect(w, r, "/settings", 303)
		return
	}
	p, status, fragment := s.settingsPage(csrf), 200, ""
	if partial(r) {
		fragment = "priority-saved"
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

// outputPage checks each owned file of a job as recorded and as found now.
func (s *Server) outputPage(ctx context.Context, csrf string, n int64) (Page, error) {
	j, checks, e := s.store.Outputs(ctx, n)
	p := Page{Title: "Outputs", CSRF: csrf, Job: j, Outputs: checks}
	if e == nil && j.State == "held" {
		observed, collision, err := s.store.CollisionOutput(ctx, n)
		if err == nil && observed.Revision == j.Revision {
			p.Collision = &collision
		} else if err != nil && strings.HasPrefix(j.Message, "Publication check: unrelated output collision: ") {
			p.CollisionBlocked = humanize(err.Error())
		}
	}
	if e == nil && j.Replaces != 0 {
		current, target, _, err := s.store.UnlinkPreview(n)
		if err != nil {
			p.UnlinkBlocked = humanize(err.Error())
		} else if current.Revision == j.Revision {
			p.UnlinkTarget = &target
		}
	}
	if e == nil && j.State == "published" && !j.CapacityHold && len(checks) > 0 {
		for _, c := range checks {
			if c.Problem != "" || c.Current == "" || c.Current != c.Hash {
				p.Blocked = "An output changed or cannot be checked. Scan completed files to review this track before correcting it."
				return p, nil
			}
		}
		p.OutputCorrectTrack = j.CanCorrectTrack() == nil
		p.OutputCorrectGenre = j.CanCorrectGenre() == nil
		p.OutputRefresh = j.Refreshable() || j.PublishedCoverArtRefreshable()
	} else if e == nil && len(checks) > 0 {
		if err := j.CanRetain(checks); err != nil {
			p.Blocked = humanize(err.Error())
		}
	}
	return p, e
}
func (s *Server) outputs(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	p, e := s.outputPage(r.Context(), csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

// retain keeps the files in the state shown on the page, after explicit
// consent. A rejected request shows the files as they are now.
func (s *Server) retain(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if rev, err := strconv.Atoi(r.FormValue("revision")); err != nil {
		e = errors.New("invalid output check version")
	} else {
		e = s.store.Retain(n, rev, r.PostForm["seen"])
	}
	if e != nil {
		p, err := s.outputPage(r.Context(), csrf, n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, jobURLWithNotice(n, "External output changes retained. Check the track status before taking further action."), 303)
}

// unlinkSource separates an approved source link after explicit consent.
func (s *Server) unlinkSource(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	target, targetErr := number(r, "target")
	rev, revErr := strconv.Atoi(r.FormValue("revision"))
	targetRev, targetRevErr := strconv.Atoi(r.FormValue("target_revision"))
	if err != nil || targetErr != nil || revErr != nil || targetRevErr != nil {
		http.Error(w, "Invalid track or version. Reload the outputs page.", http.StatusBadRequest)
		return
	}
	err = s.store.UnlinkSource(n, rev, target, targetRev, r.PostForm["seen"], r.FormValue("confirm") == "yes")
	if err != nil {
		p, pageErr := s.outputPage(r.Context(), csrf, n)
		if pageErr != nil {
			jobReadError(w, r, pageErr)
			return
		}
		p.Error = err.Error()
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, jobURLWithNotice(n, "Earlier source unlinked and skipped. Current files and approval are unchanged."), http.StatusSeeOther)
}

// adoptCollision saves the exact observed external file after confirmation.
func (s *Server) adoptCollision(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rev, err := strconv.Atoi(r.FormValue("revision"))
	if err == nil {
		err = s.store.AdoptCollision(n, rev, r.FormValue("path"), r.FormValue("seen"), r.FormValue("confirm") == "yes")
	}
	if err != nil {
		p, pageErr := s.outputPage(r.Context(), csrf, n)
		if pageErr != nil {
			jobReadError(w, r, pageErr)
			return
		}
		p.Error = err.Error()
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, jobURLWithNotice(n, "External file adopted. No file changed or work queued."), http.StatusSeeOther)
}

// releaseOutputs relinquishes the checked files only after explicit consent.
func (s *Server) releaseOutputs(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rev, err := strconv.Atoi(r.FormValue("revision"))
	if err == nil {
		err = s.store.ReleaseOutputs(n, rev, r.PostForm["seen"], r.FormValue("confirm") == "yes")
	}
	if err != nil {
		p, pageErr := s.outputPage(r.Context(), csrf, n)
		if pageErr != nil {
			jobReadError(w, r, pageErr)
			return
		}
		p.Error = err.Error()
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, jobURLWithNotice(n, "Ownership released. The files remain in place."), http.StatusSeeOther)
}

func (p Page) CanLink() bool { return p.Job.CanLinkSource() == nil }

func (s *Server) linkChoosePage(w http.ResponseWriter, r *http.Request, csrf string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	n, idErr := id(r)
	at, atErr := jobsCursor(query)
	filter, textErr := jobFilter(url.Values{"q": query["q"]})
	if err = cmp.Or(err, idErr, atErr, textErr); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p := Page{Title: "Find a published song", CSRF: csrf, JobCursor: at, JobFilter: filter}
	if p.Job, err = s.store.Get(n); err != nil {
		jobReadError(w, r, err)
		return
	}
	if err = p.Job.CanLinkSource(); err != nil {
		p.Blocked = humanize(err.Error())
	} else if p.LinkTargets, err = s.store.LinkTargets(r.Context(), p.Job, filter.Text, at); err != nil {
		http.Error(w, "Cannot read the published songs.", http.StatusInternalServerError)
		return
	}
	s.render(w, p, http.StatusOK, "")
}

// linkView compares a reviewed track with a published track and observes the
// published track's owned files. Blocked says why the link is refused.
func (s *Server) linkView(ctx context.Context, csrf string, n, target int64) (Page, error) {
	j, e := s.store.Get(n)
	if e != nil {
		return Page{}, e
	}
	old, checks, e := s.store.Outputs(ctx, target)
	if e != nil {
		return Page{}, e
	}
	if e = s.store.ResolveChineseAlbumHistory(&old); e != nil {
		return Page{}, e
	}
	p := Page{Title: "Link", CSRF: csrf, Job: j, Target: old, Outputs: checks}
	if e = j.CanLink(old); e != nil {
		p.Blocked = humanize(e.Error())
		return p, nil
	}
	for _, k := range flow.Core {
		p.Fields = append(p.Fields, field(k, j.Proposed.Value(k), old.Approved.Value(k)))
	}
	return p, nil
}
func (s *Server) linkPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	target, err := number(r, "target")
	if e != nil || err != nil {
		http.Error(w, "Choose a published track to compare.", 400)
		return
	}
	p, e := s.linkView(r.Context(), csrf, n, target)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

// link saves the link after explicit confirmation of the same recording and
// exact edition. A rejected request shows both tracks as they are now.
func (s *Server) link(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	target, err := number(r, "target")
	if e != nil || err != nil {
		http.Error(w, "Choose a published track to compare.", 400)
		return
	}
	rev, revErr := strconv.Atoi(r.FormValue("revision"))
	targetRev, targetErr := strconv.Atoi(r.FormValue("target_revision"))
	switch {
	case revErr != nil || targetErr != nil:
		e = errors.New("invalid track version")
	default:
		e = s.store.Link(n, rev, target, targetRev, r.FormValue("note"))
	}
	if e != nil {
		p, err := s.linkView(r.Context(), csrf, n, target)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.Error, p.Note = e.Error(), r.FormValue("note")
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/review?id=%d&notice=%s", n, url.QueryEscape("Linked. No file changed. Review the carried metadata and approve this source to rebuild the published copy.")), 303)
}

func (s *Server) cancelLinkView(csrf string, n int64) (Page, error) {
	j, old, blocked, e := s.store.LinkCancellation(n)
	p := Page{Title: "Cancel source link", CSRF: csrf, Job: j, Target: old}
	if blocked != nil {
		p.Blocked = humanize(blocked.Error())
	}
	return p, e
}

func (s *Server) cancelLinkPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, "Choose a linked track.", 400)
		return
	}
	p, e := s.cancelLinkView(csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

func (s *Server) cancelLink(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	target, targetErr := number(r, "target")
	rev, revErr := strconv.Atoi(r.FormValue("revision"))
	targetRev, targetRevErr := strconv.Atoi(r.FormValue("target_revision"))
	if e != nil || targetErr != nil || revErr != nil || targetRevErr != nil {
		http.Error(w, "Invalid track or version. Reload the confirmation page.", 400)
		return
	}
	if e = s.store.CancelLink(n, rev, target, targetRev, true); e != nil {
		p, err := s.cancelLinkView(csrf, n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/review?id=%d&notice=%s", n, url.QueryEscape("Source link cancelled. Earlier ownership and the prior unapproved review restored. No file changed or work queued.")), 303)
}

// lyricsView shows the lyric files beside a source as found now, or why none
// can be chosen.
func (s *Server) lyricsView(csrf string, n int64) (Page, error) {
	j, files, e := s.store.LyricFiles(n)
	p := Page{Title: "Lyrics", CSRF: csrf, Job: j, Lyrics: files}
	if e == nil {
		if err := j.CanChooseLyrics(); err != nil {
			p.Blocked = humanize(err.Error())
		}
	}
	return p, e
}
func (s *Server) lyricsPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	p, e := s.lyricsView(csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

// timedLyrics downloads approved lyrics with time codes that were published as
// plain text, as the .lrc file that a lyric refresh can read.
func (s *Server) timedLyrics(w http.ResponseWriter, r *http.Request, _ string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	j, e := s.store.Get(n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	if !j.TimedLyricsPossible() {
		http.Error(w, "The approved lyrics of this track have no time codes, or they are timed lyrics already.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": lyricFileName(j.Source)}))
	io.WriteString(w, strings.TrimRight(j.Approved.Value("LYRICS"), "\r\n")+"\n")
}

// chooseLyrics saves the chosen lyric file, or discards the choice, for the
// files as shown on the page; for a published track it saves a lyric refresh
// preview. A rejected request shows the files as they are now.
func (s *Server) chooseLyrics(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if rev, err := strconv.Atoi(r.FormValue("revision")); err != nil {
		e = errors.New("invalid review version")
	} else {
		e = s.store.ChooseLyrics(n, rev, r.FormValue("file"), r.PostForm["seen"])
	}
	if e != nil {
		p, err := s.lyricsView(csrf, n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	if j, err := s.store.Get(n); err == nil && !j.Fresh() {
		http.Redirect(w, r, fmt.Sprintf("/lyrics?id=%d#preview", n), 303)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/review?id=%d#lyrics", n), 303)
}

// applyLyrics approves the lyric refresh preview after explicit consent and
// queues publication. A rejected request shows the files as they are now.
func (s *Server) applyLyrics(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if rev, err := strconv.Atoi(r.FormValue("revision")); err != nil {
		e = errors.New("invalid track version")
	} else {
		e = s.store.ApplyLyrics(n, rev)
	}
	if e != nil {
		p, err := s.lyricsView(csrf, n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, jobURLWithNotice(n, "Lyric refresh approved and queued. The published copy stays until the replacement is validated."), 303)
}

// refreshView shows a published track's refresh preview, or why it cannot
// refresh.
func (s *Server) refreshView(csrf string, n int64) (Page, error) {
	j, e := s.store.Get(n)
	p := Page{Title: "Refresh", CSRF: csrf, Job: j, Settings: s.store.Settings()}
	if e == nil && !j.Refreshable() {
		p.Blocked = humanize(j.CanPriorityArtistRefresh().Error()) + " " + humanize(j.CanPriorityTitleRefresh().Error()) + " " + humanize(j.CanRefresh().Error()) + " " + humanize(j.CanTitleRefresh().Error()) + " " + humanize(j.CanRelationshipRefresh().Error())
	}
	return p, e
}
func (s *Server) refreshPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	p, e := s.refreshView(csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

// refresh previews new values from the explicitly named provider. A provider failure is saved on the job
// and shown on the page; a rejected request shows the track as it is now.
func (s *Server) refresh(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if rev, err := strconv.Atoi(r.PostForm.Get("revision")); err != nil || len(r.PostForm["revision"]) != 1 || len(r.PostForm["provider"]) != 1 || len(r.PostForm["id"]) != 1 {
		e = errors.New("invalid or repeated track version or provider")
	} else {
		switch r.PostForm.Get("provider") {
		case "Title priority":
			if len(r.PostForm[flow.TitleOrderField]) != 1 {
				e = errors.New("submit one displayed source order")
			} else {
				e = s.store.PreviewPriorityTitleRefresh(r.Context(), n, rev, r.PostForm.Get(flow.TitleOrderField))
			}
		case "iTunes":
			e = s.store.PreviewRefresh(r.Context(), n, rev)
		case "MusicBrainz":
			e = s.store.PreviewTitleRefresh(r.Context(), n, rev)
		case "MusicBrainz relationships":
			e = s.store.PreviewRelationshipRefresh(r.Context(), n, rev)
		default:
			e = errors.New("choose a named iTunes or MusicBrainz refresh action")
		}
	}
	s.refreshDone(w, r, csrf, n, e, fmt.Sprintf("/refresh?id=%d#preview", n))
}

// applyRefresh saves the chosen values after explicit consent and queues
// publication.
func (s *Server) applyRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	rev, revErr := strconv.Atoi(r.FormValue("revision"))
	number, numberErr := strconv.Atoi(r.FormValue("preview"))
	switch {
	case revErr != nil || numberErr != nil || len(r.PostForm["id"]) != 1 || len(r.PostForm["revision"]) != 1 || len(r.PostForm["preview"]) != 1 || len(r.PostForm["provider"]) != 1:
		e = errors.New("invalid or repeated track, preview version or provider")
	case len(r.PostForm["note"]) != 1:
		e = errors.New("record the original-credit evidence once; it is missing or repeated")
	case r.PostForm.Get("provider") == "Title priority":
		e = s.store.ApplyPriorityTitleRefresh(n, rev, number, r.PostForm["field"], r.PostForm.Get("note"), true)
	case r.FormValue("provider") == "MusicBrainz relationships":
		e = s.store.ApplyRelationshipRefresh(n, rev, number, r.PostForm["field"], r.FormValue("note"), true)
	case r.FormValue("provider") == "MusicBrainz":
		e = s.store.ApplyTitleRefresh(n, rev, number, r.PostForm["field"], r.FormValue("note"), true)
	case r.FormValue("provider") == "iTunes":
		e = s.store.ApplyRefresh(n, rev, number, r.PostForm["field"], r.FormValue("note"))
	default:
		e = errors.New("choose a named iTunes or MusicBrainz refresh action")
	}
	s.refreshDone(w, r, csrf, n, e, jobURLWithNotice(n, "Metadata refresh approved and queued. The published copy stays until the replacement is validated."))
}
func (s *Server) applyArtistRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	rev, revErr := strconv.Atoi(r.PostForm.Get("revision"))
	number, numberErr := strconv.Atoi(r.PostForm.Get("preview"))
	switch {
	case revErr != nil || numberErr != nil || r.PostForm.Get("provider") != "iTunes":
		e = errors.New("invalid iTunes artist preview version or provider")
	case len(r.PostForm["itunes_artist_note"]) != 1:
		e = errors.New("iTunes artist evidence is missing or repeated")
	default:
		e = s.store.ApplyArtistRefresh(n, rev, number, r.PostForm.Get("itunes_artist_note"), true)
	}
	s.refreshDone(w, r, csrf, n, e, jobURLWithNotice(n, "iTunes artist refresh approved and queued. Other metadata is unchanged."))
}

func (s *Server) refreshDone(w http.ResponseWriter, r *http.Request, csrf string, n int64, e error, next string) {
	if e == nil {
		http.Redirect(w, r, next, 303)
		return
	}
	p, err := s.refreshView(csrf, n)
	if err != nil {
		jobReadError(w, r, err)
		return
	}
	p.Error, p.Note = e.Error(), r.FormValue("note")
	p.ITunesArtistNote = r.PostForm.Get("itunes_artist_note")
	// Choices are kept only for the preview they were made on.
	if f := p.Job.Refresh; f != nil && (f.Fetched != nil || f.Title != nil || f.Relationships != nil || f.Resolution != nil) && r.FormValue("provider") == f.From() && r.FormValue("revision") == strconv.Itoa(p.Job.Revision) && r.FormValue("preview") == strconv.Itoa(f.Number) {
		p.Chosen = r.PostForm["field"]
	}
	s.render(w, p, 400, "")
}

func jobReadStatus(err error) int {
	if errors.Is(err, sql.ErrNoRows) {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func jobReadError(w http.ResponseWriter, r *http.Request, err error) {
	if jobReadStatus(err) == http.StatusNotFound {
		http.NotFound(w, r)
		return
	}
	http.Error(w, "Cannot read job or album conversion history.", http.StatusInternalServerError)
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	var before, lifetime int64
	query := r.URL.Query()
	if len(query["before"]) > 0 || len(query["lifetime"]) > 0 {
		if len(query["before"]) != 1 || len(query["lifetime"]) != 1 {
			http.Error(w, "Invalid correction note page.", 400)
			return
		}
		before, e = strconv.ParseInt(query.Get("before"), 10, 64)
		if e == nil {
			lifetime, e = strconv.ParseInt(query.Get("lifetime"), 10, 64)
		}
		if e != nil || before <= 0 || lifetime <= 0 {
			http.Error(w, "Invalid correction note page.", 400)
			return
		}
	}
	var low, damaged *int64
	for _, field := range []struct {
		name string
		dst  **int64
	}{{"low", &low}, {"damaged", &damaged}} {
		if values, ok := query[field.name]; ok {
			if len(values) != 1 || before == 0 {
				http.Error(w, "Invalid correction note page.", 400)
				return
			}
			value, parseErr := strconv.ParseInt(values[0], 10, 64)
			if parseErr != nil || (field.name == "low" && (before != 1 || value > 0)) {
				http.Error(w, "Invalid correction note page.", 400)
				return
			}
			*field.dst = &value
		}
	}
	j, notes, notesErr := s.store.CorrectionHistoryPage(n, before, lifetime, low, damaged)
	if notesErr != nil && !errors.Is(notesErr, flow.ErrHistoryJobUnavailable) && !errors.Is(notesErr, flow.ErrHistoryCurrentUnavailable) && !errors.Is(notesErr, flow.ErrHistoryLedgerUnavailable) {
		jobReadError(w, r, notesErr)
		return
	}
	events, e := s.store.History(n)
	if e != nil {
		http.Error(w, "Cannot read job history.", 500)
		return
	}
	p := Page{Title: "History", CSRF: csrf, Job: j, OutputCorrectTrack: j.CanCorrectTrack() == nil, History: entries(events), CorrectionNotes: notes,
		HistoryJobUnavailable: errors.Is(notesErr, flow.ErrHistoryJobUnavailable)}
	p.AppliedIntake, e = s.store.LatestAppliedIntake(r.Context(), n)
	if e != nil {
		p.AppliedIntakeError = "Cannot read automatic approval evidence."
	}
	if notesErr != nil {
		if p.HistoryJobUnavailable {
			p.CorrectionNotesError = notesErr.Error()
		} else {
			p.CorrectionNotesError = "Cannot read release correction notes: " + notesErr.Error()
		}
		if errors.Is(notesErr, flow.ErrHistoryLedgerUnavailable) {
			p.CorrectionNotesError += " Unreadable notes remain stored and are skipped in this view."
		}
	}
	s.render(w, p, 200, "")
}

// releaseRow is a track as compared for release membership: its approved
// values with their verified release identifiers, or its imported tags while
// it has no approval. It retains only display fields.
type releaseRow struct {
	ID                                                      int64
	Title, Source, State                                    string
	Album, AlbumArtists, Disc, Track, Release, ReleaseTrack string
	Approved, Leavable, Chosen                              bool
}

func releaseOf(j flow.Job) releaseRow {
	m := j.Proposed
	if j.Approved != nil {
		m = *j.Approved
	}
	return releaseRow{ID: j.ID, Title: track(j).Title, Source: j.Source, State: j.State, Leavable: j.Release != nil && j.CanLeave() == nil,
		Album: m.Value("ALBUM"), AlbumArtists: strings.Join(m.Tags["ALBUMARTIST"], ", "), Disc: m.Value("DISCNUMBER"), Track: m.Value("TRACKNUMBER"),
		Release: strings.Join(m.VerifiedIDs("MusicBrainz release"), ", "), ReleaseTrack: strings.Join(m.VerifiedIDs("MusicBrainz release track"), ", "), Approved: j.Approved != nil}
}

// releaseGroup is one group of a Releases page with its shown tracks.
type releaseGroup struct {
	flow.ReleaseGroup
	Rows []releaseRow
}

// releases lists one page of releases with their members, then the tracks in
// no release, for an explicit choice. Nothing is preselected or suggested.
// Ticked tracks travel in the query, so a choice can span pages.
func (s *Server) releases(w http.ResponseWriter, r *http.Request, csrf string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid Releases query.", http.StatusBadRequest)
		return
	}
	var page, release int64
	for key, dst := range map[string]*int64{"page": &page, "release": &release} {
		if values, ok := query[key]; ok {
			n, parseErr := strconv.ParseInt(values[0], 10, 64)
			if len(values) != 1 || parseErr != nil || n < 1 {
				http.Error(w, "Invalid Albums page.", http.StatusBadRequest)
				return
			}
			*dst = n
		}
	}
	chosen, err := trackIDs(query["track"])
	if err != nil {
		http.Error(w, "Invalid track number.", http.StatusBadRequest)
		return
	}
	ticked := make(map[int64]bool, len(chosen))
	for _, n := range chosen {
		if ticked[n] {
			http.Error(w, "Choose each listed track at most once.", http.StatusBadRequest)
			return
		}
		ticked[n] = true
	}
	var rows []releaseRow
	listing, e := s.store.ReleasePage(r.Context(), int(min(page, math.MaxInt)), release, chosen, func(j flow.Job) {
		row := releaseOf(j)
		row.Chosen = ticked[j.ID]
		rows = append(rows, row)
	})
	dateReleases, dateErr := s.store.ProviderDateReleases()
	albumReleases, albumErr := s.store.ProviderAlbumReleases()
	itunesAlbums, itunesErr := s.store.ITunesAlbumRefreshReleases()
	itunesArtists, artistErr := s.store.ITunesAlbumArtistRefreshReleases()
	fallbacks, fallbackErr := s.store.AlbumTitleFallbackReleases()
	if dateErr != nil || albumErr != nil || itunesErr != nil || artistErr != nil || fallbackErr != nil || e != nil && len(dateReleases) == 0 && len(albumReleases) == 0 && len(itunesAlbums) == 0 && len(itunesArtists) == 0 && len(fallbacks) == 0 {
		http.Error(w, "Cannot read releases.", 500)
		return
	}
	p := Page{Title: "Releases", CSRF: csrf, ReleaseList: listing, ProviderDateReleases: dateReleases, ProviderAlbumReleases: albumReleases, ITunesAlbumRefreshReleases: itunesAlbums, ITunesArtistRefreshReleases: itunesArtists, AlbumTitleFallbackReleases: fallbacks, ReleasesUnavailable: e != nil, Notice: query.Get("notice")}
	if e == nil {
		for _, g := range listing.Groups {
			shown := rows[:g.Shown]
			for i := range shown {
				shown[i].Leavable = shown[i].Leavable && !g.Fixed
			}
			p.ReleaseGroups = append(p.ReleaseGroups, releaseGroup{g, shown})
			rows = rows[g.Shown:]
		}
	}
	status := http.StatusOK
	if listing.UnreadableTotal > 0 && len(dateReleases)+len(albumReleases)+len(itunesAlbums)+len(itunesArtists)+len(fallbacks) == 0 {
		status = http.StatusInternalServerError
	}
	s.render(w, p, status, "")
}

// releaseView compares the chosen tracks with the current members of the
// release they join.
func (s *Server) releaseView(csrf string, chosen []string) (Page, error) {
	ids, e := trackIDs(chosen)
	if e != nil {
		return Page{}, e
	}
	a, e := s.store.Associate(ids)
	p := Page{Title: "Release", CSRF: csrf, Association: a, Chosen: chosen, ReleasesBack: (&url.URL{Path: "/releases", RawQuery: url.Values{"track": chosen}.Encode()}).String()}
	if e == nil && a.Blocked != nil {
		p.Blocked = humanize(a.Blocked.Error())
	}
	return p, e
}
func trackIDs(values []string) ([]int64, error) {
	var ids []int64
	for _, v := range values {
		n, e := strconv.ParseInt(v, 10, 64)
		if e != nil || n < 1 {
			return nil, errors.New("invalid track number")
		}
		ids = append(ids, n)
	}
	return ids, nil
}
func (s *Server) releasePage(w http.ResponseWriter, r *http.Request, csrf string) {
	p, e := s.releaseView(csrf, r.URL.Query()["track"])
	if e != nil {
		http.Error(w, humanize(e.Error()), 400)
		return
	}
	s.render(w, p, 200, "")
}

// associate saves the association after explicit consent, for the tracks as
// compared. A rejected request shows them as they are now.
func (s *Server) associate(w http.ResponseWriter, r *http.Request, csrf string) {
	ids, e := trackIDs(r.PostForm["track"])
	if e != nil {
		http.Error(w, humanize(e.Error()), 400)
		return
	}
	seen := map[int64]int{}
	for _, v := range r.PostForm["seen"] {
		n, rev, _ := strings.Cut(v, ":")
		id, err := strconv.ParseInt(n, 10, 64)
		version, revErr := strconv.Atoi(rev)
		if _, repeated := seen[id]; err != nil || revErr != nil || repeated {
			e = errors.New("invalid track version")
		}
		seen[id] = version
	}
	if e == nil {
		e = s.store.Join(ids, seen, true, r.FormValue("note"))
	}
	if e != nil {
		p, err := s.releaseView(csrf, r.PostForm["track"])
		if err != nil {
			http.Error(w, humanize(err.Error()), 400)
			return
		}
		p.Error, p.Note = e.Error(), r.FormValue("note")
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/releases?notice="+url.QueryEscape("Release association saved. No approved metadata, queue or file changed."), 303)
}

// leaveView shows a member with its release, or why it cannot leave.
func (s *Server) leaveView(ctx context.Context, csrf string, n int64) (Page, error) {
	j, group, blocked, err := s.store.PreviewLeave(ctx, n)
	if err != nil {
		return Page{}, err
	}
	p := Page{Title: "Leave", CSRF: csrf, Job: j}
	if blocked != nil {
		p.Blocked = humanize(blocked.Error())
	} else {
		p.Association = flow.Association{Release: j.Release.ID, Tracks: group}
	}
	return p, nil
}
func (s *Server) leavePage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	p, e := s.leaveView(r.Context(), csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

// leave removes a track from its release after explicit consent. A rejected
// request shows the track as it is now.
func (s *Server) leave(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if rev, err := strconv.Atoi(r.FormValue("revision")); err != nil {
		e = errors.New("invalid track version")
	} else {
		e = s.store.Leave(n, rev)
	}
	if e != nil {
		p, err := s.leaveView(r.Context(), csrf, n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	target := "/releases?notice=" + url.QueryEscape("Track removed from its release. No approved metadata, state, queue or file changed.")
	if release, err := strconv.ParseInt(r.PostFormValue("returnRelease"), 10, 64); err == nil && release > 0 {
		target += fmt.Sprintf("&release=%d#release-%d", release, release)
	}
	http.Redirect(w, r, target, 303)
}

// correctionView shows a release with its latest correction preview. The form
// proposes ordinary preview values, or current approved values for conversions.
func (s *Server) correctionView(csrf string, release int64, proposed map[string]string) (Page, error) {
	c, e := s.store.Correction(release)
	p := Page{Title: "Correct release", CSRF: csrf, Correction: c, Proposed: proposed}
	if p.Proposed == nil {
		p.Proposed = map[string]string{}
		values := c.Current
		if c.Preview != nil && c.Preview.Mode == "" && c.Preview.Conversion == nil && !c.Preview.Pending && !c.Preview.Interrupted {
			values = c.Preview.Tags
		}
		for _, k := range flow.Correctable {
			p.Proposed[k] = strings.Join(values[k], "\n")
		}
	}
	return p, e
}
func releaseReadError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, flow.ErrReleaseNoMembers) {
		http.NotFound(w, r)
		return
	}
	http.Error(w, "Cannot read the release.", http.StatusInternalServerError)
}

func (s *Server) correctionPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := number(r, "release")
	if e != nil {
		http.Error(w, "Choose a release.", 400)
		return
	}
	p, e := s.correctionView(csrf, n, nil)
	if e != nil {
		releaseReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

// previewCorrection saves the proposed values as the release's preview. It
// changes no track.
func (s *Server) previewCorrection(w http.ResponseWriter, r *http.Request, csrf string) {
	if len(r.PostForm["release"]) != 1 || r.URL.Query().Has("release") {
		http.Error(w, "Choose one release. "+releasePreviewWarning, http.StatusBadRequest)
		return
	}
	n, e := number(r, "release")
	if e != nil {
		http.Error(w, "Choose a release. "+releasePreviewWarning, http.StatusBadRequest)
		return
	}
	proposed, tags := map[string]string{}, map[string][]string{}
	for _, k := range flow.Correctable {
		proposed[k] = strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get(k), "\r\n", "\n"))
		tags[k] = strings.Split(proposed[k], "\n")
	}
	if e = s.store.PreviewCorrection(n, tags); e != nil {
		p, err := s.correctionView(csrf, n, proposed)
		if err != nil {
			http.Error(w, "Cannot read the release or confirm that the earlier preview was retired. An earlier preview may remain active; reload before approving.", http.StatusInternalServerError)
			return
		}
		p.Error = e.Error()
		if p.Correction.Preview != nil {
			p.Error += " An earlier preview may remain active. Reload and check it before approving."
			p.Correction.Preview = nil
		}
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/correct?release=%d#preview", n), 303)
}

// applyCorrection approves the preview named in the form after explicit
// consent. The submitted values must be the preview's own.
func (s *Server) applyCorrection(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := number(r, "release")
	if e != nil {
		http.Error(w, "Choose a release.", 400)
		return
	}
	tags := map[string][]string{}
	for _, k := range flow.Correctable {
		tags[k] = r.PostForm[k]
	}
	if preview, err := number(r, "preview"); err != nil {
		e = errors.New("invalid preview version")
	} else {
		e = s.store.ApplyCorrection(n, preview, tags, r.FormValue("note"))
	}
	if e != nil {
		p, err := s.correctionView(csrf, n, nil)
		if err != nil {
			releaseReadError(w, r, err)
			return
		}
		p.Error, p.Note = e.Error(), r.FormValue("note")
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/releases?notice="+url.QueryEscape("Release-wide correction approved. Published members are queued; each published copy stays until its replacement is validated.")+fmt.Sprintf("&release=%d#release-%d", n, n), 303)
}

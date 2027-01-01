package flow

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

type Job struct {
	// AutomaticIdentity records the identity used by active intake for later correction. It grants no tag permission.
	AutomaticIdentity                                          *Identifiers           `json:",omitempty"`
	FieldPolicies                                              map[string]FieldPolicy `json:",omitempty"`
	fieldPolicyEdit                                            bool                   // Set only by explicit local decisions.
	reviewObservation                                          *reviewObservation     // Read-only Review row observation; never saved.
	observedBody                                               string                 // Worker-only exact last committed job bytes.
	reservedFrom                                               string                 // Exact row bytes from which this attempt was reserved.
	CapacityHold                                               bool                   `json:"-"` // Display only; the saved body remains authoritative.
	Damaged                                                    bool                   `json:"-"`
	SearchCandidates                                           []string               `json:"-"` // Display only, in a list: see listedCandidates.
	ID                                                         int64
	Revision                                                   int
	Source, SourceHash, State, Message, Warning, PublishedStem string
	ReviewSteps                                                reviewSteps `json:"-"` // Derived from Message. Older writers reject new job fields.
	Proposed                                                   Metadata
	DraftCoverArt                                              *SelectedCoverArt         `json:",omitempty"`
	CoverArtRefresh                                            *PublishedCoverArtRefresh `json:",omitempty"`
	Approved                                                   *Metadata
	ApprovedSourceHash                                         string
	WrongMatch                                                 bool `json:",omitempty"`
	ApprovalNote                                               string
	Profile                                                    int
	Owned                                                      []OwnedFile
	OwnershipReleases                                          []OwnershipRelease `json:",omitempty"`
	CollisionEvidence                                          *CollisionEvidence `json:",omitempty"`
	Pending                                                    *Journal
	// SkippedSourceHash keeps an explicit skip or cancellation through output
	// holds. Only a new scanned source or a return to review clears it.
	SkippedSourceHash string `json:",omitempty"`
	// Attempt counts worker runs. FullHistory is false for jobs created before
	// history was recorded; their earlier events are unavailable.
	Attempt     int
	FullHistory bool
	Retry       *PublicationRetry `json:",omitempty"`
	// Lookup, Selected and Draft belong to the current source version of a
	// track awaiting its first approval or a different identity; a new source
	// version clears them.
	// Draft holds unapproved manual corrections of core fields; imported tags
	// stay in Proposed and the chosen catalogue evidence in Selected.
	Lookup   *Lookup           `json:",omitempty"`
	Selected *Selection        `json:",omitempty"`
	Draft    map[string]string `json:",omitempty"`
	// RefusedMatch is the newest refused match, and RefusedMatches are the earlier
	// ones, see refusals. The first version of the app knows only the newest.
	RefusedMatches []RefusedMatch `json:",omitempty"`
	RefusedMatch   *RefusedMatch  `json:",omitempty"`
	// CollectionObservation is unapproved wire evidence, never field authority.
	// It stays on this source job across linking and becomes stale if selection changes.
	CollectionObservation    *ITunesCollectionObservation `json:",omitempty"`
	AcceptedITunesEdition    *ITunesEditionEligibility    `json:",omitempty"`
	HistoricalITunesEditions []ITunesEditionEligibility   `json:",omitempty"`
	// DraftTitle is an unapproved title decision. Title is its approved
	// provenance, retained while a changed source awaits an identity decision.
	DraftTitle            *TitleChoice           `json:",omitempty"`
	Title                 *TitleChoice           `json:",omitempty"`
	DraftITunesTitle      *ITunesTitleChoice     `json:",omitempty"`
	ITunesTitle           *ITunesTitleChoice     `json:",omitempty"`
	DraftITunesArtist     *ITunesArtistChoice    `json:",omitempty"`
	ITunesArtist          *ITunesArtistChoice    `json:",omitempty"`
	DraftArtistResolution *ArtistResolution      `json:",omitempty"`
	ArtistResolution      *ArtistResolution      `json:",omitempty"`
	RefreshedArtist       *ArtistRefreshDecision `json:",omitempty"`
	DraftResolution       *TitleResolution       `json:",omitempty"`
	TitleResolution       *TitleResolution       `json:",omitempty"`
	// RefreshedTitleResolution records the last approved priority refresh;
	// TitleResolution remains the historical first-approval identity review.
	RefreshedTitleResolution *TitleResolution `json:",omitempty"`
	// Roles keeps each approved relationship role and its exact evidence.
	Roles map[string]RoleChoice `json:",omitempty"`
	// Work keeps approved direct work text separate from role decisions.
	Work *WorkChoice `json:",omitempty"`
	// Unapproved relationships stay separate from imported and approved metadata.
	RelationshipPreview  *RelationshipPreview  `json:",omitempty"`
	DraftRelationships   *RelationshipDraft    `json:",omitempty"`
	DraftRelease         *ReleaseReuse         `json:",omitempty"`
	AcceptedRelease      *ReleaseReuse         `json:",omitempty"`
	DraftEditionReuse    json.RawMessage       `json:",omitempty"`
	AcceptedEditionReuse *AcceptedEditionReuse `json:",omitempty"`
	RetiredEditionReuse  *AcceptedEditionReuse `json:",omitempty"`
	// DraftNote is the unapproved identity note; Query holds the storefront
	// and search field of the latest lookup attempt. Lookup.Store and
	// Lookup.By instead name the search that returned the kept candidates.
	DraftNote            string                `json:",omitempty"`
	Query                *Query                `json:",omitempty"`
	SearchVariantPreview *SearchVariantPreview `json:",omitempty"`
	SearchVariantRequest *ChineseTitleRequest  `json:",omitempty"`
	SearchAttempt        *TextSearchAttempt    `json:",omitempty"`
	// Duration is the source length in seconds; 0 until measured.
	Duration float64 `json:",omitempty"`
	// FieldSources records where each approved core field came from:
	// iTunes, MusicBrainz, imported, manual or release member. Older records can lack a field's source.
	FieldSources                   map[string]string               `json:",omitempty"`
	ChineseArtistPreview           *ChineseArtistPreview           `json:",omitempty"`
	ChineseArtistRequest           *ChineseTitleRequest            `json:",omitempty"`
	PublishedChineseGenrePreview   *PublishedChineseGenrePreview   `json:",omitempty"`
	PublishedChineseGenreRequest   *ChineseTitleRequest            `json:",omitempty"`
	PublishedChineseGenreHistory   []PublishedChineseGenreDecision `json:",omitempty"`
	ChineseArtistHistory           []ChineseArtistDecision         `json:",omitempty"`
	RetiredImportedArtists         []FirstChineseArtist            `json:",omitempty"`
	DateCorrectionHistory          []TrackCorrection               `json:",omitempty"`
	ChineseTitlePreview            *ChineseTitlePreview            `json:",omitempty"`
	ChineseTitleRequest            *ChineseTitleRequest            `json:",omitempty"`
	ChineseTitleHistory            []ChineseTitleDecision          `json:",omitempty"`
	RetiredImportedTitles          []FirstChineseTitle             `json:",omitempty"`
	ChineseAlbumHistory            []ChineseAlbumDecision          `json:",omitempty"`
	FirstChinesePreview            *FirstChineseTitle              `json:",omitempty"`
	FirstChineseTitle              *FirstChineseTitle              `json:",omitempty"`
	FirstChineseGenre              *FirstChineseGenreBridge        `json:",omitempty"`
	ChineseGenreHistory            []FirstChineseGenreBridge       `json:",omitempty"`
	FirstChineseRequest            *ChineseTitleRequest            `json:",omitempty"`
	FirstChineseArtist             *FirstChineseArtist             `json:",omitempty"`
	FirstChineseArtistPreview      *FirstChineseArtist             `json:",omitempty"`
	FirstChineseArtistRequest      *ChineseTitleRequest            `json:",omitempty"`
	FirstChineseAlbumArtist        *FirstChineseAlbumArtist        `json:",omitempty"`
	FirstChineseAlbumArtistPreview *FirstChineseAlbumArtist        `json:",omitempty"`
	FirstChineseAlbumArtistRequest *ChineseTitleRequest            `json:",omitempty"`
	AcceptedChineseAlbumArtist     *FirstChineseAlbumArtist        `json:",omitempty"`
	HistoricalAlbumArtists         []HistoricalAlbumArtistDecision `json:",omitempty"`
	FirstChineseAlbumTitle         *FirstChineseAlbumTitle         `json:",omitempty"`
	FirstChineseAlbumTitlePreview  *FirstChineseAlbumTitle         `json:",omitempty"`
	FirstChineseAlbumTitleRequest  *ChineseTitleRequest            `json:",omitempty"`
	AcceptedChineseAlbumTitle      *FirstChineseAlbumTitle         `json:",omitempty"`
	HistoricalAlbumTitles          []HistoricalAlbumTitleDecision  `json:",omitempty"`
	// MusicBrainz is the latest check of the imported identifiers for the
	// current source version. Approval keeps it only when the administrator
	// chooses to save it; it never supplies field values.
	MusicBrainz *Evidence `json:",omitempty"`
	// RecordingSearch is unapproved discovery evidence for the current source.
	RecordingSearch *RecordingSearch        `json:",omitempty"`
	LRCLIBSearch    *LRCLIBSearch           `json:",omitempty"`
	LRCLIBLyrics    *LRCLIBLyricPreview     `json:",omitempty"`
	PublishedLRCLIB *PublishedLRCLIBPreview `json:",omitempty"`
	QQMusicSearch   *QQMusicSearch          `json:",omitempty"`
	QQMusicApproval *QQMusicSearch          `json:",omitempty"`
	// AcceptedRecordingIdentity grants exact identity constraints only. Its original
	// evidence source/version never grants completed-import consent to another source.
	AcceptedRecordingIdentity *AcceptedRecordingIdentity `json:",omitempty"`
	DraftRecordingGenre       *RecordingGenreDecision    `json:",omitempty"`
	DraftGenreResolution      *GenreResolution           `json:",omitempty"`
	AcceptedRecordingGenre    *RecordingGenreApproval    `json:",omitempty"`
	HistoricalRecordingGenres []RecordingGenreApproval   `json:",omitempty"`
	AcceptedAlbumTitle        *AlbumTitleChoice          `json:",omitempty"`
	AcceptedReleaseDate       *ReleaseDateChoice         `json:",omitempty"`
	HistoricalReleaseDates    []ReleaseDateChoice        `json:",omitempty"`
	AcceptedAlbumArtist       *ReleaseArtistChoice       `json:",omitempty"`
	// Full first-approval relationship evidence is separate from identity.
	AcceptedRecordingRelationships *AcceptedRecordingRelationships `json:",omitempty"`
	// AcoustID is the latest fingerprint lookup for the current source
	// version, kept with approval only on request like MusicBrainz.
	AcoustID *Fingerprint `json:",omitempty"`
	// Replaces names the published job whose copy, approved metadata and
	// output this job took over by an explicit link; ReplacedBy names that
	// newer job on the replaced one, which owns nothing and does not run
	// while the link remains.
	Replaces   int64 `json:",omitempty"`
	ReplacedBy int64 `json:",omitempty"`
	// LinkPrior is saved atomically with a future link, never reconstructed
	// for older links. Only the exact post-link revisions can be cancelled.
	LinkPrior *LinkPrior `json:",omitempty"`
	// NewIdentity is the source version that the administrator marked as a
	// different recording or edition from the saved approval. Its review
	// starts from that source; the saved approval only describes the
	// published copy until a new approval replaces it.
	NewIdentity string `json:",omitempty"`
	// Refresh is the latest metadata-refresh preview of the published approved
	// source; RefreshNote is the original-credit evidence of the latest
	// applied refresh.
	Refresh     *Refresh `json:",omitempty"`
	RefreshNote string   `json:",omitempty"`
	// ChosenLyrics is the lyric file chosen in the review of the current
	// source version. Approval copies its text into the approved metadata and
	// keeps it as provenance; a new source version clears it.
	ChosenLyrics *LyricChoice `json:",omitempty"`
	// LyricRefresh is the latest lyric-file preview of the published approved
	// source. Applying it saves its text and moves it to ChosenLyrics.
	LyricRefresh *LyricChoice `json:",omitempty"`
	// Instrumental is an explicit decision for the saved approved identity.
	// Missing lyrics never create it; different-identity approval clears it.
	Instrumental *InstrumentalDecision `json:",omitempty"`
	// DraftInstrumental retains an older unapproved decision until explicit discard.
	DraftInstrumental   *InstrumentalDecision `json:",omitempty"`
	DraftDate           *FirstDate            `json:",omitempty"`
	DraftGenre          *FirstGenre           `json:",omitempty"`
	DraftClassification *ClassificationDraft  `json:",omitempty"`
	// Classification is the accepted per-track classification of the saved
	// approved identity. Same-identity approval, rebuild and link keep it;
	// different-identity approval replaces or clears it.
	Classification *ClassificationDraft `json:",omitempty"`
	DraftClassical *ClassicalMapping    `json:",omitempty"`
	Classical      *ClassicalMapping    `json:",omitempty"`
	// Release is the explicit membership of one exact release. A link moves
	// it to the new source; approval of a different identity and a changed
	// source before the first approval remove it.
	Release *Membership `json:",omitempty"`
	// Correction is the evidence of the latest release-wide correction of the
	// approved album values. A same-identity link carries it; approval of a
	// different identity removes it.
	Correction *Correction `json:",omitempty"`
	// TrackCorrections keeps separate independent evidence for each current
	// manual title or artist correction, not the identity approval note.
	TrackCorrections map[string]TrackCorrection `json:",omitempty"`
	// decision, when set, is the history event of a save that changes only a
	// decision, such as release membership, and leaves the job message.
	InitialReview               *InitialReview `json:",omitempty"`
	qqEvidenceSnapshot          string
	qqEvidenceSnapshotKnown     bool
	decision                    string
	discardITunesAlbum          bool
	discardITunesDate           bool
	discardFirstDate            bool
	replaceITunesDateResolution bool
	discardITunesGenre          bool
	genreConversionTransition   bool
	discardRecordingGenre       bool
	replaceGenreResolution      bool
	discardITunesAlbumArtist    bool
	discardITunesEdition        bool
}

// Lookup is the latest metadata search for one source version. A failed
// attempt keeps the earlier candidates and records the failure beside them.
type Lookup struct {
	// Origin and CollectionID name numeric discovery, never title search.
	Origin                            string             `json:",omitempty"`
	CollectionID                      int64              `json:",omitempty"`
	CollectionTitle, CollectionArtist string             `json:",omitempty"`
	CollectionTracks                  int                `json:",omitempty"`
	Integrity                         string             `json:",omitempty"`
	Collection                        *CollectionAttempt `json:",omitempty"`
	CollectionIntegrity               string             `json:",omitempty"`
	// Keep the numeric selection's existing seal outside its removable record.
	CollectionSelectionIntegrity string `json:",omitempty"`
	Number                       int
	SourceHash                   string
	Store, By                    string
	At                           time.Time
	Fresh                        bool
	Variant                      *SearchVariantPreview `json:",omitempty"`
	Candidates                   []Candidate
	Skipped                      int
	HistoryOmitted               int `json:",omitempty"`
	Failure                      string
	FailedAt                     time.Time
	Attempts                     []LookupAttempt `json:",omitempty"`
}

// LookupAttempt records one storefront in an explicitly guided search.
type LookupAttempt struct {
	Store, Status string
}

// Selection is a candidate confirmed against its release lookup. It supplies
// evidence, not edition defaults; title and artist need separate reviews.
type Selection struct {
	// CollectionAlbum is the exact song collectionName before native Album
	// confirmation replaces Album with the collection wrapper's title.
	CollectionAlbum string `json:",omitempty"`
	Origin          string `json:",omitempty"`
	Integrity       string `json:",omitempty"`
	// SearchVariant and SearchResult preserve the exact guided terms and row.
	SearchVariant *SearchVariantPreview `json:",omitempty"`
	SearchResult  *Candidate            `json:",omitempty"`
	Candidate
	AlbumArtist   string
	SourceHash    string
	At            time.Time
	Listed, Total int
	UniqueTrack   bool
}

// Value is a core field in the catalogue evidence, not an outgoing default.
func (s Selection) Value(k string) string {
	position := func(n, total int) string {
		if total >= n {
			return fmt.Sprintf("%d/%d", n, total)
		}
		return fmt.Sprint(n)
	}
	switch k {
	case "TITLE":
		return s.Title
	case "ARTIST":
		return s.Artist
	case "ALBUM":
		return s.Album
	case "ALBUMARTIST":
		return s.AlbumArtist
	case "DISCNUMBER":
		return position(s.Disc, s.Discs)
	case "TRACKNUMBER":
		return position(s.Track, s.Tracks)
	}
	return ""
}

// CanLookup reports whether this job permits a catalogue evidence lookup.
// Approved identities are not refreshed by lookup.
func (j Job) CanLookup() bool {
	return j.State == "review" && j.Fresh() && j.Pending == nil
}

// Fresh reports whether proposals start from the current source: a first
// approval, or a source marked as a different recording or edition.
func (j Job) Fresh() bool {
	return j.Approved == nil || j.NewIdentity == j.SourceHash
}

// SourceChanged reports whether a track with saved metadata awaits review of a
// source version that was never approved: a changed file at its path, or a
// linked source that inherited the approval of the track it replaces.
func (j Job) SourceChanged() bool {
	return j.State == "review" && j.Pending == nil && j.Approved != nil && (j.WrongMatch || j.ApprovedSourceHash != j.SourceHash)
}

// Corrections lists the saved manual corrections of the approved core fields.
func (j Job) Corrections() []string {
	var out []string
	for _, k := range Core {
		if j.Approved != nil && j.FieldSources[k] == "manual" {
			out = append(out, k)
		}
	}
	return out
}

// Is reports whether the selection is this candidate: the same track in the
// same release and storefront.
func (s *Selection) Is(c Candidate) bool {
	return s != nil && s.Store == c.Store && s.CollectionID == c.CollectionID && s.TrackID == c.TrackID
}

// Selection is the chosen candidate for the current source version, if any.
func (j Job) Selection() *Selection {
	if j.Fresh() && j.Selected != nil && j.Selected.SourceHash == j.SourceHash {
		return j.Selected
	}
	return nil
}

// Default is a core field's proposal without manual corrections: saved
// approval unless the review is fresh, then reviewed title/artist choices,
// then the imported tag. A candidate never establishes the imported edition.
func (j Job) Default(k string) string {
	if p := j.FieldPolicies[k]; p.Locked && slices.Contains(Core, k) {
		return p.CoreValue
	}
	if !j.Fresh() {
		return j.Approved.Value(k)
	}
	if d := j.DraftClassical; d != nil && d.Source == j.Source && d.SourceHash == j.SourceHash && (k == "ARTIST" || k == "ALBUMARTIST") {
		return strings.Join(d.Tags[k], "\n")
	}
	if d := j.DraftRelease; d != nil && j.Approved == nil && d.Source == j.Source && d.SourceHash == j.SourceHash && slices.Contains(d.Keys, k) {
		return strings.Join(d.Authority.Suppliers[0].Tags[k], "\n")
	}
	if k == "ALBUMARTIST" && j.Approved == nil {
		if d := j.FirstChineseAlbumArtist; d != nil && d.Preview.Index >= 0 && d.Preview.Index < len(d.Preview.Originals) {
			values := slices.Clone(d.Preview.Originals)
			values[d.Preview.Index] = d.Preview.Converted
			return strings.Join(values, "\n")
		}
		if r := j.ITunesAlbumArtistReview(); r != nil {
			return strings.Join(r.Values, "\n")
		}
		if c := j.RecordingAlbumArtistChoice(); c != nil {
			return strings.Join(c.Values, "\n")
		}
	}
	if k == "ALBUM" && j.Approved == nil {
		if d := j.FirstChineseAlbumTitle; d != nil {
			return d.Preview.Converted
		}
		if r := j.ITunesAlbumReview(); r != nil {
			return r.Value
		}
		if c := j.RecordingAlbumTitleChoice(); c != nil {
			return c.Title
		}
	}
	if k == "TITLE" {
		if d := j.FirstChineseTitle; d != nil {
			return d.Preview.Converted
		}
		if r := j.DraftResolution; r != nil {
			return r.Value
		}
		if t := j.DraftTitle; t != nil && t.Evidence.SourceHash == j.SourceHash {
			return t.Evidence.TrackTitle
		}
		// An iTunes candidate has no verified original-title decision.
		return j.Proposed.Value(k)
	}
	if k == "ARTIST" {
		if d := j.FirstChineseArtist; d != nil {
			values := slices.Clone(d.Preview.Originals)
			if d.Preview.Index >= 0 && d.Preview.Index < len(values) {
				values[d.Preview.Index] = d.Preview.Converted
				return strings.Join(values, "\n")
			}
		}
		if r := j.DraftArtistResolution; r != nil && j.Approved == nil {
			return strings.Join(r.Values, "\n")
		}
		if c := j.DraftITunesArtist; c != nil && c.Selection.SourceHash == j.SourceHash {
			return c.Selection.Artist
		}
		return j.Proposed.Value(k)
	}
	return j.Proposed.Value(k)
}

// Shown is the value offered for review: a manual correction, else the default.
func (j Job) Shown(k string) string {
	if v, ok := j.Draft[k]; ok {
		return v
	}
	return j.Default(k)
}

// NoteField is the form key of the identity note in a submitted draft.
const NoteField = "note"

// setDraft keeps submitted core values that differ from the default as manual
// corrections. A correction submitted unchanged stays, even when a candidate
// now proposes the same value; changing it to the default removes it. The
// submitted note is kept as the unapproved note.
func (j *Job) setDraft(values map[string]string) error {
	if note, ok := values[NoteField]; ok {
		if len(note) > 2000 {
			return errors.New("identity evidence can have up to 2000 characters")
		}
		j.DraftNote = note
	}
	tags := map[string][]string{}
	for _, k := range Core {
		if v, ok := values[k]; ok {
			tags[k] = strings.Split(v, "\n")
		}
	}
	if e := validateTags(tags); e != nil {
		return e
	}
	for _, k := range Core {
		v, ok := values[k]
		old, drafted := j.Draft[k]
		switch {
		case !ok:
		case drafted && v == old:
		// Preserve an explicitly cleared title when Review offers the filename for an untagged source.
		case v == j.Default(k) && !(k == "TITLE" && v == "" && j.CanLookup()):
			delete(j.Draft, k)
		default:
			if j.Draft == nil {
				j.Draft = map[string]string{}
			}
			j.Draft[k] = v
		}
	}
	return nil
}

// Event is one saved job state from the durable history.
type Event struct {
	Time           time.Time
	Attempt        int
	State, Message string
	Profile        int
	SourceHash     string
	Outputs        []string
}

const maxEventMessage = 4096

// Saved metadata can remain available for corrections without authorizing a
// different source. Missing source-version evidence never grants permission.
func (j *Job) requireSourceApproval() error {
	if !j.WrongMatch && j.Approved != nil && j.ApprovedSourceHash != "" && j.ApprovedSourceHash == j.SourceHash {
		return nil
	}
	j.State = "review"
	j.Message = "The current source has no saved approval. Review it and explicitly approve before processing."
	if j.Pending != nil {
		j.State = "held"
		j.Message = "Publication has no matching approved source version. Files and journal are retained for manual recovery."
	}
	return errors.New(j.Message)
}

var defaultPriorityOrder = []string{"iTunes", "MusicBrainz", "QQ Music", "NetEase", "Cover Art Archive", "LRCLIB"}

type Settings struct {
	Profile       int
	Paused        bool
	Priority      []string
	PriorityEpoch uint64
	SettingsEpoch uint64
}
type Store struct {
	startupDone           chan struct{}
	startupErr            error // Published before startupDone closes.
	mu                    sync.Mutex
	automationDispatch    sync.RWMutex
	autoMatchJob          int64
	autoMatchCancel       context.CancelFunc
	autoMatchWake         chan struct{}
	autoMatchSearch       func(context.Context, Job) (AutoMatchResult, error)
	autoMatchCursor       int64
	autoMatchNew          int     // tracks that the matcher took since the last saved match
	autoMatchChanged      bool    // a list saw a file with another state than at its search
	autoMatchRechecks     []int64 // tracks whose content the matcher compares with their saved search
	scanMu                sync.Mutex
	retryFailedMu         sync.Mutex             // Admits one RetryFailed at a time.
	service               context.Context        // Ends when Run must stop; nil before Run; protected by mu.
	scanStoppedAt         string                 // Last file where a stopped pass kept the cursor, protected by scanMu.
	refused               map[string]refusedFile // Refused sources by path, protected by scanMu.
	scanWake              chan struct{}          // Wakes scheduled discovery after a scan intent acknowledgement.
	activeScanIntent      atomic.Int64           // Intent of the scan copy that this process is inspecting now.
	lidarrInspections     map[int64]bool         // Active report IDs, protected by mu.
	discovery             Discovery
	scanning              bool   // An admitted discovery pass is in progress.
	jobsGeneration        uint64 // Advances when discovery or processing can have changed the Jobs list.
	db                    *sql.DB
	scanRecoveryDB        *sql.DB
	input, output         *os.Root
	inputAnchor           *os.File // Retained before access loss for confined source audit witnesses.
	InputPath, OutputPath string
	locks                 []*os.File
	settings              Settings
	queued                map[int64]queuedJob           // Derived selection data for queued rows; protected by mu.
	processing            map[int64]processingStage     // Live worker attempts and stages; protected by mu, never saved.
	retryAttempts         map[int64]*publicationAttempt // Last committed retry, to link live waiters to its next attempt.
	// LRCLIB and Cover Art Archive hold the store lock from their final
	// review check until response headers arrive.
	Catalogue   *ITunes
	MusicBrainz *MusicBrainz
	LRCLIB      *LRCLIB
	QQMusic     *QQMusic
	coverArt    *coverArtArchive
	AcoustID    *AcoustID
	// LidarrQueue is nil when the queue check is not set up.
	LidarrQueue *LidarrQueue
	// slots admits at most two on-request metadata jobs at once, whichever
	// provider they ask, so concurrent requests cannot fill staging, exhaust
	// processes or queue unbounded provider work.
	slots chan struct{}
	// dryRunReads remembers the sources that the dry run read. Only EvaluateAutomation uses it.
	dryRunReads    map[string]earlyHash
	dateRequests   map[int64]int64
	albumRequests  map[int64]int64
	databaseFailed atomic.Bool
}

func sqliteDSN(filename string, busyMillis int, setWAL bool) string {
	u := url.URL{Scheme: "file", Path: filename}
	q := u.Query()
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyMillis))
	q.Add("_pragma", "synchronous(FULL)")
	if setWAL {
		q.Add("_pragma", "journal_mode(WAL)")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func Open(data, input, output string) (*Store, error) {
	return openStore(data, input, output, false, nil)
}

// OpenForRecovery makes scan recovery available while startup output checks run.
// All service entry points must reject work until StartupValidationError is nil.
func OpenForRecovery(data, input, output string) (*Store, error) {
	return openStore(data, input, output, true, nil)
}

// OpenWhenReady calls admit after root separation is checked and before any
// storage writes. It returns only after startup validation has completed.
func OpenWhenReady(data, input, output string, admit func() error) (*Store, error) {
	return openStoreGuarded(data, input, output, false, nil, admit)
}

func openStore(data, input, output string, asynchronous bool, beforeValidation func() error) (*Store, error) {
	return openStoreGuarded(data, input, output, asynchronous, beforeValidation, nil)
}

var scanStartupStaging = (*Store).ScanStaging

// databaseFormat changes with every change to a table or a saved record. Music
// Flow has no conversion: another number means a new database.
const databaseFormat = 1

// refuseOtherDatabase reads the format through a read-only connection. A normal
// connection writes: it sets the journal mode and merges the -wal file.
func refuseOtherDatabase(filename string) error {
	dsn := url.URL{Scheme: "file", Path: filename, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil
	}
	defer db.Close()
	format, tables, err := readDatabaseFormat(db)
	if err != nil {
		return nil // No database yet, or a fault that the normal connection reports.
	}
	return checkDatabaseFormat(format, tables)
}

func readDatabaseFormat(db *sql.DB) (format, tables int, err error) {
	err = db.QueryRow("SELECT user_version, (SELECT count(*) FROM sqlite_schema) FROM pragma_user_version").Scan(&format, &tables)
	return format, tables, err
}

func checkDatabaseFormat(format, tables int) error {
	if format != databaseFormat && tables != 0 {
		return fmt.Errorf("the saved database comes from another version of Music Flow (format %d, this version needs %d), and Music Flow does not convert databases. Stop the service, keep the data folder and the output folder together as a backup, and start the service with an empty data folder and an empty output folder", format, databaseFormat)
	}
	return nil
}

func openStoreGuarded(data, input, output string, asynchronous bool, beforeValidation, admit func() error) (_ *Store, err error) {
	log.Print("private staging has not yet been checked; leftovers may exist. Stop the service before inspection. Do not remove publication staging; it may contain journal or retained evidence.")
	paths := []string{data, input, output}
	for i, p := range paths {
		a, e := filepath.Abs(p)
		if e != nil {
			return nil, e
		}
		a, e = resolveRoot(a)
		if e != nil {
			return nil, e
		}
		paths[i] = a
	}
	for i, a := range paths {
		for k, b := range paths {
			rel, e := filepath.Rel(b, a)
			if i != k && e == nil && filepath.IsLocal(rel) {
				return nil, errors.New("data, input and output roots must be separate, not nested")
			}
		}
	}
	s := &Store{InputPath: paths[1], OutputPath: paths[2], settings: Settings{Priority: slices.Clone(defaultPriorityOrder)}, scanWake: make(chan struct{}, 1), autoMatchWake: make(chan struct{}, 1)}
	fail := func(e error) (*Store, error) { s.Close(); return nil, e }
	var e error
	s.input, e = os.OpenRoot(paths[1])
	if e != nil {
		return fail(e)
	}
	if e = checkSafeOpen(s.input); e != nil {
		return fail(e)
	}
	s.inputAnchor, e = openConfined(s.input, ".", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
	if e != nil {
		return fail(fmt.Errorf("anchor input root: %w", e))
	}
	if admit != nil {
		if e := admit(); e != nil {
			return fail(e)
		}
	}
	for _, p := range []string{paths[0], paths[2]} {
		if e := os.MkdirAll(p, 0750); e != nil {
			return fail(e)
		}
	}
	for _, p := range []string{paths[0], paths[2]} {
		f, e := os.OpenFile(filepath.Join(p, ".music-flow.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if e != nil {
			return fail(e)
		}
		s.locks = append(s.locks, f)
		if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
			return fail(errors.New("another process owns the data or output root"))
		}
	}
	s.output, e = os.OpenRoot(paths[2])
	if e != nil {
		return fail(e)
	}
	// Report before opening the database so a database failure cannot hide it.
	staging := scanStartupStaging(s)
	log.Printf("private staging check: %d scan-*, check-*, lookup-* or fingerprint-* names found; %d job-* names found; incomplete: %t. Entries may be active, held, archived or left over; ownership is unknown. No matching names do not prove staging is clear; renamed or unidentified leftovers may exist. Stop the service before inspection. After recovery, startup removes each superseded job-* folder: a folder of a published job that no pending or archived journal names and that holds only regular source.* copies with the approved source hash and unfinished conversions. Startup also removes each recorded private copy that still repeats its source; the next lines name what it removed or kept. Do not remove publication staging; it may contain journal or retained evidence.", staging.Matches, staging.Publication, staging.Incomplete)
	if e = refuseOtherDatabase(filepath.Join(paths[0], "music-flow.sqlite")); e != nil {
		return fail(e)
	}
	s.db, e = sql.Open("sqlite", sqliteDSN(filepath.Join(paths[0], "music-flow.sqlite"), 5000, true))
	if e != nil {
		return fail(e)
	}
	// Provider cache and cooldown writes also use this connection, outside mu.
	s.db.SetMaxOpenConns(1)
	s.Catalogue = newITunes(s.db)
	s.MusicBrainz = newMusicBrainz(s.db)
	s.LRCLIB = newLRCLIB(s.db)
	s.QQMusic = newQQMusic(s.db)
	s.coverArt = newCoverArtArchive(s.db)
	s.AcoustID, s.slots = newAcoustID(), make(chan struct{}, 2)
	format, tables, e := readDatabaseFormat(s.db)
	if e == nil {
		e = checkDatabaseFormat(format, tables)
	}
	if e == nil && format != databaseFormat {
		// Before the first table: an interrupted creation then continues at the next start.
		_, e = s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", databaseFormat))
	}
	if e != nil {
		return fail(e)
	}
	_, e = s.db.Exec(`
 CREATE TABLE IF NOT EXISTS jobs(id INTEGER PRIMARY KEY, source TEXT NOT NULL UNIQUE, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS job_changes(id INTEGER PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS edition_capacity_holds(job INTEGER PRIMARY KEY, body_hash TEXT NOT NULL, cause TEXT NOT NULL DEFAULT '');
` + jobStateIndex + `;
` + jobChangeTriggers + `
 CREATE TABLE IF NOT EXISTS discovery(id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS lidarr_hints(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT NOT NULL UNIQUE, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS lidarr_receipt(id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS settings(id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS history` + historyColumns + `;
 CREATE INDEX IF NOT EXISTS history_job ON history(job, id);
 CREATE TABLE IF NOT EXISTS journal_archives(id INTEGER PRIMARY KEY, job INTEGER NOT NULL, revision INTEGER NOT NULL,
  directory TEXT NOT NULL UNIQUE, at TEXT NOT NULL, prohibited TEXT NOT NULL, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS lyric_policy_confirmations(id INTEGER PRIMARY KEY, job INTEGER NOT NULL, revision INTEGER NOT NULL,
  at TEXT NOT NULL, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS instrumental_withdrawals(id INTEGER PRIMARY KEY, job INTEGER NOT NULL, revision INTEGER NOT NULL,
  at TEXT NOT NULL, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS itunes_cache(key TEXT PRIMARY KEY, at INTEGER NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS musicbrainz_cache(key TEXT PRIMARY KEY, at INTEGER NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS cover_art_cache(key TEXT PRIMARY KEY, at INTEGER NOT NULL, body BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS selected_cover_art(id INTEGER PRIMARY KEY AUTOINCREMENT, job INTEGER NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS lrclib_cache(key TEXT PRIMARY KEY, at INTEGER NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS qq_music_cooldown(id INTEGER PRIMARY KEY CHECK(id=1), until TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS lrclib_cooldown(id INTEGER PRIMARY KEY CHECK(id=1), until TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS cover_art_cooldown(id INTEGER PRIMARY KEY CHECK(id=1), until TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS provider_cooldown_recoveries(id INTEGER PRIMARY KEY, provider TEXT NOT NULL, at TEXT NOT NULL,
  observed TEXT NOT NULL, until TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS releases(id INTEGER PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS release_layouts(release INTEGER PRIMARY KEY REFERENCES releases(id), body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS release_composers(release INTEGER PRIMARY KEY REFERENCES releases(id), body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS initial_previews(id INTEGER PRIMARY KEY AUTOINCREMENT, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS chinese_album_snapshots(id INTEGER PRIMARY KEY, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS release_previews(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_previews_release ON release_previews(release);
 CREATE TABLE IF NOT EXISTS release_date_observations(release INTEGER PRIMARY KEY, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS release_date_application_previews(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL UNIQUE, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS release_date_applications(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_date_applications_release ON release_date_applications(release);
 CREATE TABLE IF NOT EXISTS release_album_observations(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_observations_release ON release_album_observations(release);
 CREATE TABLE IF NOT EXISTS release_itunes_album_observations(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_itunes_album_observations_release ON release_itunes_album_observations(release);
 CREATE TABLE IF NOT EXISTS release_itunes_artist_observations(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_itunes_artist_observations_release ON release_itunes_artist_observations(release);
 CREATE TABLE IF NOT EXISTS release_itunes_artist_reviews(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL, applied TEXT);
 CREATE INDEX IF NOT EXISTS release_itunes_artist_reviews_release ON release_itunes_artist_reviews(release);
 CREATE TABLE IF NOT EXISTS release_itunes_album_previews(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_itunes_album_previews_release ON release_itunes_album_previews(release);
 CREATE TABLE IF NOT EXISTS release_itunes_album_applications(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_itunes_album_applications_release ON release_itunes_album_applications(release);
 CREATE TABLE IF NOT EXISTS release_album_fallback_observations(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_fallback_observations_release ON release_album_fallback_observations(release);
 CREATE TABLE IF NOT EXISTS release_album_fallback_previews(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_fallback_previews_release ON release_album_fallback_previews(release);
 CREATE TABLE IF NOT EXISTS release_album_fallback_applications(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_fallback_applications_release ON release_album_fallback_applications(release);
 CREATE TABLE IF NOT EXISTS release_album_previews(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_previews_release ON release_album_previews(release);
 CREATE TABLE IF NOT EXISTS release_album_applications(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_applications_release ON release_album_applications(release);
 CREATE TABLE IF NOT EXISTS release_album_artist_previews(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_artist_previews_release ON release_album_artist_previews(release);
 CREATE TABLE IF NOT EXISTS release_album_artist_applications(id INTEGER PRIMARY KEY AUTOINCREMENT, release INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_album_artist_applications_release ON release_album_artist_applications(release);
 CREATE TABLE IF NOT EXISTS saved_manual_reviews(lifetime INTEGER NOT NULL, source_hash TEXT NOT NULL, revision INTEGER NOT NULL, body BLOB NOT NULL, PRIMARY KEY(lifetime,source_hash));
 CREATE TABLE IF NOT EXISTS damaged_manual_reviews(lifetime INTEGER NOT NULL, source_hash TEXT NOT NULL, revision INTEGER NOT NULL, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS file_witness(root TEXT NOT NULL, path TEXT NOT NULL, dev INTEGER NOT NULL, ino INTEGER NOT NULL, size INTEGER NOT NULL, mtime_ns INTEGER NOT NULL, ctime_ns INTEGER NOT NULL, hash TEXT NOT NULL, PRIMARY KEY(root, path));`)
	if e != nil {
		return fail(e)
	}
	// Earlier versions kept every damaged review. Keep the most recent for each track.
	if _, e = s.db.Exec(`DELETE FROM damaged_manual_reviews WHERE rowid IN (
 SELECT id FROM (SELECT rowid AS id, row_number() OVER (PARTITION BY lifetime ORDER BY rowid DESC) AS position
 FROM damaged_manual_reviews) WHERE position>?)`, damagedManualReviewLimit); e != nil {
		return fail(e)
	}
	if _, e = s.db.Exec(reviewListSchema); e != nil {
		return fail(e)
	}
	if _, e = s.db.Exec(autoMatchSchema + staleSongs); e != nil {
		return fail(e)
	}
	if _, e = s.db.Exec(correctionLedgerSchema); e != nil {
		return fail(e)
	}
	if _, e = s.db.Exec(trackVersionSchema); e != nil {
		return fail(e)
	}
	if _, e = s.db.Exec(automationPolicySchema); e != nil {
		return fail(e)
	}
	if _, e = s.db.Exec(automationDryRunSchema); e != nil {
		return fail(e)
	}
	if _, e = s.db.Exec(publicationGuardSchema + privateCopySchema + scanRefusalSchema); e != nil {
		return fail(e)
	}
	if e = s.createScanIntentTables(); e != nil {
		return fail(e)
	}
	if e = s.createLidarrRecoveryTables(); e != nil {
		return fail(e)
	}
	if e = s.openScanRecoveryDB(filepath.Join(paths[0], "music-flow.sqlite")); e != nil {
		return fail(e)
	}
	var raw string
	e = s.db.QueryRow("SELECT body FROM settings WHERE id=1").Scan(&raw)
	if e == nil {
		if e = json.Unmarshal([]byte(raw), &s.settings); e != nil {
			return fail(e)
		}
	} else if !errors.Is(e, sql.ErrNoRows) {
		return fail(e)
	}
	if e = s.loadDiscovery(); e != nil {
		return fail(e)
	}
	s.startupDone = make(chan struct{})
	validate := func() {
		if beforeValidation != nil {
			s.startupErr = beforeValidation()
		}
		if s.startupErr == nil {
			s.startupErr = s.validateStagingRoots()
		}
		if s.startupErr == nil {
			// Validate every job before other recovery writes. Recovery saves
			// leave queue markers for the first worker poll.
			s.startupErr = s.initializeQueue()
		}
		if s.startupErr == nil {
			s.startupErr = s.interruptAlbumPreviews()
		}
		if s.startupErr == nil {
			s.startupErr = s.recoverStartupJobs()
		}
		if s.startupErr == nil {
			s.startupErr = s.removeInterruptedCopies()
		}
		if s.startupErr == nil {
			s.removeSupersededStaging(0)
		}
		close(s.startupDone)
	}
	if asynchronous {
		go validate()
	} else {
		validate()
		if s.startupErr != nil {
			return fail(s.startupErr)
		}
	}

	return s, nil
}

func (s *Store) validateStagingRoots() error {
	for _, p := range []string{".staging", "library"} {
		mode := fs.FileMode(0755)
		if p == ".staging" {
			mode = 0700
		}
		if e := s.output.MkdirAll(p, mode); e != nil {
			return e
		}
		info, e := s.output.Lstat(p)
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("staging and library must be real directories")
		}
	}
	a, e := s.output.Stat(".staging")
	if e != nil {
		return e
	}
	b, e := s.output.Stat("library")
	if e != nil {
		return e
	}
	if a.Sys().(*syscall.Stat_t).Dev != b.Sys().(*syscall.Stat_t).Dev {
		return errors.New("staging and library must share one filesystem")
	}
	return nil
}

func (s *Store) recoverStartupJobs() error {
	var raw string
	var e error
	// Read one row at a time in the same order. Scan closes each cursor before
	// save needs the single connection. Use the row key, not the decoded ID.
	query := "SELECT id, body, (SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs ORDER BY id DESC LIMIT 1"
	var args []any
	witnessRows := &statWitness{db: s.db, batch: true}
	witness := context.WithValue(context.Background(), statWitnessKey{}, witnessRows)
	for {
		var id int64
		var hold sql.NullString
		e = s.db.QueryRow(query, args...).Scan(&id, &raw, &hold)
		if errors.Is(e, sql.ErrNoRows) {
			break
		}
		if e != nil {
			return e
		}
		query, args = "SELECT id, body, (SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs WHERE id < ? ORDER BY id DESC LIMIT 1", []any{id}
		if hold.Valid {
			continue
		}
		var j Job
		if e = unmarshalJob([]byte(raw), &j); e != nil {
			return e
		}
		if j.ID != id {
			continue // A save would replace another song. The worker holds this record.
		}
		original := j
		capacityHeld := false
		recoverySave := func() error {
			err := s.save(&j)
			if err == nil {
				original = j
				return s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw)
			}
			if !requiresEditionHold(err) {
				return err
			}
			var failure error
			if j.State == "held" && j.Message != original.Message {
				failure = errors.New(j.Message)
			}
			failure = editionHoldReason(err, failure)
			err = s.holdCurrentEditionCapacity(original, raw, failure)
			capacityHeld = err == nil
			return err
		}
		// Older skipped records still name the skipped source. An older hold
		// does not establish a skip, and a journal must keep its recovery path.
		if j.State == "skipped" && j.Pending == nil && j.SkippedSourceHash == "" && j.SourceHash != "" {
			j.SkippedSourceHash = j.SourceHash
			if e = recoverySave(); e != nil {
				return e
			}
			if capacityHeld {
				continue
			}
		}
		if j.State == "published" || j.State == "skipped" {
			if err := checkOwnedContext(witness, s.output, j.Owned); err != nil {
				j.State = "held"
				j.Message = err.Error()
				if e = recoverySave(); e != nil {
					return e
				}
			}
		}
		if j.State == "active" {
			j.State = "queued"
			j.Message = "Recovered after interruption; saved approval is unchanged."
			if e = recoverySave(); e != nil {
				return e
			}
		}
	}
	witnessRows.flush()
	return nil
}

// StartupValidationError fails closed until startup recovery succeeds.
func (s *Store) StartupValidationError() error {
	if s.startupDone == nil {
		return nil
	}
	select {
	case <-s.startupDone:
		if s.startupErr != nil {
			return fmt.Errorf("startup validation failed: %w", s.startupErr)
		}
		return nil
	default:
		return errors.New("startup validation is still running; retry shortly")
	}
}

func (s *Store) awaitStartup(ctx context.Context) bool {
	if s.startupDone == nil {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-s.startupDone:
	}
	if s.startupErr != nil {
		<-ctx.Done()
		return false
	}
	return true
}

// Resolve existing parents before creating anything, so invalid roots cannot
// create an output directory inside the read-only source tree.
func resolveRoot(p string) (string, error) {
	resolved, e := filepath.EvalSymlinks(p)
	if e == nil {
		return resolved, nil
	}
	if !errors.Is(e, fs.ErrNotExist) {
		return "", e
	}
	parent, e := resolveRoot(filepath.Dir(p))
	if e != nil {
		return "", e
	}
	return filepath.Join(parent, filepath.Base(p)), nil
}

func (s *Store) Close() {
	if s.startupDone != nil {
		<-s.startupDone
	}
	if s.scanRecoveryDB != nil {
		s.scanRecoveryDB.Close()
	}
	if s.db != nil {
		s.db.Close()
	}
	if s.inputAnchor != nil {
		s.inputAnchor.Close()
	}
	if s.input != nil {
		s.input.Close()
	}
	if s.output != nil {
		s.output.Close()
	}
	for _, f := range s.locks {
		f.Close()
	}
}

// save stores the jobs and appends their history events in one transaction,
// so a state change never commits without its event or the other jobs, and a
// failed history write fails the save like any other database error.
func (s *Store) save(jobs ...*Job) error { return s.update(nil, jobs...) }

// saveIfBody acquires SQLite's writer lock and refuses to replace a job if
// its source or saved bytes changed since the review check.
func (s *Store) saveIfBody(j *Job, body string) error {
	return s.update(func(tx *sql.Tx) error {
		// Match the store's existing writer-lock convention without firing a
		// job update trigger before the actual save.
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		var source, current sql.NullString
		err := tx.QueryRow(`SELECT CASE WHEN octet_length(source) = ? THEN source END,
			CASE WHEN octet_length(body) = ? THEN body END FROM jobs WHERE id=?`, len(j.Source), len(body), j.ID).Scan(&source, &current)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (!source.Valid || !current.Valid || source.String != j.Source || current.String != body) {
			return errors.New("the review changed; reload and try again")
		}
		return err
	}, j)
}

// update runs first, if set, then saves the jobs, in one transaction.
func (s *Store) update(first func(*sql.Tx) error, jobs ...*Job) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if first != nil {
		if e = first(tx); e != nil {
			return e
		}
	}
	if e = saveJobs(tx, jobs...); e != nil {
		return e
	}
	return tx.Commit()
}

// jobForSave applies the stored revision and review changes to a value copy.
// Keep it free of mutations through pointers, maps or slices: initial admission
// uses the same transformation without changing its retained snapshots.
func jobForSave(j Job) Job {
	j.fieldPolicyEdit = false
	if j.Approved != nil {
		j.ReviewSteps = reviewSteps{}
	} else if j.State == "review" || j.State == "skipped" {
		j.Message = j.ReviewSteps.withResult(j.Message)
	}
	// Keep a changed imported review visible, but never revive it if a later
	// edit restores an earlier identity, source, value or provider decision.
	if d := j.FirstChineseAlbumTitle; d != nil && d.Imported != nil && !d.Imported.Stale && d.Imported.check(j, d.Preview) != nil {
		decision := *d
		imported := *d.Imported
		imported.Stale = true
		imported.Seal = imported.reference()
		decision.Imported = &imported
		j.FirstChineseAlbumTitle = &decision
	}
	j.Revision++
	if j.Query == nil {
		j.SearchAttempt = nil
	}
	if j.SearchVariantPreview != nil && j.SearchVariantPreview.Revision != j.Revision {
		j.SearchVariantPreview = nil
	}
	if j.SearchVariantRequest != nil && j.SearchVariantRequest.Revision != j.Revision {
		j.SearchVariantRequest = nil
	}
	if j.InitialReview != nil && j.InitialReview.Revision != j.Revision {
		// Older batch reviews stored batch evidence in the ordinary draft note.
		if j.LegacyBatchDraftNote() {
			j.DraftNote = ""
		}
		j.InitialReview = nil
	}
	if j.FirstChinesePreview != nil && j.FirstChinesePreview.Preview.Revision != j.Revision {
		p := j.FirstChinesePreview
		if p.Imported == nil || slices.ContainsFunc(j.RetiredImportedTitles, func(d FirstChineseTitle) bool { return reflect.DeepEqual(d, *p) }) {
			j.FirstChinesePreview = nil
		} else if len(j.RetiredImportedTitles) < maxChineseTitleHistory {
			j.RetiredImportedTitles = append(slices.Clone(j.RetiredImportedTitles), *p)
			j.FirstChinesePreview = nil
		}
	}
	if j.FirstChineseRequest != nil && j.FirstChineseRequest.Revision != j.Revision {
		j.FirstChineseRequest = nil
	}
	if j.FirstChineseArtistPreview != nil && j.FirstChineseArtistPreview.Preview.Revision != j.Revision {
		p := j.FirstChineseArtistPreview
		if p.ImportedCredit == nil || slices.ContainsFunc(j.RetiredImportedArtists, func(d FirstChineseArtist) bool { return reflect.DeepEqual(d, *p) }) {
			j.FirstChineseArtistPreview = nil
		} else if len(j.RetiredImportedArtists) < maxChineseTitleHistory {
			j.RetiredImportedArtists = append(slices.Clone(j.RetiredImportedArtists), *p)
			j.FirstChineseArtistPreview = nil
		}
	}
	if j.FirstChineseAlbumArtistPreview != nil && j.FirstChineseAlbumArtistPreview.Preview.Revision != j.Revision {
		j.FirstChineseAlbumArtistPreview = nil
	}
	if j.FirstChineseAlbumArtistRequest != nil && j.FirstChineseAlbumArtistRequest.Revision != j.Revision {
		j.FirstChineseAlbumArtistRequest = nil
	}
	if d := j.FirstChineseAlbumTitlePreview; d != nil && d.Preview.Revision != j.Revision {
		// Keep the preview in the value copy if history is full; saveJobs refuses it.
		if j.retainUnapprovedImportedAlbumTitle(d) == nil {
			j.FirstChineseAlbumTitlePreview = nil
		}
	}
	if j.FirstChineseAlbumTitleRequest != nil && j.FirstChineseAlbumTitleRequest.Revision != j.Revision {
		j.FirstChineseAlbumTitleRequest = nil
	}
	if j.FirstChineseArtistRequest != nil && j.FirstChineseArtistRequest.Revision != j.Revision {
		j.FirstChineseArtistRequest = nil
	}
	if j.PublishedChineseGenrePreview != nil && j.PublishedChineseGenrePreview.Revision != j.Revision {
		j.PublishedChineseGenrePreview = nil
	}
	if j.PublishedChineseGenreRequest != nil && j.PublishedChineseGenreRequest.Revision != j.Revision {
		j.PublishedChineseGenreRequest = nil
	}
	if j.ChineseArtistPreview != nil && j.ChineseArtistPreview.Revision != j.Revision {
		j.ChineseArtistPreview = nil
	}
	if j.ChineseArtistRequest != nil && j.ChineseArtistRequest.Revision != j.Revision {
		j.ChineseArtistRequest = nil
	}
	if j.ChineseTitlePreview != nil && j.ChineseTitlePreview.Revision != j.Revision {
		j.ChineseTitlePreview = nil
	}
	if j.ChineseTitleRequest != nil && j.ChineseTitleRequest.Revision != j.Revision {
		j.ChineseTitleRequest = nil
	}
	return j
}

// checkPreviewRetirement refuses a save when a stale imported preview cannot fit in history.
func checkPreviewRetirement(j Job) error {
	projected := jobForSave(j)
	if p := projected.FirstChinesePreview; p != nil && p.Imported != nil && p.Preview.Revision != projected.Revision {
		return errors.New("imported title evidence history is full")
	}
	if p := projected.FirstChineseArtistPreview; p != nil && p.ImportedCredit != nil && p.Preview.Revision != projected.Revision {
		return errors.New("imported artist evidence history is full")
	}
	return nil
}

// guardJobSaves runs the save guards in their precedence order.
func guardJobSaves(tx *sql.Tx, jobs ...*Job) error {
	return checkJobSaveGuards(tx, correctionNoteCapture(tx), jobs...)
}

func checkJobSaveGuards(tx holdQuery, captureCorrection func(Job) error, jobs ...*Job) error {
	for _, j := range jobs {
		if err := j.checkLockedMetadata(); err != nil {
			return err
		}
		if err := checkPreviewRetirement(*j); err != nil {
			return err
		}
	}
	if err := guardDuplicateJournal(tx, jobs...); err != nil {
		return err
	}
	if err := guardImportedAlbumArtistSaves(tx, jobs...); err != nil {
		return err
	}
	if err := checkEditionSaveGuards(tx, captureCorrection, jobs...); err != nil {
		return err
	}
	return guardClassicalSave(tx, jobs...)
}

func prepareJobSave(j Job) (Job, []byte, error) {
	j = jobForSave(j)
	if d := j.FirstChineseAlbumTitlePreview; d != nil && d.Imported != nil && d.Preview.Revision != j.Revision {
		return j, nil, errImportedAlbumHistoryFull
	}
	b, err := json.Marshal(&j)
	return j, b, err
}

func checkJobSaveSize(j Job, body []byte) error {
	if len(body) > MaxInitialRecordBytes && (hasSearchVariantEvidence(j) || hasRecordingEvidence(j) || len(j.RetiredImportedArtists) != 0) {
		return errSearchVariantCapacity
	}
	return nil
}

// saveJobs is the transaction-local save path, including review invalidation
// and History. The caller must roll back the whole transaction on failure.
func saveJobs(tx *sql.Tx, jobs ...*Job) error {
	// Capture any displaced release correction from the stored row while the
	// writer lock protects both the read and the subsequent job save.
	if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
		return err
	}
	if err := guardJobSaves(tx, jobs...); err != nil {
		return err
	}
	for _, j := range jobs {
		isNew := j.ID == 0
		if isNew {
			res, e := tx.Exec("INSERT INTO jobs(source,body) VALUES(?, '{}')", j.Source)
			if e != nil {
				return e
			}
			j.ID, e = res.LastInsertId()
			if e != nil {
				return e
			}
			j.FullHistory = true
			if hasEditionRecord(*j) || hasRecordingEvidence(*j) {
				if e = checkEditionSaveSize(*j); e != nil {
					return e
				}
			}
		}
		next, b, e := prepareJobSave(*j)
		*j = next
		if e != nil {
			return e
		}
		// An unchanged live journal is evidence. Preserve its original JSON
		// bytes across decisions, retries and held-state saves.
		if j.Pending != nil {
			var body string
			if e = tx.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); e != nil {
				return e
			}
			var fields map[string]json.RawMessage
			if e = json.Unmarshal([]byte(body), &fields); e != nil {
				return e
			}
			for key, raw := range fields {
				if !strings.EqualFold(key, "Pending") {
					continue
				}
				var previous *Journal
				if e = json.Unmarshal(raw, &previous); e != nil {
					return e
				}
				if reflect.DeepEqual(previous, j.Pending) {
					start, end, err := journalJSONRange(string(b))
					if err != nil {
						return err
					}
					b = append(append(append([]byte(nil), b[:start]...), raw...), b[end:]...)
				}
				break
			}
		}
		// Check actual search fields, including saved link reviews, without
		// treating unrelated metadata keys as search evidence.
		if e = checkJobSaveSize(*j, b); e != nil {
			return e
		}
		if e = recordTrackVersion(tx, *j, isNew); e != nil {
			return e
		}
		// A source link can be cancelled. Only an approval of the current
		// source ends its first review. Keep cleanup in the approval transaction.
		if j.State == "queued" && j.Approved != nil && j.ApprovedSourceHash != "" && j.ApprovedSourceHash == j.SourceHash {
			if _, e = tx.Exec("DELETE FROM saved_manual_reviews WHERE lifetime=(SELECT id FROM job_lifetimes WHERE job=?)", j.ID); e != nil {
				return e
			}
		}
		if _, e = tx.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); e != nil {
			return e
		}
		// A matching hold was refused above. Any remaining hold describes an
		// older body and is superseded only with this successful save.
		if _, e = tx.Exec("DELETE FROM edition_capacity_holds WHERE job=?", j.ID); e != nil {
			return e
		}
		if e = record(tx, j); e != nil {
			return e
		}
		if e = j.captureQQEvidence(); e != nil {
			return e
		}
	}
	return nil
}

// record appends the saved state with bounded text. Approval notes and tag
// values are not recorded. A save that repeats the previous event, such as a
// rescan of an unchanged hold, adds nothing.
func record(tx *sql.Tx, j *Job) error {
	message := cmp.Or(j.decision, j.Message)
	if len(message) > maxEventMessage {
		message = strings.ToValidUTF8(message[:maxEventMessage], "") + " [truncated]"
	}
	var outputs []string
	for _, f := range j.Owned {
		outputs = append(outputs, f.Path)
	}
	row := []any{j.Attempt, j.State, message, j.Profile, j.SourceHash, strings.Join(outputs, "\n")}
	var last []any
	var attempt, profile int
	var state, text, source, files string
	e := tx.QueryRow("SELECT attempt, state, message, profile, source, outputs FROM history WHERE job=? ORDER BY id DESC LIMIT 1", j.ID).Scan(&attempt, &state, &text, &profile, &source, &files)
	if e == nil {
		last = []any{attempt, state, text, profile, source, files}
	} else if !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if reflect.DeepEqual(row, last) {
		return nil
	}
	_, e = tx.Exec("INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(?, ?, ?, ?, ?, ?, ?, ?)",
		append([]any{j.ID, time.Now().UTC().Format(time.RFC3339Nano)}, row...)...)
	return e
}

// History returns every recorded event for a job, oldest first.
func (s *Store) History(id int64) ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, e := s.db.Query("SELECT at, attempt, state, message, profile, source, outputs FROM history WHERE job=? ORDER BY id", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var v Event
		var at, outputs string
		if e = rows.Scan(&at, &v.Attempt, &v.State, &v.Message, &v.Profile, &v.SourceHash, &outputs); e != nil {
			return nil, e
		}
		if v.Time, e = time.Parse(time.RFC3339Nano, at); e != nil {
			return nil, e
		}
		if outputs != "" {
			v.Outputs = strings.Split(outputs, "\n")
		}
		events = append(events, v)
	}
	return events, rows.Err()
}
func (s *Store) get(id int64) (Job, error) {
	j, _, err := s.getWithBody(id)
	return j, err
}

func (s *Store) getWithBody(id int64) (Job, string, error) {
	return readJobWithBody(s.db, id)
}

func readJobWithBody(q holdQuery, id int64) (Job, string, error) {
	if err := checkNoEditionHold(q, id); err != nil {
		return Job{}, "", err
	}
	var b string
	if e := q.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&b); e != nil {
		return Job{}, "", e
	}
	j, e := decodeJob(id, b)
	return j, b, e
}
func (s *Store) list() ([]Job, error) {
	rows, e := s.db.Query("SELECT id, body FROM jobs ORDER BY id DESC")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var id int64
		var b string
		if e = rows.Scan(&id, &b); e != nil {
			return nil, e
		}
		j, e := decodeJob(id, b)
		if e != nil {
			return nil, e
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

var errJobMembership = errors.New("cannot determine job membership")

// reviewJob reads unambiguous membership before using a job in a review.
func reviewJob(id int64, source, body string, j Job, release int64, affected bool) (Job, error) {
	raw := []byte(body)
	if !validJSONUnicode(raw) {
		return Job{}, fmt.Errorf("%w: cannot determine job membership from invalid Unicode", ErrEditionUnsupported)
	}
	if err := rejectRepeatedLayoutFields(raw, "ID", "Source"); err != nil {
		return Job{}, err
	}
	if err := rejectRepeatedLayoutFields(raw, "Release"); err != nil {
		return Job{}, fmt.Errorf("%w: %v", errAmbiguousClassical, err)
	}
	if j.ID != id {
		return Job{}, fmt.Errorf("stored job identifier %d does not match row key %d", j.ID, id)
	}
	if j.Source == "" || j.Source != source || j.Release != nil && j.Release.ID <= 0 {
		return Job{}, errJobMembership
	}
	var fields struct{ Release json.RawMessage }
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Job{}, err
	}
	if len(fields.Release) != 0 && string(fields.Release) != "null" {
		if err := rejectRepeatedLayoutFields(fields.Release, "ID", "Note", "At"); err != nil {
			return Job{}, fmt.Errorf("%w: %v", errAmbiguousClassical, err)
		}
		var membership map[string]json.RawMessage
		if err := json.Unmarshal(fields.Release, &membership); err != nil {
			return Job{}, err
		}
		for name := range membership {
			if !strings.EqualFold(name, "ID") && !strings.EqualFold(name, "Note") && !strings.EqualFold(name, "At") && (affected || j.Release.ID == release) {
				return Job{}, errors.New("unknown release membership field")
			}
		}
	}
	return j, nil
}

func reviewGroup(j Job, release int64, folder string) bool {
	return release != 0 && j.Release != nil && j.Release.ID == release ||
		release == 0 && folder != "" && j.Release == nil && filepath.Dir(j.Source) == folder
}

// UnreadableRecordError names the saved record that stops an action, because the
// action must know the release of every song.
type UnreadableRecordError struct {
	ID     int64
	Source string
	Err    error
}

func (e *UnreadableRecordError) Error() string {
	return fmt.Sprintf("job %d source %q: %v", e.ID, e.Source, e.Err)
}

func (e *UnreadableRecordError) Unwrap() error { return e.Err }

type reviewJobBody struct {
	hash   [sha256.Size]byte
	source string
}

// listWithBodies retains only the jobs and body hashes used by the review.
func (s *Store) listWithBodies(release int64, folder string, affected ...int64) ([]Job, map[int64]reviewJobBody, error) {
	return s.listWithGroupBodies(release, folder, false, affected...)
}

func (s *Store) listWithGroupBodies(release int64, folder string, includeFolder bool, affected ...int64) ([]Job, map[int64]reviewJobBody, error) {
	return listWithGroupBodiesQuery(s.db, release, folder, includeFolder, affected...)
}

func listWithGroupBodiesQuery(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, release int64, folder string, includeFolder bool, affected ...int64) ([]Job, map[int64]reviewJobBody, error) {
	rows, e := q.Query("SELECT id, source, body FROM jobs ORDER BY id DESC")
	if e != nil {
		return nil, nil, e
	}
	defer rows.Close()
	var jobs []Job
	var membershipErr error
	bodies := make(map[int64]reviewJobBody)
	for rows.Next() {
		var id int64
		var source, b string
		if e = rows.Scan(&id, &source, &b); e != nil {
			return nil, nil, e
		}
		var j Job
		if err := unmarshalJob([]byte(b), &j); err != nil {
			return nil, nil, &UnreadableRecordError{id, source, err}
		}
		// Keep scanning this same snapshot for List decode errors before returning
		// the first membership error, without retaining unrelated raw bodies.
		j, err := reviewJob(id, source, b, j, release, slices.Contains(affected, id))
		if err != nil {
			if membershipErr == nil {
				membershipErr = &UnreadableRecordError{id, source, err}
			}
			continue
		}
		if reviewGroup(j, release, folder) || includeFolder && reviewGroup(j, 0, folder) || slices.Contains(affected, id) {
			bodies[id] = reviewJobBody{hash: sha256.Sum256([]byte(b)), source: source}
			jobs = append(jobs, j)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if membershipErr != nil {
		return nil, nil, membershipErr
	}
	return jobs, bodies, nil
}

// checkJobBodies locks the writer and checks affected jobs and group membership.
// Unrelated changes are safe only when their current membership can be decoded.
func checkJobBodies(tx *sql.Tx, expected map[int64]reviewJobBody, release int64, folder string, affected ...int64) error {
	return checkGroupBodies(tx, expected, release, folder, false, affected...)
}

func checkGroupBodies(tx *sql.Tx, expected map[int64]reviewJobBody, release int64, folder string, includeFolder bool, affected ...int64) error {
	if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
		return err
	}
	protected := make(map[int64]bool, len(expected)+len(affected))
	for id := range expected {
		protected[id] = true
	}
	for _, id := range affected {
		protected[id] = true
	}
	rows, err := tx.Query("SELECT id, source, body FROM jobs")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var source, body string
		if err = rows.Scan(&id, &source, &body); err != nil {
			return err
		}
		if protected[id] {
			previous, existed := expected[id]
			if !existed || previous.hash != sha256.Sum256([]byte(body)) || previous.source != source {
				return errors.New("a track changed during review; reload and try again")
			}
			delete(protected, id)
			continue
		}
		var j Job
		if err := unmarshalJob([]byte(body), &j); err != nil {
			return &UnreadableRecordError{id, source, err}
		}
		j, err = reviewJob(id, source, body, j, release, false)
		if err != nil {
			return &UnreadableRecordError{id, source, err}
		}
		if reviewGroup(j, release, folder) || includeFolder && reviewGroup(j, 0, folder) {
			return errors.New("a track changed during review; reload and try again")
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(protected) != 0 {
		return errors.New("a track changed during review; reload and try again")
	}
	return nil
}

// LinkTarget contains only the saved values that a list of published songs
// needs. Title uses the approved tags.
type LinkTarget struct {
	ID                                int64
	Source, Title, ApprovedSourceHash string
}

// MatchesSavedSource is display-only evidence from the two saved digests.
func (t LinkTarget) MatchesSavedSource(sourceHash string) bool {
	return isDigest(sourceHash) && sourceHash == t.ApprovedSourceHash
}

func isDigest(hash string) bool {
	return len(hash) == 64 && strings.Trim(hash, "0123456789abcdefABCDEF") == ""
}

type LinkTargetPage struct {
	Same    []LinkTarget
	Found   []LinkTarget
	Next    int64
	Damaged []LinkTarget
}

// LinkTargets lists the published songs that job can take over, from row key at
// down or from the newest one. It holds no lock, because a link checks both songs
// again. The caller must check that job can link.
func (s *Store) LinkTargets(ctx context.Context, job Job, text string, at int64) (page LinkTargetPage, err error) {
	if _, err = s.refreshReviewList(); err != nil {
		return page, err
	}
	found, args := "TRUE", []any(nil)
	if at != 0 {
		found, args = "id<=?", []any{at}
	}
	if text != "" {
		ids, err := s.matchingJobs(ctx, JobFilter{State: "published", Text: text})
		if err != nil {
			return page, err
		}
		only, err := json.Marshal(ids)
		if err != nil {
			return page, err
		}
		found, args = found+" AND id IN (SELECT value FROM json_each(?))", append(args, string(only))
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	read := func(limit int, where string, args ...any) (targets, damaged []LinkTarget, err error) {
		rows, err := tx.QueryContext(ctx, "SELECT id, source, body FROM jobs WHERE "+savedState+"='published' AND "+where+" ORDER BY id DESC", args...)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		for len(targets) != limit && rows.Next() {
			var id int64
			var source, body string
			if err = rows.Scan(&id, &source, &body); err != nil {
				return nil, nil, err
			}
			if j, err := decodeJob(id, body); err != nil {
				damaged = append(damaged, LinkTarget{ID: id, Source: source})
			} else if j.ID != job.ID && j.State == "published" && j.Pending == nil && j.Approved != nil {
				targets = append(targets, LinkTarget{ID: j.ID, Source: j.Source, Title: strings.Join(j.Approved.Tags["TITLE"], " / "), ApprovedSourceHash: j.ApprovedSourceHash})
			}
		}
		return targets, damaged, rows.Err()
	}
	if _, page.Damaged, err = read(-1, "id IN (SELECT job FROM review_list WHERE waiting IS NULL)"); err != nil {
		return page, err
	}
	if isDigest(job.SourceHash) {
		if page.Same, _, err = read(-1, "body LIKE '%'||?||'%'", job.SourceHash); err != nil {
			return page, err
		}
		page.Same = slices.DeleteFunc(page.Same, func(t LinkTarget) bool { return !t.MatchesSavedSource(job.SourceHash) })
	}
	if page.Found, _, err = read(101, found, args...); err != nil {
		return page, err
	}
	if len(page.Found) > 100 {
		page.Found, page.Next = page.Found[:100], page.Found[100].ID
	}
	return page, tx.Commit()
}

// DamagedRecords names up to 100 songs, in any state and also on hold, whose saved
// record does not decode or names another file. Approve refuses every song while there is one. It names
// none while another writer holds the database.
func (s *Store) DamagedRecords() (damaged []LinkTarget, err error) {
	if busy, err := s.refreshReviewList(); err != nil || busy {
		return nil, err
	}
	rows, err := s.db.Query("SELECT id, source, body FROM jobs WHERE id IN (SELECT job FROM review_list WHERE waiting IS NULL) ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for len(damaged) < 100 && rows.Next() {
		var id int64
		var source, body string
		if err = rows.Scan(&id, &source, &body); err != nil {
			return nil, err
		}
		if _, err := listedRecord(id, source, body); err != nil {
			damaged = append(damaged, LinkTarget{ID: id, Source: source})
		}
	}
	return damaged, rows.Err()
}

// VisitJobs decodes complete saved jobs in List order without retaining them.
// It supplies a separate live stage only for the matching active attempt.
// The locked visitor must not call Store methods or retain jobs. A later decode
// error can follow earlier visits; callers must discard their results on failure.
func (s *Store) VisitJobs(visit func(Job, string)) error {
	_, err := s.visitJobs(0, 0, func(j Job, stage, _ string) { visit(j, stage) })
	return err
}

// VisitJobsPage visits up to 100 jobs, starting at or below the given row key.
// A zero key starts at the newest row. A nonzero result starts the next page.
// The same visitor and error rules as VisitJobs apply.
func (s *Store) VisitJobsPage(at int64, visit func(Job, string, string)) (int64, error) {
	return s.visitJobs(at, 100, visit)
}

// JobsContextCursor starts at the newest page when it contains the target.
// Otherwise it leaves room for rows on both sides of the target.
func (s *Store) JobsContextCursor(id int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var count, cursor int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM (SELECT id FROM jobs WHERE id > ? ORDER BY id ASC LIMIT 100)`, id).Scan(&count)
	if err != nil || count < 100 {
		return 0, err
	}
	err = s.db.QueryRow(`SELECT id FROM jobs WHERE id > ? ORDER BY id ASC LIMIT 1 OFFSET 49`, id).Scan(&cursor)
	return cursor, err
}

func (s *Store) visitJobs(at int64, limit int, visit func(Job, string, string)) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.visitJobsUsing(s.db, at, limit, "", false, visit)
}

// visitJobsUsing visits only the jobs in the JSON list, or all jobs without a
// list. Hold s.mu.
func (s *Store) visitJobsUsing(q songQuery, at int64, limit int, only string, showDamaged bool, visit func(Job, string, string)) (int64, error) {
	query := `SELECT j.id, j.body, h.body_hash, h.cause, COALESCE(policy.enabled,0), a.token, a.status, a.stopped, j.source, a.witness,
 CASE WHEN COALESCE(policy.enabled,0)=0 THEN ` + savedMatchInputs + ` END, ` + listedMatchBody + `
 FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id
 LEFT JOIN auto_match_policy policy ON policy.id=1
 LEFT JOIN auto_match_results a ON a.job=j.id`
	query += " WHERE 1"
	var args []any
	if at != 0 {
		query += " AND j.id<=?"
		args = append(args, at)
	}
	if only != "" {
		query += " AND j.id IN (SELECT value FROM json_each(?))"
		args = append(args, only)
	}
	query += " ORDER BY j.id DESC"
	if limit != 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, e := q.Query(query, args...)
	if e != nil {
		return 0, e
	}
	defer rows.Close()
	var id int64
	count := 0
	for ; rows.Next(); count++ {
		var b string
		var hold, cause sql.NullString
		var enabled bool
		var token, status, witness, inputs sql.NullString
		var source string
		var stopped sql.NullBool
		var match []byte
		if e = rows.Scan(&id, &b, &hold, &cause, &enabled, &token, &status, &stopped, &source, &witness, &inputs, &match); e != nil {
			return 0, e
		}
		if hold.Valid && !holdIntact(b, hold, cause) {
			visit(Job{ID: id, Source: source, State: "held", Message: changedHoldMessage, CapacityHold: true}, "", "")
			continue
		}
		var j Job
		e = unmarshalJob([]byte(b), &j)
		if !hold.Valid && showDamaged && (e != nil || j.ID != id || j.Source != source) {
			visit(Job{ID: id, Source: source, State: "held", Message: DamagedMessage, Damaged: true}, "", "")
			continue
		}
		if e != nil {
			if !hold.Valid {
				return 0, e
			}
			j = Job{Source: source}
		}
		if hold.Valid {
			j.ID = id // The saved identifier can be the damage.
			j.State, j.Message, j.CapacityHold = "held", editionHoldMessage(cause.String), true
		}
		stage := ""
		if p, ok := s.processing[j.ID]; ok && j.State == "active" && p.attempt == j.Attempt {
			stage = p.name
		}
		matchState := ""
		if (enabled || autoMatchFinished(status.String)) && autoMatchEligible(j) {
			saved := token.Valid && j.ID == id && j.Source == source
			if saved { // The same rule as Review.
				matchState = s.matchState(&j, enabled, source, listedMatch{token: token, status: status, witness: witness, inputs: inputs, stopped: stopped, body: match})
				j.SearchCandidates = listedCandidates(match)
			}
			if enabled && !(saved && savedMatchFits(j, enabled, token.String, status.String, inputs.String)) {
				matchState = "pending"
			}
		}
		visit(j, stage, matchState)
	}
	if e = rows.Err(); e != nil || limit == 0 || count < limit {
		return 0, e
	}
	var next int64
	e = q.QueryRow("SELECT COALESCE(MAX(id), 0) FROM jobs WHERE id<?", id).Scan(&next)
	return next, e
}

func (s *Store) List() ([]Job, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.list() }
func (s *Store) Get(id int64) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, err
	}
	if err = resolveChineseAlbumHistory(s.db, &j); err != nil {
		return Job{}, err
	}
	return j, nil
}

// ResolveChineseAlbumHistory fills display-only snapshots without changing stored jobs.
func (s *Store) ResolveChineseAlbumHistory(j *Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return resolveChineseAlbumHistory(s.db, j)
}

func resolveChineseAlbumHistory(q editionQuery, j *Job) error {
	j.ChineseAlbumHistory = slices.Clone(j.ChineseAlbumHistory)
	for i := range j.ChineseAlbumHistory {
		d := &j.ChineseAlbumHistory[i]
		if d.Snapshot < 1 {
			return errors.New("album conversion history has no snapshot")
		}
		p := d.Preview
		if p == nil {
			var body sql.NullString
			if err := q.QueryRow("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM chinese_album_snapshots WHERE id=?", MaxInitialRecordBytes, d.Snapshot).Scan(&body); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("album conversion history snapshot %d is missing", d.Snapshot)
				}
				return fmt.Errorf("album conversion history snapshot %d: %w", d.Snapshot, err)
			}
			if !body.Valid || !utf8.ValidString(body.String) {
				return fmt.Errorf("album conversion history snapshot %d is oversized or invalid text", d.Snapshot)
			}
			if err := json.Unmarshal([]byte(body.String), &p); err != nil {
				return fmt.Errorf("album conversion history snapshot %d: %w", d.Snapshot, err)
			}
			// Only stored history may adapt the earlier album-only format.
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(body.String), &fields); err != nil {
				return err
			}
			hasField, hasAlbum := false, false
			for key := range fields {
				if strings.EqualFold(key, "Field") {
					hasField = true
				}
				if strings.EqualFold(key, "OriginalAlbum") {
					hasAlbum = true
				}
			}
			if p != nil && !hasField && !hasAlbum {
				p.Field, p.Index, p.OriginalAlbum = "ALBUM", 0, []string{p.Original}
			}
		}
		if err := validateChineseAlbumSnapshot(p); err != nil {
			return fmt.Errorf("album conversion history snapshot %d: %w", d.Snapshot, err)
		}
		if err := validateChineseAlbumDecision(p, *d); err != nil {
			return fmt.Errorf("album conversion history snapshot %d: %w", d.Snapshot, err)
		}
		d.Preview = p
	}
	return nil
}

const historyColumns = `(id INTEGER PRIMARY KEY, job INTEGER NOT NULL, at TEXT NOT NULL, attempt INTEGER NOT NULL,
  state TEXT NOT NULL, message TEXT NOT NULL, profile INTEGER NOT NULL, source TEXT NOT NULL, outputs TEXT NOT NULL)`

const jobChangeTriggers = `
 CREATE TRIGGER IF NOT EXISTS jobs_insert AFTER INSERT ON jobs BEGIN
  INSERT OR IGNORE INTO job_changes(id) VALUES(NEW.id);
 END;
 CREATE TRIGGER IF NOT EXISTS jobs_update AFTER UPDATE ON jobs BEGIN
  INSERT OR IGNORE INTO job_changes(id) VALUES(OLD.id);
  INSERT OR IGNORE INTO job_changes(id) VALUES(NEW.id);
 END;
 CREATE TRIGGER IF NOT EXISTS jobs_delete AFTER DELETE ON jobs BEGIN
  INSERT OR IGNORE INTO job_changes(id) VALUES(OLD.id);
 END;
`

func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.settings
	v.Priority = append([]string(nil), v.Priority...)
	return v
}
func (v Settings) SettingsVersion() string {
	return fmt.Sprintf("%d:%d:%t", v.SettingsEpoch, v.Profile, v.Paused)
}
func (v Settings) PriorityVersion() string {
	return fmt.Sprintf("%d:%s", v.PriorityEpoch, strings.Join(v.Priority, "|"))
}

// ValidatedSettings reads the saved state before exposing it for editing.
func (s *Store) ValidatedSettings() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := readSettingsUsing(s.db)
	if err != nil {
		return Settings{}, err
	}
	if !reflect.DeepEqual(saved, s.settings) {
		return Settings{}, errUnsupportedSettings
	}
	return saved, nil
}

func (s *Store) SetSettings(profile int, paused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setSettings(profile, paused)
}

func (s *Store) SetSettingsReviewed(profile int, paused bool, version string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setSettingsReviewed(profile, paused, version)
}

func (s *Store) SetProfileReviewed(profile int, version string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setSettingsReviewed(profile, s.settings.Paused, version)
}

func (s *Store) SetPausedReviewed(paused bool, version string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setSettingsReviewed(s.settings.Profile, paused, version)
}

func (s *Store) setSettingsReviewed(profile int, paused bool, version string) error {
	if version != s.settings.SettingsVersion() {
		return errors.New("settings changed; reload before saving")
	}
	return s.setSettings(profile, paused)
}

func (s *Store) setSettings(profile int, paused bool) error {
	if profile < 0 || profile >= len(Profiles) {
		return errors.New("select a supported output profile")
	}
	v := s.settings
	if profile != v.Profile || paused != v.Paused {
		if v.SettingsEpoch == ^uint64(0) {
			return errors.New("settings generation is exhausted")
		}
		v.SettingsEpoch++
	}
	v.Profile = profile
	v.Paused = paused
	return s.saveSettings(v, false)
}

// SetPriority saves a complete source order. It must name every configured
// source exactly once; other settings are unchanged.
func (s *Store) SetPriority(order []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setPriority(order)
}

func (s *Store) SetPriorityReviewed(order []string, version string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if version != s.settings.PriorityVersion() {
		return errors.New("source order changed; reload before saving")
	}
	return s.setPriority(order)
}

func (s *Store) setPriority(order []string) error {
	v := s.settings
	// With equal lengths, containing every source rules out duplicates and unknown names.
	if len(order) != len(defaultPriorityOrder) {
		return errors.New("submit every metadata source exactly once")
	}
	for _, n := range defaultPriorityOrder {
		if !slices.Contains(order, n) {
			return errors.New("submit every metadata source exactly once")
		}
	}
	if !slices.Equal(v.Priority, order) {
		if v.PriorityEpoch == ^uint64(0) {
			return errors.New("source priority generation is exhausted")
		}
		v.PriorityEpoch++
	}
	v.Priority = slices.Clone(order)
	return s.saveSettings(v, true)
}
func (s *Store) saveSettings(v Settings, priority bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	saved, exists, err := readSettingsUsing(tx)
	if err != nil {
		return err
	}
	if !exists && !reflect.DeepEqual(s.settings, defaultSettings()) {
		return errUnsupportedSettings
	}
	if priority {
		if !slices.Equal(saved.Priority, s.settings.Priority) || saved.PriorityEpoch != s.settings.PriorityEpoch {
			return errUnsupportedSettings
		}
		saved.Priority, saved.PriorityEpoch = v.Priority, v.PriorityEpoch
	} else {
		if saved.Profile != s.settings.Profile || saved.Paused != s.settings.Paused || saved.SettingsEpoch != s.settings.SettingsEpoch {
			return errUnsupportedSettings
		}
		saved.Profile, saved.Paused, saved.SettingsEpoch = v.Profile, v.Paused, v.SettingsEpoch
	}
	b, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO settings VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", string(b)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.settings = saved
	return nil
}

const changedSource = "Source bytes changed. Confirm the same recording and edition to carry the saved metadata forward, or record a different recording or edition and choose which saved corrections to carry. The published copy stays unchanged until a replacement is approved and validated."

// DecideIdentity records whether a changed source is a different recording or
// edition from its saved approval. A different identity starts the review from
// the new source and drafts only the saved manual corrections named in carry;
// it needs written evidence. Returning to the same identity discards that
// review. Neither choice approves, processes or changes output.
func (s *Store) DecideIdentity(id int64, rev int, different bool, carry []string, note string) error {
	note = strings.TrimSpace(note)
	if different && (note == "" || len(note) > 2000) {
		return errors.New("record the evidence that this source is a different recording or edition (up to 2000 characters)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.WrongMatch && !different {
		return errors.New("the published identity was marked wrong; choose a different recording or edition")
	}
	if different && j.Classical != nil {
		return errors.New("different-identity replacement of accepted classical mapping is not supported")
	}
	if j.Revision != rev || !j.SourceChanged() || different == j.Fresh() {
		return errors.New("review changed; reload before deciding the identity")
	}
	saved := j.Corrections()
	draft := map[string]string{}
	for _, k := range carry {
		if !different || !slices.Contains(saved, k) {
			return errors.New("only saved manual corrections can be carried to a different identity")
		}
		draft[k] = j.Approved.Value(k)
	}
	h, e := rootHash(s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	j.Lookup, j.Selected, j.Query, j.MusicBrainz, j.AcoustID, j.Draft, j.DraftNote, j.NewIdentity, j.ChosenLyrics = nil, nil, nil, nil, nil, nil, "", "", nil
	j.RecordingSearch = nil
	j.LRCLIBSearch, j.LRCLIBLyrics = nil, nil
	j.QQMusicSearch = nil
	j.DraftEditionReuse = nil
	j.DraftTitle, j.DraftITunesTitle, j.DraftResolution = nil, nil, nil
	j.DraftITunesArtist = nil
	j.DraftGenre = nil
	j.DraftDate = nil
	j.DraftArtistResolution = nil
	j.RelationshipPreview, j.DraftRelationships = nil, nil
	j.DraftClassification = nil
	j.Message = "Different-identity review discarded by the administrator; its note, edits, lookups, checks, classification draft and lyric file choice were removed. The saved approval is offered again: confirm the same recording and edition to carry it forward, or record a different identity. The published copy is unchanged."
	if different {
		j.Draft, j.DraftNote, j.NewIdentity = draft, note, j.SourceHash
		j.Message = fmt.Sprintf("Different recording or edition recorded for this source; %d of %d saved manual corrections carried. Metadata starts from the new source; the saved identifiers, artwork, lyrics and other saved metadata are not used. Approve explicitly to replace the published copy, which stays until the replacement is validated.", len(draft), len(saved))
	}
	return s.save(&j)
}

// Approve saves the reviewed metadata for the current source version. With
// keepEvidence, the current MusicBrainz check is saved with the approval as
// evidence, and with keepFingerprint the current AcoustID check; otherwise
// they are discarded. Neither changes a field. m.Verified names the
// identifier tags the administrator verified, with their evidence; the
// listening copy omits every other identifier. profile is the explicit choice
// displayed for this approval, never a substitute from current Settings.
func (s *Store) Approve(id int64, rev int, m Metadata, note string, sameIdentity, keepEvidence, keepFingerprint, importComplete bool, profile int) error {
	ctx := s.earlySourceHash(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	var recipient approvalRecipientSnapshot
	j, e := s.editionRecipientJobObserved(id, false, &recipient)
	if e != nil {
		return e
	}
	if j.ID != id || j.Source != recipient.source {
		return errors.New("the review changed; reload and try again")
	}
	editionBefore := j
	if len(j.DraftEditionReuse) > 0 {
		// Admit raw suppliers before the ordinary permissive member reader.
		if _, e = s.editionAuthority(j, true); e != nil {
			return e
		}
	}
	release, folder := int64(0), filepath.Dir(j.Source)
	if j.Release != nil {
		release = j.Release.ID
	}
	includeFolder := release != 0 && j.Approved != nil && j.Fresh()
	groupJobs, bodies, e := s.listWithGroupBodies(release, folder, includeFolder, id)
	if e != nil {
		return e
	}
	if body, ok := bodies[id]; !ok || body.source != recipient.source || body.hash != recipient.body {
		return errors.New("the review changed; reload and try again")
	}
	var jobs []Job
	for _, other := range groupJobs {
		if reviewGroup(other, release, folder) {
			jobs = append(jobs, other)
		}
	}
	group := &approvalGroupSnapshot{jobs: groupJobs, bodies: bodies}
	// Each composer read must match the first read of its release.
	observations := composerObservations{}
	if e = s.constructApprovalObserved(ctx, &j, rev, m, note, sameIdentity, keepEvidence, keepFingerprint, importComplete, profile, jobs, nil, false, group, observations, nil); e != nil {
		return e
	}
	return s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		var sourceMatches bool
		var body sql.NullString
		// The writer lock keeps this bound valid for the diagnostic reads below.
		limit := max(recipient.length, MaxInitialRecordBytes)
		err := tx.QueryRow("SELECT CAST(source AS BLOB) = CAST(? AS BLOB), CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?", recipient.source, limit, recipient.id).Scan(&sourceMatches, &body)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("the review changed; reload and try again")
		}
		if err != nil {
			return err
		}
		if !sourceMatches || !body.Valid || sha256.Sum256([]byte(body.String)) != recipient.body {
			if body.Valid {
				if err = checkNoEditionHoldWithSourceLimit(tx, recipient.id, max(len(recipient.source), MaxInitialRecordBytes)); err != nil {
					return err
				}
			}
			return errors.New("the review changed; reload and try again")
		}
		if j.Approved != nil && j.Approved.LyricRanking != nil {
			if err := s.checkLyricPrioritySettings(tx); err != nil {
				return err
			}
		}
		if err = checkGroupBodies(tx, bodies, release, folder, includeFolder, id); err != nil {
			return err
		}
		if err = s.checkEditionSupplierSnapshot(tx, editionBefore); err != nil {
			return err
		}
		changed, err := observations.changedFrom(tx)
		if err != nil || !changed {
			return err
		}
		// Keep each save guard's diagnostic ahead of the stale-review refusal.
		// Mark a guard failure that the changed composer record caused.
		if err = guardJobSaves(tx, &j); err != nil {
			if errors.As(err, new(composerDecodeError)) || errors.As(err, new(composerInvalidError)) || errors.Is(err, errComposerRecordTooLarge) {
				return fmt.Errorf("%w: %w", errInitialComposerChanged, err)
			}
			return err
		}
		return errInitialComposerChanged
	}, &j)
}

type approvalGroupSnapshot struct {
	jobs   []Job
	bodies map[int64]reviewJobBody
	raw    map[int64]string
}

// constructApproval changes only a private job copy. Both approval paths use
// these checks and provenance rules before their own single transaction.
func (s *Store) constructApproval(j *Job, rev int, m Metadata, note string, sameIdentity, keepEvidence, keepFingerprint, importComplete bool, profile int, jobs []Job, composers map[int64]mappingAuthority, deferDateGroupCheck bool, group *approvalGroupSnapshot) error {
	return s.constructApprovalObserved(context.Background(), j, rev, m, note, sameIdentity, keepEvidence, keepFingerprint, importComplete, profile, jobs, composers, deferDateGroupCheck, group, nil, nil)
}

func (s *Store) constructApprovalObserved(ctx context.Context, j *Job, rev int, m Metadata, note string, sameIdentity, keepEvidence, keepFingerprint, importComplete bool, profile int, jobs []Job, composers map[int64]mappingAuthority, deferDateGroupCheck bool, group *approvalGroupSnapshot, observations composerObservations, observedCatalogue *Evidence) error {
	var e error
	if !importComplete {
		return errors.New("confirm that this source has completed importing and no downloader is still writing it")
	}
	if profile < 0 || profile >= len(Profiles) {
		return errors.New("select a supported output profile")
	}
	if e := m.Validate(); e != nil {
		return e
	}
	note = strings.TrimSpace(note)
	if len(note) > 2000 {
		return errors.New("identity evidence can have up to 2000 characters")
	}
	if j.Revision != rev || j.State != "review" || j.Pending != nil {
		return errors.New("review changed; reload before approval")
	}
	if j.DraftInstrumental != nil {
		return errors.New("discard the existing instrumental draft in Review before approval")
	}
	if j.Approved == nil {
		qq, err := j.checkedQQMusicSelection()
		if err != nil {
			return err
		}
		if qq != nil && qq.Lyric != "" && (j.LyricChoice() == nil || j.LyricChoice().LRCLIB != nil) {
			if err = s.checkQQLyricConflict(*j); err != nil {
				return err
			}
			if j.LyricChoice() != nil && j.LyricChoice().LRCLIB != nil && (qq.PriorityEpoch == nil || *qq.PriorityEpoch != s.settings.PriorityEpoch || !slices.Equal(qq.Order, s.settings.Priority)) {
				return errors.New("lyric source order changed; review the QQ Music selection again")
			}
		}
		if c := j.LyricChoice(); c != nil && c.LRCLIB != nil && j.FieldPolicies["LYRICS"].Locked {
			return errors.New("lyrics are locked; unlock them before applying provider lyrics")
		}
	}

	if d := j.DraftClassification; d != nil && d.AcceptConsent.IsZero() {
		return errClassificationDraft
	}
	if e = j.checkCollectionEvidence(); e != nil {
		return e
	}
	// A saved invalid conditional choice blocks even a nonwinning title.
	if e = j.checkConditionalRecordingTitle(m.Value); e != nil {
		return e
	}
	if e = j.checkRecordingDate(m); e != nil {
		return e
	}
	if e = j.checkConditionalAlbumTitle(m.Value); e != nil {
		return e
	}
	if e = j.checkConditionalAlbumArtist(m); e != nil {
		return e
	}
	if e = j.checkFirstChineseAlbumTitle(m); e != nil {
		return e
	}
	if d := j.FirstChineseAlbumTitle; d != nil && d.Imported != nil {
		if e = s.checkImportedAlbumTitle(*j, d.Imported, d.Preview); e != nil {
			return e
		}
	}
	if e = j.checkFirstChineseAlbumArtist(m); e != nil {
		return e
	}
	if d := j.FirstChineseAlbumArtist; d != nil && d.Imported != nil {
		if !slices.Equal(d.Imported.Order, s.settings.Priority) || d.Imported.PriorityEpoch != s.settings.PriorityEpoch {
			return errors.New("album artist priority changed; discard and review again")
		}
		if e = checkTrackArtistClassicalUsing(automationQueries{ctx, s.db}, *j, observations); e != nil {
			return e
		}
	}
	if j.RecordingAlbumArtistChoice() != nil || j.FirstChineseAlbumTitle != nil {
		if e = checkTrackCreditSize(*j); e != nil {
			return e
		}
		if e = checkTrackArtistClassicalUsing(automationQueries{ctx, s.db}, *j, observations); e != nil {
			return e
		}
	}
	if e = j.checkFirstChineseTitle(s.settings.Priority, m); e != nil {
		return e
	}
	// Refuse a changed order before interpreting unchanged submitted text.
	if j.Fresh() {
		value := m.Value
		if d := j.FirstChineseTitle; d != nil {
			value = func(k string) string {
				if k == "TITLE" {
					return d.Preview.Original
				}
				return m.Value(k)
			}
		}
		if e = j.checkTitleResolution(s.settings.Priority, value); e != nil {
			return e
		}
	}
	if j.Approved == nil && (j.DraftArtistResolution != nil || j.TrackArtistChoice() != nil) {
		if e = checkTrackCreditSize(*j); e != nil {
			return e
		}
	}
	if e = j.checkFirstChineseArtist(s.settings.Priority, m); e != nil {
		return e
	}
	artistMetadataForResolution := m
	if d := j.FirstChineseArtist; d != nil {
		if e = checkTrackArtistClassicalUsing(automationQueries{ctx, s.db}, *j, observations); e != nil {
			return e
		}
		artistMetadataForResolution.Tags = maps.Clone(m.Tags)
		artistMetadataForResolution.Tags["ARTIST"] = slices.Clone(d.Preview.Originals)
	}
	if e = j.checkArtistResolution(s.settings.Priority, artistMetadataForResolution); e != nil {
		return e
	}
	// A candidate is supporting evidence, never identity verification.
	selected := j.Selection()
	// A different identity always needs a written note; it replaces the saved
	// approval, which the new metadata does not start from.
	different := j.Approved != nil && j.Fresh()
	if j.WrongMatch && !different {
		return errors.New("the published identity was marked wrong; choose a different recording or edition before approval")
	}
	if note == "" && len(j.DraftEditionReuse) != 0 {
		return errors.New("record independent evidence for this track’s recording or performance before reusing edition evidence")
	}
	if note == "" && different {
		return errors.New("record the evidence that this source is a different recording or edition (up to 2000 characters)")
	}
	if !j.Fresh() && !sameIdentity {
		return errors.New("confirm the unchanged recording and edition to carry corrections forward")
	}
	evidence := j.MusicBrainz
	// Keep the saved review evidence in place for priority and draft checks.
	// The dry-run attaches the catalogue observation from this evaluation.
	if observedCatalogue != nil {
		evidence = observedCatalogue
	}
	if keepEvidence && (evidence == nil || evidence.At.IsZero() || evidence.SourceHash != j.SourceHash) {
		return errors.New("check MusicBrainz for this source version before saving its evidence")
	}
	fingerprint := j.AcoustID
	if keepFingerprint && (fingerprint == nil || fingerprint.At.IsZero() || fingerprint.SourceHash != j.SourceHash) {
		return errors.New("check the fingerprint with AcoustID for this source version before saving its evidence")
	}
	// Only the six core fields can be edited. Keep all other evidence unchanged.
	base := j.Proposed
	if !j.Fresh() {
		base = *j.Approved
	}
	tags := map[string][]string{}
	for k, v := range base.Tags {
		tags[k] = v
	}
	for _, k := range Core {
		tags[k] = m.Tags[k]
	}
	base.Tags = tags
	if j.Fresh() {
		base.LyricContentProtected = true
	}
	if e = base.designate(m.Designated); e != nil {
		return e
	}
	identifiers := j.withIdentifierMetadata(base).IdentifierTags()
	if base.Verified, e = verify(identifiers, m.Verified); e != nil {
		return e
	}
	if j.Fresh() && j.DraftCoverArt != nil && j.DraftCoverArt.Source == j.Source && j.DraftCoverArt.SourceHash == j.SourceHash {
		if e = s.applySelectedCoverArt(*j, &base); e != nil {
			return e
		}
	}
	// Validate the reviewed LRCLIB identity even when another provider wins.
	if chosen := j.LyricChoice(); chosen != nil && chosen.LRCLIB != nil {
		check := base
		check.Tags = maps.Clone(base.Tags)
		if e = chosen.apply(&check); e != nil {
			return e
		}
	}
	lyrics := j.PriorityLyricChoice(s.settings.Priority)
	if lyrics != nil {
		if lyrics.LRCLIB != nil && lyrics.LRCLIB.Selection.Source != j.Source {
			return errors.New("saved LRCLIB lyrics belong to a different source; review them again")
		}
		if e = lyrics.apply(&base); e != nil {
			return e
		}
		if lyrics.LRCLIB != nil || lyrics.Path == "QQ Music" && lyrics.Hash == "" {
			winner := "QQ Music"
			if lyrics.LRCLIB != nil {
				winner = "LRCLIB"
			}
			var lr *LyricChoice
			if c := j.LyricChoice(); c != nil && c.LRCLIB != nil {
				lr = c
			}
			base.LyricRanking = &LyricRanking{Source: j.Source, SourceHash: j.SourceHash, Winner: winner, Order: slices.Clone(s.settings.Priority), PriorityEpoch: s.settings.PriorityEpoch, LRCLIB: lr}
			if j.LRCLIBSearch != nil {
				base.LyricRanking.LRCLIBSearchStatus, base.LyricRanking.LRCLIBSearchFailure = j.LRCLIBSearch.Status, j.LRCLIBSearch.Failure
			}
			if j.LRCLIBLyrics != nil {
				base.LyricRanking.LRCLIBRetrievalStatus, base.LyricRanking.LRCLIBRetrievalFailure = j.LRCLIBLyrics.Status, j.LRCLIBLyrics.Failure
			}
		}
	}
	if !j.Fresh() {
		if e = j.checkAcceptedRecordingRelationships(); e != nil {
			return e
		}
	}
	conditional, conditionalEvidence, e := j.applyRecordingRelationships(&base)
	if e != nil {
		return e
	}
	if e = j.applyRelationshipDraft(&base); e != nil {
		return e
	}
	if e = s.applyClassical(automationQueries{ctx, s.db}, j, &base, composers, observations); e != nil {
		return e
	}
	if e = j.applyFirstDate(&base); e != nil {
		return e
	}
	if e = j.applyFirstGenre(&base); e != nil {
		return e
	}
	if e = base.Validate(); e != nil {
		return e
	}
	if e = j.checkClassificationAcceptance(base); e != nil {
		return e
	}
	if e = s.checkReleaseReuse(ctx, *j, jobs, base); e != nil {
		return e
	}
	edition, e := s.prospectiveEditionReuse(*j, base)
	if e != nil {
		return e
	}
	identity, e := j.prospectiveRecordingIdentity(base)
	if e != nil {
		return e
	}
	if j.WrongMatch {
		if e = j.rejectWrongMatchIdentity(identity, base); e != nil {
			return e
		}
	}

	if d := j.FirstChineseAlbumArtist; d != nil && d.Imported != nil {
		reference := ""
		if identity != nil {
			reference = identity.Reference()
		}
		if d.Imported.Identity != reference {
			return errors.New("album artist identity changed; discard and review again")
		}
	}
	itunesEdition, e := prospectiveITunesEdition(*j, base, jobs)
	if e != nil {
		return e
	}
	dateSource, e := j.applyITunesDate(&base, itunesEdition, s.settings.Priority)
	if e != nil {
		return e
	}
	if r := j.ITunesDateReview(); r != nil {
		copy := *r
		itunesEdition.DateReview = &copy
	}
	genreManualReview, genreITunesReview := j.DraftGenre, j.ITunesGenreReview()
	genreSource, e := s.applyFirstChineseGenre(*j, &base, m, identity, itunesEdition)
	if e != nil {
		return e
	}
	if r := j.ITunesGenreReview(); r != nil {
		copy := *r
		itunesEdition.GenreReview = &copy
	}
	if e = j.checkITunesAlbumReview(s.settings.Priority, itunesEdition); e != nil {
		return e
	}
	if e = j.checkITunesAlbumArtistReview(s.settings.Priority, itunesEdition, base); e != nil {
		return e
	}
	if j.ITunesAlbumArtistReview() != nil {
		if e = checkTrackArtistClassicalUsing(automationQueries{ctx, s.db}, *j, observations); e != nil {
			return e
		}
	}
	if r := j.ITunesAlbumArtistReview(); r != nil {
		copy := *r
		itunesEdition.AlbumArtistReview = &copy
	}
	if r := j.ITunesAlbumReview(); r != nil {
		copy := *r
		itunesEdition.AlbumReview = &copy
	}
	prospective := *j
	prospective.AcceptedRecordingIdentity = identity
	dateJob, dateJobs := *j, jobs
	if different && j.Release != nil {
		// A different identity leaves its release and joins its unassociated folder.
		dateJob.Release = nil
		if group != nil {
			dateJobs = group.jobs
		} else {
			dateJobs, e = s.list()
			if e != nil {
				return e
			}
		}
	}
	if !deferDateGroupCheck {
		var readBody func(int64) (string, error)
		if group != nil && group.raw != nil {
			readBody = func(id int64) (string, error) {
				if raw, ok := group.raw[id]; ok {
					return raw, nil
				}
				return "", errors.New("a track is missing from the approval snapshot")
			}
		} else {
			var bodies map[int64]reviewJobBody
			if group != nil {
				bodies = group.bodies
			}
			readBody = s.reviewedDateBody(bodies, 0)
		}
		if e = checkReviewedDateGroupUsing(dateJobs, dateJob, base, readBody); e != nil {
			return e
		}
	}
	if e = checkApprovalGroup(jobs, prospective, base); e != nil {
		return e
	}
	if e = checkOwnedContext(ctx, s.output, j.Owned); e != nil {
		return e
	}
	h, e := rootHashContext(ctx, s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	// The same identity keeps the saved provenance of each unchanged field; a
	// field without one, from an older record, stays without one. Equality with
	// the new source's tags proves nothing about where a saved value came from.
	saved := j.FieldSources
	j.FieldSources = map[string]string{}
	// Optional-field corrections stay protected for this identity too.
	for key, source := range saved {
		if !different && !slices.Contains(Core, key) {
			j.FieldSources[key] = source
		}
	}
	if j.FirstChineseGenre != nil {
		j.FieldSources["GENRE"] = "manual"
	} else if j.DraftGenre == nil {
		if genreSource == "MusicBrainz" || genreSource == "iTunes" {
			j.FieldSources["GENRE"] = genreSource
		} else if j.ITunesGenreReview() != nil {
			j.FieldSources["GENRE"] = "iTunes"
		}
	}
	if dateSource != "" {
		j.FieldSources["DATE"] = dateSource
	}
	fromCatalogue := 0
	for _, k := range Core {
		v := base.Value(k)
		_, drafted := j.Draft[k]
		switch {
		case !j.Fresh() && v == j.Approved.Value(k):
			if src, ok := saved[k]; ok {
				j.FieldSources[k] = src
			}
		case !j.Fresh():
			j.FieldSources[k] = "manual"
		case drafted && v == j.Draft[k]:
			j.FieldSources[k] = "manual"
		case k == "ALBUMARTIST" && j.ITunesAlbumArtistReview() != nil && j.ITunesAlbumArtistReview().Provider == "iTunes" && (j.DraftRelease == nil || !slices.Contains(j.DraftRelease.Keys, k)) && slices.Equal(base.Tags[k], j.ITunesAlbumArtistReview().Values):
			j.FieldSources[k] = "iTunes"
			fromCatalogue++
		case k == "ALBUMARTIST" && j.ITunesAlbumArtistReview() != nil && (j.DraftRelease == nil || !slices.Contains(j.DraftRelease.Keys, k)) && !slices.Equal(base.Tags[k], j.ITunesAlbumArtistReview().Values):
			j.FieldSources[k] = "manual"
		case k == "ALBUM" && j.ITunesAlbumReview() != nil && j.ITunesAlbumReview().Provider == "iTunes" && v == j.ITunesAlbumReview().Value:
			j.FieldSources[k] = "iTunes"
			fromCatalogue++
		case k == "ALBUM" && j.ITunesAlbumReview() != nil && j.FirstChineseAlbumTitle == nil && (j.DraftRelease == nil || !slices.Contains(j.DraftRelease.Keys, k)) && v != j.ITunesAlbumReview().Value:
			j.FieldSources[k] = "manual"
		case k == "ALBUM" && j.FirstChineseAlbumTitle != nil:
			j.FieldSources[k] = "manual"
		case k == "ALBUMARTIST" && j.FirstChineseAlbumArtist != nil:
			j.FieldSources[k] = "manual"
		case k == "TITLE" && j.FirstChineseTitle != nil && v == j.FirstChineseTitle.Preview.Converted:
			j.FieldSources[k] = "manual"
		case j.DraftRelease != nil && slices.Contains(j.DraftRelease.Keys, k):
			j.FieldSources[k] = "release member"
		case k == "ALBUMARTIST" && j.RecordingAlbumArtistChoice() != nil && slices.Equal(base.Tags[k], j.RecordingAlbumArtistChoice().Values):
			j.FieldSources[k] = "MusicBrainz"
		case k == "ALBUM" && j.RecordingAlbumTitleChoice() != nil && v == j.RecordingAlbumTitleChoice().Title:
			j.FieldSources[k] = "MusicBrainz"
		case k == "TITLE" && j.DraftResolution != nil && v == j.DraftResolution.Value:
			j.FieldSources[k] = j.DraftResolution.Provider
			if j.DraftResolution.Provider == "iTunes" {
				fromCatalogue++
			}
		case k == "TITLE" && j.DraftResolution != nil:
			j.FieldSources[k] = "manual"
		case k == "TITLE" && j.DraftTitle != nil && v == j.DraftTitle.Evidence.TrackTitle:
			if problem := j.titleProblem(j.MusicBrainz, base.Value); problem != "" {
				return fmt.Errorf("review the title again: %s", problem)
			}
			if j.MusicBrainz.TrackTitle != v {
				return errors.New("the checked release-track title changed; review the title again")
			}
			if problem := j.titleProblem(&j.DraftTitle.Evidence, base.Value); problem != "" {
				return fmt.Errorf("review the title again: %s", problem)
			}
			j.FieldSources[k] = "MusicBrainz"
		case k == "ARTIST" && j.Approved == nil && j.DraftArtistResolution != nil && slices.Equal(base.Tags[k], j.DraftArtistResolution.Values):
			j.FieldSources[k] = j.DraftArtistResolution.Provider
			if j.DraftArtistResolution.Provider == "iTunes" {
				fromCatalogue++
			}
		case k == "ARTIST" && j.Approved == nil && j.DraftArtistResolution != nil:
			j.FieldSources[k] = "manual"
		case k == "ARTIST" && j.DraftITunesArtist != nil && v == j.DraftITunesArtist.Selection.Artist:
			if problem := j.artistChoiceProblem(base.Value); problem != "" {
				return errors.New(problem)
			}
			j.FieldSources[k] = "iTunes"
			fromCatalogue++
		case k == "ARTIST" && j.DraftITunesArtist != nil:
			j.FieldSources[k] = "manual"
		case v == j.Proposed.Value(k):
			j.FieldSources[k] = "imported"
		default:
			j.FieldSources[k] = "manual"
		}
	}
	if j.Approved == nil {
		j.ArtistResolution = j.DraftArtistResolution
		if j.ArtistResolution == nil {
			j.ArtistResolution = j.resolveArtists(s.settings.Priority, base.Value)
		}
	} else if different {
		j.ArtistResolution = nil
		j.RefreshedArtist = nil
	}
	if j.Fresh() {
		j.RefreshedTitleResolution = nil
		j.ITunesArtist = j.DraftITunesArtist
		j.TitleResolution = j.DraftResolution
		if j.TitleResolution == nil {
			// Direct approval must retain attempt outcomes too. Record them only
			// after provenance is decided; never replace the submitted title.
			j.TitleResolution = j.resolveTitles(s.settings.Priority, base.Value)
		}
		if j.Lookup != nil && j.Lookup.Collection != nil {
			// Freeze private copies; never mutate an initial preview's retained pointers.
			resolution, attempt := *j.TitleResolution, *j.Lookup.Collection
			resolution.Collection = &attempt
			resolution.CollectionIntegrity = j.Lookup.CollectionIntegrity
			j.TitleResolution = &resolution
		}
		if j.FirstChineseTitle == nil {
			j.TitleResolution.Provider, j.TitleResolution.Value = j.FieldSources["TITLE"], base.Value("TITLE")
		}
		j.ITunesTitle = nil
		if j.FieldSources["TITLE"] == "iTunes" || (j.FirstChineseTitle != nil && j.FirstChineseTitle.Resolution.Provider == "iTunes") {
			j.ITunesTitle = j.DraftITunesTitle
		}
		j.Roles, j.Work, j.Instrumental = nil, nil, nil
		j.AcceptedRecordingRelationships = nil
		if different && (j.AcceptedAlbumTitle != nil || j.AcceptedChineseAlbumTitle != nil) {
			prior := HistoricalAlbumTitleDecision{Title: j.AcceptedAlbumTitle, Conversion: j.AcceptedChineseAlbumTitle}
			if !slices.ContainsFunc(j.HistoricalAlbumTitles, func(d HistoricalAlbumTitleDecision) bool { return reflect.DeepEqual(d, prior) }) {
				if len(j.HistoricalAlbumTitles) >= maxChineseTitleHistory {
					return errors.New("album title evidence history is full; approval refused")
				}
				j.HistoricalAlbumTitles = append(slices.Clone(j.HistoricalAlbumTitles), prior)
			}
		}
		if different && j.AcceptedReleaseDate != nil {
			if len(j.HistoricalReleaseDates) >= maxChineseTitleHistory {
				return errors.New("release date evidence history is full; approval refused")
			}
			j.HistoricalReleaseDates = append(slices.Clone(j.HistoricalReleaseDates), *j.AcceptedReleaseDate)
		}
		j.AcceptedReleaseDate = j.RecordingDateChoice()
		j.AcceptedAlbumTitle = j.RecordingAlbumTitleChoice()
		if e = j.retainUnapprovedImportedAlbumTitle(j.FirstChineseAlbumTitlePreview); e != nil {
			return e
		}
		j.AcceptedChineseAlbumTitle = j.FirstChineseAlbumTitle
		j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview, j.FirstChineseAlbumTitleRequest = nil, nil, nil
		if different && (j.AcceptedAlbumArtist != nil || j.AcceptedChineseAlbumArtist != nil) {
			prior := HistoricalAlbumArtistDecision{Credit: j.AcceptedAlbumArtist, Conversion: j.AcceptedChineseAlbumArtist}
			if !slices.ContainsFunc(j.HistoricalAlbumArtists, func(d HistoricalAlbumArtistDecision) bool { return reflect.DeepEqual(d, prior) }) {
				if len(j.HistoricalAlbumArtists) >= maxChineseTitleHistory {
					return errors.New("album artist evidence history is full; approval refused")
				}
				j.HistoricalAlbumArtists = append(slices.Clone(j.HistoricalAlbumArtists), prior)
			}
		}
		j.AcceptedAlbumArtist = j.RecordingAlbumArtistChoice()
		j.AcceptedChineseAlbumArtist = j.FirstChineseAlbumArtist
		j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
		j.Title = nil
		if c := j.RecordingTitleChoice(); c != nil {
			// Retain independent consent even when iTunes or manual text wins.
			j.Title = c
		} else if j.FieldSources["TITLE"] == "MusicBrainz" || (j.FirstChineseTitle != nil && j.FirstChineseTitle.Resolution.Provider == "MusicBrainz") {
			j.Title = j.DraftTitle
		}
	}
	// Same-identity approval keeps historical provider decisions even after a
	// manual correction. Refresh gates check current field provenance separately.
	j.DraftTitle, j.DraftITunesTitle, j.DraftResolution = nil, nil, nil
	j.DraftITunesArtist = nil
	j.DraftArtistResolution = nil
	// History keeps only the job message, so the approval message is the audit
	// trail of an accepted classification and of the earlier one it replaces.
	var classificationAudit string
	if j.Fresh() {
		j.Instrumental = nil
		if old := j.Classification; old != nil {
			classificationAudit = fmt.Sprintf(" Earlier accepted classification %s for source version %s (accepted %s) is removed by this different-identity approval; catalogue reference: %q.",
				old.Result, old.SourceHash, old.AcceptedAt.UTC().Format(time.RFC3339), truncateOutputDiagnostic(old.Reference, 600))
		}
		j.Classification = nil
		if d := j.DraftClassification; d != nil {
			accepted := *d
			accepted.AcceptedAt = time.Now().UTC()
			j.Classification = &accepted
			kind := "Manual"
			if d.Automatic != nil {
				kind = "Automatic proposal"
			}
			classificationAudit += fmt.Sprintf(" %s classification %s accepted for this source version with separate consent of %s; catalogue reference: %q. It changes no tags.",
				kind, d.Result, d.AcceptConsent.UTC().Format(time.RFC3339), truncateOutputDiagnostic(d.Reference, 600))
		}
	}
	j.DraftClassification = nil
	if d := j.DraftRelationships; d != nil {
		for _, key := range d.Keys {
			if key == "WORK" {
				j.Work = &WorkChoice{Evidence: d.Evidence, Note: d.Note, At: d.At}
			} else {
				if j.Roles == nil {
					j.Roles = map[string]RoleChoice{}
				}
				j.Roles[key] = RoleChoice{Evidence: d.Evidence, Note: d.Note, At: d.At}
			}
		}
	}
	if conditional != nil {
		j.AcceptedRecordingRelationships = conditional
		for _, key := range conditional.Choice.Keys {
			if key == "WORK" || key == hierarchyField {
				j.Work = &WorkChoice{Evidence: conditionalEvidence, Note: conditional.Choice.Note, At: conditional.Choice.At}
			} else {
				if j.Roles == nil {
					j.Roles = map[string]RoleChoice{}
				}
				j.Roles[key] = RoleChoice{Evidence: conditionalEvidence, Note: conditional.Choice.Note, At: conditional.Choice.At}
			}
		}
	}
	j.RelationshipPreview, j.DraftRelationships = nil, nil
	if j.Approved == nil {
		j.AcceptedRelease = j.DraftRelease
	}
	j.DraftRelease = nil
	firstChineseArtist := j.FirstChineseArtist != nil
	if d := j.FirstChineseArtist; d != nil {
		if j.TrackCorrections == nil {
			j.TrackCorrections = map[string]TrackCorrection{}
		} else {
			j.TrackCorrections = maps.Clone(j.TrackCorrections)
		}
		p := d.Preview
		j.TrackCorrections["ARTIST"] = TrackCorrection{Before: slices.Clone(p.Originals), Values: slices.Clone(base.Tags["ARTIST"]), Source: p.Source, SourceHash: p.SourceHash, Note: p.LanguageEvidence, At: d.AcceptedAt, ArtistConversion: &p}
		history := ChineseArtistDecision{Preview: p, PriorFieldSource: d.Resolution.Provider, AcceptedAt: d.AcceptedAt}
		if d.ImportedCredit != nil {
			history.FirstApproval = d
		}
		j.ChineseArtistHistory = append(slices.Clone(j.ChineseArtistHistory), history)
		j.FirstChineseArtist, j.FirstChineseArtistPreview = nil, nil
	}
	firstChineseGenre := j.FirstChineseGenre != nil
	if d := j.FirstChineseGenre; d != nil {
		if len(j.ChineseGenreHistory) >= maxChineseTitleHistory {
			return errors.New("genre conversion history is full")
		}
		j.TrackCorrections = maps.Clone(j.TrackCorrections)
		if j.TrackCorrections == nil {
			j.TrackCorrections = map[string]TrackCorrection{}
		}
		p := d.Preview
		j.TrackCorrections["GENRE"] = TrackCorrection{Before: []string{p.Original}, Values: []string{p.Converted}, Source: p.Source, SourceHash: p.SourceHash, Note: p.LanguageEvidence, At: d.AcceptedAt, Conversion: &p}
		j.ChineseGenreHistory = append(slices.Clone(j.ChineseGenreHistory), *d)
		j.FirstChineseGenre, j.genreConversionTransition = nil, true
	}
	firstChinese := j.FirstChineseTitle != nil
	if d := j.FirstChineseTitle; d != nil {
		if j.TrackCorrections == nil {
			j.TrackCorrections = map[string]TrackCorrection{}
		} else {
			j.TrackCorrections = maps.Clone(j.TrackCorrections)
		}
		p := d.Preview
		j.TrackCorrections["TITLE"] = TrackCorrection{Before: []string{p.Original}, Values: []string{p.Converted}, Source: p.Source, SourceHash: p.SourceHash, Note: p.LanguageEvidence, At: d.AcceptedAt, Conversion: &p}
		history := ChineseTitleDecision{Preview: p, AcceptedAt: d.AcceptedAt}
		if d.Imported != nil {
			history.FirstApproval = d
		}
		j.ChineseTitleHistory = append(slices.Clone(j.ChineseTitleHistory), history)
		j.FirstChineseTitle, j.FirstChinesePreview = nil, nil
	}
	for key, correction := range j.TrackCorrections {
		if different || !slices.Equal(base.Tags[key], correction.Values) {
			if key == "DATE" {
				if err := j.retainDateCorrection(correction); err != nil {
					return err
				}
			}
			delete(j.TrackCorrections, key)
		}
	}
	if d := j.DraftDate; d != nil {
		j.TrackCorrections = maps.Clone(j.TrackCorrections)
		if j.TrackCorrections == nil {
			j.TrackCorrections = map[string]TrackCorrection{}
		}
		if prior, ok := j.TrackCorrections["DATE"]; ok {
			if err := j.retainDateCorrection(prior); err != nil {
				return err
			}
		}
		if slices.Equal(base.Tags["DATE"], d.Correction.Values) {
			j.repinManualField(base, "DATE")
		}
		j.TrackCorrections["DATE"] = d.Correction
		j.FieldSources["DATE"] = "manual"
		j.DraftDate = nil
	}
	if d := j.DraftGenre; d != nil {
		j.TrackCorrections = maps.Clone(j.TrackCorrections)
		if j.TrackCorrections == nil {
			j.TrackCorrections = map[string]TrackCorrection{}
		}
		if slices.Equal(base.Tags["GENRE"], d.Correction.Values) {
			j.repinManualField(base, "GENRE")
		}
		if !firstChineseGenre {
			j.TrackCorrections["GENRE"] = d.Correction
		}
		j.FieldSources["GENRE"] = "manual"
		j.DraftGenre = nil
	}
	if j.Classical == nil && j.DraftClassical != nil {
		accepted := *j.DraftClassical
		accepted.AcceptedAt = time.Now().UTC()
		j.Classical = &accepted
	}
	j.DraftClassical = nil
	if j.Classical != nil {
		for key := range j.Classical.Tags {
			j.FieldSources[key] = classicalSource
		}
	}
	// Stamp the accepted resolution only after final provenance overrides.
	if j.Approved == nil && !firstChineseArtist {
		j.ArtistResolution.Provider, j.ArtistResolution.Values = j.FieldSources["ARTIST"], slices.Clone(base.Tags["ARTIST"])
	}
	j.AcceptedRecordingIdentity = identity
	if different {
		j.AutomaticIdentity = nil
	}
	if different && j.AcceptedRecordingGenre != nil {
		if len(j.HistoricalRecordingGenres) >= maxChineseTitleHistory {
			return errors.New("recording genre evidence history is full; approval refused")
		}
		j.HistoricalRecordingGenres = append(slices.Clone(j.HistoricalRecordingGenres), *j.AcceptedRecordingGenre)
		j.AcceptedRecordingGenre = nil
	}
	if j.DraftRecordingGenre != nil {
		j.AcceptedRecordingGenre = &RecordingGenreApproval{Decision: *j.DraftRecordingGenre, Resolution: *j.DraftGenreResolution, ITunesReview: genreITunesReview, ManualReview: genreManualReview}
		j.DraftRecordingGenre, j.DraftGenreResolution = nil, nil
	}
	if different && j.AcceptedITunesEdition != nil {
		if len(j.HistoricalITunesEditions) >= maxChineseTitleHistory {
			return errors.New("iTunes edition eligibility history is full; approval refused")
		}
		j.HistoricalITunesEditions = append(slices.Clone(j.HistoricalITunesEditions), *j.AcceptedITunesEdition)
		j.AcceptedITunesEdition = nil
	}
	if itunesEdition != nil {
		j.AcceptedITunesEdition = itunesEdition
	}
	if different && j.AcceptedEditionReuse != nil {
		j.RetiredEditionReuse = j.AcceptedEditionReuse
	}
	j.AcceptedEditionReuse, j.DraftEditionReuse = edition, nil
	for _, key := range Core {
		if observedCatalogue == nil && j.FieldPolicies[key].Locked && base.Value(key) == m.Value(key) && (j.FieldSources[key] == "manual" || base.Value(key) == j.Shown(key)) {
			j.repinManualField(base, key)
		}
	}
	j.Approved = &base
	j.Profile = profile
	j.ApprovedSourceHash = h
	j.WrongMatch = false
	j.ApprovalNote = note
	j.RecordingSearch = nil
	j.LRCLIBSearch, j.LRCLIBLyrics = nil, nil
	if j.QQMusicSearch != nil && j.QQMusicSearch.Selected != nil && j.ApprovedSourceHash == j.SourceHash {
		j.QQMusicApproval = j.QQMusicSearch
	} else if different {
		j.QQMusicApproval = nil
	}
	j.QQMusicSearch = nil
	j.Draft, j.DraftNote, j.Query, j.Lookup, j.MusicBrainz, j.AcoustID, j.NewIdentity = nil, "", nil, nil, nil, nil, ""
	j.queue()
	j.Message = "Explicit manual approval saved."
	if selected != nil {
		j.Message = fmt.Sprintf("Explicit approval saved with iTunes candidate evidence: track %d in release %d (%s storefront); %d of %d fields from iTunes.",
			selected.TrackID, selected.CollectionID, selected.Store, fromCatalogue, len(Core))
	}
	if identity != nil {
		j.Message += " Separately consented recording/edition identity retained with its original full evidence; it grants no metadata or outgoing identifier permission."
	}
	if edition != nil {
		j.Message += " Separate edition-only reuse retained with original supplier evidence and independent recipient consent; no recipient recording authority was created."
	}
	if itunesEdition != nil {
		j.Message += " Independent iTunes digital-edition eligibility evidence retained; it grants no field authority."
	}
	j.Message += " The administrator confirmed completed import with no downloader still writing this source."
	if identifiers != nil {
		j.Message += fmt.Sprintf(" Identifiers: %d verified, %d omitted from the listening copy.", len(base.Verified), len(identifiers)-len(base.Verified))
	}
	if lyrics != nil {
		if lyrics.LRCLIB != nil {
			j.Message += fmt.Sprintf(" Lyrics saved from LRCLIB record %d (response %s).", lyrics.LRCLIB.Selection.Record.ID, lyrics.LRCLIB.ResponseSHA256)
		} else if lyrics.Path == "QQ Music" && lyrics.Hash == "" {
			j.Message += " Lyrics saved from the reviewed QQ Music selection."
		} else {
			j.Message += fmt.Sprintf(" Lyrics saved from input file %s (version %s).", lyrics.Path, lyrics.Hash[:12])
		}
	}
	if different {
		// Original-credit evidence of an earlier refresh or release correction
		// describes the old identity.
		j.RefreshNote, j.Correction, j.AcceptedRelease = "", nil, nil
		j.Message += " It replaces the previous approval with a different recording or edition; the published copy stays until the replacement is validated."
		if j.Release != nil {
			j.Message += fmt.Sprintf(" Association with release %d removed: a different recording or edition is not assumed to be on the same release. Associate it again explicitly if it is.", j.Release.ID)
			j.Release = nil
		}
	}
	j.Message += classificationAudit
	if keepEvidence {
		checks := evidence.Checks(base.Value, j.Duration)
		evidence.Accepted, j.MusicBrainz = true, evidence
		j.Message += fmt.Sprintf(" MusicBrainz evidence saved: release %s, release track %s, recording %s; %d of %d checks conflict.",
			evidence.Release, evidence.ReleaseTrack, evidence.Recording, conflicts(checks), len(checks))
	}
	if keepFingerprint {
		fingerprint.Accepted, j.AcoustID = true, fingerprint
		j.Message += fmt.Sprintf(" AcoustID evidence saved: %d match(es), %d recording identifier(s).", len(fingerprint.Results), len(fingerprint.Recordings()))
	}
	j.Message += " Waiting for the worker."
	j.Warning = base.Warnings()
	j.InitialReview = nil
	if firstChinese || identity != nil || edition != nil || j.RetiredEditionReuse != nil || j.ArtistResolution != nil || len(j.HistoricalAlbumArtists) > 0 || len(j.HistoricalAlbumTitles) > 0 || j.AcceptedChineseAlbumTitle != nil {
		return checkRecordingObservationSize(*j)
	}
	return checkNumericReviewSize(*j)
}
func (s *Store) Action(id int64, rev int, action string) error {
	return s.act(context.Background(), id, rev, action)
}

// act accepts a context that holds an early hash of the source.
func (s *Store) act(ctx context.Context, id int64, rev int, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("track changed; reload Songs before choosing an action")
	}
	switch action {
	case "skip":
		if j.State != "review" && j.State != "failed" {
			return errors.New("only review or failed jobs can be skipped")
		}
		if j.Pending != nil {
			return errors.New("publication recovery must finish before skipping")
		}
		if e = j.retireImportedTitles(); e != nil {
			return e
		}
		if e = j.retireImportedArtists(); e != nil {
			return e
		}
		if e = j.retainUnapprovedImportedAlbumTitles(); e != nil {
			return e
		}
		j.State = "skipped"
		j.SkippedSourceHash = j.SourceHash
		j.RecordingSearch = nil
		j.LRCLIBSearch, j.LRCLIBLyrics = nil, nil
		j.QQMusicSearch = nil
		j.DraftEditionReuse = nil
		j.FirstChineseTitle, j.FirstChinesePreview = nil, nil
		j.FirstChineseArtist, j.FirstChineseArtistPreview = nil, nil
		j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
		j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview, j.FirstChineseAlbumTitleRequest = nil, nil, nil
		j.DraftClassical = nil
		j.RelationshipPreview, j.DraftRelationships = nil, nil
		j.DraftGenre = nil
		j.DraftDate = nil
		j.Message = "Skipped by the administrator. Scans keep this decision until the source changes."
		if j.DraftClassification != nil {
			j.DraftClassification = nil
			j.Message += " Unapproved classification draft cleared; metadata and output stay unchanged."
		}
	case "review":
		if j.State != "skipped" {
			return errors.New("only skipped jobs can return to review")
		}
		j.State = "review"
		j.SkippedSourceHash = ""
		j.Message = "Review the identity and metadata before approval."
	case "cancel":
		if j.State != "queued" || j.Pending != nil {
			return errors.New("only queued jobs before publication can be cancelled")
		}
		j.State = "skipped"
		j.SkippedSourceHash = j.SourceHash
		j.Message = "Queued work cancelled. Existing output is unchanged."
	case "retry", "rebuild":
		if action == "retry" && j.State != "failed" && j.State != "held" {
			return errors.New("only failed or held jobs can be checked and retried")
		}
		if action == "rebuild" && j.State != "published" {
			return errors.New("only published jobs can be rebuilt")
		}
		message := "Retry queued after checks. Saved approval and corrections will be reused; no metadata refresh."
		if action == "rebuild" {
			message = "Rebuild queued with the current output profile. Saved approval and corrections will be reused; no metadata refresh."
		}
		if j.Pending == nil {
			if e = checkOwned(s.output, j.Owned); e != nil {
				// A copy that cannot be read now is no external change.
				if j.State == "failed" && !errors.As(e, new(safetyHold)) {
					return fmt.Errorf("the app cannot read a published copy (%w). Check the permissions and the storage, then select Check and retry", e)
				}
				j.State = "held"
				j.Message = e.Error()
				if saveErr := s.save(&j); saveErr != nil {
					return saveErr
				}
				return e
			}
			h, e := rootHashContext(ctx, s.input, j.Source)
			if errors.Is(e, fs.ErrNotExist) {
				stays := "The saved approval stays as it is"
				if len(j.Owned) > 0 {
					stays = "The saved approval and the published copy stay as they are"
				}
				return fmt.Errorf("%s Nothing was queued. %s", missingSource(j.Source), stays)
			} else if e != nil {
				return e
			}
			if h != j.SourceHash {
				return errors.New("source changed; scan and confirm its identity first")
			}
			if j.SkippedSourceHash == h {
				j.State = "skipped"
				j.Message = "Source and output checks passed. The saved skip is unchanged; no work was queued."
				break
			}
			if action == "rebuild" {
				j.Profile = s.settings.Profile
			}
		}
		if e = j.requireSourceApproval(); e != nil {
			if saveErr := s.save(&j); saveErr != nil {
				return saveErr
			}
			return e
		}
		j.queue()
		j.Message = message
	default:
		return errors.New("unsupported action")
	}
	j.Retry = nil
	return s.save(&j)
}

// CanLink explains why job j cannot take over the published copy of target,
// or returns nil. Only a newly scanned track awaiting its first approval can
// take over, and only from a published track; replaced, pending, queued and
// active jobs are refused.
func (j Job) CanLink(target Job) error {
	if e := j.CanLinkSource(); e != nil {
		return e
	}
	if e := j.requireManualDateDiscard(); e != nil {
		return e
	}
	if target.ID == j.ID || target.State != "published" || target.Pending != nil {
		return errors.New("only a published track can be replaced; it must not be queued, processing, held or already replaced")
	}
	if target.Approved == nil {
		return errors.New("the published track has no saved approval to transfer")
	}
	return nil
}

// CanLinkSource reports whether this job can take over a published track.
func (j Job) CanLinkSource() error {
	if j.State != "review" || j.Approved != nil || j.Pending != nil {
		return errors.New("only a newly scanned track awaiting its first approval can take over a published track")
	}
	if j.Release != nil {
		return fmt.Errorf("this track is associated with release %d, so it cannot take over another track", j.Release.ID)
	}
	return nil
}

// Link moves the approved metadata, output ownership and published filename
// stem of target to job id after the administrator confirmed the same
// recording and exact edition. No file changes: job id stays in review, and
// only its own explicit approval and normal validated publication replace the
// copy. target keeps its source file, approval record and history, owns
// nothing and does not run while the link remains. Both jobs and the prior
// unapproved review for bounded cancellation are saved in one transaction.
func (s *Store) Link(id int64, rev int, target int64, targetRev int, note string) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("record the evidence that both sources are the same recording and exact edition (up to 2000 characters)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.linkLocked(id, rev, target, targetRev, note, false)
}

func (s *Store) linkLocked(id int64, rev int, target int64, targetRev int, note string, automatic bool) error {
	return s.linkLockedGuarded(id, rev, target, targetRev, note, automatic, nil)
}

func (s *Store) linkLockedGuarded(id int64, rev int, target int64, targetRev int, note string, automatic bool, guard func(*sql.Tx, []Job) error) error {
	var j, old Job
	var jBody, oldBody string
	var e error
	if guard != nil {
		tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		if err = checkRenameCapacity(tx); err == nil {
			j, jBody, err = readJobWithBody(tx, id)
		}
		if err == nil {
			old, oldBody, err = readJobWithBody(tx, target)
		}
		if rollbackErr := tx.Rollback(); err == nil {
			err = rollbackErr
		}
		if err != nil {
			return err
		}
	} else {
		j, jBody, e = s.getWithBody(id)
		if e != nil {
			return e
		}
		old, oldBody, e = s.getWithBody(target)
		if e != nil {
			return e
		}
	}
	jHash := sha256.Sum256([]byte(jBody))
	jBody = ""
	// Resolve copies so display-only snapshots do not enter the saved link.
	for _, job := range []Job{j, old} {
		if e = resolveChineseAlbumHistory(s.db, &job); e != nil {
			return fmt.Errorf("cannot link track %d: %w", job.ID, e)
		}
	}
	if j.Revision != rev || old.Revision != targetRev {
		return errors.New("a track changed; compare them again before linking")
	}
	if e = j.CanLink(old); e != nil {
		return e
	}
	if e = checkOwned(s.output, old.Owned); e != nil {
		old.State, old.Message = "held", e.Error()
		if saveErr := s.saveIfBody(&old, oldBody); saveErr != nil {
			return saveErr
		}
		return e
	}
	oldHash := sha256.Sum256([]byte(oldBody))
	oldBody = ""
	h, e := rootHash(s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	for key := range j.TrackCorrections {
		if normalized(key) == "GENRE" {
			return errors.New("incoming GENRE correction requires separate review before linking")
		}
	}
	var priorDateCorrection *TrackCorrection
	if correction, ok := j.TrackCorrections["DATE"]; ok {
		priorDateCorrection = &correction
	}
	priorNote := j.DraftNote
	if j.LegacyBatchDraftNote() {
		priorNote = ""
	}
	j.LinkPrior = &LinkPrior{Target: old.ID, Revision: j.Revision + 1, TargetRevision: old.Revision + 1,
		Review: LinkReview{FieldPolicies: j.FieldPolicies, PublishedChineseGenreHistory: slices.Clone(j.PublishedChineseGenreHistory), FirstChineseGenre: j.FirstChineseGenre, ChineseGenreHistory: slices.Clone(j.ChineseGenreHistory), DateCorrection: priorDateCorrection, DateCorrectionHistory: slices.Clone(j.DateCorrectionHistory), HistoricalRecordingGenres: slices.Clone(j.HistoricalRecordingGenres), DraftRecordingGenre: j.DraftRecordingGenre, DraftGenreResolution: j.DraftGenreResolution, HistoricalITunesEditions: slices.Clone(j.HistoricalITunesEditions), HistoricalReleaseDates: slices.Clone(j.HistoricalReleaseDates), Lookup: j.Lookup, Selected: j.Selected, Draft: j.Draft, DraftNote: priorNote, Query: j.Query, SearchAttempt: j.SearchAttempt, SearchVariantPreview: j.SearchVariantPreview,
			RecordingSearch: j.RecordingSearch, DraftCoverArt: j.DraftCoverArt, LRCLIBSearch: j.LRCLIBSearch, LRCLIBLyrics: j.LRCLIBLyrics, QQMusicSearch: j.QQMusicSearch, FirstChineseTitle: j.FirstChineseTitle, FirstChinesePreview: j.FirstChinesePreview, FirstChineseArtist: j.FirstChineseArtist, FirstChineseArtistPreview: j.FirstChineseArtistPreview, RetiredImportedArtists: slices.Clone(j.RetiredImportedArtists), RetiredImportedTitles: slices.Clone(j.RetiredImportedTitles), FirstChineseAlbumArtist: j.FirstChineseAlbumArtist, FirstChineseAlbumArtistPreview: j.FirstChineseAlbumArtistPreview, FirstChineseAlbumTitle: j.FirstChineseAlbumTitle, FirstChineseAlbumTitlePreview: j.FirstChineseAlbumTitlePreview, HistoricalAlbumTitles: slices.Clone(j.HistoricalAlbumTitles), MusicBrainz: j.MusicBrainz, AcoustID: j.AcoustID, ChosenLyrics: j.ChosenLyrics, DraftTitle: j.DraftTitle, DraftITunesTitle: j.DraftITunesTitle, DraftITunesArtist: j.DraftITunesArtist, DraftArtistResolution: j.DraftArtistResolution, DraftResolution: j.DraftResolution, DraftInstrumental: j.DraftInstrumental, DraftGenre: j.DraftGenre, DraftDate: j.DraftDate, DraftClassification: j.DraftClassification, DraftClassical: j.DraftClassical, RelationshipPreview: j.RelationshipPreview, DraftRelationships: j.DraftRelationships, DraftRelease: j.DraftRelease, DraftEditionReuse: j.DraftEditionReuse, ChineseTitleHistory: slices.Clone(j.ChineseTitleHistory), ChineseArtistHistory: slices.Clone(j.ChineseArtistHistory), HistoricalAlbumArtists: slices.Clone(j.HistoricalAlbumArtists), ChineseAlbumHistory: slices.Clone(j.ChineseAlbumHistory), Message: j.Message, Warning: j.Warning}}
	if automatic && guard != nil {
		j.LinkPrior.Rename = &LinkRename{Source: j.Source, SourceHash: j.SourceHash, PreviousSource: old.Source, PreviousHash: old.SourceHash}
	}
	if e = j.retireImportedTitles(); e != nil {
		return e
	}
	if e = j.retireImportedArtists(); e != nil {
		return e
	}
	for _, d := range old.RetiredImportedTitles {
		if !slices.ContainsFunc(j.RetiredImportedTitles, func(v FirstChineseTitle) bool { return reflect.DeepEqual(v, d) }) {
			if len(j.RetiredImportedTitles) >= maxChineseTitleHistory {
				return errors.New("imported title evidence history is full; link refused")
			}
			j.RetiredImportedTitles = append(slices.Clone(j.RetiredImportedTitles), d)
		}
	}
	for _, d := range old.RetiredImportedArtists {
		if !slices.ContainsFunc(j.RetiredImportedArtists, func(v FirstChineseArtist) bool { return reflect.DeepEqual(v, d) }) {
			if len(j.RetiredImportedArtists) >= maxChineseTitleHistory {
				return errors.New("imported artist evidence history is full; link refused")
			}
			j.RetiredImportedArtists = append(slices.Clone(j.RetiredImportedArtists), d)
		}
	}
	j.inheritFieldPolicies(old)
	j.Approved, j.ApprovalNote, j.FieldSources, j.Correction = old.Approved, old.ApprovalNote, old.FieldSources, old.Correction
	j.AcceptedRecordingIdentity = old.AcceptedRecordingIdentity
	j.AutomaticIdentity = old.AutomaticIdentity
	j.AcceptedRecordingGenre = old.AcceptedRecordingGenre
	for _, evidence := range old.HistoricalRecordingGenres {
		if !slices.ContainsFunc(j.HistoricalRecordingGenres, func(v RecordingGenreApproval) bool { return reflect.DeepEqual(v, evidence) }) {
			if len(j.HistoricalRecordingGenres) >= maxChineseTitleHistory {
				return errors.New("recording genre evidence history is full; link refused")
			}
			j.HistoricalRecordingGenres = append(slices.Clone(j.HistoricalRecordingGenres), evidence)
		}
	}
	for _, evidence := range old.ChineseGenreHistory {
		if !slices.ContainsFunc(j.ChineseGenreHistory, func(v FirstChineseGenreBridge) bool { return reflect.DeepEqual(v, evidence) }) {
			if len(j.ChineseGenreHistory) >= maxChineseTitleHistory {
				return errors.New("genre conversion history is full; link refused")
			}
			j.ChineseGenreHistory = append(slices.Clone(j.ChineseGenreHistory), evidence)
		}
	}
	if e = j.retireFirstChineseGenreReview(j.FirstChineseGenre); e != nil {
		return e
	}
	j.FirstChineseGenre, j.genreConversionTransition = nil, true
	j.DraftRecordingGenre, j.DraftGenreResolution = nil, nil
	// A source link does not transfer edition eligibility to the new source.
	for _, d := range append(slices.Clone(old.HistoricalITunesEditions), func() []ITunesEditionEligibility {
		if old.AcceptedITunesEdition != nil {
			return []ITunesEditionEligibility{*old.AcceptedITunesEdition}
		}
		return nil
	}()...) {
		if !slices.ContainsFunc(j.HistoricalITunesEditions, func(v ITunesEditionEligibility) bool { return reflect.DeepEqual(v, d) }) {
			if len(j.HistoricalITunesEditions) >= maxChineseTitleHistory {
				return errors.New("iTunes edition eligibility history is full; link refused")
			}
			j.HistoricalITunesEditions = append(slices.Clone(j.HistoricalITunesEditions), d)
		}
	}
	j.AcceptedITunesEdition = nil
	j.AcceptedRecordingRelationships = old.AcceptedRecordingRelationships
	j.AcceptedAlbumTitle = old.AcceptedAlbumTitle
	j.AcceptedReleaseDate = old.AcceptedReleaseDate
	for _, d := range old.HistoricalReleaseDates {
		if !slices.ContainsFunc(j.HistoricalReleaseDates, func(v ReleaseDateChoice) bool { return reflect.DeepEqual(v, d) }) {
			if len(j.HistoricalReleaseDates) >= maxChineseTitleHistory {
				return errors.New("release date evidence history is full; link refused")
			}
			j.HistoricalReleaseDates = append(slices.Clone(j.HistoricalReleaseDates), d)
		}
	}
	j.AcceptedAlbumArtist = old.AcceptedAlbumArtist
	j.AcceptedChineseAlbumArtist = old.AcceptedChineseAlbumArtist
	j.AcceptedChineseAlbumTitle = old.AcceptedChineseAlbumTitle
	if priorDateCorrection != nil {
		if e = j.retainDateCorrection(*priorDateCorrection); e != nil {
			return e
		}
	}
	// Keep every recorded decision, including identical entries from either job.
	for _, decision := range old.DateCorrectionHistory {
		if e = j.retainDateCorrection(decision); e != nil {
			return e
		}
	}
	j.TrackCorrections = old.TrackCorrections
	for _, decision := range old.ChineseTitleHistory {
		if !slices.ContainsFunc(j.ChineseTitleHistory, func(v ChineseTitleDecision) bool { return reflect.DeepEqual(v, decision) }) {
			if len(j.ChineseTitleHistory) >= maxChineseTitleHistory {
				return errors.New("conversion history is full; this track cannot safely inherit more records")
			}
			j.ChineseTitleHistory = append(j.ChineseTitleHistory, decision)
		}
	}
	for i, decision := range old.PublishedChineseGenreHistory {
		required, present := 0, 0
		for _, d := range old.PublishedChineseGenreHistory[:i+1] {
			if reflect.DeepEqual(d, decision) {
				required++
			}
		}
		for _, d := range j.PublishedChineseGenreHistory {
			if reflect.DeepEqual(d, decision) {
				present++
			}
		}
		if present < required {
			if len(j.PublishedChineseGenreHistory) >= maxChineseTitleHistory {
				return errors.New("genre conversion history is full; link refused")
			}
			j.PublishedChineseGenreHistory = append(slices.Clone(j.PublishedChineseGenreHistory), decision)
		}
	}
	for _, decision := range old.ChineseArtistHistory {
		if !slices.ContainsFunc(j.ChineseArtistHistory, func(d ChineseArtistDecision) bool { return reflect.DeepEqual(d, decision) }) {
			if len(j.ChineseArtistHistory) >= maxChineseTitleHistory {
				return errors.New("artist conversion history is full; link refused")
			}
			j.ChineseArtistHistory = append(j.ChineseArtistHistory, decision)
		}
	}
	for _, decision := range old.HistoricalAlbumArtists {
		if !slices.ContainsFunc(j.HistoricalAlbumArtists, func(d HistoricalAlbumArtistDecision) bool { return reflect.DeepEqual(d, decision) }) {
			if len(j.HistoricalAlbumArtists) >= maxChineseTitleHistory {
				return errors.New("album artist evidence history is full; link refused")
			}
			j.HistoricalAlbumArtists = append(slices.Clone(j.HistoricalAlbumArtists), decision)
		}
	}
	for _, decision := range old.HistoricalAlbumTitles {
		if !slices.ContainsFunc(j.HistoricalAlbumTitles, func(d HistoricalAlbumTitleDecision) bool { return reflect.DeepEqual(d, decision) }) {
			if len(j.HistoricalAlbumTitles) >= maxChineseTitleHistory {
				return errors.New("album title evidence history is full; link refused")
			}
			j.HistoricalAlbumTitles = append(slices.Clone(j.HistoricalAlbumTitles), decision)
		}
	}
	for _, decision := range old.ChineseAlbumHistory {
		if !slices.ContainsFunc(j.ChineseAlbumHistory, func(d ChineseAlbumDecision) bool { return reflect.DeepEqual(d, decision) }) {
			if len(j.ChineseAlbumHistory) >= maxChineseTitleHistory {
				return errors.New("album conversion history is full; link refused")
			}
			j.ChineseAlbumHistory = append(j.ChineseAlbumHistory, decision)
		}
	}
	j.Classical, j.DraftClassical = old.Classical, nil
	j.Title, j.DraftTitle, j.Roles, j.Work = old.Title, nil, old.Roles, old.Work
	j.Instrumental = old.Instrumental
	j.DraftGenre = nil
	j.DraftDate = nil
	j.Classification, j.DraftClassification = old.Classification, nil
	j.AcceptedRelease, j.DraftRelease = old.AcceptedRelease, nil
	j.AcceptedEditionReuse, j.DraftEditionReuse = old.AcceptedEditionReuse, nil
	j.RetiredEditionReuse = old.RetiredEditionReuse
	j.RelationshipPreview, j.DraftRelationships = nil, nil
	j.ITunesTitle, j.TitleResolution = old.ITunesTitle, old.TitleResolution
	j.QQMusicApproval = old.QQMusicApproval
	j.RefreshedTitleResolution = old.RefreshedTitleResolution
	j.ITunesArtist, j.DraftITunesArtist = old.ITunesArtist, nil
	j.ArtistResolution, j.DraftArtistResolution = old.ArtistResolution, nil
	j.RefreshedArtist = old.RefreshedArtist
	j.DraftITunesTitle, j.DraftResolution = nil, nil
	j.FirstChineseTitle, j.FirstChinesePreview = nil, nil
	j.FirstChineseArtist, j.FirstChineseArtistPreview = nil, nil
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
	if e = j.retainUnapprovedImportedAlbumTitle(j.FirstChineseAlbumTitlePreview); e != nil {
		return e
	}
	j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview, j.FirstChineseAlbumTitleRequest = nil, nil, nil
	j.Owned, j.PublishedStem, j.Replaces = old.Owned, old.PublishedStem, old.ID
	j.RecordingSearch = nil
	j.DraftCoverArt = nil
	j.LRCLIBSearch, j.LRCLIBLyrics = nil, nil
	j.QQMusicSearch = nil
	j.Lookup, j.Selected, j.Draft, j.Query, j.MusicBrainz, j.AcoustID, j.ChosenLyrics = nil, nil, nil, nil, nil, nil, nil
	j.DraftNote = note
	j.Warning = j.Approved.Warnings()
	j.Message = fmt.Sprintf("Linked to published job %d (%s): the administrator confirmed the same recording and exact edition. Its approved metadata, corrections, owned output and filename stem %s now belong to this source; no file changed. Approve this source to rebuild the published copy from it.", old.ID, old.Source, old.PublishedStem)
	if automatic {
		j.Message = fmt.Sprintf("Automatically linked to published job %d (%s): %s Its approved metadata, corrections, owned output and filename stem %s now belong to this source; no file changed. Approve this source to rebuild the published copy from it.", old.ID, old.Source, note, old.PublishedStem)
	}
	old.Owned, old.PublishedStem, old.ReplacedBy = nil, "", j.ID
	old.State = "replaced"
	old.Message = fmt.Sprintf("Replaced by job %d (%s): its owned output, filename stem and approved metadata moved there. This source file, its approval record and history are kept; scans no longer process this path.", j.ID, j.Source)
	if automatic {
		old.Message = fmt.Sprintf("Replaced by job %d (%s): its owned output, filename stem and approved metadata moved there. This source path was missing; its approval record and history are kept.", j.ID, j.Source)
	}
	if old.Release != nil {
		j.Message += fmt.Sprintf(" Its association with release %d moved here too.", old.Release.ID)
		old.Message += fmt.Sprintf(" Its association with release %d moved there too.", old.Release.ID)
		j.Release, old.Release = old.Release, nil
	}
	release, folder := int64(0), filepath.Dir(j.Source)
	if j.Release != nil {
		release = j.Release.ID
	}
	var jobs []Job
	var bodies map[int64]reviewJobBody
	if guard != nil {
		tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		if err = checkRenameCapacity(tx); err == nil {
			jobs, bodies, err = listWithGroupBodiesQuery(tx, release, folder, false, j.ID, old.ID)
		}
		if rollbackErr := tx.Rollback(); err == nil {
			err = rollbackErr
		}
		e = err
	} else {
		jobs, bodies, e = s.listWithBodies(release, folder, j.ID, old.ID)
	}
	if e != nil {
		return e
	}
	if bodies[j.ID].hash != jHash || bodies[old.ID].hash != oldHash {
		return errors.New("a track changed during review; reload and try again")
	}
	// Remove the earlier owner from the proposed membership, as Link does.
	for i := range jobs {
		if jobs[i].ID == old.ID {
			jobs[i].Release = nil
			jobs[i].State = "replaced"
		}
	}
	if guard != nil {
		e = checkReviewedDateGroupUsing(jobs, j, *j.Approved, s.reviewedDateBody(bodies, MaxInitialRecordBytes))
	} else {
		e = s.checkReviewedDateGroupSnapshot(jobs, j, *j.Approved, bodies)
	}
	if e != nil {
		return e
	}
	if e = checkRelease(jobs, j, *j.Approved); e != nil {
		return e
	}
	if j.LinkPrior.Review.FirstChineseGenre != nil || len(j.HistoricalITunesEditions) != 0 || j.LinkPrior.Review.RecordingSearch != nil && j.LinkPrior.Review.RecordingSearch.Selected != nil && j.LinkPrior.Review.RecordingSearch.Selected.ITunesEditionDraft != nil || len(j.HistoricalReleaseDates) != 0 || j.AcceptedReleaseDate != nil || len(j.HistoricalAlbumTitles) != 0 || j.LinkPrior.Review.FirstChineseAlbumTitle != nil || j.LinkPrior.Review.FirstChineseAlbumTitlePreview != nil || j.AcceptedChineseAlbumTitle != nil || len(j.HistoricalAlbumArtists) != 0 || len(j.ChineseAlbumHistory) != 0 || len(j.ChineseArtistHistory) != 0 || len(j.ChineseTitleHistory) != 0 || j.LinkPrior.Review.SearchAttempt != nil || j.LinkPrior.Review.SearchVariantPreview != nil || (j.LinkPrior.Review.Lookup != nil && j.LinkPrior.Review.Lookup.Variant != nil) || j.LinkPrior.Review.FirstChinesePreview != nil || j.LinkPrior.Review.FirstChineseTitle != nil || j.LinkPrior.Review.FirstChineseArtist != nil || j.LinkPrior.Review.FirstChineseArtistPreview != nil || j.LinkPrior.Review.FirstChineseAlbumArtist != nil || j.LinkPrior.Review.FirstChineseAlbumArtistPreview != nil || j.AcceptedChineseAlbumArtist != nil {
		if e = checkRecordingObservationSize(j); e != nil {
			return e
		}
	}
	if j.RefreshedArtist != nil {
		if e = checkPublishedArtistSize(j); e != nil {
			return e
		}
	} else if j.AcceptedRecordingIdentity != nil || j.AcceptedEditionReuse != nil || j.RetiredEditionReuse != nil || len(j.LinkPrior.Review.DraftEditionReuse) > 0 {
		if e = checkRecordingObservationSize(j); e != nil {
			return e
		}
	}
	return s.update(func(tx *sql.Tx) error {
		var renameCandidates []Job
		if guard != nil {
			if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
				return err
			}
			var err error
			if renameCandidates, err = renameJobs(tx); err != nil {
				return err
			}
			for _, id := range []int64{j.ID, old.ID} {
				var size int64
				err := tx.QueryRow(`SELECT coalesce((SELECT octet_length(v.body) FROM track_versions v JOIN job_lifetimes l ON l.id=v.lifetime WHERE l.job=? ORDER BY v.id DESC LIMIT 1),0)`, id).Scan(&size)
				if err != nil {
					return err
				}
				if size > MaxInitialRecordBytes {
					return ErrInitialCapacity
				}
			}
		}
		if err := checkJobBodies(tx, bodies, release, folder, j.ID, old.ID); err != nil {
			return err
		}
		if guard != nil {
			return guard(tx, renameCandidates)
		}
		return nil
	}, &j, &old)
}

// CanRetain explains why these observed outputs cannot be retained, or returns
// nil. A pending journal must recover first, and a collision or other hold
// with unchanged owned files has nothing to retain.
func (j Job) CanRetain(checks []OutputCheck) error {
	if j.Pending != nil {
		return errors.New("a publication journal is pending; its recovery must finish before external changes can be retained")
	}
	if j.State != "held" {
		return errors.New("only held tracks can retain external output changes")
	}
	changed := false
	for _, c := range checks {
		if c.Problem != "" {
			return fmt.Errorf("output %s cannot be retained: %s", c.Path, c.Problem)
		}
		changed = changed || c.Current != c.Hash
	}
	if !changed {
		return errors.New("owned files match the saved record, so there is nothing to retain; resolve other holds outside the application, then select Check and retry")
	}
	return nil
}

// Outputs observes each owned file of a job for the retain decision.
func (s *Store) Outputs(ctx context.Context, id int64) (Job, []OutputCheck, error) {
	s.mu.Lock()
	j, e := s.get(id)
	s.mu.Unlock()
	if e != nil {
		return j, nil, e
	}
	checks := observeContext(ctx, s.output, j.Owned)
	return j, checks, ctx.Err()
}

// Retain saves the observed state of a held job's owned files as its owned
// set. seen holds the hash of each owned file as shown to the administrator,
// in order, empty for a missing file; any difference refuses the request.
// Changed files stay in place as retained external bytes. Missing files leave
// the owned set and are not recreated. Approval and metadata are unchanged.
func (s *Store) Retain(id int64, rev int, seen []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("track changed; check its outputs again before retaining")
	}
	if j.SkippedSourceHash != "" {
		h, err := rootHash(s.input, j.Source)
		if err != nil {
			return err
		}
		if h != j.SourceHash || h != j.SkippedSourceHash {
			return errors.New("source changed; scan and review it before retaining a skipped track")
		}
	}
	checks := observe(s.output, j.Owned)
	if e = j.CanRetain(checks); e != nil {
		return e
	}
	if len(seen) != len(checks) {
		return errors.New("submitted output check is incomplete; check the outputs again")
	}
	var owned []OwnedFile
	var kept, missing []string
	for i, c := range checks {
		if c.Current != seen[i] {
			return fmt.Errorf("output %s changed after the check; check the outputs again", c.Path)
		}
		switch {
		case c.Current == "":
			missing = append(missing, c.Path)
		case c.Current != c.Hash:
			kept = append(kept, c.Path)
			owned = append(owned, OwnedFile{Path: c.Path, Hash: c.Current, External: true})
		default:
			owned = append(owned, c.OwnedFile)
		}
	}
	j.Owned = owned
	j.State = "published"
	j.Message = "External output changes retained by the administrator."
	if kept != nil {
		j.Message += " Changed files kept in place: " + strings.Join(kept, ", ") + "."
	}
	if missing != nil {
		j.Message += " Missing files no longer owned and not recreated: " + strings.Join(missing, ", ") + "."
	}
	j.Message += " A later rebuild replaces retained files, keeps their bytes in private staging and creates missing files again."
	// A saved skip needs no approval. Other sources without their own approval
	// return to review instead of publication.
	retained := j.Message
	if j.SkippedSourceHash != "" {
		j.State = "skipped"
		j.Message += " The saved skip is unchanged; no work was queued."
	} else if j.requireSourceApproval() != nil {
		j.Message = retained + " " + j.Message
	}
	return s.save(&j)
}
func (s *Store) Run(ctx context.Context) error {
	s.mu.Lock()
	s.service = ctx
	s.mu.Unlock()
	if !s.awaitStartup(ctx) {
		return nil
	}
	laneCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.runAutoMatch(laneCtx) }()
	defer func() { cancel(); <-done }()
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			if _, e := s.ProcessOne(ctx); e != nil {
				return e
			}
		}
	}
}
func (s *Store) ProcessOne(ctx context.Context) (bool, error) {
	if err := s.StartupValidationError(); err != nil {
		return false, err
	}
	s.mu.Lock()
	if s.settings.Paused {
		s.mu.Unlock()
		return false, nil
	}
	job, e := s.reserveJob()
	var attempt *publicationAttempt
	if e == nil && job != nil && job.State == "active" {
		if s.processing == nil {
			s.processing = make(map[int64]processingStage)
		}
		attempt = &publicationAttempt{done: make(chan struct{})}
		if previous := s.retryAttempts[job.ID]; previous != nil {
			if previous.retryBody == job.reservedFrom {
				previous.next = attempt
			}
			delete(s.retryAttempts, job.ID)
		}
		if job.Pending != nil && job.Retry != nil {
			attempt.journalBody = job.observedBody
		}
		s.processing[job.ID] = processingStage{attempt: job.Attempt, publication: attempt}
	} else if job != nil {
		s.jobsGeneration++
	}
	s.mu.Unlock()
	if e != nil {
		return job != nil && job.State != "active", e
	}
	if job == nil {
		return false, nil
	}
	if job.State != "active" {
		return true, nil
	}
	succeeded := false
	defer func() { s.finishPublicationAttempt(job.ID, job.Attempt, attempt, succeeded) }()
	e = s.process(ctx, job)
	var saveFailure jobSaveError
	if errors.As(e, &saveFailure) {
		if errors.Is(e, errEditionCapacityHeld) {
			return true, nil
		}
		return true, e
	}
	completed := job.Pending
	if e == nil {
		// Publication and the completed row commit under one writer lock.
		job.Pending = nil
		early := s.earlySourceHash(job.ID)
		s.mu.Lock()
		if completed != nil {
			s.cleanupStage(early, *completed, job.Source, job.ApprovedSourceHash)
			succeeded = true
		}
		s.mu.Unlock()
		// The verified copy now proves the unfinished files of earlier attempts.
		s.removeSupersededStaging(job.ID)
		return true, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	scheduledRetry := false
	if e != nil {
		job.State = "failed"
		job.Message = e.Error()
		var hold safetyHold
		var deferred publicationRetryDeferred
		if errors.As(e, &hold) {
			job.State = "held"
		} else if errors.As(e, &deferred) {
			job.State = "queued"
			job.Message = "Waiting for the pending publication retry. Saved approval is unchanged."
		} else if job.retryPublication(e, time.Now()) {
			// The retry or exhausted budget is saved with its history below.
			scheduledRetry = job.State == "queued" && job.Pending != nil && job.Retry != nil
		} else if shutdownInterrupted(ctx, e) {
			job.State = "queued"
			job.Message = "Interrupted during shutdown. Saved approval will resume after restart."
		} else {
			job.Message = failureAdvice(e) + " Details: " + e.Error()
		}
	}
	if saveErr := s.saveWorkerJob(job, e); saveErr != nil {
		if errors.Is(saveErr, errEditionCapacityHeld) {
			return true, nil
		}
		return true, saveErr
	}
	if scheduledRetry {
		attempt.retryBody = job.observedBody
		if s.retryAttempts == nil {
			s.retryAttempts = make(map[int64]*publicationAttempt)
		}
		s.retryAttempts[job.ID] = attempt
	}
	return true, nil
}

type processingStage struct {
	attempt     int
	name        string
	publication *publicationAttempt
}

// shownError replaces the text of a failure and keeps its causes.
type shownError struct {
	text string
	error
}

func (e shownError) Error() string { return e.text }
func (e shownError) Unwrap() error { return e.error }

// missingSource says what to do when no source file is at its path.
func missingSource(source string) string {
	return "The source file is missing: " + source + ". Put it back at this path, or check that the input folder is mounted, then try again."
}

// process shares each entered stage between live display and failure labels.
func (s *Store) process(ctx context.Context, j *Job) (err error) {
	attempt := j.Attempt
	stage := ""
	enter := func(name string) {
		stage = name
		s.mu.Lock()
		if p, ok := s.processing[j.ID]; ok && p.attempt == attempt {
			p.name = name
			s.processing[j.ID] = p
		}
		s.mu.Unlock()
	}
	enter("Ownership check")
	defer func() {
		if err != nil {
			err = shownError{s.withoutPrivate(stage + ": " + err.Error()), err}
		}
	}()
	s.mu.Lock()
	mappingErr := s.checkClassicalPublication(*j)
	s.mu.Unlock()
	if mappingErr != nil {
		return safetyHold{mappingErr}
	}
	if e := j.Approved.checkLyricContent(); e != nil {
		return e
	}
	if w := j.Work; w != nil {
		evidence := w.Evidence.checkedWork()
		if h := w.Evidence.Hierarchy; h != nil && j.AcceptedRecordingRelationships != nil && slices.Contains(j.AcceptedRecordingRelationships.Choice.Keys, hierarchyField) {
			if e := j.checkAcceptedRecordingRelationships(); e != nil || h.Status != "available" {
				return safetyHold{errors.New("the approved work hierarchy lacks valid retained evidence")}
			}
			for key, value := range h.Values() {
				if j.FieldSources[key] != "manual" && !slices.Equal(j.Approved.Tags[key], []string{value}) {
					return safetyHold{fmt.Errorf("the approved %s differs from its saved work hierarchy", key)}
				}
			}
			evidence.Title = h.Work
		}
		if evidence.Status != "available" || w.At.IsZero() || strings.TrimSpace(w.Note) == "" || !slices.Equal(j.Approved.Tags["WORK"], []string{evidence.Title}) {
			return safetyHold{errors.New("the approved WORK differs from its saved relationship or lacks original-credit consent")}
		}
	}
	recovering := j.Pending != nil
	j.CollisionEvidence = nil
	if recovering {
		if e := admitJournal(j.Owned, *j.Pending); e != nil {
			return e
		}
	} else {
		if e := checkOwnedContext(ctx, s.output, j.Owned); e != nil {
			return e
		}
		enter("Source copy")
		dir, e := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), fmt.Sprintf("job-%d-", j.ID))
		if e != nil {
			return e
		}
		// Failed and interrupted stages are retained for inspection, never exposed.
		src := filepath.Join(dir, "source"+strings.ToLower(filepath.Ext(j.Source)))
		hash, e := copySourceContext(ctx, s.input, j.Source, src)
		if errors.As(e, new(safetyHold)) && errors.Is(e, fs.ErrNotExist) {
			return safetyHold{fmt.Errorf("%s The saved approval stays. Details: %w", missingSource(j.Source), e)}
		} else if e != nil {
			return e
		}
		if hash != j.ApprovedSourceHash {
			return safetyHold{errors.New("approved source changed; scan and review again")}
		}
		s.removeEarlierStages(j.ID, src, hash)
		enter("Audio preparation")
		var selectedArtwork [][]byte
		if j.Approved.CoverArt != nil {
			if e := checkArtworkEdition(j.Approved.CoverArt, *j.Approved, j.AcceptedRecordingIdentity); e != nil {
				return safetyHold{e}
			}
			if !coverArtEmbeddingAllowed(j.Approved.CoverArt) {
				return safetyHold{errors.New("authorize embedding for the exact artwork digest")}
			}
			art, e := s.selectedCoverBytes(j.Approved.CoverArt)
			if e != nil {
				return safetyHold{e}
			}
			selectedArtwork = append(selectedArtwork, art)
		}
		audio, summary, e := renderAudio(ctx, src, dir, *j.Approved, Profiles[j.Profile], selectedArtwork...)
		if e != nil {
			return e
		}
		enter("Source recheck")
		if e := checkHashContext(ctx, s.input, j.Source, hash, "source changed during processing"); e != nil {
			return e
		}
		stem := j.PublishedStem
		if stem == "" {
			stem = filepath.Join("library", strings.TrimSuffix(j.Source, filepath.Ext(j.Source)))
		}
		enter("Output staging")
		relDir, e := filepath.Rel(s.OutputPath, dir)
		if e != nil {
			return e
		}
		journal := &Journal{Old: j.Owned, Directory: relDir}
		add := func(path, dest string) error {
			if e := os.Chmod(path, 0644); e != nil {
				return e
			}
			if e := syncFile(path); e != nil {
				return e
			}
			stage, e := filepath.Rel(s.OutputPath, path)
			if e != nil {
				return e
			}
			h, e := rootHashContext(ctx, s.output, stage)
			if e != nil {
				return e
			}
			for _, previous := range journal.Old {
				if previous.Path == dest && previous.Hash != h {
					journal.ParkedReplacement = true
				}
			}
			journal.New = append(journal.New, NewFile{dest, h, stage})
			return nil
		}
		if e = add(audio, stem+filepath.Ext(audio)); e != nil {
			return e
		}
		if lyrics, ext := j.Approved.LyricSidecar(); lyrics != "" {
			p := filepath.Join(dir, "lyrics"+ext)
			if e = os.WriteFile(p, []byte(lyrics+"\n"), 0600); e != nil {
				return e
			}
			if e = add(p, stem+ext); e != nil {
				return e
			}
		}
		if e = syncDirAncestors(s.output, relDir); e != nil {
			return e
		}
		enter("Publication check")
		if e = admitJournal(j.Owned, *journal); e != nil {
			return e
		}
		if e = preflightContext(ctx, s.output, *journal); e != nil {
			return s.collisionHold(ctx, j, *journal, e)
		}
		enter("Publication journal")
		for {
			s.mu.Lock()
			if e = s.waitForPublication(ctx, j); e != nil {
				s.mu.Unlock()
				return e
			}
			// Recheck the owned output and source without blocking the store,
			// then repeat the blanket guard.
			s.mu.Unlock()
			if e = preflightContext(ctx, s.output, *journal); e != nil {
				enter("Publication check")
				return s.collisionHold(ctx, j, *journal, e)
			}
			if e = checkHashContext(ctx, s.input, j.Source, hash, "source changed during processing"); e != nil {
				return e
			}
			s.mu.Lock()
			if e = ctx.Err(); e != nil {
				s.mu.Unlock()
				return e
			}
			if e = s.checkOtherPublications(j.ID); e == nil {
				break
			}
			var conflict publicationGuardConflict
			if !errors.As(e, &conflict) {
				s.mu.Unlock()
				return jobSaveError{e}
			}
			// Another worker may have entered publication during the checks.
			// Recheck its identity and wait without creating another stage.
			s.mu.Unlock()
		}
		previousStem, previousMessage := j.PublishedStem, j.Message
		j.Pending = journal
		j.PublishedStem = stem
		j.Message = "Validated output: " + summary + ". Publication journal saved before file changes."
		e = s.saveWorkerJournal(j)
		if e == nil {
			if p, ok := s.processing[j.ID]; ok && p.attempt == j.Attempt && p.publication != nil {
				p.publication.journalBody = j.observedBody
			}
		}
		s.mu.Unlock()
		if e != nil {
			var hold journalGuardHold
			if errors.As(e, &hold) {
				j.Pending = nil
				j.PublishedStem, j.Message = previousStem, previousMessage
				return hold.safetyHold
			}
			return jobSaveError{e}
		}
	}
	enter("Identifier check")
	if held, e := s.stagedMetadata(*j.Pending, *j.Approved, j); e != nil {
		return e
	} else if held != nil {
		return fmt.Errorf("%w: %s. No further file was changed; the journal, staged files and published copy are kept. Review the identifier decisions, then select Check and retry; a fingerprint, missing approved value or identifier to omit needs the separate Archive held journal check, which refuses any exchanged or uncertain arrangement, or manual recovery as the operations guide describes", errUnverified, strings.Join(held, ", "))
	}
	if j.Classical != nil {
		enter("Classical source recheck")
		if e := checkHash(s.input, j.Source, j.ApprovedSourceHash, "approved classical source changed or is missing"); e != nil {
			return e
		}
	}
	enter("Publication")
	// The committed journal must remain authoritative through every file change
	// and until the completed job is durable. Keep the writer lock even if the
	// context is cancelled after the filesystem transition starts.
	s.mu.Lock()
	e := func() error {
		tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
		if err != nil {
			return jobSaveError{err}
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, "DELETE FROM job_changes WHERE 0"); err != nil {
			return jobSaveError{err}
		}
		var raw, source string
		var hold sql.NullString
		if err = tx.QueryRow(`SELECT j.body, j.source, h.body_hash FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id WHERE j.id=?`, j.ID).Scan(&raw, &source, &hold); err != nil {
			return jobSaveError{err}
		}
		if j.observedBody == "" || raw != j.observedBody || source != j.Source || hold.Valid {
			return jobSaveError{errors.New("job changed during processing; publication refused")}
		}
		current, err := decodeJob(j.ID, raw)
		if err != nil || current.Source != source || current.State != "active" || current.Revision != j.Revision || current.Attempt != j.Attempt || current.Pending == nil || !reflect.DeepEqual(current.Pending, j.Pending) {
			return jobSaveError{errors.New("job changed during processing; publication refused")}
		}
		if err = guardDuplicateJournal(tx, j); err != nil {
			return jobSaveError{err}
		}
		if err = s.checkOtherPublicationsIn(tx, j.ID); err != nil {
			return publicationGuardFailure(err)
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if recovering {
			// Older journals synced the staging directory, but could omit its parents.
			if err = syncDirAncestors(s.output, filepath.Dir(j.Pending.Directory)); err != nil {
				return err
			}
			if err = checkHashContext(ctx, s.input, j.Source, j.ApprovedSourceHash, "approved source changed or is missing"); err != nil {
				return err
			}
		}
		if err = publish(s.output, *j.Pending); err != nil {
			return err
		}
		completed := *j
		completed.Owned = nil
		for _, f := range j.Pending.New {
			completed.Owned = append(completed.Owned, OwnedFile{Path: f.Path, Hash: f.Hash})
		}
		completed.Pending = nil
		completed.State = "published"
		completed.Message = "Validated independent copy published with the approved metadata."
		if err = saveJobs(tx, &completed); err != nil {
			return jobSaveError{err}
		}
		if err = tx.Commit(); err != nil {
			return jobSaveError{err}
		}
		completed.Pending = j.Pending // Retain the committed journal only for cleanup.
		*j = completed
		return nil
	}()
	s.mu.Unlock()
	return e
}

// folderKeys are the fields in which the approved songs of a folder must agree
// while they are in no release.
var folderKeys = []string{"ALBUM", "ALBUMARTIST"}

// sharesFolder reports that the approval of other binds j. A track reviewed as a
// different identity still counts: its published copy keeps the saved approval
// until its own replacement is validated.
func sharesFolder(j, other Job) bool {
	return j.Release == nil && other.Release == nil && other.ID != j.ID && other.Approved != nil && other.State != "replaced" && filepath.Dir(other.Source) == filepath.Dir(j.Source)
}

// FolderValue is a value that the approval of a song needs, because Source, an
// approved song in the same folder, has it.
type FolderValue struct{ Key, Value, Source string }

// maxFolderSongs bounds the folder that the page of a song compares.
const maxFolderSongs = 200

// FolderValues are the values that checkApprovalGroup asks of an approval of j. It
// gives nothing for a folder with more songs than a page can read at once.
func (s *Store) FolderValues(j Job) (values []FolderValue, err error) {
	if j.Release != nil {
		return nil, nil
	}
	from, to := "", "\U0010ffff"
	if dir := filepath.Dir(j.Source); dir != "." {
		from, to = dir+"/", dir+"0" // "0" follows "/".
	}
	rows, err := s.db.Query(`WITH folder AS MATERIALIZED (SELECT id FROM jobs WHERE source>=?1 AND source<?2 AND instr(substr(source,length(?1)+1),'/')=0 LIMIT ?3)
 SELECT id, body FROM jobs WHERE id IN folder AND (SELECT count(*) FROM folder)<?3 AND json_type(CASE WHEN json_valid(body) THEN body END,'$.Approved')='object' ORDER BY id DESC`, from, to, maxFolderSongs+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var body string
		if err = rows.Scan(&id, &body); err != nil {
			return nil, err
		}
		other, err := decodeJob(id, body)
		if err != nil {
			return nil, err
		}
		if !sharesFolder(j, other) {
			continue
		}
		for _, k := range folderKeys {
			v := other.Approved.Value(k)
			if !slices.ContainsFunc(values, func(f FolderValue) bool { return f.Key == k && f.Value == v }) {
				values = append(values, FolderValue{k, v, other.Source})
			}
		}
	}
	return values, rows.Err()
}

// checkApprovalGroup also checks a complete proposed set before any save.
func checkApprovalGroup(jobs []Job, j Job, base Metadata) error {
	if j.Approved == nil && len(base.VerifiedIDs("MusicBrainz release")) > 1 {
		return errors.New("verified MusicBrainz release identifiers conflict; review the identifiers before approval")
	}
	different := j.Approved != nil && j.Fresh()
	// A different identity leaves its release at approval. A track that stays in a
	// release is checked against that release only; the folder guard compares
	// tracks in no release, whose release identity is not established. A
	// member confirmed as a different identity is not assumed to share a
	// release with its folder either, so neither check applies to it.
	if j.Release != nil && !different {
		if e := checkRelease(jobs, j, base); e != nil {
			return e
		}
	} else if a := j.AcceptedRecordingIdentity; a != nil {
		if err := a.checkMetadata(base); err != nil {
			return err
		}
	}
	for _, other := range jobs {
		if sharesFolder(j, other) {
			for _, k := range folderKeys {
				// A confirmed same identity keeps its unchanged saved value;
				// only a changed value must agree with the folder.
				if !j.Fresh() && reflect.DeepEqual(base.Tags[k], j.Approved.Tags[k]) {
					continue
				}
				if !reflect.DeepEqual(base.Tags[k], other.Approved.Tags[k]) {
					return fmt.Errorf("%s must agree with approved track %s; a release-wide correction needs the tracks associated as one release", k, other.Source)
				}
			}
		}
	}
	return nil
}

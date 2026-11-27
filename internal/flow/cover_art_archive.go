package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type coverArtDispatchGuardKey struct{}

var archiveMetadataHost = regexp.MustCompile(`^(ia|dn)[0-9]{6,8}\.[a-z]{2}\.archive\.org$`)

func coverArtRedirect(location, release string, hop int) (string, error) {
	bad := errors.New("Cover Art Archive returned an unsupported listing redirect")
	u, ok := archiveURL(location)
	if !ok {
		return "", bad
	}
	if hop == 0 {
		if u.Host != "archive.org" || u.Path != "/download/mbid-"+release+"/index.json" {
			return "", bad
		}
	} else if hop == 1 {
		parts := strings.Split(u.Path, "/")
		if !archiveMetadataHost.MatchString(u.Host) || len(parts) != 5 || parts[0] != "" || len(parts[1]) < 1 || len(parts[1]) > 3 || parts[2] != "items" || parts[3] != "mbid-"+release || parts[4] != "index.json" {
			return "", bad
		}
		if n, e := strconv.Atoi(parts[1]); e != nil || n < 0 || strconv.Itoa(n) != parts[1] {
			return "", bad
		}
	} else {
		return "", bad
	}
	return u.String(), nil
}

// archiveURL parses a redirect target without credentials, port, query,
// fragment or alternative path encoding.
func archiveURL(location string) (*url.URL, bool) {
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return nil, false
	}
	return u, true
}

// coverArtImageFormats maps an archive file suffix to its media type and Go
// decoder name. Other stored suffixes, such as GIF and PDF, are refused.
var coverArtImageFormats = map[string][2]string{"jpg": {"image/jpeg", "jpeg"}, "png": {"image/png", "png"}}

// Decoding allocates memory for every pixel, so the decoded size is bounded
// as well as the encoded size (maxArtworkBytes, the embedding limit).
const (
	maxCoverArtSide   = 6000
	maxCoverArtPixels = 16 << 20
)

// coverArtImageRedirect accepts only the original archive file of this exact
// release and image: never a thumbnail, another image or another release.
// It returns the validated target and the stored file suffix.
func coverArtImageRedirect(location, release, id string, hop int) (string, string, error) {
	bad := errors.New("Cover Art Archive returned an unsupported image redirect")
	u, ok := archiveURL(location)
	if !ok {
		return "", "", bad
	}
	parts := strings.Split(u.Path, "/")
	var name string
	switch {
	case hop == 0 && u.Host == "archive.org" && len(parts) == 4 && parts[0] == "" && parts[1] == "download" && parts[2] == "mbid-"+release:
		name = parts[3]
	case hop == 1 && archiveMetadataHost.MatchString(u.Host) && len(parts) == 5 && parts[0] == "" && parts[2] == "items" && parts[3] == "mbid-"+release:
		if n, e := strconv.Atoi(parts[1]); e != nil || n < 0 || len(parts[1]) > 3 || strconv.Itoa(n) != parts[1] {
			return "", "", bad
		}
		name = parts[4]
	default:
		return "", "", bad
	}
	suffix, ok := strings.CutPrefix(name, "mbid-"+release+"-"+id+".")
	if _, known := coverArtImageFormats[suffix]; !ok || !known {
		return "", "", bad
	}
	return u.String(), suffix, nil
}

// coverArtImage is one retrieved original image, bound to the requested
// release and image identifiers. Nothing saves or embeds it: any runtime use
// needs established reuse rights and a separate identity approval.
type coverArtImage struct {
	Release, ID, Format string
	Width, Height       int
	SHA256              string
	Data                []byte
}

// image retrieves one exact original image through the documented
// /release/{mbid}/{id} endpoint, with the same pacing and cooldown as the
// listing. It never uses front, back, thumbnail, release-group or
// provider-supplied URLs. No service path calls it: it is disabled until
// rights and identity approval exist, and only offline tests exercise it.
func (c *coverArtArchive) image(ctx context.Context, release, id string) (coverArtImage, error) {
	if n, err := strconv.ParseUint(id, 10, 64); !mbid.MatchString(release) || err != nil || n == 0 || strconv.FormatUint(n, 10) != id {
		return coverArtImage{}, errors.New("artwork needs a canonical MusicBrainz release and Cover Art Archive image identifier")
	}
	done, err := c.begin(ctx)
	if err != nil {
		return coverArtImage{}, err
	}
	defer done()
	var suffix string
	redirects := 0
	result := coverArtImage{Release: release, ID: id}
	err = c.exchange(ctx, "https://coverartarchive.org/release/"+release+"/"+id, "image/jpeg, image/png", func(location string, hop int) (string, error) {
		target, s, e := coverArtImageRedirect(location, release, id, hop)
		if e != nil || (hop == 1 && s != suffix) {
			return "", errors.New("Cover Art Archive returned an unsupported image redirect")
		}
		suffix = s
		redirects++
		return target, nil
	}, func(resp *http.Response) error {
		// The image must come from the archive server named by both redirects.
		if redirects != 2 {
			return &ProviderError{"Cover Art Archive returned an image without the documented redirects."}
		}
		format := coverArtImageFormats[suffix]
		mediaType, _, mimeErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if mimeErr != nil || mediaType != format[0] {
			return &ProviderError{"Cover Art Archive returned an unexpected image type."}
		}
		if resp.ContentLength > maxArtworkBytes {
			return &ProviderError{"Cover Art Archive image exceeds the 2 MiB artwork limit."}
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxArtworkBytes+1))
		if readErr != nil || len(data) == 0 || len(data) > maxArtworkBytes {
			return &ProviderError{"Cover Art Archive returned an unreadable, empty or oversized image."}
		}
		cfg, name, e := image.DecodeConfig(bytes.NewReader(data))
		if e != nil || name != format[1] || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxCoverArtSide || cfg.Height > maxCoverArtSide || cfg.Width*cfg.Height > maxCoverArtPixels {
			return &ProviderError{"Cover Art Archive image has an unsupported format or size."}
		}
		if _, _, e = image.Decode(bytes.NewReader(data)); e != nil {
			return &ProviderError{"Cover Art Archive image could not be decoded."}
		}
		result.Format, result.Width, result.Height, result.SHA256, result.Data = suffix, cfg.Width, cfg.Height, artworkHash(data), data
		return nil
	})
	if err != nil {
		return coverArtImage{}, err
	}
	return result, nil
}

// coverArtArchive requests release listings and, offline only, exact images.
// It never follows image URLs from a listing.
type coverArtArchive struct {
	db       *sql.DB
	disabled bool
	client   *http.Client
	dispatch chan struct{}
	ttl      time.Duration
	pace
}

func newCoverArtArchive(db *sql.DB) *coverArtArchive {
	return &coverArtArchive{
		db:       db,
		client:   &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		dispatch: make(chan struct{}, 1),
		ttl:      time.Hour,
		pace:     pace{interval: time.Second},
	}
}

func (c *coverArtArchive) listing(ctx context.Context, release string) (result coverArtListing, resultErr error) {
	if !mbid.MatchString(release) {
		return coverArtListing{}, errors.New("release identifier must be a canonical MusicBrainz identifier")
	}
	done, err := c.begin(ctx)
	if err != nil {
		return coverArtListing{}, err
	}
	defer done()
	if c.db != nil {
		// A recent validated listing needs no request, pause or cooldown.
		hit, at, e := cached(c.db, "cover_art_cache", release, c.ttl, &result)
		if e != nil {
			return coverArtListing{}, &ProviderError{"Cover Art Archive cache could not be read."}
		}
		if hit {
			if result.Release != release || !validCoverArtImages(result.Images) {
				return coverArtListing{}, &ProviderError{"Cover Art Archive cache contains an inconsistent release listing."}
			}
			if err = checkProviderRequest(ctx); err != nil {
				return coverArtListing{}, err
			}
			result.At = at
			return result, nil
		}
	}
	err = c.exchange(ctx, "https://coverartarchive.org/release/"+release+"/", "application/json", func(location string, hop int) (string, error) {
		return coverArtRedirect(location, release, hop)
	}, func(resp *http.Response) error {
		mediaType, _, mimeErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if mimeErr != nil || mediaType != "application/json" {
			return &ProviderError{"Cover Art Archive returned an unexpected response type."}
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
		if readErr != nil || len(body) > 1<<20 {
			return &ProviderError{"Cover Art Archive returned an unreadable or oversized listing."}
		}
		var e error
		if result, e = readCoverArtListing(body, release); e != nil {
			return &ProviderError{"Cover Art Archive returned an unsupported release listing."}
		}
		result.At = time.Now().UTC()
		return nil
	})
	if err != nil {
		return coverArtListing{}, err
	}
	// Only a complete validated listing is reused. A failed cache write keeps
	// the valid listing; the next request asks again.
	if c.db != nil {
		if err := keep(c.db, "cover_art_cache", release, result.At, c.ttl, result); err != nil {
			log.Printf("Cover Art Archive listing was not cached: %v", err)
		}
	}
	return result, nil
}

// begin admits one request at a time and loads the saved cooldown. The caller
// must call the returned function when it finishes.
func (c *coverArtArchive) begin(ctx context.Context) (func(), error) {
	done, err := lockProviderRequest(ctx, c.dispatch)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (func(), error) { done(); return nil, e }
	if c.disabled {
		return fail(&ProviderError{"Cover Art Archive cooldown is unavailable; manual recovery is required."})
	}
	if c.db == nil {
		return done, nil
	}
	var saved string
	err = c.db.QueryRowContext(ctx, "SELECT until FROM cover_art_cooldown WHERE id=1").Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return done, nil
	}
	if err != nil {
		return fail(&ProviderError{"Cover Art Archive cooldown could not be checked."})
	}
	if saved == "pending" {
		return fail(&ProviderError{"Cover Art Archive request was interrupted before its cooldown was saved; manual recovery is required."})
	}
	at, err := time.Parse(time.RFC3339Nano, saved)
	if err != nil {
		return fail(&ProviderError{"Cover Art Archive cooldown is invalid."})
	}
	c.mu.Lock()
	if at.After(c.next) {
		c.next = at
	}
	c.mu.Unlock()
	return done, nil
}

// exchange sends one paced request chain after begin. It follows only the
// redirects that next validates: a 307 first and a 302 second. read receives
// the final 200 response before the cooldown is saved. A transport failure
// after dispatch leaves the cooldown pending for manual recovery.
func (c *coverArtArchive) exchange(ctx context.Context, target, accept string, next func(location string, hop int) (string, error), read func(*http.Response) error) (resultErr error) {
	if err := c.reserve(ctx, "Cover Art Archive", "a pause between requests"); err != nil {
		return err
	}
	if err := checkProviderRequest(ctx); err != nil {
		return err
	}
	if c.db != nil {
		if _, err := c.db.ExecContext(ctx, "INSERT INTO cover_art_cooldown(id,until) VALUES(1,'pending') ON CONFLICT(id) DO UPDATE SET until='pending'"); err != nil {
			return &ProviderError{"Cover Art Archive request could not be reserved."}
		}
	}
	unknownCooldown := false
	defer func() {
		if unknownCooldown {
			// The server may have sent a cooldown that never reached us.
			c.disabled = true
			return
		}
		c.mu.Lock()
		if next := time.Now().Add(c.interval); next.After(c.next) {
			c.next = next
		}
		at := c.next
		c.mu.Unlock()
		if c.db != nil {
			if _, err := c.db.Exec("INSERT INTO cover_art_cooldown(id,until) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET until=excluded.until", at.UTC().Format(time.RFC3339Nano)); err != nil {
				c.disabled = true
				resultErr = &ProviderError{"Cover Art Archive cooldown could not be saved; manual recovery is required."}
			}
		}
	}()
	for hop := 0; hop < 3; hop++ {
		if hop > 0 {
			if err := c.reserve(ctx, "Cover Art Archive", "a pause between requests"); err != nil {
				return err
			}
			if err := checkProviderRequest(ctx); err != nil {
				return err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return &ProviderError{"Cover Art Archive request could not be prepared."}
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", accept)
		releaseGuard := func() {}
		if guard, ok := ctx.Value(coverArtDispatchGuardKey{}).(func() (func(), error)); ok {
			releaseGuard, err = guard()
			if err != nil {
				return err
			}
		}
		resp, err := func() (*http.Response, error) {
			defer releaseGuard()
			return c.client.Do(req)
		}()
		if err != nil {
			unknownCooldown = true
			return &ProviderError{"Cover Art Archive could not be reached; its cooldown is unknown and manual recovery is required."}
		}
		if wait := retryAfter(resp.Header); wait > 0 {
			c.mu.Lock()
			if until := time.Now().Add(wait); until.After(c.next) {
				c.next = until
			}
			c.mu.Unlock()
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			c.pause(resp.Header)
		}
		if (hop == 0 && resp.StatusCode == http.StatusTemporaryRedirect) || (hop == 1 && resp.StatusCode == http.StatusFound) {
			target, err = next(resp.Header.Get("Location"), hop)
			resp.Body.Close()
			if err != nil {
				return err
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return &ProviderError{fmt.Sprintf("Cover Art Archive returned HTTP %d.", resp.StatusCode)}
		}
		err = read(resp)
		resp.Body.Close()
		return err
	}
	return &ProviderError{"Cover Art Archive returned too many redirects."}
}

// CoverArtObservation records a request about an inspected release, without
// assigning identity or authority to the returned summaries.
type CoverArtObservation struct {
	Number                                    int
	Release, InspectionToken, Status, Failure string
	AttemptedAt                               time.Time
	Preview                                   *CoverArtPreview `json:",omitempty"`
}

type CoverArtPreview struct {
	Release, InspectionToken string
	InspectionNumber         int
	InspectionAt, At         time.Time
	Images                   []coverArtSummary
}

type coverArtEvidenceError struct{}

func (*coverArtEvidenceError) Error() string { return "unsupported saved artwork evidence" }

// Saved observations must not silently turn missing or null values into zero values.
func readSavedCoverArt(raw []byte, required []string, dst any) error {
	invalid := func() error { return &coverArtEvidenceError{} }
	var fields map[string]json.RawMessage
	names := append(append([]string(nil), required...), "Preview")
	if json.Unmarshal(raw, &fields) != nil || fields == nil || rejectRepeatedLayoutFields(raw, names...) != nil {
		return invalid()
	}
	for _, name := range required {
		found := false
		for key, value := range fields {
			if strings.EqualFold(key, name) {
				found = len(value) != 0 && string(value) != "null"
				break
			}
		}
		if !found {
			return invalid()
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return invalid()
	}
	return nil
}

func (o *CoverArtObservation) UnmarshalJSON(raw []byte) error {
	type wire CoverArtObservation
	var value wire
	if err := readSavedCoverArt(raw, []string{"Number", "Release", "InspectionToken", "Status", "Failure", "AttemptedAt"}, &value); err != nil {
		return err
	}
	*o = CoverArtObservation(value)
	return nil
}

func (p *CoverArtPreview) UnmarshalJSON(raw []byte) error {
	type wire CoverArtPreview
	var value wire
	if err := readSavedCoverArt(raw, []string{"Release", "InspectionToken", "InspectionNumber", "InspectionAt", "At", "Images"}, &value); err != nil {
		return err
	}
	*p = CoverArtPreview(value)
	return nil
}

func (s *coverArtSummary) UnmarshalJSON(raw []byte) error {
	type wire coverArtSummary
	var value wire
	if err := readSavedCoverArt(raw, []string{"ID", "Approved", "Front", "Back", "Types", "Comment"}, &value); err != nil {
		return err
	}
	for _, kind := range value.Types {
		if strings.TrimSpace(kind) == "" || len(kind) > 128 || !text(kind) {
			return &coverArtEvidenceError{}
		}
	}
	*s = coverArtSummary(value)
	return nil
}

func (p RecordingObservation) CoverArtToken() string {
	if p.Inspection.Preview == nil {
		return ""
	}
	var number int
	if p.CoverArt != nil {
		number = p.CoverArt.Number
	}
	b, err := json.Marshal(struct {
		Selection  string
		Inspection RecordingInspection
		Number     int
	}{p.token(), p.Inspection, number})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// coverArtListing is an observation only. It contains no image URLs or bytes.
type coverArtListing struct {
	Release string
	Images  []coverArtSummary
	// At is when the provider response was received; a cache hit keeps it.
	At time.Time `json:"-"`
}

func (l *coverArtListing) UnmarshalJSON(raw []byte) error {
	type wire coverArtListing
	var value wire
	if !utf8.Valid(raw) || !validJSONUnicode(raw) {
		return &coverArtEvidenceError{}
	}
	if err := readSavedCoverArt(raw, []string{"Release", "Images"}, &value); err != nil {
		return err
	}
	*l = coverArtListing(value)
	return nil
}

type coverArtSummary struct {
	ID                    string
	Approved, Front, Back bool
	Types                 []string
	Comment               string
}

func validCoverArtImages(images []coverArtSummary) bool {
	if images == nil || len(images) > 100 {
		return false
	}
	seen := make(map[string]bool, len(images))
	for _, image := range images {
		n, err := strconv.ParseUint(image.ID, 10, 64)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != image.ID || seen[image.ID] {
			return false
		}
		seen[image.ID] = true
		if image.Types == nil || len(image.Types) > 32 || len(image.Comment) > 1024 || (image.Comment != "" && !text(image.Comment)) {
			return false
		}
	}
	return true
}

func readCoverArtListing(body []byte, release string) (coverArtListing, error) {
	bad := errors.New("Cover Art Archive returned an unsupported release listing")
	if !mbid.MatchString(release) || len(body) > 1<<20 || !utf8.Valid(body) || !validJSONUnicode(body) || rejectRepeatedLayoutFields(body, "release", "images") != nil {
		return coverArtListing{}, bad
	}
	var root struct {
		Release string          `json:"release"`
		Images  json.RawMessage `json:"images"`
	}
	if json.Unmarshal(body, &root) != nil {
		return coverArtListing{}, bad
	}
	u, err := url.Parse(root.Release)
	if err != nil || u.Scheme != "https" || u.Host != "musicbrainz.org" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.EscapedPath() != "/release/"+release {
		return coverArtListing{}, bad
	}
	result := coverArtListing{Release: release, Images: make([]coverArtSummary, 0)}
	_, err = layoutArray(root.Images, 100, "cover art summaries", func(raw json.RawMessage) error {
		if rejectRepeatedLayoutFields(raw, "id", "approved", "front", "back", "types", "comment") != nil {
			return bad
		}
		var item struct {
			ID       json.RawMessage `json:"id"`
			Approved *bool           `json:"approved"`
			Front    *bool           `json:"front"`
			Back     *bool           `json:"back"`
			Types    json.RawMessage `json:"types"`
			Comment  *string         `json:"comment"`
		}
		if json.Unmarshal(raw, &item) != nil || item.Approved == nil || item.Front == nil || item.Back == nil || item.Comment == nil {
			return bad
		}
		id := string(item.ID)
		if strings.HasPrefix(id, `"`) && json.Unmarshal(item.ID, &id) != nil {
			return bad
		}
		types := make([]string, 0)
		_, e := layoutArray(item.Types, 32, "cover art types", func(value json.RawMessage) error {
			var kind string
			if json.Unmarshal(value, &kind) != nil || strings.TrimSpace(kind) == "" || len(kind) > 128 || !text(kind) {
				return bad
			}
			types = append(types, kind)
			return nil
		})
		if e != nil {
			return bad
		}
		result.Images = append(result.Images, coverArtSummary{ID: id, Approved: *item.Approved, Front: *item.Front, Back: *item.Back, Types: types, Comment: *item.Comment})
		return nil
	})
	if err != nil || !validCoverArtImages(result.Images) {
		return coverArtListing{}, bad
	}
	return result, nil
}

// ObserveCoverArt lists only the currently inspected release. It never fetches
// returned image URLs and does not establish that the source has that edition.
func (s *Store) ObserveCoverArt(ctx context.Context, id int64, rev int, token string, consent bool) error {
	if !consent {
		return errors.New("separate Cover Art Archive listing consent is required")
	}
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && (j.Revision != rev || !j.CanLookup()) {
		err = errors.New("review changed; reload before requesting")
	}
	var release, inspection string
	var inspectionNumber int
	var inspectionAt time.Time
	if err == nil {
		p := j.RecordingObservation()
		if p == nil || p.Inspection.Preview == nil || token == "" || token != p.CoverArtToken() {
			err = errors.New("recording selection or inspected release changed; reload before requesting")
		} else {
			release = p.Inspection.Preview.Layout.Release
			inspection = token
			inspectionNumber, inspectionAt = p.Inspection.Preview.Number, p.Inspection.Preview.At
			if !mbid.MatchString(release) {
				err = errors.New("inspected release identifier is invalid")
			}
		}
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		p := j.RecordingSearch.Selected
		var number int
		var prior *CoverArtPreview
		if p.CoverArt != nil {
			number = p.CoverArt.Number
			prior = p.CoverArt.Preview
		}
		p.CoverArt = &CoverArtObservation{Number: number + 1, Release: release, InspectionToken: inspection, Status: "incomplete", AttemptedAt: time.Now().UTC(), Preview: prior}
		j.decision = "Cover Art Archive listing started; no identity or processing permission granted."
		err = checkRecordingObservationSize(j)
		if err == nil {
			err = s.save(&j)
		}
	}
	var raw string
	if err == nil {
		err = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	checkLocked := func() (Job, error) {
		current, e := s.current(id, j)
		if e != nil {
			return current, e
		}
		var now string
		if e = s.db.QueryRow("SELECT body FROM jobs WHERE id=? AND octet_length(body)<=?", id, MaxInitialRecordBytes).Scan(&now); e != nil {
			return current, e
		}
		if now != raw {
			return current, errors.New("saved review evidence changed; result discarded")
		}
		return current, s.checkTitleSource(current)
	}
	check := func() error { s.mu.Lock(); defer s.mu.Unlock(); _, e := checkLocked(); return e }
	guard := func() (func(), error) {
		s.mu.Lock()
		if _, e := checkLocked(); e != nil {
			s.mu.Unlock()
			return nil, e
		}
		return s.mu.Unlock, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done, requestErr := s.metadataJob(ctx)
	var listing coverArtListing
	if requestErr == nil {
		defer done()
		if requestErr = check(); requestErr == nil {
			requestCtx := context.WithValue(ctx, providerRequestCheckKey{}, check)
			requestCtx = context.WithValue(requestCtx, coverArtDispatchGuardKey{}, guard)
			listing, requestErr = s.coverArt.listing(requestCtx, release)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := checkLocked()
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		requestErr = ctx.Err()
	}
	p := current.RecordingSearch.Selected.CoverArt
	if requestErr == nil {
		p.Status = "observed"
		p.Preview = &CoverArtPreview{Release: release, InspectionToken: inspection, InspectionNumber: inspectionNumber, InspectionAt: inspectionAt, At: listing.At, Images: listing.Images}
		if err = checkRecordingObservationSize(current); err != nil {
			requestErr = err
		}
	}
	if requestErr != nil {
		p.Status = "failed"
		p.Failure = requestErr.Error()
		if len(p.Failure) > 1000 || !utf8.ValidString(p.Failure) || !text(p.Failure) {
			p.Failure = "Request failed or response could not be safely retained."
		}
		p.Preview = j.RecordingSearch.Selected.CoverArt.Preview
	}
	if err = checkRecordingObservationSize(current); err != nil {
		return errors.Join(requestErr, err)
	}
	current.decision = "Cover Art Archive listing: " + p.Status + "; no identity, metadata or processing permission granted."
	if err = s.save(&current); err != nil {
		return err
	}
	return requestErr
}

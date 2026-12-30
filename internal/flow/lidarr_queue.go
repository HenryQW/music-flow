package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// LidarrQueue reads Lidarr's download queue to tell whether Lidarr may still
// be importing a release group. It sends GET requests only. The API key is
// read from its mounted file for each check and sent only in the X-Api-Key
// header, never in an address; it is never shown, logged or recorded.
// Requests follow no redirects, and each request's time, each page's size and
// the page count are bounded. A nil LidarrQueue is not set up: every check
// fails and nothing is sent.
type LidarrQueue struct {
	base    *url.URL
	keyFile string
	client  *http.Client
	// timeout bounds each page request, from sending to the end of the body.
	timeout time.Duration
}

const (
	// Each record embeds its album, so pages stay small to fit 1 MiB.
	lidarrQueuePageSize  = 25
	lidarrQueuePages     = 20
	lidarrQueueBody      = 1 << 20
	lidarrQueueTitles    = 10
	lidarrQueueTitleRune = 200
)

var lidarrKey = regexp.MustCompile(`^[\x21-\x7e]{1,128}$`)

// NewLidarrQueue validates the queue check configuration once, at startup.
// Without an address and a key file it returns nil, which is not set up.
// Only one of the two, an address that is not a plain http or https base, or
// a key file that cannot be read is an error. Errors never repeat the
// address, which can hold user information, or the key.
func NewLidarrQueue(address, keyFile string) (*LidarrQueue, error) {
	if address == "" && keyFile == "" {
		return nil, nil
	}
	if address == "" || keyFile == "" {
		return nil, errors.New("MUSIC_FLOW_LIDARR_URL and MUSIC_FLOW_LIDARR_API_KEY_FILE must both be set, or both be unset")
	}
	base, e := url.Parse(address)
	if e != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil || base.Opaque != "" || base.RawQuery != "" || base.ForceQuery || strings.Contains(address, "#") {
		return nil, errors.New("MUSIC_FLOW_LIDARR_URL must be an http or https base address without user information, query or fragment")
	}
	q := &LidarrQueue{base: base, keyFile: keyFile, timeout: 10 * time.Second,
		client: &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if _, e = q.key(); e != nil {
		return nil, e
	}
	return q, nil
}

func (q *LidarrQueue) key() (string, error) {
	file, e := os.Open(q.keyFile)
	if e != nil {
		return "", errors.New("cannot read the Lidarr API key file")
	}
	defer file.Close()
	raw, e := io.ReadAll(io.LimitReader(file, 1025))
	defer clear(raw)
	if e != nil {
		return "", errors.New("cannot read the Lidarr API key file")
	}
	key := strings.TrimSpace(string(raw))
	if len(raw) > 1024 || !lidarrKey.MatchString(key) {
		return "", errors.New("the Lidarr API key file must hold one key of 1 to 128 visible ASCII characters")
	}
	return key, nil
}

// LidarrQueueCheck is one complete read of Lidarr's queue for a release group.
type LidarrQueueCheck struct {
	// Busy reports that Lidarr may still be importing the release group: a
	// queue item has its release group, or an item has no release group and
	// can be the same import.
	Busy bool
	// Blocking counts the items that make the queue busy, and Unknown those of
	// them without a release group. Titles names the first ten items of the
	// release group, or the first ten unknown items when it has none.
	Blocking, Unknown int
	Titles            []string
}

// Check reads every page of Lidarr's queue, including items of unknown
// artists, and reports whether Lidarr may still be importing releaseGroup, a
// MusicBrainz release group identifier. Any error means the check failed,
// never that the queue is clear. A failure that Lidarr causes is a
// *ProviderError; a cancelled ctx returns its error.
func (q *LidarrQueue) Check(ctx context.Context, releaseGroup string) (LidarrQueueCheck, error) {
	releaseGroup = strings.ToLower(strings.TrimSpace(releaseGroup))
	if !mbid.MatchString(releaseGroup) {
		return LidarrQueueCheck{}, errors.New("the release group is not a MusicBrainz identifier, so the Lidarr queue was not read")
	}
	snapshot, err := q.snapshot(ctx)
	if err != nil {
		return LidarrQueueCheck{}, err
	}
	return snapshot.check(releaseGroup), nil
}

type lidarrQueueItem struct {
	id           int64
	group, title string
}

type lidarrQueueSnapshot struct {
	first, second []lidarrQueueItem
}

func (s *lidarrQueueSnapshot) check(group string) LidarrQueueCheck {
	blocks := func(item lidarrQueueItem) bool { return item.group == "" || item.group == group }
	var check LidarrQueueCheck
	var own, unknown []string
	for i, item := range s.first {
		if !blocks(item) {
			if s.second == nil || !blocks(s.second[i]) {
				continue
			}
			item = s.second[i]
		}
		if item.group == "" && s.second != nil && s.second[i].group == group {
			item = s.second[i]
		}
		if item.group == "" {
			unknown = append(unknown, item.title)
		} else {
			own = append(own, item.title)
		}
	}
	check.Blocking, check.Unknown = len(own)+len(unknown), len(unknown)
	check.Busy = check.Blocking > 0
	if check.Titles = own; len(own) == 0 {
		check.Titles = unknown
	}
	check.Titles = check.Titles[:min(len(check.Titles), lidarrQueueTitles)]
	return check
}

func (q *LidarrQueue) snapshot(ctx context.Context) (*lidarrQueueSnapshot, error) {
	if q == nil {
		return nil, errors.New("the Lidarr queue check is not set up: MUSIC_FLOW_LIDARR_URL and MUSIC_FLOW_LIDARR_API_KEY_FILE are unset, so nothing was sent")
	}
	key, err := q.key()
	if err != nil {
		return nil, err
	}
	first, err := q.read(ctx, key)
	if err != nil {
		return nil, err
	}
	s := &lidarrQueueSnapshot{first: first}
	if len(first) <= lidarrQueuePageSize {
		return s, nil
	}
	// The order can change between pages. Require the same IDs in order on
	// both reads, and keep the blocking evidence from both observations.
	s.second, err = q.read(ctx, key)
	if err != nil {
		return nil, err
	}
	if len(first) != len(s.second) {
		return nil, lidarrQueueChanged()
	}
	for i, item := range first {
		if item.id != s.second[i].id {
			return nil, lidarrQueueChanged()
		}
	}
	return s, nil
}

func lidarrQueueChanged() error {
	return &ProviderError{"Lidarr's queue changed while it was read. Check again later."}
}

func (q *LidarrQueue) read(ctx context.Context, key string) ([]lidarrQueueItem, error) {
	var items []lidarrQueueItem
	seen := map[int64]bool{}
	total := 0
	for page := 1; page == 1 || (page-1)*lidarrQueuePageSize < total; page++ {
		p, e := q.page(ctx, key, page)
		if e != nil {
			return nil, e
		}
		switch {
		case page == 1 && *p.TotalRecords > lidarrQueuePages*lidarrQueuePageSize:
			return nil, &ProviderError{fmt.Sprintf("Lidarr's queue holds %d items, more than the %d this check reads.", *p.TotalRecords, lidarrQueuePages*lidarrQueuePageSize)}
		case page == 1:
			total = *p.TotalRecords
		case *p.TotalRecords != total:
			return nil, lidarrQueueChanged()
		}
		if len(*p.Records) != min(lidarrQueuePageSize, total-(page-1)*lidarrQueuePageSize) {
			return nil, &ProviderError{"Lidarr's queue pages do not add up to its total. Check again later."}
		}
		for _, r := range *p.Records {
			if r.ID == nil {
				return nil, &ProviderError{"Lidarr returned a queue item without an identifier."}
			}
			if seen[*r.ID] {
				return nil, lidarrQueueChanged()
			}
			seen[*r.ID] = true
			item := lidarrQueueItem{id: *r.ID, title: queueTitle(r.Title)}
			if r.Album != nil {
				group := strings.ToLower(strings.TrimSpace(r.Album.ForeignAlbumID))
				if mbid.MatchString(group) {
					item.group = group
				}
			}
			// An item without a valid release group can be the same import.
			items = append(items, item)
		}
	}
	return items, nil
}

type lidarrQueuePage struct {
	// Pointers tell missing paging fields from zero values.
	Page         *int `json:"page"`
	PageSize     *int `json:"pageSize"`
	TotalRecords *int `json:"totalRecords"`
	Records      *[]struct {
		ID    *int64 `json:"id"`
		Title string `json:"title"`
		Album *struct {
			ForeignAlbumID string `json:"foreignAlbumId"`
		} `json:"album"`
	} `json:"records"`
}

func (q *LidarrQueue) page(parent context.Context, key string, page int) (lidarrQueuePage, error) {
	var p lidarrQueuePage
	ctx, cancel := context.WithTimeout(parent, q.timeout)
	defer cancel()
	address := q.base.JoinPath("api", "v1", "queue")
	address.RawQuery = url.Values{"page": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(lidarrQueuePageSize)}, "includeAlbum": {"true"}, "includeUnknownArtistItems": {"true"}}.Encode()
	request, e := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if e != nil {
		return p, &ProviderError{"The Lidarr queue request could not be prepared."}
	}
	request.Header.Set("X-Api-Key", key)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", userAgent)
	failed := func(e error, message string) error {
		if err := parent.Err(); err != nil {
			return err
		}
		if errors.Is(e, context.DeadlineExceeded) {
			return &ProviderError{"Lidarr did not answer in time."}
		}
		return &ProviderError{message}
	}
	release, e := lockAutomationDispatch(ctx)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			return p, failed(e, "Lidarr did not answer in time.")
		}
		return p, e
	}
	response, e := q.client.Do(request)
	release()
	if e != nil {
		return p, failed(e, "Lidarr could not be reached.")
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode >= 300 && response.StatusCode < 400:
		return p, &ProviderError{fmt.Sprintf("Lidarr redirected the queue request (HTTP %d). Redirects are not followed; check MUSIC_FLOW_LIDARR_URL.", response.StatusCode)}
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return p, &ProviderError{fmt.Sprintf("Lidarr refused the API key (HTTP %d).", response.StatusCode)}
	case response.StatusCode != http.StatusOK:
		return p, &ProviderError{fmt.Sprintf("Lidarr returned an unexpected response (HTTP %d).", response.StatusCode)}
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, lidarrQueueBody+1))
	if e != nil {
		return p, failed(e, "The Lidarr queue response was interrupted.")
	}
	if len(body) > lidarrQueueBody {
		return p, &ProviderError{"A Lidarr queue page exceeded 1 MiB."}
	}
	if json.Unmarshal(body, &p) != nil || p.Page == nil || *p.Page != page || p.PageSize == nil || *p.PageSize != lidarrQueuePageSize || p.TotalRecords == nil || *p.TotalRecords < 0 || p.Records == nil {
		return p, &ProviderError{"Lidarr returned queue data that could not be read."}
	}
	return p, nil
}

// queueTitle bounds a queue item title for display.
func queueTitle(title string) string {
	title = strings.TrimSpace(strings.ToValidUTF8(title, "\uFFFD"))
	if r := []rune(title); len(r) > lidarrQueueTitleRune {
		title = string(r[:lidarrQueueTitleRune]) + "…"
	}
	if title == "" {
		return "Untitled queue item"
	}
	return title
}

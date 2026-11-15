package flow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"
)

// PositionRelationshipRecord is an observation for one captured position, even
// without a local member. It is not a job draft and is never promoted at approval.
type PositionRelationshipRecord struct {
	Number      int
	AttemptedAt time.Time
	Failure     string
	Observation *PositionRelationshipObservation
}
type PositionRelationshipObservation struct {
	At       time.Time
	Evidence RelationshipEvidence
}
type PositionRelationshipPage struct {
	Position LayoutPosition
	Index    int
	Token    string
	Record   PositionRelationshipRecord
}

func positionCaptureToken(p LayoutRecord) string {
	// Sibling observations are deliberately excluded from capture identity.
	raw, _ := json.Marshal(struct {
		Number  int
		Capture *LayoutCapture
	}{p.Number, p.Preview})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func positionRequestToken(capture string, index, attempt int) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d", capture, index, attempt))))
}

// Called with the store lock held, including after pacing and before each retry.
func (s *Store) checkPositionRequest(release, anchor int64, index, attempt int, capture string) (LayoutRecord, error) {
	p, err := s.layoutRecord(release)
	if err != nil {
		return p, err
	}
	if p.Preview == nil || p.Failure != "" || index < 0 || index >= len(p.Preview.Layout.Positions) || p.Preview.Binding.Anchor != anchor || positionCaptureToken(p) != capture || p.Positions[index].Number != attempt {
		return p, errors.New("position request is stale: capture a complete current layout and review this exact position again")
	}
	current, err := s.layoutBinding(release, anchor, true)
	if err != nil {
		return p, err
	}
	if !reflect.DeepEqual(current, p.Preview.Binding) {
		return p, errors.New("position request is stale: release membership, identity, review or source changed")
	}
	return p, nil
}

// ObservePositionRelationships makes one consented recording lookup. The server
// selects the recording from the exact saved position, not from a submitted ID.
func (s *Store) ObservePositionRelationships(ctx context.Context, release, anchor int64, index int, token string, consent bool) error {
	if !consent {
		return errors.New("separate position relationship lookup consent is required")
	}
	if release < 1 || anchor < 1 || index < 0 || len(token) != 64 {
		return errors.New("invalid position relationship request")
	}
	s.mu.Lock()
	p, err := s.layoutRecord(release)
	capture := positionCaptureToken(p)
	attempt := p.Positions[index].Number
	if err == nil && token != positionRequestToken(capture, index, attempt) {
		err = errors.New("position form is stale; reload and review the saved position")
	}
	if err == nil {
		p, err = s.checkPositionRequest(release, anchor, index, attempt, capture)
	}
	if err == nil {
		row := p.Positions[index]
		row.Number++
		row.AttemptedAt, row.Failure = time.Now().UTC(), "Position request is incomplete. Earlier observation is kept; request again if interrupted."
		if p.Positions == nil {
			p.Positions = make(map[int]PositionRelationshipRecord)
		}
		p.Positions[index] = row
		err = s.saveLayout(release, anchor, p, fmt.Sprintf("position %d request %d started; earlier observation retained.", index+1, row.Number))
		attempt = row.Number
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	recording := p.Preview.Layout.Positions[index].Recording
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, err := s.checkPositionRequest(release, anchor, index, attempt, capture)
		return err
	})
	done, err := s.metadataJob(ctx)
	var observed mbRecordingRelations
	if err == nil {
		defer done()
		observed, err = s.MusicBrainz.recordingRelations(ctx, recording)
		if err == nil && observed.ID != recording {
			err = errors.New("MusicBrainz returned a different recording from the exact requested recording")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Always reread: another position may have completed while transport ran.
	current, readErr := s.layoutRecord(release)
	if readErr != nil {
		return readErr
	}
	if positionCaptureToken(current) != capture || current.Positions[index].Number != attempt {
		return errors.New("a newer layout or position attempt exists; late result was discarded")
	}
	if _, checkErr := s.checkPositionRequest(release, anchor, index, attempt, capture); checkErr != nil {
		err = checkErr
	}
	if err == nil {
		err = ctx.Err()
	}
	row := current.Positions[index]
	if err == nil {
		previous := row.Observation
		row.Observation = &PositionRelationshipObservation{At: time.Now().UTC(), Evidence: recordingRelationshipEvidence(observed)}
		row.Failure = ""
		current.Positions[index] = row
		if saveErr := s.saveLayout(release, anchor, current, fmt.Sprintf("position %d request %d saved UNAPPROVED relationships only.", index+1, attempt)); saveErr == nil {
			return nil
		} else {
			err = saveErr
		}
		row.Observation = previous
	}
	row.Failure = err.Error()
	if len(row.Failure) > 2000 {
		row.Failure = "Position relationship request failed; earlier observation was kept."
	}
	current.Positions[index] = row
	if saveErr := s.saveLayout(release, anchor, current, fmt.Sprintf("position %d request %d failed; earlier observation retained.", index+1, attempt)); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

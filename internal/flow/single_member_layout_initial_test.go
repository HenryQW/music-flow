package flow

import (
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"go.senan.xyz/taglib"
)

func TestSingleMemberLayoutInitialApproval(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()

	j, sourcePath, provider := checkedTitle(t, s)
	if err := taglib.WriteTags(sourcePath, map[string][]string{"TRACKNUMBER": {"1/3"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	plan, err := s.Associate([]int64{j.ID})
	if err != nil || plan.Blocked != nil || len(plan.Tracks) != 1 || j.Release != nil || j.Approved != nil {
		t.Fatalf("one unapproved source association: %+v, %v", plan, err)
	}
	if err := s.Join([]int64{j.ID}, revisions(j), true, "Synthetic booklet identifies this local release member"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Release == nil || j.State != "review" || j.Approved != nil {
		t.Fatal("association did not retain the unapproved review")
	}

	release := layoutRelease(t)
	provider.respond(func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != "/ws/2/release/"+mbReleaseID || req.URL.Query().Get("inc") != "recordings artist-credits" || req.URL.Query().Get("fmt") != "json" {
			t.Error("unexpected native release request", req.URL)
		}
		encodeLayoutRelease(t, w, release)
		return true
	})
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ReviewTitle(j.ID, j.Revision, form(j), "Separate synthetic identity and title review", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	original, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(s.OutputPath, "unrelated.txt")
	if err := os.WriteFile(outputPath, []byte("unrelated output"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	calls := provider.count()
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	layout := layoutPage(t, s, j)
	if provider.count() != calls+1 || layout.Record.Preview == nil || layout.Record.Failure != "" || layout.Stale != "" {
		t.Fatal("native layout was not captured", layout.Record)
	}
	positions := layout.Record.Preview.Layout.Positions
	if layout.Record.Preview.Layout.Release != mbReleaseID || layout.Record.Preview.Layout.Media != 1 || len(layout.Binding.Members) != 1 || len(positions) != 3 {
		t.Fatal("layout did not retain the full native release", positions)
	}
	for i, position := range positions {
		track := release.Media[0].Tracks[i]
		local := int64(0)
		if i == 0 {
			local = j.ID
		}
		if position.Disc != 1 || position.Track != i+1 || position.Tracks != 3 || position.ReleaseTrack != track.ID || position.Recording != track.Recording.ID || position.Title != track.Title || position.Local != local {
			t.Fatal("layout changed a native position or invented a local member", position)
		}
	}
	after, err := s.List()
	if err != nil || !reflect.DeepEqual(before, after) || len(after) != 1 || after[0].Approved != nil || after[0].State != "review" {
		t.Fatal("layout observation changed, approved, or invented local jobs", err)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("layout observation queued work", err)
	}

	j = prepareInitial(t, s, j, initialInput(j))
	if j.Approved != nil || j.State != "review" {
		t.Fatal("saving the initial review approved the source")
	}
	previewNumber, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	initial, err := s.Initial()
	if err != nil || initial.Problem != "" || initial.Preview == nil || len(initial.Preview.Members) != 1 || initial.Preview.Members[0].Before.ID != j.ID {
		t.Fatal("initial preview did not freeze the one reviewed source", err)
	}
	if err := s.ApplyInitial(previewNumber, false); err == nil {
		t.Fatal("initial approval accepted without separate processing consent")
	}
	if current := mustJob(t, s); !reflect.DeepEqual(current, j) {
		t.Fatal("refused consent changed the reviewed source")
	}
	s.Close()
	s = reopen()
	kept := layoutPage(t, s, j)
	if !reflect.DeepEqual(kept.Record.Preview, layout.Record.Preview) {
		t.Fatal("restart lost the captured layout")
	}
	frozen, err := s.Initial()
	if err != nil || !reflect.DeepEqual(initial, frozen) {
		t.Fatal("restart lost the frozen initial review and evidence", err)
	}
	if err := s.ApplyInitial(previewNumber, true); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.List()
	if err != nil || len(jobs) != 1 || jobs[0].ID != j.ID || jobs[0].State != "queued" || jobs[0].Approved == nil || jobs[0].InitialReview != nil {
		t.Fatal("consent did not approve and queue exactly the reviewed source", err)
	}
	if data, err := os.ReadFile(sourcePath); err != nil || !reflect.DeepEqual(data, original) {
		t.Fatal("source changed", err)
	}
	if data, err := os.ReadFile(outputPath); err != nil || string(data) != "unrelated output" {
		t.Fatal("unrelated output changed", err)
	}
}

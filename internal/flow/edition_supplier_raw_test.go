package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
)

func alterEditionSupplier(t *testing.T, s *Store, peer Job, kind string) {
	t.Helper()
	raw := editionReviewRaw(t, s, peer.ID)
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	identity := string(body["AcceptedRecordingIdentity"])
	changed := identity
	switch kind {
	case "unknown":
		changed = `{"FutureOriginalEvidence":{"origin":"must survive"},` + identity[1:]
	case "nested-unknown":
		changed = strings.Replace(identity, `"Binding":{`, `"Binding":{"FutureOriginalEvidence":"retain exactly",`, 1)
	case "folded-time":
		changed = strings.Replace(identity, `"SelectedAt":`, `"SelectedAt":null,"ſelectedAt":`, 1)
	case "consent-null-last":
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(identity), &fields); err != nil {
			t.Fatal(err)
		}
		changed = strings.Replace(identity, `"EditionAt":`+string(fields["EditionAt"]), `"EditionAt":`+string(fields["EditionAt"])+`,"EditionAt":null`, 1)
	case "hidden-membership":
		raw = strings.Replace(raw, `"Release":`+string(body["Release"]), `"Release":`+string(body["Release"])+`,"Releaſe":{"ID":999999}`, 1)
	case "membership-consent":
		var membership map[string]json.RawMessage
		if err := json.Unmarshal(body["Release"], &membership); err != nil {
			t.Fatal(err)
		}
		changedMembership := strings.Replace(string(body["Release"]), `"At":`+string(membership["At"]), `"At":null`, 1)
		raw = strings.Replace(raw, `"Release":`+string(body["Release"]), `"Release":`+changedMembership, 1)
	case "membership-inner":
		membership := string(body["Release"])
		changedMembership := strings.Replace(membership, `"ID":`+fmt.Sprint(peer.Release.ID), `"ID":`+fmt.Sprint(peer.Release.ID)+`,"ID":999999`, 1)
		raw = strings.Replace(raw, `"Release":`+membership, `"Release":`+changedMembership, 1)
	case "malformed-hidden-membership":
		raw = strings.Replace(raw, `"Release":`+string(body["Release"]), `"Release":`+string(body["Release"])+`,"Release":{"ID":999999}`, 1)
		changed = strings.Replace(identity, `"Binding":{`, `"Binding":{"Future":"retain exactly",`, 1)
	case "hidden-identity":
		raw = strings.Replace(raw, `"AcceptedRecordingIdentity":`, `"AcceptedRecordingIdentity":{"Binding":{"Future":"retain"}},"AcceptedRecordingIdentity":`, 1)
	case "duplicate":
		changed = strings.Replace(identity, `"RecordingAt":`, `"RecordingAt":null,"RecordingAt":`, 1)
	case "folded-duplicate":
		changed = strings.Replace(identity, `"RecordingAt":`, `"RecordingAt":null,"reCORDING\u0041t":`, 1)
	case "source":
		raw = strings.Replace(raw, `"SourceHash":`, `"SourceHash":"earlier-contradictory-source","SourceHaſh":`, 1)
	case "approval":
		raw = strings.Replace(raw, `"Approved":`, `"Approved":null,"Approved":`, 1)
	case "outer-surrogate":
		raw = `{"Future":"\ud800",` + raw[1:]
	case "approved-position":
		approved := string(body["Approved"])
		bad := strings.Replace(approved, `"TRACKNUMBER":`, `"tracknumber":["invalid"],"TRACKNUMBER":`, 1)
		raw = strings.Replace(raw, `"Approved":`+approved, `"Approved":`+bad, 1)
	case "surrogate":
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(identity), &fields); err != nil {
			t.Fatal(err)
		}
		changed = strings.Replace(identity, `"RecordingNote":`+string(fields["RecordingNote"]), `"RecordingNote":"original \ud800 evidence"`, 1)
	case "byte-only":
		changed = "{ \n" + identity[1:]
	case "job-byte-only":
		raw += " \n"
	case "oversized":
		changed = "{" + strings.Repeat(" ", maxRecordingObservationBytes) + identity[1:]
	case "state":
		raw = strings.Replace(raw, `"State":`, `"State":"replaced","State":`, 1)
	case "membership":
		raw = strings.Replace(raw, `"Release":`, `"Release":null,"Releaſe":`, 1)
	}
	if changed != identity {
		raw = strings.Replace(raw, `"AcceptedRecordingIdentity":`+identity, `"AcceptedRecordingIdentity":`+changed, 1)
	}
	if raw == editionReviewRaw(t, s, peer.ID) {
		t.Fatal("mutation did not reach the stored supplier", kind)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, peer.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEditionReuseRawSupplierRefusal(t *testing.T) {
	run := func(supplierSet, stage, kind string) {
		t.Run(supplierSet+"/"+stage+"/"+kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			if supplierSet != "only" {
				extra := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "independent-peer.flac", mbReleaseID, 3)), false)
				extra.State = "published"
				if err := s.save(&extra); err != nil {
					t.Fatal(err)
				}
				if err := s.Join([]int64{peer.ID, j.ID, extra.ID}, revisions(peer, j, extra), true, "Independent shared edition membership"); err != nil {
					t.Fatal(err)
				}
				peer, j = jobAt(t, s, peer.Source), jobAt(t, s, j.Source)
				if supplierSet == "selected" {
					peer = jobAt(t, s, extra.Source)
				}
			}
			if err := peer.checkPublishedAcceptedEvidence(); err != nil {
				t.Fatal("supplier was not genuinely promoted", err)
			}
			p, err := s.EditionReuse(j.ID)
			if err != nil || p.Problem != "" {
				t.Fatal(p.Problem, err)
			}
			var number int64
			if stage != "preview" && stage != "save" {
				j = chooseEdition(t, s, j)
			}
			if stage == "initial-preview" || stage == "initial-view" || stage == "initial-apply" {
				j = prepareInitial(t, s, j, initialInput(j))
			}
			if stage == "initial-view" || stage == "initial-apply" {
				number, err = s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
			}
			alterEditionSupplier(t, s, peer, kind)
			before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
			switch stage {
			case "preview":
				var page EditionReusePage
				page, err = s.EditionReuse(j.ID)
				if err == nil && page.Problem != "" {
					err = fmt.Errorf("%s", page.Problem)
				}
			case "save":
				err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, p.Positions[1].ReleaseTrack, "Independent actual edition source material", true)
			case "ordinary":
				err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate recording/performance evidence", false, false, false, true, j.Profile)
			case "prepare":
				err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
			case "initial-preview":
				_, err = s.PreviewInitial(revisions(j))
			case "initial-view":
				var page InitialPage
				page, err = s.Initial()
				if err == nil && page.Problem != "" {
					err = fmt.Errorf("%s", page.Problem)
				}
			case "initial-apply":
				err = s.ApplyInitial(number, true)
			}
			if err == nil {
				t.Error("supplier raw evidence was silently normalized, discarded or excluded")
			}
			if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Error("raw supplier refusal changed complete jobs, draft, preview, History, queue or files")
			}
		})
	}

	// Keep a healthy second supplier: silently ignoring the malformed peer would let preview succeed.
	for _, kind := range []string{"unknown", "nested-unknown", "duplicate", "folded-duplicate", "folded-time", "consent-null-last", "surrogate", "oversized", "source", "approval", "outer-surrogate", "approved-position", "state", "membership", "membership-consent", "hidden-membership", "membership-inner", "malformed-hidden-membership", "hidden-identity"} {
		run("other", "preview", kind)
	}
	run("only", "preview", "nested-unknown")
	run("selected", "preview", "hidden-identity")

	// Once a snapshot exists, even valid JSON with changed bytes is stale.
	// Check a malformed sole supplier and both types of byte change at each consumer.
	for _, stage := range []string{"save", "ordinary", "prepare", "initial-preview", "initial-view", "initial-apply"} {
		run("only", stage, "nested-unknown")
		run("selected", stage, "byte-only")
		run("other", stage, "job-byte-only")
	}
}

func TestEditionReuseRawSupplierValidControls(t *testing.T) {
	for _, paired := range []bool{false, true} {
		t.Run(fmt.Sprint(paired), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			extra := identityApprovalReview(t, s, "second-supplier.flac", mbReleaseID, 3)
			extra.RecordingSearch.Selected.Inspection.Preview.Millis["Case"] = 1
			extra.RecordingSearch.Selected.Inspection.Preview.Millis["case"] = 2
			extra.RecordingSearch.Selected.Inspection.Preview.Millis["Caſe"] = 3
			extra.RecordingSearch.Selected.Inspection.Preview.Millis["1"] = 4
			extra.RecordingSearch.Selected.Inspection.Preview.Millis["01"] = 5
			// Promote through the real observation/consent consumer, never reseal an accepted identity.
			if err := s.save(&extra); err != nil {
				t.Fatal(err)
			}
			extra = jobAt(t, s, extra.Source)
			track := extra.RecordingObservation().Inspection.Preview.Layout.Positions[2].ReleaseTrack
			if _, err := s.SetRecordingIdentityDraft(extra.ID, extra.Revision, extra.RecordingIdentityToken(), track, form(extra), true, "Original literal � and 😀 recording evidence", recordingEditionReference, recordingInventoryNote, true, true, false); err != nil {
				t.Fatal(err)
			}
			extra = identityApprove(t, s, jobAt(t, s, extra.Source), false)
			extra.State = "published"
			if err := s.save(&extra); err != nil {
				t.Fatal(err)
			}
			// Extra exact duration-map keys do not change the complete position inventory.
			if err := s.Join([]int64{peer.ID, j.ID, extra.ID}, revisions(peer, j, extra), true, "Independent shared exact edition membership"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			extra = jobAt(t, s, extra.Source)
			unrelated := identityApprovalReview(t, s, "no-accepted-identity.flac", mbReleaseID, 2)
			unrelated.Release = j.Release
			if err := s.save(&unrelated); err != nil {
				t.Fatal(err)
			}
			if paired {
				raw := editionReviewRaw(t, s, extra.ID)
				raw = strings.ReplaceAll(raw, "😀", `\ud83d\ude00`)
				raw = strings.Replace(raw, `"SourceHash":`, "\"SourceHaſh\" \t : \n", 1)
				raw = strings.Replace(raw, `"AcceptedRecordingIdentity":`, "\"AcceptedRecordingIdentit\\u0079\" : \n", 1)
				raw = strings.Replace(raw, `"EditionAt":`, `"eDITION\u0041t":`, 1)
				storeEditionSupplierRaw(t, s, extra, raw)
			}
			original := extra.AcceptedRecordingIdentity
			if err := extra.checkPublishedAcceptedEvidence(); err != nil {
				t.Fatal("second peer was not genuinely promoted", err)
			}
			peerRaw, extraRaw, unrelatedRaw := editionReviewRaw(t, s, peer.ID), editionReviewRaw(t, s, extra.ID), editionReviewRaw(t, s, unrelated.ID)
			files := recoveryFiles(t, s)
			p, err := s.EditionReuse(j.ID)
			if err != nil || p.Problem != "" || len(p.Authority.Suppliers) != 2 || len(p.Authority.Members) != 4 {
				t.Fatal("valid complete authority was refused or a peer disappeared", p.Problem, err)
			}
			if err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, p.Positions[1].ReleaseTrack, "Independent current-source edition applicability", true); err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, jobAt(t, s, j.Source), paired)
			if j.AcceptedRecordingIdentity != nil || j.RecordingSearch != nil || j.AcceptedEditionReuse == nil || j.State != "queued" {
				t.Fatal("invented recipient recording authority")
			}
			found := false
			for _, supplier := range j.AcceptedEditionReuse.Authority.Suppliers {
				if supplier.ID == extra.ID {
					found = true
					if !reflect.DeepEqual(&supplier.Identity, original) {
						t.Fatal("original consent, source, identity or exact map keys changed")
					}
				}
			}
			if !found {
				t.Fatal("valid original supplier omitted")
			}
			if editionReviewRaw(t, s, peer.ID) != peerRaw || editionReviewRaw(t, s, extra.ID) != extraRaw || editionReviewRaw(t, s, unrelated.ID) != unrelatedRaw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("valid promotion changed original suppliers, unrelated evidence or files")
			}
		})
	}
}

func TestEditionReuseSupplierValidationDoesNotWidenLegacy(t *testing.T) {
	for _, kind := range []string{"source", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			alterEditionSupplier(t, s, peer, kind)
			before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
			if kind == "unknown" {
				if _, err := s.ReleaseValues(j.ID); !errors.Is(err, ErrEditionUnsupported) {
					t.Fatal("release values accepted unsupported peer evidence", err)
				}
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent ordinary manual approval without edition reuse", false, false, false, true, j.Profile); !errors.Is(err, ErrEditionUnsupported) {
					t.Fatal("ordinary approval accepted unsupported peer evidence", err)
				}
				if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("refusal changed saved evidence, history, queue or files")
				}
				return
			}
			page, err := s.EditionReuse(j.ID)
			if err == nil && page.Problem == "" {
				t.Fatal("edition reuse accepted contradictory supplier source")
			}
			if _, err := s.ReleaseValues(j.ID); err != nil {
				t.Fatal("unrelated release-value behavior changed", err)
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent ordinary manual approval without edition reuse", false, false, false, true, j.Profile); err != nil {
				t.Fatal("no-edition approval acquired a supplier gate", err)
			}
		})
	}
}

func TestEditionReuseRawSupplierRetention(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			raw := editionReviewRaw(t, s, peer.ID)
			// An equivalent stored representation must be retained, not resealed.
			raw = strings.Replace(raw, `"AcceptedRecordingIdentity":{`, "\"AcceptedRecordingIdentity\":{ \n", 1)
			storeEditionSupplierRaw(t, s, peer, raw)
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &body); err != nil {
				t.Fatal(err)
			}
			j = chooseEdition(t, s, j)
			j = identityApprove(t, s, j, initial)
			b, err := json.Marshal(j.AcceptedEditionReuse.Authority.Suppliers[0])
			if err != nil {
				t.Fatal(err)
			}
			var supplier struct{ RawEvidence string }
			if err := json.Unmarshal(b, &supplier); err != nil {
				t.Fatal(err)
			}
			var evidence map[string]json.RawMessage
			if err := json.Unmarshal([]byte(supplier.RawEvidence), &evidence); err != nil {
				t.Fatal("complete exact raw evidence missing", err)
			}
			if string(evidence["AcceptedRecordingIdentity"]) != string(body["AcceptedRecordingIdentity"]) {
				t.Fatal("original raw accepted evidence was compacted or omitted")
			}
			if editionReviewRaw(t, s, peer.ID) != raw {
				t.Fatal("supplier was rewritten")
			}
			if !reflect.DeepEqual(j.AcceptedEditionReuse.Authority.Suppliers[0].Identity, *peer.AcceptedRecordingIdentity) {
				t.Fatal("identity or prior consent changed")
			}
		})
	}
}

func TestEditionReuseRawSupplierUnrelated(t *testing.T) {
	for _, kind := range []string{"known-unrelated", "unknown-membership-field", "invalid-other-field", "duplicate-other-membership"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			other := identityApprovalReview(t, s, "truly-unrelated.flac", mbReleaseID, 3)
			raw := editionReviewRaw(t, s, other.ID)
			field := `"Release":{"ID":999999,"Note":"unrelated","At":"2026-01-01T00:00:00Z","Future":"not authority"},`
			if kind == "known-unrelated" {
				field = `"Release":{"ID":999999,"Note":"unrelated","At":"2026-01-01T00:00:00Z"},"FutureNonAuthority":"preserve",`
			}
			if kind == "invalid-other-field" {
				field = `"Release":{"ID":999999,"Future":"\ud800"},"AcceptedRecordingIdentity":{"Future":true},`
			}
			if kind == "duplicate-other-membership" {
				field = `"Release":{"ID":999998,"ID":999999},"Releaſe":null,`
			}
			raw = "{" + field + raw[1:]
			storeEditionSupplierRaw(t, s, other, raw)
			page, err := s.EditionReuse(j.ID)
			if err != nil || page.Problem != "" || len(page.Positions) < 2 {
				t.Fatal("unrelated evidence blocked edition preview", page.Problem, err)
			}
			if err := s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, page.Token, page.Positions[1].ReleaseTrack, "Independent actual-edition source evidence <recipient>", true); err != nil {
				t.Fatal("unrelated evidence blocked edition draft", err)
			}
			j, err = s.Get(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "known-unrelated" || kind == "unknown-membership-field" {
				approved := identityApprove(t, s, j, false)
				if approved.AcceptedEditionReuse == nil || len(approved.AcceptedEditionReuse.Authority.Suppliers) != 1 || !reflect.DeepEqual(approved.AcceptedEditionReuse.Authority.Suppliers[0].Identity, *peer.AcceptedRecordingIdentity) || !reflect.DeepEqual(approved.Release, j.Release) {
					t.Fatal("approval changed supplier identity or recipient membership")
				}
			} else {
				before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
				cause := map[string]string{
					"invalid-other-field":        "unsupported saved release inspection evidence",
					"duplicate-other-membership": "saved job has ambiguous duplicate classical mapping or release membership fields: release layout has a repeated Release field",
				}[kind]
				sentinel := map[string]error{"invalid-other-field": ErrEditionUnsupported, "duplicate-other-membership": errAmbiguousClassical}[kind]
				err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, true, j.Profile)
				if err == nil || !errors.Is(err, sentinel) || err.Error() != fmt.Sprintf("job %d source %q: %s", other.ID, other.Source, cause) {
					t.Fatal("approval did not identify unsafe unrelated membership", err)
				}
				if kind == "invalid-other-field" {
					var decodeErr *releaseInspectionEvidenceError
					if !errors.As(err, &decodeErr) {
						t.Fatal("approval lost the underlying Unicode fixture decode error", err)
					}
				}
				if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("refusal changed saved evidence, history, queue or files")
				}
			}
			if editionReviewRaw(t, s, other.ID) != raw {
				t.Fatal("unrelated evidence was changed")
			}
		})
	}
}

func storeEditionSupplierRaw(t *testing.T, s *Store, j Job, raw string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEditionReuseRawSupplierStoredLimit(t *testing.T) {
	for _, over := range []bool{false, true} {
		t.Run(fmt.Sprint(over), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			raw := editionReviewRaw(t, s, peer.ID)
			raw = `{"FutureNonAuthority":"",` + raw[1:]
			size := MaxInitialRecordBytes
			if over {
				size++
			}
			raw = strings.Replace(raw, `"FutureNonAuthority":""`, `"FutureNonAuthority":"`+strings.Repeat("p", size-len(raw))+`"`, 1)
			if len(raw) != size {
				t.Fatal("incorrect stored-byte limit fixture")
			}
			storeEditionSupplierRaw(t, s, peer, raw)
			before, files := editionReviewState(t, s), recoveryFiles(t, s)
			p, err := s.EditionReuse(j.ID)
			if over {
				if err == nil && p.Problem == "" {
					t.Fatal("oversized supplier admitted")
				}
				if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("capacity refusal changed durable state or files")
				}
				return
			}
			if err != nil || p.Problem != "" {
				t.Fatal("exact-boundary valid supplier refused", p.Problem, err)
			}
			j = chooseEdition(t, s, j)
			identityApprove(t, s, j, false)
			if editionReviewRaw(t, s, peer.ID) != raw {
				t.Fatal("large supplier evidence was rewritten")
			}
		})
	}
}

func TestEditionReuseRawSupplierUnclassifiable(t *testing.T) {
	for _, membership := range []string{`[]`, `{"ID":"not an integer"}`, `{"ID":9223372036854775808}`, `{"ID":1e0}`} {
		t.Run(membership, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			other := identityApprovalReview(t, s, "unclassifiable.flac", mbReleaseID, 3)
			raw := editionReviewRaw(t, s, other.ID)
			raw = `{"Release":` + membership + `,` + raw[1:]
			storeEditionSupplierRaw(t, s, other, raw)
			before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
			p, err := s.EditionReuse(j.ID)
			if err == nil && !strings.Contains(p.Problem, "unclassifiable") {
				t.Fatal("unclassifiable membership did not reach bounded refusal", p.Problem)
			}
			if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("membership classification changed state or files")
			}
		})
	}
}

func TestReviewMembershipSnapshotClassification(t *testing.T) {
	for _, tc := range []struct {
		name, membership, cause string
		sentinel                error
	}{
		{"unknown unrelated", `{"ID":2,"Future":true}`, "", nil},
		{"unknown member", `{"ID":1,"Future":true}`, "unknown release membership field", nil},
		{"duplicate ID alias", `{"ID":2,"id":3}`, "repeated ID field", errAmbiguousClassical},
		{"invalid unicode", `{"ID":2,"Future":"\ud800"}`, "invalid Unicode", ErrEditionUnsupported},
		{"missing ID", `{"Future":true}`, "cannot determine job membership", nil},
		{"null ID", `{"ID":null,"Future":true}`, "cannot determine job membership", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			target := Job{Source: "target", Release: &Membership{ID: 1}}
			other := Job{Source: "unrelated"}
			if err := s.save(&target, &other); err != nil {
				t.Fatal(err)
			}
			_, expected, err := s.listWithGroupBodies(1, "", false, target.ID)
			if err != nil {
				t.Fatal(err)
			}
			raw := editionReviewRaw(t, s, other.ID)
			raw = `{"Release":` + tc.membership + `,` + raw[1:]
			storeEditionSupplierRaw(t, s, other, raw)
			before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
			_, _, initialErr := s.listWithGroupBodies(1, "", false, target.ID)
			tx, err := s.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			writerErr := checkGroupBodies(tx, expected, 1, "", false, target.ID)
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			for phase, got := range map[string]error{"initial": initialErr, "writer": writerErr} {
				if tc.cause == "" {
					if got != nil {
						t.Fatalf("%s rejected unrelated membership: %v", phase, got)
					}
				} else if got == nil || !strings.Contains(got.Error(), tc.cause) || !strings.Contains(got.Error(), fmt.Sprintf("job %d source %q:", other.ID, other.Source)) || tc.sentinel != nil && !errors.Is(got, tc.sentinel) {
					t.Fatalf("%s lost refusal identity or cause: %v", phase, got)
				}
			}
			if editionReviewRaw(t, s, other.ID) != raw || !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("membership checks changed saved data, history, queue or files")
			}
		})
	}
}

func TestReviewAffectedMembershipSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	target := Job{Source: "target", Release: &Membership{ID: 1}}
	if err := s.save(&target); err != nil {
		t.Fatal(err)
	}
	_, expected, err := s.listWithGroupBodies(1, "", false, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw := editionReviewRaw(t, s, target.ID)
	changed := strings.Replace(raw, `"Release":{`, `"Release":{"Future":true,`, 1)
	if changed == raw {
		t.Fatal("missing release fixture")
	}
	storeEditionSupplierRaw(t, s, target, changed)
	before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
	_, _, initialErr := s.listWithGroupBodies(1, "", false, target.ID)
	want := fmt.Sprintf("job %d source %q: unknown release membership field", target.ID, target.Source)
	if initialErr == nil || initialErr.Error() != want {
		t.Fatal("affected membership was not rejected", initialErr)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	writerErr := checkGroupBodies(tx, expected, 1, "", false, target.ID)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if writerErr == nil || writerErr.Error() != "a track changed during review; reload and try again" {
		t.Fatal("writer accepted affected membership change", writerErr)
	}
	if editionReviewRaw(t, s, target.ID) != changed || !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("membership checks changed saved data, history, queue or files")
	}
}

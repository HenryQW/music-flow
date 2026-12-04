package web

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type hierarchyWebTransport struct {
	base *recordingRelationshipWebTransport
}

func (p hierarchyWebTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	const work = "44444444-4444-4444-8444-444444444444"
	const parent = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	const sibling = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	edge := func(direction, id, title string, n int) string {
		return fmt.Sprintf(`{"type":"parts","type-id":"ca8d3642-ce5f-49f8-91f2-125d72524e6a","direction":"%s","target-type":"work","attributes":["movement"],"attribute-ids":{"movement":"1d05bc4b-9884-4c9f-9f69-616f119047f3"},"ordering-key":%d,"work":{"id":"%s","title":"%s"}}`, direction, n, id, title)
	}
	var body string
	switch r.URL.Path {
	case "/ws/2/recording/" + mbRecording:
		body = fmt.Sprintf(`{"id":"%s","title":"Recording","relations":[{"type":"performance","type-id":"a3005666-a872-32c3-ad06-98af558e99b0","direction":"forward","target-type":"work","attributes":[],"work":{"id":"%s","title":"Movement <two>","relations":[%s]}}]}`, mbRecording, work, edge("backward", parent, "Parent <work>", 2))
	case "/ws/2/work/" + work:
		body = fmt.Sprintf(`{"id":"%s","title":"Movement <two>","relations":[%s]}`, work, edge("backward", parent, "Parent <work>", 2))
	case "/ws/2/work/" + parent:
		body = fmt.Sprintf(`{"id":"%s","title":"Parent <work>","relations":[%s,%s]}`, parent, edge("forward", sibling, "First", 1), edge("forward", work, "Movement <two>", 2))
	default:
		return p.base.RoundTrip(r)
	}
	p.base.calls = append(p.base.calls, r.URL.Path)
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}
func TestClassicalHierarchyReviewForm(t *testing.T) {
	f, provider := recordingRelationshipWeb(t)
	prior := http.DefaultTransport
	http.DefaultTransport = hierarchyWebTransport{base: provider}
	t.Cleanup(func() { http.DefaultTransport = prior })
	v := recordingRelationshipForm(t, f)
	w := f.request("POST", "/review/recordings/relationships", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	f.job, _ = f.store.Get(1)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, text := range []string{"Work hierarchy: available", "Parent &lt;work&gt;", "Movement &lt;two&gt;", "value=\"CLASSICAL_HIERARCHY\"", "Work and movement hierarchy"} {
		if !strings.Contains(page, text) {
			t.Fatal("missing hierarchy review", text)
		}
	}
	v = conditionalRelationshipForm(t, f)
	v["conditional_relationship_field"] = []string{"CLASSICAL_HIERARCHY"}
	w = f.request("POST", "/review/recordings/relationship-fields", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	f.job, _ = f.store.Get(1)
	if f.job.RecordingRelationshipChoice() == nil || f.job.Approved != nil || len(provider.calls) != 4 {
		t.Fatal("selection did not remain unapproved")
	}
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("complete", "yes")
	v.Set("note", "Separate processing identity evidence")
	w = f.request("POST", "/approve", v.Encode(), "")
	if w.Code != http.StatusSeeOther && w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	for k, want := range map[string]string{"WORK": "Parent <work>", "MOVEMENTNAME": "Movement <two>", "MOVEMENTNUMBER": "2", "MOVEMENTCOUNT": "2"} {
		if j.Approved == nil || j.Approved.Value(k) != want {
			t.Fatal(k, j.Approved)
		}
	}
}

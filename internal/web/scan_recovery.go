package web

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

// Bound concurrent recovery handlers and their retained evidence buffers.
var scanRecoveryGate = make(chan struct{}, 1)

func enterScanRecovery(w http.ResponseWriter) bool {
	select {
	case scanRecoveryGate <- struct{}{}:
		return true
	default:
		http.Error(w, "Scan recovery is busy. Try again.", http.StatusServiceUnavailable)
		return false
	}
}

func scanRecoveryCursor(values url.Values, key string) (*int64, error) {
	cursors, ok := values[key]
	if !ok {
		return nil, nil
	}
	if len(cursors) != 1 {
		return nil, errors.New("invalid intent page")
	}
	id, err := strconv.ParseInt(cursors[0], 10, 64)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// scanRecovery never reads staging or decodes a Lidarr report.
func (s *Server) scanRecovery(w http.ResponseWriter, r *http.Request, csrf string) {
	if !enterScanRecovery(w) {
		return
	}
	defer func() { <-scanRecoveryGate }()
	w.Header().Set("Referrer-Policy", "same-origin")
	p := Page{Title: "Scan recovery", CSRF: csrf}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid recovery query.", http.StatusBadRequest)
		return
	}
	after, err := scanRecoveryCursor(q, "after")
	if err != nil {
		http.Error(w, "Invalid intent page.", http.StatusBadRequest)
		return
	}
	reportAfter, err := scanRecoveryCursor(q, "reports-after")
	if err != nil {
		http.Error(w, "Invalid report cursor.", http.StatusBadRequest)
		return
	}
	p.InvalidLidarrAfter = reportAfter
	p.ScanRecovery, err = s.store.ScanRecoveryPage(after)
	if err != nil {
		http.Error(w, "Cannot read scan recovery. Scans remain held; investigate the database offline.", http.StatusServiceUnavailable)
		return
	}
	p.InvalidLidarrReports, p.InvalidLidarrNext, err = s.store.InvalidLidarrReportsPage(reportAfter)
	p.InvalidLidarrError = err != nil
	if text := q.Get("report"); text != "" {
		id, e := strconv.ParseInt(text, 10, 64)
		if e != nil {
			http.Error(w, "Invalid report.", http.StatusBadRequest)
			return
		}
		view, report, e := s.store.PreviewInvalidLidarrReport(id)
		if e != nil {
			http.Error(w, "Cannot read that report. Reload Scan recovery.", http.StatusBadRequest)
			return
		}
		proof := ""
		if report != nil {
			proof = token()
		}
		s.mu.Lock()
		if s.session.CSRF != csrf {
			s.mu.Unlock()
			http.Error(w, "Session changed. Sign in again.", http.StatusUnauthorized)
			return
		}
		s.scanPreview, s.reportPreview, s.scanPreviewToken, s.scanPreviewCSRF = nil, report, proof, csrf
		s.mu.Unlock()
		p.InvalidLidarrPreview, p.ScanPreviewToken = &view, proof
		s.render(w, p, http.StatusOK, "")
		return
	}
	var preview *flow.ScanIntentPreview
	proof := q.Get("proof")
	if proof != "" {
		s.mu.Lock()
		if s.session.CSRF == csrf && s.scanPreviewCSRF == csrf && equal(s.scanPreviewToken, proof) {
			preview = s.scanPreview
		}
		s.mu.Unlock()
		if preview == nil {
			http.Error(w, "Preview expired. Reload Scan recovery.", http.StatusBadRequest)
			return
		}
	} else if idText := q.Get("id"); idText != "" {
		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			http.Error(w, "Invalid scan intent.", http.StatusBadRequest)
			return
		}
		_, preview, err = s.store.PreviewScanIntent(id)
		if err != nil {
			http.Error(w, "Cannot preview this record. It may exceed 64 KiB, use an unsupported SQLite storage class, or be unreadable. Scans remain held; investigate offline.", http.StatusBadRequest)
			return
		}
		proof = token()
		s.mu.Lock()
		if s.session.CSRF != csrf {
			s.mu.Unlock()
			http.Error(w, "Session changed. Sign in again.", http.StatusUnauthorized)
			return
		}
		s.scanPreview, s.reportPreview, s.scanPreviewToken, s.scanPreviewCSRF = preview, nil, proof, csrf
		s.mu.Unlock()
	}
	if preview != nil {
		offset := 0
		if text := q.Get("offset"); text != "" {
			offset, err = strconv.Atoi(text)
			if err != nil {
				http.Error(w, "Invalid evidence page.", http.StatusBadRequest)
				return
			}
		}
		view, err := s.store.ViewScanIntentPreview(preview, offset)
		if err != nil {
			http.Error(w, "Invalid evidence page.", http.StatusBadRequest)
			return
		}
		p.ScanPreview, p.ScanPreviewToken = &view, proof
	}
	s.render(w, p, http.StatusOK, "")
}

func (s *Server) acknowledgeScanRecovery(w http.ResponseWriter, r *http.Request, csrf string) {
	if !enterScanRecovery(w) {
		return
	}
	defer func() { <-scanRecoveryGate }()
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		http.Error(w, "Invalid recovery query.", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid intent page.", http.StatusBadRequest)
		return
	}
	after, err := scanRecoveryCursor(r.Form, "after")
	if err != nil {
		http.Error(w, "Invalid intent page.", http.StatusBadRequest)
		return
	}
	reportAfter, err := scanRecoveryCursor(r.Form, "reports-after")
	if err != nil {
		http.Error(w, "Invalid report cursor.", http.StatusBadRequest)
		return
	}
	values := url.Values{}
	if after != nil {
		values.Set("after", strconv.FormatInt(*after, 10))
	}
	if reportAfter != nil {
		values.Set("reports-after", strconv.FormatInt(*reportAfter, 10))
	}
	target := "/scan-recovery"
	if len(values) > 0 {
		target += "?" + values.Encode()
	}
	failure := func(message string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "<!doctype html><title>Scan recovery</title><p>%s</p><p><a href=\"%s\">Return to scan recovery</a></p>", html.EscapeString(message), html.EscapeString(target))
	}
	s.mu.Lock()
	var preview *flow.ScanIntentPreview
	var report *flow.InvalidLidarrReportPreview
	if (s.scanPreview != nil || s.reportPreview != nil) && s.scanPreviewCSRF == csrf && equal(s.scanPreviewToken, r.FormValue("preview")) {
		preview, report = s.scanPreview, s.reportPreview
		s.scanPreview, s.reportPreview, s.scanPreviewToken, s.scanPreviewCSRF = nil, nil, "", ""
	}
	s.mu.Unlock()
	if preview == nil && report == nil {
		failure("Preview expired. Reload Scan recovery.")
		return
	}
	if report != nil {
		err = s.store.AcknowledgeInvalidLidarrReport(report, r.FormValue("accept") == "yes")
	} else {
		err = s.store.AcknowledgeScanPreview(preview, r.FormValue("accept") == "yes")
	}
	if err != nil {
		failure(err.Error())
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

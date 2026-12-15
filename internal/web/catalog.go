package web

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/store"
)

// Read-only catalogue and job views. The AI-driven parts of the job surface
// (submitting, retrying and streaming work) stay unported, but everything an
// operator can already look at is served here.

// apiLanguages publishes the transcription catalogue the interface renders.
func (s *Server) apiLanguages(w http.ResponseWriter, r *http.Request) {
	catalogue := make([]map[string]any, 0, len(store.Languages))
	for _, language := range store.Languages {
		catalogue = append(catalogue, map[string]any{
			"id":       language.ID,
			"code":     language.Code,
			"label":    language.Label,
			"label_en": language.LabelEN,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"languages":      catalogue,
		"modes":          store.LanguageModes,
		"max_candidates": store.MaxCandidates,
	})
}

// apiLexicon returns the translation glossary and its revision.
func (s *Server) apiLexicon(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	lexicon, err := s.store.GetLexicon(r.Context(), owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, lexicon)
}

// apiJobsList returns the processing jobs, optionally only the active ones.
func (s *Server) apiJobsList(w http.ResponseWriter, r *http.Request) {
	if !s.storeReady(w) {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	// The workspace reads the whole list; /api/v1 and MCP always send a page.
	limit, offset := 0, 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			s.writeError(w, http.StatusBadRequest, "limit 必須介於 1 到 200。")
			return
		}
		limit = parsed
		if raw := r.URL.Query().Get("offset"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 0 || parsed > 100000 {
				s.writeError(w, http.StatusBadRequest, "offset 必須介於 0 到 100000。")
				return
			}
			offset = parsed
		}
	}
	jobs, total, err := s.store.ListJobsPage(r.Context(), queryFlag(r, "active"), &owner, limit, offset)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	payload := map[string]any{"jobs": jobs}
	if limit > 0 {
		payload["total"], payload["limit"], payload["offset"] = total, limit, offset
	}
	writeJSON(w, http.StatusOK, payload)
}

// apiJobItem returns one processing job.
func (s *Server) apiJobItem(w http.ResponseWriter, r *http.Request, jobID string) {
	job, ok := s.ownedJob(w, r, jobID)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// apiJobLogs returns the job and its event log, or the log as a text download.
func (s *Server) apiJobLogs(w http.ResponseWriter, r *http.Request, jobID string) {
	job, ok := s.ownedJob(w, r, jobID)
	if !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return
	}
	download := queryFlag(r, "download")
	rawLimit := strings.TrimSpace(r.URL.Query().Get("limit"))
	if download && rawLimit == "" {
		s.downloadFullJobLog(w, r, job, jobID, owner)
		return
	}
	limit := 200
	if parsed, err := strconv.Atoi(rawLimit); err == nil {
		limit = parsed
	}
	events, err := s.store.ListJobEvents(r.Context(), jobID, &owner, limit)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if !download {
		writeJSON(w, http.StatusOK, map[string]any{"job": job, "events": events})
		return
	}
	var builder strings.Builder
	builder.WriteString(jobLogHeader(job))
	for _, event := range events {
		_, _ = writeJobLogEvent(&builder, event)
	}
	body := builder.String()
	setJobLogDownloadHeaders(w, jobID)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = io.WriteString(w, body)
}

func (s *Server) downloadFullJobLog(w http.ResponseWriter, r *http.Request, job map[string]any, jobID, owner string) {
	started := false
	start := func() error {
		started = true
		setJobLogDownloadHeaders(w, jobID)
		_, err := io.WriteString(w, jobLogHeader(job))
		return err
	}
	err := s.store.VisitOwnedJobEvents(r.Context(), jobID, owner, func(event map[string]any) error {
		if !started {
			if err := start(); err != nil {
				return err
			}
		}
		_, err := writeJobLogEvent(w, event)
		return err
	})
	if err != nil {
		if !started {
			s.storeFailure(w, err)
		} else {
			// Once the file starts, a second HTTP response would look like
			// a successful but incomplete download.
			panic(http.ErrAbortHandler)
		}
		return
	}
	if !started {
		_ = start()
	}
}

func jobLogHeader(job map[string]any) string {
	lines := []string{
		fmt.Sprintf("# Vidora job %s", textOf(job["id"])),
		fmt.Sprintf("kind: %s", textOf(job["kind"])),
		fmt.Sprintf("status: %s (%s %s%%)", textOf(job["status"]), textOf(job["step"]), formatNumber(job["progress"])),
		fmt.Sprintf("attempt: %s", formatNumber(job["attempt"])),
		fmt.Sprintf("input_revision: %s", formatNumber(job["input_revision"])),
		fmt.Sprintf("created_at: %s", textOf(job["created_at"])),
		fmt.Sprintf("finished_at: %s", textOf(job["finished_at"])),
		fmt.Sprintf("error: %s", textOf(job["error"])),
		"",
	}
	return strings.Join(lines, "\n") + "\n"
}

func writeJobLogEvent(w io.Writer, event map[string]any) (int, error) {
	line := fmt.Sprintf("%s [%s] %s %s",
		textOf(event["created_at"]), textOf(event["level"]), textOf(event["stage"]), textOf(event["message"]))
	return io.WriteString(w, strings.TrimRight(line, " ")+"\n")
}

func setJobLogDownloadHeaders(w http.ResponseWriter, jobID string) {
	shortID := jobID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="vidora-job-%s.log"`, shortID))
	w.Header().Set("Cache-Control", "no-store")
}

// ownedJob loads one job, answering 404 when it is missing or foreign.
func (s *Server) ownedJob(w http.ResponseWriter, r *http.Request, jobID string) (map[string]any, bool) {
	if !s.storeReady(w) {
		return nil, false
	}
	owner, err := s.owner(r)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, MessageInternal)
		return nil, false
	}
	job, err := s.store.GetJob(r.Context(), jobID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return nil, false
	}
	if job == nil {
		s.writeError(w, http.StatusNotFound, "找不到這個工作。")
		return nil, false
	}
	return job, true
}

// formatNumber renders a numeric column without Python's trailing ".0".
func formatNumber(value any) string { return strconv.FormatInt(numberOf(value), 10) }

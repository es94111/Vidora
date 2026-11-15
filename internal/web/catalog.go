package web

import (
	"fmt"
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
	jobs, err := s.store.ListJobs(r.Context(), queryFlag(r, "active"), &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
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
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	events, err := s.store.ListJobEvents(r.Context(), jobID, &owner, limit)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if !queryFlag(r, "download") {
		writeJSON(w, http.StatusOK, map[string]any{"job": job, "events": events})
		return
	}
	var builder strings.Builder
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
	for _, line := range lines {
		builder.WriteString(line)
		builder.WriteByte('\n')
	}
	for _, event := range events {
		line := fmt.Sprintf("%s [%s] %s %s",
			textOf(event["created_at"]), textOf(event["level"]), textOf(event["stage"]), textOf(event["message"]))
		builder.WriteString(strings.TrimRight(line, " "))
		builder.WriteByte('\n')
	}
	body := builder.String()
	shortID := jobID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="vidora-job-%s.log"`, shortID))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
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

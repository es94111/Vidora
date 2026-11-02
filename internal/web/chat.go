package web

import (
	"net/http"
	"strings"
)

// Personal chat memory for one video.
//
// A conversation belongs to the viewer who asked, not to the video, so every
// read and write is scoped by the request's owner. Generations exist so a
// question can be cancelled and looked up while its answer is still arriving.

const (
	// messageGenerationNotFound is the reply for a generation that is gone or
	// belongs to someone else.
	messageGenerationNotFound = "找不到這次生成紀錄。"
)

// apiChatGeneration serves GET /api/chat/generations/{id}.
func (s *Server) apiChatGeneration(w http.ResponseWriter, r *http.Request, generationID string) {
	if !objectIDParam(generationID) {
		s.notFound(w, r)
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	generation, err := s.store.GetChatGeneration(r.Context(), generationID, &owner, nil)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if generation == nil {
		s.writeError(w, http.StatusNotFound, messageGenerationNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"generation": generation})
}

// apiCancelChatGeneration serves POST /api/chat/generations/{id}/cancel.
func (s *Server) apiCancelChatGeneration(w http.ResponseWriter, r *http.Request, generationID string) {
	if !objectIDParam(generationID) {
		s.notFound(w, r)
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	generation, err := s.store.CancelChatGeneration(r.Context(), generationID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if generation == nil {
		s.writeError(w, http.StatusNotFound, messageGenerationNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"generation": generation})
}

// apiVideoChat serves GET /api/videos/{id}/chat: the conversation so far.
func (s *Server) apiVideoChat(w http.ResponseWriter, r *http.Request, videoID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	messages, err := s.store.ListChatMessages(r.Context(), videoID, &owner, 0)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": messages})
}

// apiClearChat serves DELETE /api/videos/{id}/chat: forget the conversation.
func (s *Server) apiClearChat(w http.ResponseWriter, r *http.Request, videoID string) {
	if _, ok := s.requireOwnedVideo(w, r, videoID); !ok {
		return
	}
	owner, err := s.owner(r)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	removed, err := s.store.ClearChatMessages(r.Context(), videoID, &owner)
	if err != nil {
		s.storeFailure(w, err)
		return
	}
	if removed == nil {
		s.writeError(w, http.StatusNotFound, messageVideoNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": *removed})
}

// chatGenerationPath splits /api/chat/generations/{id}[/cancel].
func chatGenerationPath(path string) (generationID string, cancel, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/chat/generations/")
	if !found || rest == "" {
		return "", false, false
	}
	if trimmed, found := strings.CutSuffix(rest, "/cancel"); found {
		return trimmed, true, trimmed != ""
	}
	if strings.Contains(rest, "/") {
		return "", false, false
	}
	return rest, false, true
}

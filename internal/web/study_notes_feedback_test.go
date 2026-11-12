package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/store"
)

func TestStudyNoteRoutesPersistAndMaskOwnership(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	adminCookie := signedIn(t, manager, adminTestStaff)
	viewerCookie := signedIn(t, manager, adminTestViewer)
	base := "/api/videos/" + videoID + "/notes"

	created := adminRequest(t, server, http.MethodPost, base, adminCookie, "application/json",
		map[string]any{"timestamp_ms": 1250, "text": "Important moment"})
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", created.Code, created.Body)
	}
	var createdBody struct {
		Note store.StudyNote `json:"note"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &createdBody); err != nil {
		t.Fatal(err)
	}
	if createdBody.Note.ID == 0 || createdBody.Note.TimestampMS != 1250 || createdBody.Note.Text != "Important moment" {
		t.Fatalf("created note = %#v", createdBody.Note)
	}

	listed := adminRequest(t, server, http.MethodGet, base, adminCookie, "", nil)
	if listed.Code != http.StatusOK || !containsJSONText(listed.Body.Bytes(), "Important moment") {
		t.Fatalf("list status = %d, body = %s", listed.Code, listed.Body)
	}
	foreignList := adminRequest(t, server, http.MethodGet, base, viewerCookie, "", nil)
	if foreignList.Code != http.StatusNotFound {
		t.Fatalf("foreign list status = %d, body = %s", foreignList.Code, foreignList.Body)
	}

	notePath := base + "/" + strconv.FormatInt(createdBody.Note.ID, 10)
	updated := adminRequest(t, server, http.MethodPut, notePath, adminCookie, "application/json",
		map[string]any{"timestamp_ms": 2800, "text": "Updated moment"})
	if updated.Code != http.StatusOK || !containsJSONText(updated.Body.Bytes(), "Updated moment") {
		t.Fatalf("update status = %d, body = %s", updated.Code, updated.Body)
	}
	foreignUpdate := adminRequest(t, server, http.MethodPut, notePath, viewerCookie, "application/json",
		map[string]any{"timestamp_ms": 2800, "text": "Not mine"})
	if foreignUpdate.Code != http.StatusNotFound {
		t.Fatalf("foreign update status = %d, body = %s", foreignUpdate.Code, foreignUpdate.Body)
	}
	deleted := adminRequest(t, server, http.MethodDelete, notePath, adminCookie, "", nil)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body = %s", deleted.Code, deleted.Body)
	}
	missing := adminRequest(t, server, http.MethodGet, "/api/videos/00000000-0000-4000-8000-000000000000/notes", adminCookie, "", nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing video status = %d, body = %s", missing.Code, missing.Body)
	}
}

func TestStudyNoteRoutesRejectInvalidPayloadsAndRequireAPIAccess(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	base := "/api/videos/" + videoID + "/notes"
	cookie := signedIn(t, manager, adminTestStaff)

	for _, body := range []string{
		`{"timestamp_ms":-1,"text":"bad"}`,
		`{"timestamp_ms":1.5,"text":"bad"}`,
		`{"timestamp_ms":1,"text":"  "}`,
		`{"text":"missing timestamp"}`,
	} {
		response := adminRequest(t, server, http.MethodPost, base, cookie, "application/json", body)
		if response.Code != http.StatusBadRequest {
			t.Errorf("body %s status = %d, want 400: %s", body, response.Code, response.Body)
		}
	}
	unauthorized := adminRequest(t, server, http.MethodPost, base, nil, "application/json",
		map[string]any{"timestamp_ms": 1, "text": "blocked"})
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous note create status = %d, body = %s", unauthorized.Code, unauthorized.Body)
	}
}

func TestProblemReportRoutesAndAdminInboxAuthorization(t *testing.T) {
	server, manager := videoTestServer(t)
	videoID, _ := seedVideo(t, server)
	adminCookie := signedIn(t, manager, adminTestStaff)
	viewerCookie := signedIn(t, manager, adminTestViewer)

	created := adminRequest(t, server, http.MethodPost, "/api/feedback", adminCookie, "application/json",
		map[string]any{"description": "Player stops after seeking", "video_id": videoID})
	if created.Code != http.StatusCreated || !containsJSONText(created.Body.Bytes(), "created_at") {
		t.Fatalf("create report status = %d, body = %s", created.Code, created.Body)
	}
	if _, err := server.store.CreateProblemReport(t.Context(), adminTestStaff, "", "No video context"); err != nil {
		t.Fatalf("seed context-free report: %v", err)
	}

	inbox := adminRequest(t, server, http.MethodGet, "/api/admin/feedback?limit=25&offset=0", adminCookie, "", nil)
	if inbox.Code != http.StatusOK {
		t.Fatalf("inbox status = %d, body = %s", inbox.Code, inbox.Body)
	}
	var inboxBody struct {
		Items []store.ProblemReport `json:"items"`
		Total int                   `json:"total"`
	}
	if err := json.Unmarshal(inbox.Body.Bytes(), &inboxBody); err != nil {
		t.Fatal(err)
	}
	if inboxBody.Total != 2 || len(inboxBody.Items) != 2 {
		t.Fatalf("inbox returned %d items out of %d, want 2", len(inboxBody.Items), inboxBody.Total)
	}
	descriptions := map[string]bool{}
	for _, item := range inboxBody.Items {
		descriptions[item.Description] = true
		if item.Description == "Player stops after seeking" && item.VideoTitle != "測試影片" {
			t.Errorf("video title = %q, want 測試影片", item.VideoTitle)
		}
	}
	if !descriptions["Player stops after seeking"] || !descriptions["No video context"] {
		t.Fatalf("inbox descriptions = %v", descriptions)
	}
	paginatedDescriptions := map[string]bool{}
	for _, offset := range []int{0, 1} {
		page := adminRequest(t, server, http.MethodGet,
			"/api/admin/feedback?limit=1&offset="+strconv.Itoa(offset), adminCookie, "", nil)
		if page.Code != http.StatusOK {
			t.Fatalf("page offset %d status = %d, body = %s", offset, page.Code, page.Body)
		}
		var pageBody struct {
			Items []store.ProblemReport `json:"items"`
			Total int                   `json:"total"`
		}
		if err := json.Unmarshal(page.Body.Bytes(), &pageBody); err != nil {
			t.Fatal(err)
		}
		if pageBody.Total != 2 || len(pageBody.Items) != 1 {
			t.Fatalf("page offset %d returned %d items out of %d, want one of two", offset, len(pageBody.Items), pageBody.Total)
		}
		paginatedDescriptions[pageBody.Items[0].Description] = true
	}
	if !paginatedDescriptions["Player stops after seeking"] || !paginatedDescriptions["No video context"] {
		t.Fatalf("paginated descriptions = %v", paginatedDescriptions)
	}
	denied := adminRequest(t, server, http.MethodGet, "/api/admin/feedback", viewerCookie, "", nil)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("viewer inbox status = %d, body = %s", denied.Code, denied.Body)
	}
	anonymous := adminRequest(t, server, http.MethodGet, "/api/admin/feedback", nil, "", nil)
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous inbox status = %d, body = %s", anonymous.Code, anonymous.Body)
	}
	badPage := adminRequest(t, server, http.MethodGet, "/api/admin/feedback?limit=101", adminCookie, "", nil)
	if badPage.Code != http.StatusBadRequest {
		t.Fatalf("invalid page status = %d, body = %s", badPage.Code, badPage.Body)
	}
	invalid := adminRequest(t, server, http.MethodPost, "/api/feedback", adminCookie, "application/json",
		map[string]any{"description": " ", "video_id": ""})
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("blank report status = %d, body = %s", invalid.Code, invalid.Body)
	}
	foreign := adminRequest(t, server, http.MethodPost, "/api/feedback", viewerCookie, "application/json",
		map[string]any{"description": "foreign video", "video_id": videoID})
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign video report status = %d, body = %s", foreign.Code, foreign.Body)
	}
}

func containsJSONText(body []byte, fragment string) bool {
	return strings.Contains(string(body), fragment)
}

func TestProblemReportRequiresStore(t *testing.T) {
	server, _, _ := adminTestServer(t)
	server.store = nil
	request := httptest.NewRequest(http.MethodPost, "/api/feedback",
		strings.NewReader(`{"message":"無法播放"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.apiCreateProblemReport(recorder, request)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if got := decodeError(t, recorder)["error"]; got != MessageInternal {
		t.Fatalf("error = %v, want %q", got, MessageInternal)
	}
}

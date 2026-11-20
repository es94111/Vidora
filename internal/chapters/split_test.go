package chapters_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/es94111/vidora/internal/ai"
	"github.com/es94111/vidora/internal/chapters"
)

// sequentialIDs numbers generated chapters the way the job does.
func sequentialIDs() func() string {
	counter := 0
	return func() string {
		counter++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", counter)
	}
}

// promptSegmentIDs reads the cue ids a generation request carries.
func promptSegmentIDs(t *testing.T, messages []ai.Message) []int {
	t.Helper()
	content, _ := messages[1].Content.(string)
	var request struct {
		Transcript []struct {
			SegmentID int `json:"segment_id"`
		} `json:"transcript"`
	}
	if err := json.Unmarshal([]byte(content), &request); err != nil {
		t.Fatalf("decode prompt: %v", err)
	}
	ids := make([]int, 0, len(request.Transcript))
	for _, item := range request.Transcript {
		ids = append(ids, item.SegmentID)
	}
	return ids
}

func numberedCues(count int) []map[string]any {
	cues := make([]map[string]any, 0, count)
	for id := 1; id <= count; id++ {
		cues = append(cues, cue(id, (id-1)*10000, id*10000, fmt.Sprintf("第 %d 句", id)))
	}
	return cues
}

// A chunk the model cannot cover in three attempts is split in half; each half
// is drafted on its own and the two are offered to the boundary merge.
func TestGenerateSplitsAChunkTheModelCannotCover(t *testing.T) {
	counts := map[string]int{}
	complete := func(messages []ai.Message, jsonMode bool) (string, error) {
		if messages[0].Content == chapters.ChapterMergeSystem {
			counts["merge"]++
			return `{"merge":false}`, nil
		}
		ids := promptSegmentIDs(t, messages)
		if len(ids) == 8 {
			counts["whole"]++
			return "nope", nil
		}
		counts["half"]++
		first, last := ids[0], ids[len(ids)-1]
		return fmt.Sprintf(`{"chapters":[{"title":"第 %d 到 %d 句","start_segment_id":%d,"end_segment_id":%d,"points":[]}]}`,
			first, last, first, last), nil
	}
	values, err := chapters.Generate(numberedCues(8), 80000, complete, parseReply, sequentialIDs(), nil, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if counts["whole"] != 3 || counts["half"] != 2 || counts["merge"] != 1 {
		t.Fatalf("calls = %v, want 3 whole attempts, 2 halves and 1 merge", counts)
	}
	if len(values) != 2 || values[0].StartMs != 0 || values[0].EndMs != 40000 ||
		values[1].StartMs != 40000 || values[1].EndMs != 80000 {
		t.Fatalf("chapters = %+v", values)
	}
}

// A chunk below the split threshold fails after its attempts with a
// GenerationError that keeps the broken rule's own error behind it.
func TestGenerateReportsAGenerationError(t *testing.T) {
	calls := 0
	complete := func([]ai.Message, bool) (string, error) {
		calls++
		return "nope", nil
	}
	_, err := chapters.Generate(numberedCues(chapters.SplitMinCues-1), 70000, complete, parseReply,
		sequentialIDs(), nil, nil)
	var generation *chapters.GenerationError
	if !errors.As(err, &generation) || !errors.Is(err, ai.ErrNoJSON) {
		t.Fatalf("err = %#v, want a GenerationError around ErrNoJSON", err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
}

// A transport failure is not a format problem: it is returned as is, without
// splitting the chunk.
func TestGenerateDoesNotSplitOnTransportErrors(t *testing.T) {
	unavailable := &ai.PlainError{Message: "AI 服務回應 502", Status: 502}
	calls := 0
	complete := func([]ai.Message, bool) (string, error) {
		calls++
		return "", unavailable
	}
	_, err := chapters.Generate(numberedCues(8), 80000, complete, parseReply, sequentialIDs(), nil, nil)
	if !errors.Is(err, unavailable) || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

// The boundary merge only tidies a transport limit, so an unanswered merge
// decision keeps both chapters instead of failing the generation.
func TestMergeBoundaryCallFailureKeepsChaptersApart(t *testing.T) {
	long := make([]rune, 10000)
	for index := range long {
		long[index] = '長'
	}
	cues := []map[string]any{cue(1, 0, 30000, string(long)), cue(2, 30000, 60000, string(long))}
	complete := func(messages []ai.Message, jsonMode bool) (string, error) {
		if messages[0].Content == chapters.ChapterMergeSystem {
			return "", &ai.PlainError{Message: "AI 服務回應 500", Status: 500}
		}
		id := promptSegmentIDs(t, messages)[0]
		return fmt.Sprintf(`{"chapters":[{"title":"第 %d 節","start_segment_id":%d,"end_segment_id":%d,"points":[]}]}`,
			id, id, id), nil
	}
	values, err := chapters.Generate(cues, 60000, complete, parseReply, sequentialIDs(), nil, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(values) != 2 {
		t.Fatalf("chapters = %d, want 2", len(values))
	}
}

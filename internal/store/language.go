package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// Language catalogue and transcription selection, mirrored from
// vidora/languages.py. The labels are part of the API contract the interface
// renders, so they are copied rather than derived from a locale table.

// Language modes.
const (
	LanguageAuto       = "auto"
	LanguageFixed      = "fixed"
	LanguageCandidates = "candidates"
)

// MaxCandidates is the largest candidate list the provider rules allow.
const MaxCandidates = 4

// LanguageModes lists the modes in presentation order.
var LanguageModes = []string{LanguageAuto, LanguageFixed, LanguageCandidates}

// LanguageSelectionError reports a selection the transcription request cannot
// honour. It is a validation failure, only with a name the API layer can map to
// the message the interface already shows.
type LanguageSelectionError struct {
	Reason string
}

func (e *LanguageSelectionError) Error() string { return e.Reason }

func languagef(format string, args ...any) error {
	return &LanguageSelectionError{Reason: fmt.Sprintf(format, args...)}
}

// Language is one catalogue entry: the id the interface sends, the code the
// transcription provider accepts, and both labels.
type Language struct {
	ID      string
	Code    string
	Label   string
	LabelEN string
}

// Languages is the catalogue in presentation order.
var Languages = []Language{
	{"en", "en", "英文", "English"},
	{"zh", "zh", "中文", "Chinese"},
	{"ja", "ja", "日文", "Japanese"},
	{"ko", "ko", "韓文", "Korean"},
	{"fr", "fr", "法文", "French"},
	{"de", "de", "德文", "German"},
	{"es-ES", "es", "西班牙文（西班牙）", "Spanish (Spain)"},
	{"es-MX", "es", "西班牙文（墨西哥）", "Spanish (Mexico)"},
	{"pt-BR", "pt", "葡萄牙文（巴西）", "Portuguese (Brazil)"},
	{"pt-PT", "pt", "葡萄牙文（葡萄牙）", "Portuguese (Portugal)"},
	{"it", "it", "義大利文", "Italian"},
	{"ru", "ru", "俄文", "Russian"},
	{"vi", "vi", "越南文", "Vietnamese"},
	{"th", "th", "泰文", "Thai"},
	{"id", "id", "印尼文", "Indonesian"},
	{"ms", "ms", "馬來文", "Malay"},
	{"tl", "tl", "菲律賓文", "Filipino"},
	{"hi", "hi", "印地文", "Hindi"},
	{"ar", "ar", "阿拉伯文", "Arabic"},
	{"tr", "tr", "土耳其文", "Turkish"},
	{"nl", "nl", "荷蘭文", "Dutch"},
	{"pl", "pl", "波蘭文", "Polish"},
	{"sv", "sv", "瑞典文", "Swedish"},
	{"da", "da", "丹麥文", "Danish"},
	{"nb", "no", "挪威文", "Norwegian"},
	{"fi", "fi", "芬蘭文", "Finnish"},
	{"uk", "uk", "烏克蘭文", "Ukrainian"},
	{"cs", "cs", "捷克文", "Czech"},
	{"el", "el", "希臘文", "Greek"},
	{"he", "he", "希伯來文", "Hebrew"},
	{"hu", "hu", "匈牙利文", "Hungarian"},
	{"ro", "ro", "羅馬尼亞文", "Romanian"},
}

var (
	languagesByID   = map[string]Language{}
	languagesByCode = map[string]Language{}
)

func init() {
	for _, entry := range Languages {
		languagesByID[entry.ID] = entry
		// A provider code can label more than one entry; the first one wins,
		// matching Python's ordered dict build.
		if _, exists := languagesByCode[entry.Code]; !exists {
			languagesByCode[entry.Code] = entry
		}
	}
}

// Catalogue renders the catalogue for the interface.
func Catalogue() []map[string]any {
	out := make([]map[string]any, 0, len(Languages))
	for _, entry := range Languages {
		out = append(out, map[string]any{
			"id": entry.ID, "code": entry.Code, "label": entry.Label, "label_en": entry.LabelEN,
		})
	}
	return out
}

// LabelOf returns the Chinese label for a catalogue id, or "".
func LabelOf(languageID string) string {
	return languagesByID[strings.TrimSpace(languageID)].Label
}

// LabelForCode returns the label of the first entry using a provider code.
func LabelForCode(code string) string {
	return languagesByCode[strings.ToLower(strings.TrimSpace(code))].Label
}

// CodeOf returns the provider code for a catalogue id, or "".
func CodeOf(languageID string) string {
	return languagesByID[strings.TrimSpace(languageID)].Code
}

// IsKnownLanguage reports whether the id is in the catalogue.
func IsKnownLanguage(languageID string) bool {
	_, known := languagesByID[languageID]
	return known
}

// Selection is a validated language choice.
type Selection struct {
	Mode string
	IDs  []string
}

// Normalise validates a selection and returns the parts that were kept.
//
// “mode“ decides what “ids“ may contain, and each mode rejects a selection
// that cannot be honoured rather than silently narrowing it: a fixed selection
// of two languages would tell the provider something it does not do.
func NormaliseLanguageSelection(mode string, ids []string) (Selection, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = LanguageAuto
	}
	switch mode {
	case LanguageAuto, LanguageFixed, LanguageCandidates:
	default:
		return Selection{}, languagef("語言模式不正確。")
	}
	cleaned := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, raw := range ids {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if !IsKnownLanguage(value) {
			return Selection{}, languagef("不支援的語言代碼：%s", value)
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		cleaned = append(cleaned, value)
	}
	switch mode {
	case LanguageAuto:
		return Selection{Mode: LanguageAuto, IDs: []string{}}, nil
	case LanguageFixed:
		if len(cleaned) != 1 {
			return Selection{}, languagef("指定單一語言時必須選擇一種語言。")
		}
		return Selection{Mode: LanguageFixed, IDs: cleaned}, nil
	default:
		if len(cleaned) < 2 {
			return Selection{}, languagef("候選語言至少需要兩種。")
		}
		if len(cleaned) > MaxCandidates {
			return Selection{}, languagef("候選語言最多 %d 種。", MaxCandidates)
		}
		return Selection{Mode: LanguageCandidates, IDs: cleaned}, nil
	}
}

// candidateCodes lists the distinct provider codes for a selection.
func candidateCodes(selection Selection) []string {
	codes := make([]string, 0, len(selection.IDs))
	for _, languageID := range selection.IDs {
		code := CodeOf(languageID)
		if code == "" {
			continue
		}
		duplicate := false
		for _, existing := range codes {
			if existing == code {
				duplicate = true
				break
			}
		}
		if !duplicate {
			codes = append(codes, code)
		}
	}
	return codes
}

// DescribeLanguageSelection renders a selection the way the interface needs it.
//
// “mismatch“ is the honest part: when the provider detects a language outside
// the candidate list, the caller is told instead of pretending the restriction
// was honoured.
func DescribeLanguageSelection(mode string, ids []string, detected string) (map[string]any, error) {
	selection, err := NormaliseLanguageSelection(mode, ids)
	if err != nil {
		return nil, err
	}
	detected = strings.ToLower(strings.TrimSpace(detected))
	codes := []string{}
	code := ""
	if selection.Mode == LanguageCandidates {
		codes = candidateCodes(selection)
	}
	if selection.Mode == LanguageFixed {
		code = CodeOf(selection.IDs[0])
	}
	mismatch := false
	if detected != "" && len(codes) > 0 {
		mismatch = true
		for _, candidate := range codes {
			if candidate == detected {
				mismatch = false
				break
			}
		}
	}
	labels := make([]string, 0, len(selection.IDs))
	for _, languageID := range selection.IDs {
		labels = append(labels, LabelOf(languageID))
	}
	return map[string]any{
		"mode":            selection.Mode,
		"ids":             selection.IDs,
		"labels":          labels,
		"code":            code,
		"candidate_codes": codes,
		"detected":        detected,
		"detected_label":  LabelForCode(detected),
		"mismatch":        mismatch,
	}, nil
}

// NormaliseSelectionValue validates a selection that arrived as JSON.
//
// The interface sends “{"mode": ..., "ids": [...]}“, so the mapping form has to
// be accepted as well as the separate arguments.
func NormaliseSelectionValue(value any) (Selection, error) {
	mode := ""
	rawIDs := any(nil)
	if fields, ok := value.(map[string]any); ok {
		if raw, present := fields["mode"]; present {
			mode = selectionItemText(raw)
		}
		if raw, present := fields["ids"]; present {
			rawIDs = raw
		} else if raw, present := fields["languages"]; present {
			rawIDs = raw
		}
	}
	ids, err := selectionStrings(rawIDs)
	if err != nil {
		return Selection{}, err
	}
	return NormaliseLanguageSelection(mode, ids)
}

// ResolvedSelection is a selection turned into the provider request and the
// verification rules.
type ResolvedSelection struct {
	Mode           string
	IDs            []string
	Code           string
	CandidateCodes []string
	// Verify tells the caller to check the detected language itself, because
	// the provider does not support restricting it to the candidate list.
	Verify bool
}

// Map renders the resolved selection for the job record and the API.
func (r ResolvedSelection) Map() map[string]any {
	codes := r.CandidateCodes
	if codes == nil {
		codes = []string{}
	}
	ids := r.IDs
	if ids == nil {
		ids = []string{}
	}
	return map[string]any{
		"mode":            r.Mode,
		"ids":             ids,
		"code":            r.Code,
		"candidate_codes": codes,
		"verify":          r.Verify,
	}
}

// ResolveLanguageSelection turns a selection into the provider request.
func ResolveLanguageSelection(value any) (ResolvedSelection, error) {
	selection, err := NormaliseSelectionValue(value)
	if err != nil {
		return ResolvedSelection{}, err
	}
	switch selection.Mode {
	case LanguageFixed:
		return ResolvedSelection{
			Mode: LanguageFixed, IDs: selection.IDs, Code: CodeOf(selection.IDs[0]),
		}, nil
	case LanguageCandidates:
		return ResolvedSelection{
			Mode: LanguageCandidates, IDs: selection.IDs, CandidateCodes: candidateCodes(selection), Verify: true,
		}, nil
	default:
		return ResolvedSelection{Mode: LanguageAuto}, nil
	}
}

// SummaryLanguageSelection is the short string kept in the job record.
func SummaryLanguageSelection(value any) (string, error) {
	selection, err := NormaliseSelectionValue(value)
	if err != nil {
		return "", err
	}
	switch selection.Mode {
	case LanguageFixed:
		return clipRunes(selection.IDs[0], 20), nil
	case LanguageCandidates:
		return clipRunes(strings.Join(selection.IDs, ","), 20), nil
	default:
		return LanguageAuto, nil
	}
}

// DescribeSelection renders a selection that arrived as JSON.
func DescribeSelection(value any, detected string) (map[string]any, error) {
	selection, err := NormaliseSelectionValue(value)
	if err != nil {
		return nil, err
	}
	return DescribeLanguageSelection(selection.Mode, selection.IDs, detected)
}

// selectionStrings converts the ids field of a JSON selection into a list.
func selectionStrings(value any) ([]string, error) {
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case string:
		return []string{typed}, nil
	case []string:
		return typed, nil
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			out = append(out, selectionItemText(item))
		}
		return out, nil
	default:
		return nil, languagef("語言清單必須是陣列。")
	}
}

// selectionItemText is Python's “str(item or "")“ for JSON values.
func selectionItemText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if !typed {
			return ""
		}
		return "True"
	case float64:
		if typed == 0 {
			return ""
		}
		return fmt.Sprintf("%s", strconvFormat(typed))
	default:
		return fmt.Sprint(typed)
	}
}

// strconvFormat prints a float the way Python's str() does for whole numbers.
func strconvFormat(value float64) string {
	if value == float64(int64(value)) {
		return fmt.Sprintf("%.1f", value)
	}
	return fmt.Sprintf("%v", value)
}

func clipRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// UpdateLanguage saves a validated selection on a video.
//
// An out-of-range video reads as “ErrNotFound“ rather than an error, because
// the route distinguishes "no such video" from "you sent a bad selection".
func (s *Store) UpdateLanguage(ctx context.Context, videoID string, value any, owner *string) (map[string]any, error) {
	selection, err := NormaliseSelectionValue(value)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(selection.IDs)
	if err != nil {
		return nil, err
	}
	summary, err := SummaryLanguageSelection(value)
	if err != nil {
		return nil, err
	}
	saved := false
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var found int
		err := tx.QueryRow(
			"SELECT 1 FROM videos WHERE id = ?"+ownerClause(owner),
			append([]any{videoID}, ownerArgs(owner)...)...).Scan(&found)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		saved = true
		_, err = tx.Exec(
			"UPDATE videos SET language_mode = ?, language_ids_json = ?, language_selection = ? WHERE id = ?",
			selection.Mode, string(encoded), summary, videoID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !saved {
		return nil, ErrNotFound
	}
	return s.GetVideo(ctx, videoID, nil)
}

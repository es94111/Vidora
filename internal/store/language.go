package store

import (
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
		return Selection{}, validationf("語言模式不正確。")
	}
	cleaned := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, raw := range ids {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if !IsKnownLanguage(value) {
			return Selection{}, validationf("不支援的語言代碼：%s", value)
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
			return Selection{}, validationf("指定單一語言時必須選擇一種語言。")
		}
		return Selection{Mode: LanguageFixed, IDs: cleaned}, nil
	default:
		if len(cleaned) < 2 {
			return Selection{}, validationf("候選語言至少需要兩種。")
		}
		if len(cleaned) > MaxCandidates {
			return Selection{}, validationf("候選語言最多 %d 種。", MaxCandidates)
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

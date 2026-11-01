package pricing

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/es94111/vidora/internal/admin"
	"github.com/es94111/vidora/internal/textlayout"
)

const (
	// MinRows refuses a payload that would replace a good catalog with a nearly
	// empty one, the way MIN_ROWS does in pricing_catalog.parse.
	MinRows = 20
	// DefaultSourceURL is the models.dev catalog the service syncs by default.
	DefaultSourceURL = "https://models.dev/api.json?type=all"
	// DefaultSyncHours is the sync interval when the environment says nothing.
	DefaultSyncHours = 24
	// MaxSyncHours caps the interval; 0 disables automatic syncs.
	MaxSyncHours = 168
	// MaxURLLength caps the configured source URL.
	MaxURLLength = 2048
	// MaxBytes caps a downloaded payload at 16 MiB.
	MaxBytes = 16 * 1024 * 1024
	// MaxErrorLength truncates the failure recorded in the state row.
	MaxErrorLength = 300
	// RetryAfterError is how long a failed sync waits before retrying.
	RetryAfterError = 60 * 60
)

// Row is one catalog entry: the price fallback for a normalized model key.
type Row struct {
	ModelKey    string  `json:"model_key"`
	Model       string  `json:"model"`
	Deployment  string  `json:"deployment"`
	Input       string  `json:"input_usd_per_million"`
	CachedInput *string `json:"cached_input_usd_per_million"`
	Output      string  `json:"output_usd_per_million"`
	Batch       *string `json:"batch_usd_per_million"`
}

// providerPriority ranks first-party APIs above resellers and gateways; the
// catalog prices the model, and a reseller markup is not the model's price.
var providerPriority = map[string]int{
	"openai":               0,
	"anthropic":            1,
	"google":               2,
	"google-vertex":        3,
	"deepseek":             4,
	"xai":                  5,
	"mistral":              6,
	"cohere":               7,
	"meta":                 8,
	"alibaba":              9,
	"minimax":              10,
	"moonshotai":           11,
	"z-ai":                 12,
	"amazon-bedrock":       20,
	"azure":                21,
	"github-copilot":       22,
	"groq":                 23,
	"togetherai":           24,
	"fireworks-ai":         25,
	"cerebras":             26,
	"openrouter":           40,
	"vercel":               41,
	"llmgateway-providers": 42,
	"nano-gpt":             43,
}

const defaultProviderPriority = 30

var controlRe = regexp.MustCompile(`[\x00-\x1f\x7f]`)

func invalid(message string) error { return admin.New(502, message) }

func pyStrip(text string) string { return strings.TrimFunc(text, textlayout.IsSpace) }

// truthy mirrors Python's boolean coercion for the JSON scalars a provider
// record can hold; parse() uses it to fall back from "id" to the raw key.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case json.Number:
		return typed != "0"
	case float64:
		return typed != 0
	case int:
		return typed != 0
	case *object:
		return typed.len() > 0
	case []any:
		return len(typed) > 0
	default:
		return true
	}
}

// labelValue is pricing_catalog._label: whitespace-trimmed, control-free, and
// length-limited so a hostile payload cannot store unbounded text.
func labelValue(value any, name string, maximum int, required bool) (string, error) {
	text, ok := value.(string)
	if !ok {
		text = ""
	} else {
		text = pyStrip(text)
	}
	if controlRe.MatchString(text) || (required && text == "") || len([]rune(text)) > maximum {
		return "", invalid(fmt.Sprintf("價格來源的%s格式不正確。", name))
	}
	return text, nil
}

// priceValue is pricing_catalog._price: a finite, non-negative amount with at
// most six decimals, rendered with exactly six.
func priceValue(value any, name string) (string, error) {
	fromString := false
	var text string
	switch typed := value.(type) {
	case bool:
		return "", invalid(fmt.Sprintf("價格來源的%s不是有效數字。", name))
	case string:
		fromString = true
		text = pyStrip(typed)
	case json.Number:
		text = typed.String()
	case int:
		text = fmt.Sprintf("%d", typed)
	case int64:
		text = fmt.Sprintf("%d", typed)
	case float64:
		text = formatGoFloat(typed)
	default:
		return "", invalid(fmt.Sprintf("價格來源的%s不是有效數字。", name))
	}
	if text == "" {
		return "", invalid(fmt.Sprintf("價格來源缺少%s。", name))
	}
	number, ok := parseDecimal(text)
	if !ok || decNegative(number) || decAboveMax(number) {
		return "", invalid(fmt.Sprintf("價格來源的%s不是有效的非負數（最多六位小數）。", name))
	}
	if fromString && number.exponent < -6 {
		return "", invalid(fmt.Sprintf("價格來源的%s不是有效的非負數（最多六位小數）。", name))
	}
	scaled := roundToMicro(number)
	if !decZero(number) && decIsZeroInt(scaled) {
		return "", invalid(fmt.Sprintf("價格來源的%s不是有效的非負數（最多六位小數）。", name))
	}
	return formatMicro(scaled), nil
}

// candidate carries the row plus the provider that supplied it, because the
// tie-break compares providers as well as rows.
type candidate struct {
	row        Row
	providerID string
}

type rank struct {
	provider   int
	threshold  int
	effort     int
	deployment string
	model      string
	providerID string
}

func candidateRank(item candidate) rank {
	threshold := 0
	if match := thresholdRe.FindString(item.row.Model); match != "" {
		threshold = 1
		if strings.Contains(match, ">") {
			threshold = 2
		}
	}
	effort := 0
	if effortRe.MatchString(item.row.Model) {
		effort = 1
	}
	priority, ok := providerPriority[item.providerID]
	if !ok {
		priority = defaultProviderPriority
	}
	return rank{
		provider:   priority,
		threshold:  threshold,
		effort:     effort,
		deployment: foldString(item.row.Deployment),
		model:      foldString(item.row.Model),
		providerID: item.providerID,
	}
}

// less orders two candidates the way the Python tuple comparison does.
func (r rank) less(other rank) bool {
	if r.provider != other.provider {
		return r.provider < other.provider
	}
	if r.threshold != other.threshold {
		return r.threshold < other.threshold
	}
	if r.effort != other.effort {
		return r.effort < other.effort
	}
	if r.deployment != other.deployment {
		return r.deployment < other.deployment
	}
	if r.model != other.model {
		return r.model < other.model
	}
	return r.providerID < other.providerID
}

// providers resolves the payload to the provider map: models.dev wraps it in
// "providers", but a source may serve the map directly.
func providers(payload any) (*object, error) {
	root, ok := payload.(*object)
	if !ok {
		return nil, invalid("價格來源不是 models.dev 的 JSON 物件。")
	}
	if wrapped, ok := root.get("providers"); ok {
		if wrapped, ok := wrapped.(*object); ok {
			if wrapped.len() == 0 {
				return nil, invalid("價格來源沒有可用的供應商資料。")
			}
			return wrapped, nil
		}
	}
	if root.len() == 0 {
		return nil, invalid("價格來源沒有可用的供應商資料。")
	}
	return root, nil
}

// Parse validates a models.dev payload and returns one row per normalized
// model key, ordered by key.
func Parse(text string) ([]Row, error) {
	payload, err := decodeJSON(strings.TrimPrefix(text, "\ufeff"))
	if err != nil {
		return nil, invalid("價格來源不是有效的 JSON。")
	}
	root, err := providers(payload)
	if err != nil {
		return nil, err
	}
	rows := map[string]candidate{}
	err = root.each(func(rawID string, value any) error {
		provider, ok := value.(*object)
		if !ok {
			return invalid("價格來源的供應商格式不正確。")
		}
		rawProviderID, _ := provider.get("id")
		if !truthy(rawProviderID) {
			rawProviderID = rawID
		}
		providerID, err := labelValue(rawProviderID, "供應商 ID", 160, true)
		if err != nil {
			return err
		}
		rawName, _ := provider.get("name")
		if !truthy(rawName) {
			rawName = providerID
		}
		deployment, err := labelValue(rawName, "供應商名稱", 120, true)
		if err != nil {
			return err
		}
		modelsValue, present := provider.get("models")
		if !present || modelsValue == nil {
			return nil
		}
		models, ok := modelsValue.(*object)
		if !ok {
			return invalid(fmt.Sprintf("價格來源的 %s 模型清單格式不正確。", deployment))
		}
		return models.each(func(rawModelID string, modelValue any) error {
			model, ok := modelValue.(*object)
			if !ok {
				return invalid(fmt.Sprintf("價格來源的 %s 模型格式不正確。", deployment))
			}
			costValue, _ := model.get("cost")
			cost, ok := costValue.(*object)
			if !ok {
				return nil
			}
			input, hasInput := cost.get("input")
			output, hasOutput := cost.get("output")
			if !hasInput || input == nil || !hasOutput || output == nil {
				return nil
			}
			rawModel, _ := model.get("id")
			if !truthy(rawModel) {
				rawModel = rawModelID
			}
			modelID, err := labelValue(rawModel, "模型 ID", 160, true)
			if err != nil {
				return err
			}
			rawModelName, _ := model.get("name")
			if !truthy(rawModelName) {
				rawModelName = modelID
			}
			name, err := labelValue(rawModelName, "模型名稱", 200, true)
			if err != nil {
				return err
			}
			key := ModelKey(modelID)
			if key == "" {
				return invalid("價格來源有無法識別的模型 ID。")
			}
			row := Row{ModelKey: key, Model: name, Deployment: deployment}
			if row.Input, err = priceValue(input, name+" 的輸入價格"); err != nil {
				return err
			}
			if cached, ok := cost.get("cache_read"); ok && cached != nil {
				value, err := priceValue(cached, name+" 的快取輸入價格")
				if err != nil {
					return err
				}
				row.CachedInput = &value
			}
			if row.Output, err = priceValue(output, name+" 的輸出價格"); err != nil {
				return err
			}
			item := candidate{row: row, providerID: providerID}
			current, exists := rows[key]
			if !exists || candidateRank(item).less(candidateRank(current)) {
				rows[key] = item
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if len(rows) < MinRows {
		return nil, invalid(fmt.Sprintf(
			"價格來源只有 %d 筆可用模型，為避免覆蓋既有價格已取消更新。", len(rows)))
	}
	result := make([]Row, 0, len(rows))
	for _, item := range rows {
		result = append(result, item.row)
	}
	sort.Slice(result, func(left, right int) bool { return result[left].ModelKey < result[right].ModelKey })
	return result, nil
}

// formatGoFloat renders a float the way Python's str() does for prices.
func formatGoFloat(value float64) string {
	return strconv.FormatFloat(value, 'g', -1, 64)
}

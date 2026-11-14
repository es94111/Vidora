package ai

// JSONReplyRules is the single output contract every JSON-producing prompt in
// this package shares. One strict wording everywhere measurably lowers the
// rate of unparseable replies (and the retry/split calls they trigger).
const JSONReplyRules = "只回傳一個完整、可直接解析的 JSON 物件，不輸出任何其他文字：不加 Markdown 程式碼區塊、前言、說明、註解或尾註。" +
	"回覆的第一個字元必須是 {，最後一個字元必須是 }。" +
	"使用雙引號；字串內的雙引號、反斜線與控制字元必須跳脫；不使用尾逗號；不得截斷 JSON。" +
	"只使用指定的欄位名稱與型別，不輸出未定義欄位或範例佔位字；不得省略必填欄位。"

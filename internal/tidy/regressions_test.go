package tidy

import "testing"

// What follows an index may begin with a numeral as well.
func TestIndexesAndWhatFollows(t *testing.T) {
	for _, text := range []string{"標普零成長", "標普五百一路上漲", "標普五百一直漲", "標普五百三天連漲", "標普五百七月表現不錯", "標普五百十月下跌", "羅素兩千一起漲"} {
		if got := chinese.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
	if got := chinese.Text("標普五百昨天收高"); got != "標普 500 昨天收高" {
		t.Error(got)
	}
}

// 2330 K 線 is no amount in thousands, and a digit behind a label is a name.
func TestLabelsAndCandlesAreNoAmounts(t *testing.T) {
	talk := Of([]Line{{Text: "我們看 2330 K 線。"}, {Text: "這是 0050 K 線圖。"}, {Text: "3C 產品。"}, {Text: "賣 3C 的店。"}})
	for _, text := range []string{"連續三 K 收紅", "前三 K 棒的高點", "高三 C 段班", "方案二 C 級"} {
		if got := talk.Text(text); got != text {
			t.Errorf("%s became %s", text, got)
		}
	}
	if got := Of([]Line{{Text: "第 2 AI 工廠。"}, {Text: "第 3 AI 工廠。"}}).Text("這三 AI 公司"); got != "這三 AI 公司" {
		t.Error(got) // no unit
	}
	risk := Of([]Line{{Text: "停損是 1R。"}, {Text: "停利是 2.5R。"}})
	for from, to := range map[string]string{
		"賺到二 R 就走": "賺到 2R 就走", "每三 R 減碼一次": "每 3R 減碼一次", "一 R 是多少": "1R 是多少", "策略二 R 倍數": "策略二 R 倍數", "交易三 R 倍數": "交易三 R 倍數", "條件二 R 值": "條件二 R 值", "條件二 R 大於一": "條件二 R 大於一", "最高二 R 就賣": "最高 2R 就賣", "預期三 R": "預期 3R", "週三 R 值": "週三 R 值", "再一 R": "再一 R", "停損一 R": "停損一 R",
	} {
		if got := risk.Text(from); got != to {
			t.Errorf("%s became %s, want %s", from, got, to)
		}
	}
}

func TestAtLeastIsNoLittleLess(t *testing.T) {
	for from, to := range map[string]string{"至少一點五倍": "至少 1.5 倍", "最低一點五公尺": "最低 1.5 公尺", "甚至少一點二十分就會輸": "甚至少一點二十分就會輸", "甚至一點五倍": "甚至 1.5 倍"} {
		if got := chinese.Text(from); got != to {
			t.Errorf("%s became %s, want %s", from, got, to)
		}
	}
}

// What stands behind the letter tells as well, whatever the word before it is.
func TestValueOfSomethingNumbered(t *testing.T) {
	risk := Of([]Line{{Text: "停損是 1R。"}, {Text: "停利是 2.5R。"}})
	for from, to := range map[string]string{"狀況三 R 值": "狀況三 R 值", "場景二 R 倍數": "場景二 R 倍數", "狀況變成三 R": "狀況變成 3R"} {
		if got := risk.Text(from); got != to {
			t.Errorf("%s became %s, want %s", from, got, to)
		}
	}
}

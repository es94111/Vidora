package ai_test

import (
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/ai"
)

// Each line is source | translation | verdict. "block" is a changed fact,
// "retry" a finding that may also be a paraphrase, "pass" no finding at all.
const translationPairs = `
We interviewed a hundred people. | 我們訪談了 100 個人。 | pass
We interviewed a hundred people. | 我們訪談了一百人。 | pass
We interviewed a hundred people. | 我們訪談了上百人。 | pass
For the thousandth time, no. | 第 1000 次了，不行。 | pass
For the thousandth time, no. | 我說過第一千次了，不行。 | pass
For the thousandth time, no. | 我說過無數次了，不行。 | pass
Different GenAIs behave differently. | 不同的 GenAI 行為不同。 | pass
There were 24,000 users. | 有 2.4 萬名使用者。 | pass
Two hundred thousand users signed up. | 有二十萬名使用者註冊。 | pass
Two hundred thousand users signed up. | 有 20 萬名使用者註冊。 | pass
Two hundred thousand users signed up. | 有 200 萬名使用者註冊。 | block
It costs 2.5 million dollars. | 要價 250 萬美元。 | pass
It costs 2.5 million dollars. | 要價 25 萬美元。 | block
We raised three billion dollars. | 我們募得 30 億美元。 | pass
We raised three billion dollars. | 我們募得 3 億美元。 | block
Revenue was 100 billion. | 營收是 1000 億。 | pass
Revenue was 1.2 trillion. | 營收是 1.2 兆。 | pass
It rose by 0.7%. | 增加 0.7。 | block
It rose by 0.7 percent. | 增加了百分之零點七。 | pass
Twenty percent of users left. | 兩成的使用者離開了。 | pass
Fifty percent of users left. | 一半的使用者離開了。 | pass
It rose by 25 percentage points. | 上升了 25 個百分點。 | pass
It rose by 25 percentage points. | 上升了 52 個百分點。 | block
The ticket was 20 pounds. | 票價是 20 英鎊。 | pass
Add 30 grams of sugar. | 加入 30 克的糖。 | pass
Add 30 grams of sugar. | 加入 80 克的糖。 | block
Eighty-five percent agreed. | 八成五的人同意。 | pass
It is 30% off today. | 今天打七折。 | pass
It is 30% off today. | 今天打三折。 | pass
Nine out of ten people fail. | 九成的人會失敗。 | pass
Nine out of ten people fail. | 十個人裡有九個會失敗。 | pass
Five out of six signals are unsafe. | 六個訊號中有五個不安全。 | pass
Two thirds of them agreed. | 三分之二的人同意。 | pass
Two thirds of them agreed. | 四分之三的人同意。 | block
Half of the team quit. | 一半的團隊離職了。 | pass
Half of the team quit. | 50% 的團隊離職了。 | pass
Half a million people came. | 來了 50 萬人。 | pass
It took two and a half hours. | 花了兩個半小時。 | pass
It took 90 minutes. | 花了一個半小時。 | pass
It took 90 minutes. | 花了 90 小時。 | block
It is twice as fast. | 速度快了兩倍。 | pass
I told you twice. | 我跟你說過兩次。 | pass
It is 10 times faster. | 快了 10 倍。 | pass
It is 10 times faster. | 快了十倍。 | pass
It is 10 times faster. | 快了 100 倍。 | block
A dozen engineers joined. | 十幾位工程師加入。 | pass
Two dozen engineers joined. | 24 位工程師加入。 | pass
Dozens of engineers joined. | 數十位工程師加入。 | pass
Tens of thousands of users left. | 數萬名使用者離開。 | pass
Hundreds of thousands of users left. | 幾十萬名使用者離開。 | pass
Hundreds of people came. | 來了好幾百人。 | pass
A couple of weeks ago I quit. | 幾週前我辭職了。 | pass
A couple of weeks ago I quit. | 兩三週前我辭職了。 | pass
Back in the 1960s it was hard. | 在 1960 年代很難。 | pass
Back in the 1960s it was hard. | 在六○年代很難。 | pass
Back in the 1960s it was hard. | 在 1970 年代很難。 | block
In the nineties we had modems. | 九○年代我們用數據機。 | pass
In nineteen eighty-four it launched. | 它在 1984 年推出。 | pass
In twenty twenty-four it launched. | 它在二〇二四年推出。 | pass
In twenty twenty-four it launched. | 它在 2014 年推出。 | block
It returned a four oh four error. | 它回傳 404 錯誤。 | pass
The code is one two three four. | 代碼是 1234。 | pass
The code is one two three four. | 代碼是 1243。 | block
Port eighty eighty is taken. | 8080 埠被占用了。 | pass
It takes 10 to 15 minutes. | 需要 10 到 15 分鐘。 | pass
It takes ten to fifteen minutes. | 需要十到十五分鐘。 | pass
It takes 10 to 15 minutes. | 需要 10 到 50 分鐘。 | block
One to two million people. | 一百萬到兩百萬人。 | pass
She earns a six-figure salary. | 她的年薪有六位數。 | pass
She earns a six-figure salary. | 她的年薪超過十萬美元。 | retry
There are a million different ways. | 方法多到數不清。 | pass
There are a million different ways. | 有一百萬種不同的方法。 | pass
One of the things I learned is this. | 我學到的是這個。 | pass
The first thing is to test. | 首先要測試。 | pass
For one thing, it is slow. | 一來它很慢。 | pass
It just works. | 這是我第一次覺得它能用。 | pass
Just in case it fails. | 以防萬一失敗。 | pass
Do not touch it. | 千萬不要碰它。 | pass
I am 100% sure. | 我非常確定。 | pass
It runs 24/7. | 它全天候運作。 | pass
Some people like it. | 有一些人喜歡。 | pass
It is very important. | 這十分重要。 | pass
We have three problems. | 我們有四個問題。 | block
We have three problems. | 我們有三個問題。 | pass
We have three problems. | 我們有 3 個問題。 | pass
We have problems. | 我們有 37 個問題。 | retry
We waited 45 minutes there. | 我們在那裡等了很久。 | retry
We have 72 items. | 共有 12 項。 | block
It is about 5 miles away. | 大約在 8 公里外。 | pass
It is about 5 miles away. | 大約在 5 公里外。 | block
It weighs 12 kg. | 重 12 公斤。 | pass
Use 120 liters. | 用 120 公斤。 | block
Allow 12 seconds and 12 minutes. | 預留 12 秒與 12 秒。 | block
It costs $50. | 要 50 塊。 | pass
It costs $50. | 要 50 歐元。 | block
It costs fifty dollars. | 要五十美元。 | pass
Minus five degrees outside. | 外面零下五度。 | pass
Meet at 3:30 pm. | 下午三點半見。 | pass
Meet at 3:30 pm. | 15:30 見。 | pass
We used GPT-4 and an H100. | 我們用了 GPT-4 和一張 H100。 | pass
It is a 4K video. | 這是 4K 影片。 | pass
We have 10K stars. | 我們有 1 萬顆星。 | pass
On March 3rd we shipped. | 我們在 3 月 3 日出貨。 | pass
The twenty-first century is here. | 二十一世紀來了。 | pass
一共花了三万五。 | 一共花了 35,000。 | pass
大概两千三百人参加。 | 大概 2,300 人參加。 | pass
大概两千三百人参加。 | 大概 3,200 人參加。 | block
增长了百分之二十。 | 成長了 20%。 | pass
我们有三五百人。 | 我們有三五百人。 | pass
大概有十几个人。 | 大概有十幾個人。 | pass
这个东西千万别碰。 | 這個東西千萬別碰。 | pass
打八折，只要二百五十块。 | 打 8 折，只要 250 元。 | pass
It is a one in a million chance. | 機會只有百萬分之一。 | pass
It is a one in ten thousand chance. | 機會只有萬分之一。 | pass
It is a one in ten thousand chance. | 機會只有一萬分之一。 | pass
It is a one in a thousand chance. | 機會只有萬分之一。 | block
We grew by 600 percent. | 我們成長了 6 倍。 | pass
About two and a half percent of it. | 大約是其中的 2.5%。 | pass
It took 30 minutes. | 花了半小時。 | pass
It costs a dollar fifty. | 要價 1.5 美元。 | pass
It is our 10-year anniversary. | 這是我們的十週年。 | pass
He dropped it at 160 million. | 他在一億六千萬時放棄。 | pass
We counted 151 million people. | 我們算出一億五千萬人。 | pass
The market is four trillion dollars. | 市場有四萬億美元。 | pass
There are 232 million migrants. | 有 2 億 3200 萬移民。 | pass
The omen came before 9/11. | 九一一之前就有徵兆。 | pass
It was wide open. | 它漏洞百出。 | pass
It flew at 21,000 feet. | 它飛到兩萬一千英呎。 | pass
We paid six-and-a-half thousand. | 我們付了六千五百。 | pass
About 55 percent of them. | 大約 5 成 5 的人。 | pass
It was a 1980s scanner. | 那是 20 世紀 80 年代的掃描器。 | pass
Ninety percent of help is asked for. | 九成都是有人開口才幫忙。 | pass
We know that 4 minus 3 is 1. | 我們知道 4 減 3 等於 1。 | pass
So x minus 57 is zero. | 所以 x-57 等於零。 | pass
Minus eleven degrees tonight. | 今晚十一度。 | block
Millions of people watched it. | 數百萬人看過。 | pass
Millions of people watched it. | 數百億人看過。 | retry
Thousands of people came. | 成千上萬的人來了。 | pass
Billions of people use it. | 數十億人在用。 | pass
Billions of people use it. | 數十萬人在用。 | retry
Different GenAIs behave differently. | 不同的 GenAI 行為不同。 | pass
The LLMs' answers differ. | 這些 LLM 的答案不同。 | pass
Use the two CLIs and their APIs. | 使用這兩個 CLI 及其 API。 | pass
Call renderNextView. | 呼叫 renderNextView。 | pass
Call renderNextView. | 呼叫 renderNext View。 | block
Call renderNextView. | 呼叫 renderNextViews。 | block
Call renderNextView. | 呼叫下一個畫面。 | retry
Set max_tokens to zero. | 把 max_tokens 設為零。 | pass
Set max_tokens to zero. | 把 max_token 設為零。 | block
We rented two H100s. | 我們租了兩張 H100。 | pass
We asked GPT-4 about it. | 我們問了 GPT 4。 | pass
We asked GPT-4 about it. | 我們問了 GPT-5。 | block
I saw it on YouTube. | 我在 Youtube 上看到的。 | pass
McDonald's is open. | 麥當勞有開。 | pass
Our YouTubers love it. | 我們的 YouTuber 很喜歡。 | pass
We moved to PostgreSQL. | 我們改用 PostgresSQL。 | block
Two iPhones broke. | 兩支 iPhone 壞了。 | pass
The CO2 level rose. | 二氧化碳濃度上升。 | pass
In sub-Saharan Africa it works. | 在撒哈拉以南非洲可行。 | pass
`

// The faults that left cues of a real talk untranslated, and the errors the
// checks exist for.
const reportedPairs = `
I interviewed a hundred people, 10 years each. | 我訪談了 100 個人花 10 年。 | pass
a hundred people, 10 years | 一百個人花十年 | pass
I said it for the thousandth time. | 我說了第 1000 次。 | pass
I said it for the thousandth time. | 我說了第一千次。 | pass
I have 10 GenAIs, and now I have 10 times as much effort. | 我有 10 個 GenAI，就有 10 倍的心力。 | pass
LLMs' answers and an API's limits | LLM 的答案與 API 的限制 | pass
We have 200,000 users. | 我們有 2 萬名使用者。 | block
It fell by 7%. | 下降了 70%。 | block
It fell by 7%. | 下降了 7。 | block
It cost 0.075% of the budget. | 花了一部分預算。 | retry
It took 30 seconds. | 花了 30 分鐘。 | block
Then we stopped. | 然後我們在 45 分鐘後停了。 | retry
We hired 72 people. | 我們在 45 分鐘內僱了人。 | block
We need twenty, even thirty percent more. | 我們還需要多 20% 甚至 30%。 | pass
It uses 500 megawatts. | 它用掉 5 億瓦。 | pass
Growth is 0.8, not two and a half. | 成長率是 0.8%，不是 2.5%。 | pass
It happened on September 11. | 那是 911 事件。 | pass
He was born in '71. | 他生於 1971 年。 | pass
About 15 thousand people came. | 大約 1 萬 5 千人來了。 | pass
He read my mail in 1987. | 他在 1980 年讀了我的信。 | block
`

func TestTranslationPairs(t *testing.T) {
	for _, line := range strings.Split(strings.TrimSpace(translationPairs)+"\n"+strings.TrimSpace(reportedPairs), "\n") {
		pair := strings.Split(line, " | ")
		issue := ai.TranslationIssue(pair[0], pair[1], pair[1], nil)
		got := "pass"
		if ai.MeaningChanged(issue) {
			got = "block"
		} else if issue != "" {
			got = "retry"
		}
		if got != pair[2] {
			t.Errorf("%s: got %s %q", line, got, issue)
		}
	}
}

// Speech recognition produces broken number phrases. Reading them must not fail.
func TestTranslationIssueSurvivesOddNumbers(t *testing.T) {
	for _, text := range []string{"point", "hundred and", "one / 0", "zero zero", "點五", "萬", "百分之", "{0} {9}", "1,23,4", "幾數多", "兆億萬千", "a half a", "minus", "9.9.9", "廿", "twenty percent percent"} {
		ai.TranslationIssue(text, "", "數", nil)
		ai.TranslationIssue("five", "", text, nil)
	}
}

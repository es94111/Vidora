// Package tidy turns what a recogniser wrote into subtitles: without the sounds of
// somebody thinking and without stuttering, and with the numbers, characters and
// spaces a reader in Taiwan expects.
//
// It only ever removes words or writes the same words differently, by rules that can
// be read here. What takes judgement stays: 「那個」 may be a filler or point at
// something, and a repetition may be meant.
package tidy

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/es94111/vidora/internal/textlayout"
)

// Line is one subtitle with whoever says it, if that is known.
type Line struct {
	Text, Speaker string
}

// Speech is what a transcript has to be for the rules here to hold. Other languages stay
// as they are: um is a word in German, and いろいろ is no stutter.
type Speech struct {
	chinese, english bool
}

// Half a dozen of these make a tenth of the words in English speech, and next to none in
// the languages around it.
var englishOnly = wordSet("the and that you it this are for have with they what not")

// Of hears which rules hold for a transcript. An interview may need both.
func Of(lines []Line) Speech {
	other, latin, words, known := 0, 0, 0, 0
	for _, line := range lines {
		if strings.ContainsFunc(line.Text, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) }) {
			other++
		}
		if strings.ContainsFunc(line.Text, isHan) {
			continue
		}
		latin++
		for _, word := range englishTokens.FindAllString(line.Text, -1) {
			words++
			if englishOnly[strings.ToLower(word)] {
				known++
			}
		}
	}
	talk := Speech{english: latin*5 >= len(lines) && words > 0 && known*10 >= words}
	talk.chinese = other*20 <= len(lines) && slices.ContainsFunc(lines, func(line Line) bool { return textlayout.LooksChinese(line.Text) })
	return talk
}

// Lines tidies a transcript. An empty text is a line that only held a sound.
func (s Speech) Lines(lines []Line) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = s.Text(line.Text)
		if out[i] == "" && i > 0 && agrees(line.Text) && asks(lines[i-1].Text) &&
			(line.Speaker == "" || line.Speaker != lines[i-1].Speaker) {
			out[i] = strings.TrimSpace(line.Text) // 嗯 is an answer here
		}
	}
	return out
}

// Text tidies one line. Its result is tidy: done again, nothing changes.
func (s Speech) Text(text string) string {
	if !textlayout.LooksChinese(text) {
		if s.english {
			return englishText(text)
		}
		return text
	}
	if !s.chinese {
		return text
	}
	for range 5 { // one stutter may hide another: 我我我覺我覺得
		line := []rune(text)
		line = keepRunes(line, sounds(line))
		line = keepRunes(line, stutters(line))
		line = keepRunes(line, numberStutters(line))
		next := marks(string(line))
		if next == text {
			break
		}
		text = next
	}
	return marks(spaced(variants(Numbers(text))))
}

var (
	question = regexp.MustCompile(`(?:[？?]|[嗎吗呢吧]|對不對|对不对|是不是|好不好)[。，\s]*$`)
	yes      = regexp.MustCompile(`^[\s，。]*嗯+(?:哼)?[\s，。！]*$`)
)

func asks(text string) bool   { return question.MatchString(text) }
func agrees(text string) bool { return yes.MatchString(text) }

func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }
func isMark(r rune) bool {
	return strings.ContainsRune("，。？！、；：,?!;:…", r) || unicode.IsSpace(r)
}
func isLatin(r rune) bool { return r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) }

func keepRunes(line []rune, drop []bool) []rune {
	kept := make([]rune, 0, len(line))
	for i, r := range line {
		if !drop[i] {
			kept = append(kept, r)
		}
	}
	return kept
}

const (
	hesitation = "嗯呃唔"       // never a word
	opening    = "欸誒诶痾"      // a sound at the start of a clause, a tone at its end: 不知道欸
	realising  = "哦喔噢啊額额哎哈齁" // a sound only by itself: 好啊
)

// sounds marks the noises of somebody who is thinking.
func sounds(line []rune) []bool {
	drop := make([]bool, len(line))
	for i := 0; i < len(line); {
		from, thinks := i, false
		for i < len(line) && strings.ContainsRune(hesitation+opening+realising, line[i]) {
			thinks = thinks || strings.ContainsRune(hesitation, line[i])
			i++
		}
		if i == from {
			i++
			continue
		}
		if i < len(line) && line[i-1] == '嗯' && line[i] == '哼' {
			i++
		}
		before := from
		for before > 0 && line[before-1] == ' ' {
			before--
		}
		starts := before == 0 || isMark(line[before-1])
		alone := starts && (i == len(line) || isMark(line[i])) && !(i-from > 1 && line[from] == '哈')
		if alone && before == 0 && i+1 == len(line) && (line[i] == '？' || line[i] == '?') {
			return drop // 啊？ is a question
		}
		for at := from; at < i; at++ {
			drop[at] = alone || strings.ContainsRune(hesitation, line[at]) || (starts || thinks) && strings.ContainsRune(opening, line[at])
		}
		if alone && i < len(line) && line[i] == '，' && line[max(before-1, 0)] == '，' && unfinished(line[:before-1]) {
			drop[before-1], drop[i] = true, true // 更好的一個，呃，結果
		}
	}
	return drop
}

// unfinished reports a phrase that cannot end here, so the pause in it was no comma.
func unfinished(phrase []rune) bool {
	text := folded(phrase)
	for _, word := range []string{"在", "把", "被", "跟", "和", "与", "从", "让", "很", "到", "一个", "的"} {
		if strings.HasSuffix(text, word) {
			return !slices.ContainsFunc([]string{"第一个", "好的", "是的", "对的", "真的", "有的", "会的", "说的", "行的", "以的"}, func(word string) bool {
				return strings.HasSuffix(text, word)
			})
		}
	}
	return false
}

func runeSet(text string) map[rune]bool {
	set := map[rune]bool{}
	for _, r := range text {
		set[textlayout.FoldRune(r)] = true
	}
	return set
}

func wordSet(text string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(text) {
		set[folded([]rune(word))] = true
	}
	return set
}

func folded(line []rune) string {
	out := make([]rune, len(line))
	for i, r := range line {
		out[i] = textlayout.FoldRune(r)
	}
	return string(out)
}

var (
	// doubled characters are words of their own: 看看, 常常, 媽媽.
	doubled = runeSet("看想試聽說問走聊談講玩逛學寫改算比等慢常剛天人個種往漸謝爸媽哥姐弟妹爺奶叔舅姑寶星多大小好早遠深輕靜偏僅稍默白緊滿處時年月日步家件樣條層通統明恰單事頻紛匆悄冷熱長高胖瘦圓乖哈呵嘻拜掰狗貓飯娃太點萬區堂源滔茫彎尖滑香甜酸辣脆軟硬厚薄重細粗短新舊紅綠黑藍黃次句字口聲斤生世代久苦牢暗暫最棒球泡豆公婆伯嫂姥老上下前後痛快清楚隨普實安穩熟旁")
	action  = runeSet("看想試聽說問走聊談講玩逛學寫改算比等打跑喝吃坐躺查翻練跳唱讀洗擦摸聞嚐歇動轉猜抱親")

	pronouns  = runeSet("我你妳他她它您咱")
	addressed = runeSet("訴問教給跟對幫叫讓找陪帶求請信愛罵騙像")
	// particles join words and are repeated by accident, not on purpose.
	particles = runeSet("就都也還那這很把被從向因但所如或而且卻只才再又更其某每各該應怎為以於之與及並的了嘛跟和")
	// verbs may do the same, but also stand at the end of one clause and the start of
	// the next: 拿來用，用完就丟.
	verbs = runeSet("有沒不在要會能可是讓給當用做得到過來幾")
	// These start a word after themselves: 要要求, 會會長.
	verbal = runeSet("會要得過用做給跟")
	// An answer is said more than once: 對對對, 是是是.
	answers = runeSet("對好是行來謝不沒有")

	hollow = wordSet("這個 那個 就是 然後 因為 所以 但是 如果 我們 你們 他們 她們 它們 我就 他就 你就 那我 那你 這樣 其實 可是 而且 或者 還有 我會 我要 你要 你會 他會 要去 要把 我在 你在 是在 就會 就要 都是 也是 還是 不是 有些 有個 變成 我想 我是 你是 他是 這是 那是 這些 那些 怎麼 為了 對於 關於 透過 或是 只是 只要 只有 自己 現在 已經 應該 就像 比如 例如")
	links  = foldedList("所以 然後 因為 但是 就是 如果 其實 而且 可是 那 就 但 而 好")
	meant  = wordSet("非常 很多 好多 慢慢 越來 謝謝 加油 不要 可以 沒有")
)

const (
	digits   = "零〇一二三四五六七八九兩两"
	scales   = "十百千萬万億亿"
	counters = "個个條条本句段下碗種种張张支隻只件位塊块元天年次斤歲岁點点直樣样些"
)

// pause is what stands between two copies of the same words.
type pause int

const (
	noPause    pause = iota
	shortPause       // 我、我
	comma            // which may also part two clauses: 給他，他就會
	thinking         // two commas with a sound between them that is already gone
	brokenOff        // the recogniser heard it: 心理-心理諮商師
)

func pauseAt(line []rune, at int) (int, pause) {
	next, kind, commas := at, noPause, 0
	for next < len(line) && next-at < 4 {
		switch line[next] {
		case ' ':
		case '、':
			kind = max(kind, shortPause)
		case '，', ',':
			kind, commas = max(kind, comma), commas+1
		case '-', '…':
			kind = brokenOff
		default:
			if commas > 1 {
				kind = max(kind, thinking)
			}
			return next, kind
		}
		next++
	}
	return at, noPause
}

// stutters marks the earlier copy of whatever was said twice by accident. What might be
// meant stays, above all where a comma parts two clauses.
func stutters(line []rune) []bool {
	drop := make([]bool, len(line))
	for size := 8; size >= 2; size-- {
		for i := 0; i+2*size <= len(line); {
			next, twice := repeated(line, i, size)
			if !twice || slices.Contains(drop[i:next+size], true) {
				i++
				continue
			}
			for at := i; at < next; at++ {
				drop[at] = true
			}
			i = next
		}
	}
	for i := 0; i < len(line); {
		last := i
		for last+1 < len(line) && line[last+1] == line[i] {
			last++
		}
		if !isHan(line[i]) || drop[i] {
			i = last + 1
			continue
		}
		until := i
		if last > i && accidental(line, i, last) {
			until = last
			if last > i+1 && doubled[textlayout.FoldRune(line[i])] {
				until-- // 慢慢慢慢 is 慢慢
			}
		} else if next, kind := pauseAt(line, last+1); last == i && kind != noPause && next < len(line) && line[next] == line[i] && restarted(line, i, next, kind) {
			until, last = next, next-1
		}
		for at := i; at < until; at++ {
			drop[at] = true
		}
		i = last + 1
	}
	return drop
}

// repeated finds a second copy of the size characters at i that replaces the first.
func repeated(line []rune, i, size int) (int, bool) {
	first := line[i : i+size]
	if slices.ContainsFunc(first, isMark) || !slices.ContainsFunc(first[1:], func(r rune) bool { return r != first[0] }) {
		return 0, false
	}
	next, kind := pauseAt(line, i+size)
	if next+size > len(line) || folded(line[next:next+size]) != folded(first) {
		return 0, false
	}
	for _, at := range []int{i, i + size, next, next + size} {
		if at > 0 && at < len(line) && isLatin(line[at-1]) && isLatin(line[at]) {
			return 0, false // inside a foreign word: banana
		}
	}
	if next+size == len(line) || isMark(line[next+size]) {
		return next, false // a whole statement said twice is meant: 真的不一定真的不一定。
	}
	text, after := folded(first), line[next+size]
	last := first[size-1]
	if kind == brokenOff {
		return next, true
	}
	if size == 2 && (first[0] == '一' || meant[text]) {
		return 0, false
	}
	cutOff := !textlayout.IsWord(first[size-2], last) && textlayout.IsWord(last, after) // 我覺我覺得
	switch kind {
	case noPause:
		return next, size > 2 || hollow[text] || cutOff
	case thinking:
		return next, true
	}
	restarts := opens(line, i) && !negated(line, i) || unfinished(first) || size > 2 && (cutOff || endsHollow(text))
	return next, restarts && (size > 2 || hollow[text])
}

// endsHollow reports words that need another one after them: 複製這個，複製這個圖片.
func endsHollow(text string) bool {
	return slices.ContainsFunc([]string{"这个", "那个", "这些", "那些", "因为", "如果", "就是"}, func(word string) bool { return strings.HasSuffix(text, word) })
}

// opens reports the start of a clause, perhaps after a word like 所以.
func opens(line []rune, at int) bool {
	if at == 0 || isMark(line[at-1]) && line[at-1] != ' ' {
		return true
	}
	for _, link := range links {
		size := len([]rune(link))
		if at >= size && folded(line[at-size:at]) == link {
			return at == size || isMark(line[at-size-1])
		}
	}
	return false
}

func negated(line []rune, at int) bool {
	return at > 0 && strings.ContainsRune("不沒没別别無无未", line[at-1])
}

// accidental decides about a character that follows itself.
func accidental(line []rune, first, last int) bool {
	char, count := textlayout.FoldRune(line[first]), last-first+1
	var before, after rune
	if first > 0 {
		before = line[first-1]
	}
	if last+1 < len(line) {
		after = line[last+1]
	}
	ends := after == 0 || isMark(after)
	if strings.ContainsRune(digits, line[first]) {
		if line[first] == '一' && isHan(after) && (count > 2 || strings.ContainsRune(counters, after)) {
			return count > 2 || !strings.ContainsRune("唯統统單单專专第", before) // 唯一一個
		}
		return after != 0 && strings.ContainsRune(scales, after)
	}
	switch {
	case answers[char] && ends, count == 2 && doubled[char], strings.ContainsRune("哈呵嘻", char):
		return false
	case count == 2 && !ends && last+2 < len(line) && line[last+1] == line[last+2]:
		return false // 的的確確
	case count == 2 && isHan(before) && textlayout.IsWord(before, line[first]):
		return false // two words meet: 不要要求, 現在在做
	case count == 2 && pronouns[char] && addressed[textlayout.FoldRune(before)]:
		return false // 告訴我我要做什麼
	case pronouns[char], particles[char], verbs[char]:
		return !verbal[char] || ends || !textlayout.IsWord(line[first], after)
	case count == 2 && action[char]:
		return false
	}
	return !ends && textlayout.IsWord(line[first], after) || count > 2 && doubled[char]
}

// restarted decides about a character that comes again after a pause.
func restarted(line []rune, first, next int, kind pause) bool {
	char := textlayout.FoldRune(line[first])
	joined := first > 0 && isHan(line[first-1]) && textlayout.IsWord(line[first-1], line[first])
	switch {
	case next+1 == len(line), negated(line, first):
		return false
	case kind == brokenOff:
		return true
	case pronouns[char]:
		return kind == shortPause || opens(line, first)
	case particles[char]:
		return !joined
	}
	return (kind == shortPause || char == '是') && verbs[char] && !joined && !opens(line, first)
}

var (
	taiwanWords = strings.NewReplacer("鏈接", "連結", "概率", "機率", "幾率", "機率", "鐳射", "雷射",
		"爲", "為", "裏", "裡", "綫", "線", "啓", "啟", "羣", "群", "牀", "床", "麪", "麵", "衞", "衛", "峯", "峰", "僞", "偽",
		"賬", "帳", "着", "著", "鈎", "鉤", "擡", "抬")
	onlyAfter  = "有是要能會"
	weekAfter  = "線期年末休報刊會一二三四五六日"
	weekBefore = "每本上下這那兩幾個一二三五六七八九十"
	surrounds  = wordSet("周圍 周到 周全 周邊 周遭 周轉 周長 周密 周詳 周旋 周折")
	titles     = wordSet("先生 小姐 老師 醫師 醫生 教授 同學 主任 院長 博士 董事 總經")
)

// variants writes words with the characters used in Taiwan. A recogniser spells 週線,
// 機率 and 連結 the way it was taught, which often is that of the mainland.
func variants(text string) string {
	line := []rune(taiwanWords.Replace(text))
	for i, r := range line {
		var before, after rune
		if i > 0 {
			before = line[i-1]
		}
		if i+1 < len(line) {
			after = line[i+1]
		}
		switch {
		case r == '隻' && after != 0 && strings.ContainsRune(onlyAfter, after) &&
			!strings.ContainsRune("這那幾每半", before) && !isNumeral(textlayout.FoldRune(before)):
			line[i] = '只'
		case r == '几' && !strings.ContainsRune("茶案明", before): // Simplified characters that
			line[i] = '幾' // Traditional Chinese has for other words: 茶几, 皇后
		case r == '后' && !strings.ContainsRune("皇太王母天影歌封", before) && !strings.ContainsRune("妃冠羿土里豐宮座", after):
			line[i] = '後'
		case r != '周' || i+2 <= len(line) && surrounds[folded(line[i:i+2])] || i+3 <= len(line) && titles[folded(line[i+1:i+3])]:
		case after != 0 && strings.ContainsRune(weekAfter, after),
			before != 0 && strings.ContainsRune(weekBefore, before), unicode.IsDigit(before):
			line[i] = '週'
		}
	}
	return string(line)
}

// spaced sets foreign words and numbers apart from Chinese characters.
func spaced(text string) string {
	line, out := []rune(text), make([]rune, 0, len(text))
	for i, r := range line {
		if i > 0 {
			before := line[i-1]
			if isHan(before) && (isLatin(r) || (r == '-' || r == '$') && i+1 < len(line) && isLatin(line[i+1])) ||
				isHan(r) && (isLatin(before) || before == '%' || before == '°') {
				out = append(out, ' ')
			}
		}
		out = append(out, r)
	}
	return string(out)
}

var (
	twoMarks  = regexp.MustCompile(`[，、,\s]*([，。？！])[，、,\s]*(?:[，、,][，、,\s]*)*`)
	firstMark = regexp.MustCompile(`^(?:[，、。；：,;\s]|\.\s)+`)
	manySpace = regexp.MustCompile(`[ \t]{2,}`)
	wideSpace = regexp.MustCompile(`\s+([，。？！、；：])`)
)

// marks repairs the punctuation around what was removed.
func marks(text string) string {
	text = wideSpace.ReplaceAllString(text, "$1")
	text = twoMarks.ReplaceAllString(text, "$1")
	return said(strings.TrimSpace(manySpace.ReplaceAllString(firstMark.ReplaceAllString(text, ""), " ")))
}

// said is empty for a line of nothing but punctuation.
func said(text string) string {
	if strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPunct(r) && !unicode.IsSpace(r) }) {
		return text
	}
	return ""
}

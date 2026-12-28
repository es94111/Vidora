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

// Of hears which rules hold for a transcript. An interview may need both.
func Of(lines []Line) Speech {
	talk, other := Speech{}, 0
	for _, line := range lines {
		if strings.ContainsFunc(line.Text, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) }) {
			other++
		}
		talk.chinese = talk.chinese || textlayout.LooksChinese(line.Text)
	}
	talk.chinese = talk.chinese && other*20 <= len(lines)
	talk.english = speaksEnglish(lines)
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
	hesitation = "嗯呃"        // never a word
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
		if i == from || line[from] == '呃' && i < len(line) && line[i] == '逆' {
			i = max(i, from+1)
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
		if alone && before > 0 && strings.ContainsRune("：:", line[before-1]) || !starts && said(line, before, i) || !alone && strings.Contains(string(line[from:i]), "嗯啊") {
			continue // 觀眾：嗯！, 他嗯了一聲, 嗯嗯啊啊的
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

// said reports a sound somebody tells about: 他說嗯, 嗯跟呃, 回答嗯或是. In Taiwanese 嗯知 is 毋知.
func said(line []rune, from, to int) bool {
	before, told := line[from-1], strings.ContainsRune("說说答喊叫應应聲声", line[from-1])
	if to == len(line) || isMark(line[to]) {
		silent := line[from] == '嗯' && before == '就' && from > 1 && strings.ContainsRune("他她", line[from-2]) // 他就嗯，沒有講話
		return told || silent || before == '直' && to-from > 2 || strings.ContainsRune("跟和或", before) && from > 1 && strings.ContainsRune(hesitation, line[from-2])
	}
	switch line[to] {
	case '了', '著', '着', '的':
		return true
	case '跟', '和', '或':
		return told || to+1 < len(line) && strings.ContainsRune(hesitation, line[to+1])
	case '知', '通', '免':
		return line[from] == '嗯'
	}
	after := folded(line[to:min(len(line), to+3)])
	return before == '伊' || after == "这个字" || after == "这个音" || after == "这个声" || after == "这种声"
}

// unfinished reports a phrase that cannot end here, so the pause in it was no comma.
func unfinished(phrase []rune) bool {
	return len(phrase) > 0 && strings.ContainsRune("把被跟和與与從从讓让很", phrase[len(phrase)-1])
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

// A character that follows itself is hardly ever a slip in writing: two words meet, 被 and
// 被告, or a word is made of two. So only what cannot be meant counts as one.
var (
	// doubled characters are words of their own: 看看, 常常, 媽媽.
	doubled = runeSet("看想試聽說問走聊談講玩逛學寫改算比等慢常剛天人個種往漸謝爸媽哥姐弟妹爺奶叔舅姑寶星多大小好早遠深輕靜偏僅稍默白緊滿處時年月日步家件樣條層通統明恰單事頻紛匆悄冷熱長高胖瘦圓乖哈呵嘻拜掰狗貓飯娃太點萬區堂源滔茫彎尖滑香甜酸辣脆軟硬厚薄重細粗短新舊紅綠黑藍黃次句字口聲斤生世代久苦牢暗暫最棒球泡豆公婆伯嫂姥老上下前後痛快清楚隨普實安穩熟旁")

	pronouns = runeSet("我你妳他她它您咱")
	// particles and verbs are hardly ever said twice on purpose, and no other word ends with them.
	particles = runeSet("以就都也那這很把被從向因但如或而且卻才該應怎為於之與及並的了嘛跟和")
	verbs     = runeSet("有沒不在要是給到來")
	// These end other words, 研討會會在, 太陽能能發電, 研究所所以. After a person they are a slip.
	endings = runeSet("會能所其還")
	// An answer is said more than once: 對對對, 是是是.
	answers = runeSet("對好是行來謝不沒有")
	// bound characters are no words, and in 1.9 million lines that people wrote, no two words
	// meet at one of them. So 目目前 can only be a stutter.
	bound = runeSet("世歐雖歷技創研資目知例需認概預繼獲適媒描釋促培享複協參優規準專監企甚導突獨似原驚藝觀朋終希顯習智模政嚴恐唯決困簡須貧潛抗惡確努願採未私實畢互測悲探尋啟雜旅巨宇永危依承極顏尊孤視博避閱必應產")
	// dangling words cannot end a clause, so one before a comma was started again.
	dangling = runeSet("就也都還很把被跟從但如或而且卻才怎並")
	// slips are what people say twice while they look for the next word: 能、能夠, 再、再講.
	slips = runeSet("再用做只去給想能要會在是有就都也還很把被跟從讓")
	// restarts are the words that never follow their own first character.
	restarts = wordSet("會不 會有 會去 會在 會把 會是 會被 會跟 會讓 會很 會更 會先 會再 會直 會自 能不 能夠 能在 能把 能用 能去 能看 能做 能讓 能找 能有 能是 所以 其實 其他 其中 還是 還有 還要 還沒 還不 還在 還可 還會 還能 還蠻 還滿 還拿 還說 還想 還做 還看 還用 還算 還被 還去 還叫 還把 還跟 還很 還真 我們 你們 妳們 他們 她們 它們 就是 都是 也是 那個 那些 那邊 那裡 那麼 那樣 那時 這個 這些 這邊 這裡 這麼 這樣 這種 這是 那是 " +
		"經過 經歷 因為 但是 如果 而且 或者 或是 只是 只要 只有 只能 可以 可能 可是 沒有 不是 有些 有個 有一 要是 應該 怎麼 為什 每個 是不 很多 並且 才能 才會 什麼 已經")
	// After these a doubled character belongs to an expression: 在在顯示, 沒沒無聞.
	expressions = foldedList("在在顯 在在證 在在說 在在反 在在提 在在影 在在考 在在需 在在都 在在挑 以以色 在在凸 在在突 在在展 在在地 沒沒無 如如不 該該叫 是是的 四四十")

	// begins are the first characters of a clause that is started again.
	begins = runeSet("我你妳他她它這那所因如然但就其而有是會要在把讓跟對")
	hollow = wordSet("比如說 譬如說 例如說 比方說 或者是 或者說 所以說 就是說 這一個 那一個 有一個 第一個 第二個 第三個 第四個 第五個 這個 那個 就是 然後 因為 所以 但是 如果 我就 他就 你就 那我 那你 這樣 其實 可是 而且 或者 還有 我會 我要 你要 你會 他會 要去 要把 我在 你在 是在 就會 就要 都是 也是 還是 有些 有個 變成 我想 我是 你是 他是 這是 那是 這些 那些 怎麼 為了 對於 關於 透過 或是 只是 只要 只有 現在 已經 應該 就像 比如 例如")
	// Said twice in the middle of a clause, these may be its end and the start of the next.
	persons = wordSet("我們 你們 妳們 他們 她們 它們 自己 大家")
	links   = foldedList("所以 然後 因為 但是 如果 其實 而且 可是 覺得 那 但 而")
	degrees = runeSet("很好超真太最更非特越多")
	meant   = wordSet("非常 很多 好多 慢慢 越來 謝謝 加油 不要 可以 沒有")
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
	shortPause       // 讓、讓我, but also a list: 建築物、建築物地址
	comma            // which may also part two clauses: 給他，他就會
	thinking         // two commas with a sound between them that is already gone
	brokenOff        // the recogniser heard it: 圖書-圖書館員
)

func pauseAt(line []rune, at int) (int, pause) {
	next, kind, commas := at, noPause, 0
	for next < len(line) && next-at < 4 {
		switch line[next] {
		case '、':
			kind = max(kind, shortPause)
		case ' ', '…': // a space is the pause mark of Taiwanese subtitles
			kind = max(kind, comma)
		case '，', ',':
			kind, commas = max(kind, comma), commas+1
		case '-':
			kind = max(kind, comma)
			if next == at && next+1 < len(line) && line[next+1] != '-' {
				kind = brokenOff // it hangs on the word
			}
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
	if !slices.ContainsFunc(first, isHan) || slices.ContainsFunc(first, func(r rune) bool { return isMark(r) || r == '.' || r == '-' || unicode.IsDigit(r) }) || periodic(first) {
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
		return next, false // a whole statement said twice is meant: 明天再說吧明天再說吧。
	}
	text, after, last := folded(first), line[next+size], first[size-1]
	switch {
	case kind == brokenOff:
		return next, true
	case first[0] == '一' || kind == noPause && slices.Contains(first, '一'), slices.Contains(first, '又'), kind == noPause && (slices.Contains(first, '的') || last == '地'),
		strings.ContainsRune("不沒没", last), pronouns[textlayout.FoldRune(last)] && after == '們',
		degrees[textlayout.FoldRune(first[0])], size == 2 && meant[text]:
		return 0, false // 一步一步, 父親的父親的弟弟, 是不是不曾, 等等我，等等我們, 很重要很重要的
	}
	starts := opens(line, i)
	if kind == thinking { // 他打給醫生，呃，醫生說 is no slip
		return next, starts || hollow[text] || endsHollow(text) || strings.ContainsRune("在給给把被跟從从有是會会要能就也都太很更最", last)
	}
	if kind == noPause {
		cutOff := pronouns[textlayout.FoldRune(first[0])] && !textlayout.IsWord(first[size-2], last) && textlayout.IsWord(last, after) // 我覺我覺得
		return next, size > 2 && !asked(text) || hollow[text] || cutOff || persons[text] && starts
	}
	if size == 2 {
		return next, starts && (hollow[text] || persons[text] && after != '的')
	}
	// 我覺得，我覺得這樣好 begins again. 他看著我，他看著我爸媽 and 這是我們的牛奶，這是我們的牛奶包裝 do not.
	return next, kind == comma && !pronouns[textlayout.FoldRune(last)] && (endsHollow(text) || starts && (hollow[text] || size <= 4 && begins[textlayout.FoldRune(first[0])]))
}

// asked reports what is said twice by its nature: 怎麼做就怎麼做就好.
func asked(text string) bool {
	return slices.ContainsFunc([]string{"怎么", "什么", "谁", "哪", "多少", "几"}, func(word string) bool { return strings.Contains(text, word) })
}

// periodic reports words that already hold a repetition, 勝利勝利.
func periodic(words []rune) bool {
	for size := 1; size*2 <= len(words); size++ {
		if len(words)%size == 0 && string(words[size:]) == string(words[:len(words)-size]) {
			return true
		}
	}
	return false
}

// endsHollow reports words that need another one after them: 打開這個，打開這個檔案.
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
	if last+1 < len(line) && slices.Contains(expressions, folded(line[first:last+2])) {
		return false
	}
	if strings.ContainsRune(digits, line[first]) || char == '几' {
		// 一一一百, 幾幾萬, 一一一看就 and 這一一段, but 二零一一年, 禮拜三三十一號 and 一一說明.
		slip := char == '一' && (count > 2 && strings.ContainsRune("看聽听說说想講讲問问", after) || strings.ContainsRune("這这那每同", before))
		return !ends && (slip || strings.ContainsRune(scales, after) && !strings.ContainsRune(digits+scales+"期拜週周", before))
	}
	joining := particles[char] || verbs[char]
	switch {
	case answers[char] && ends, strings.ContainsRune("哈呵嘻", char), before == '神' && char == '在':
		return false
	case count > 2:
		return joining || endings[char] || pronouns[char] || doubled[char] && count%2 == 0 && !ends // 慢慢慢慢, but 太太太
	case ends, doubled[char], last+2 < len(line) && line[last+1] == line[last+2]: // 的的確確
		return false
	case isHan(before) && textlayout.IsWord(before, line[first]):
		return false // 不要要求, 現在在做
	case pronouns[char]:
		return opens(line, first) && !strings.ContainsRune("媽妈", after) // 告訴我我要做什麼, 他他媽的
	case endings[char]:
		return (opens(line, first) || strings.ContainsRune("我你妳他她它們们也就都不才", before)) && restarts[folded([]rune{line[first], after})]
	case textlayout.IsWord(line[first], after):
		return bound[char] || restarts[folded([]rune{line[first], after})]
	}
	return joining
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
	case line[next+1] == '的' && char == '是', line[next+1] == '們':
		return false // 是的 is an answer, and 我、我們 are two
	case char == '再' && line[next+1] == '而', pronouns[char] && line[next+1] == '的':
		return false // 一而再、再而三 and 你、你的家人
	case kind == shortPause && pronouns[char] && first > 0 && line[first-1] == '、':
		return false // 你、你、你，還有你
	case kind == shortPause && !pronouns[char]:
		return slips[char] && !joined
	case dangling[char] && !joined:
		return true
	case particles[char], pronouns[char]:
		return opens(line, first) // 給他，他就會
	}
	// 這個分數是，是會自動送出的 starts again. 問題是，是誰決定的 and 他說是，是因為 do not.
	return char == '是' && !joined && !opens(line, first) && !strings.ContainsRune("說说答應应為为", line[first-1]) && !strings.ContainsRune("否誰谁什哪不時时的如嗎吗吧啊嘛呢", line[next+1])
}

var (
	taiwanWords = strings.NewReplacer("概率", "機率", "幾率", "機率", "鐳射", "雷射",
		"爲", "為", "裏", "裡", "綫", "線", "啓", "啟", "羣", "群", "牀", "床", "麪", "麵", "衞", "衛", "峯", "峰", "僞", "偽",
		"賬", "帳", "着", "著", "鈎", "鉤", "擡", "抬")

	link = regexp.MustCompile(`(^|[^應应業业塊块值物食態态])鏈接`) // but 供應鏈接單
	only = regexp.MustCompile(`(^|[，。？！、；：我你妳他她它們也就都還但卻而]|[^0-9零一二兩三四五六七八九十百千萬幾] )隻([有是要能會])`)
	// 周 is a week in these words and with these neighbours, but also a dynasty, a circle and a
	// family name: 西周, 四周, 周杰倫, 周六福.
	week    = regexp.MustCompile(`(^|[^西東商夏殷北後姓四圓])周([線期年末休報刊])`)
	weekday = regexp.MustCompile(`(^|[^西東商夏殷北後姓四圓])周([一二三四五六日])($|[，。？！、；： 早上中下晚午凌開的到至有要會就都也還是我你他她它大休公之前後以內和跟與或0-9零一二兩三四五六七八九十該再才先可能不沒請在去來收放])`)
	weeks   = regexp.MustCompile(`([上下這那本])周($|[，。？！、；： 的會要有就都我你他開是還也可能前後內裡以左大時連共平至到才工進完做])`)
	counted = regexp.MustCompile(`([每一二三兩幾五六七八九十0-9])周($|[^杰傑董星潤润華华恩瑜迅子迪渝慧美蕙思湯汤秉公先小太老圍围邊边遭歲岁全密詳详旋轉转長长折率波朝幽王文武代禮礼易])`)
	// Characters that Simplified Chinese shares with other words, 茶几 and 皇后.
	howMany = regexp.MustCompile(`([好十百千萬幾]|^|[，。？！ 有沒這那])几([個次天年月位種十百千萬乎何點歲分樣件張句時度])`)
	behind  = regexp.MustCompile(`([以之然最今往隨背事落幕先會飯午婚])后|(^|[^皇太王母天影歌封視蜂蟻呂武竇])后([面來續天期悔半方代果退段備輩遺這])`)
	titles  = wordSet("先生 小姐 老師 醫師 醫生 教授 同學 主任 院長 博士 董事 總經")
)

// variants writes words with the characters used in Taiwan. A recogniser spells 週線,
// 機率 and 連結 the way it was taught, which often is that of the mainland.
func variants(text string) string {
	text = link.ReplaceAllString(taiwanWords.Replace(text), "${1}連結")
	text = only.ReplaceAllString(text, "${1}只$2")
	text = behind.ReplaceAllString(howMany.ReplaceAllString(text, "${1}幾$2"), "${1}${2}後$3")
	if !strings.Contains(text, "周") {
		return text
	}
	for range 2 { // 周一到周五: the end of one is the start of the next
		text = weekday.ReplaceAllString(text, "${1}週$2$3")
	}
	for _, rule := range []*regexp.Regexp{week, weeks, counted, counted} {
		text = rule.ReplaceAllString(text, "${1}週$2")
	}
	line := []rune(text)
	for i, r := range line { // 周一鳴老師, 上周先生說的
		for name := i + 1; r == '週' && name <= i+3 && name+2 <= len(line); name++ {
			if titles[folded(line[name:name+2])] {
				line[i] = '周'
			}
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
	return spoken(strings.TrimSpace(manySpace.ReplaceAllString(firstMark.ReplaceAllString(text, ""), " ")))
}

// spoken is empty for a line of nothing but punctuation.
func spoken(text string) string {
	if strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPunct(r) && !unicode.IsSpace(r) }) {
		return text
	}
	return ""
}

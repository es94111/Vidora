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
	units            string // see unitsOf
}

// Of hears which rules hold for a transcript. An interview may need both. Japanese has lines
// without kana, but not many, and music behind a Chinese talk may be heard as Japanese.
func Of(lines []Line) Speech {
	chinese, other := 0, 0
	for _, line := range lines {
		switch {
		case strings.ContainsFunc(line.Text, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) }):
			other++
		case textlayout.LooksChinese(line.Text):
			chinese++
		}
	}
	return Speech{chinese: chinese > 0 && chinese >= 3*other, english: speaksEnglish(lines), units: unitsOf(lines)}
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
	return marks(spaced(variants(inFigures(text, s.units))))
}

var (
	// talked is somebody who counts these sounds or makes one on purpose: 講了五十個呃, 只回我嗯,
	// 每句話都會呃一下, 所有的嗯, 想嗯嗯.
	talked = regexp.MustCompile(`[二兩两三四五六七八九十百千幾几0-9][個个次][嗯呃]+($|[，。！？])|(只回|回[我你他她])嗯|[嗯呃]+[一兩两幾几][下次]($|[，。！？])|(所有|全部|多[餘余])的[嗯呃]|[要想去所有發发]嗯嗯`)
	// editing takes such sounds out of a film: 把嗯跟呃都剪掉, 這個嗯不用剪.
	editing  = regexp.MustCompile(`把[嗯呃啊哦喔跟和與与、]+[^，。？！]{0,3}[剪刪删拿去]|[這这那][個个些][嗯啊]+[^，。？！]{0,3}[剪刪删]`)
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
		for i < len(line) && isSound(line[i]) {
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
		starts := before == 0 || isMark(line[before-1]) || strings.ContainsRune("）)】]", line[before-1])
		alone := starts && (i == len(line) || isMark(line[i]) || strings.ContainsRune("～~", line[i])) && !(i-from > 1 && line[from] == '哈')
		if alone && i < len(line) && strings.ContainsRune("？！?!", line[i]) || told(line, before, i, starts) {
			continue // 啊？ and 啊！ are more than a sound
		}
		for at := from; at < i; at++ {
			drop[at] = alone || strings.ContainsRune(hesitation, line[at]) || (starts || thinks) && strings.ContainsRune(opening, line[at])
		}
		if alone && i < len(line) && line[i] == '，' && line[max(before-1, 0)] == '，' && unfinished(line[:before-1]) {
			drop[before-1], drop[i] = true, true // 我們要把，呃，樣本放進去
		}
		if alone && i < len(line) && before > 0 && (strings.ContainsRune("，、", line[i]) && line[before-1] == '、' || line[i] == '。' && strings.ContainsRune("。？！", line[before-1])) {
			drop[i] = true // 蘋果、香蕉、呃，橘子 and 好。嗯。我們繼續
		}
		after := i
		for after < len(line) && line[after] == ' ' {
			after++
		}
		if !slices.Contains(drop[from:i], false) && before > 0 && after < len(line) {
			again := saidAgain(line, before, after)
			for at := before - again; at < before; at++ {
				drop[at] = true // 五呃五月份, 一個呃一個人
			}
			switch left, right := line[before-1], line[after]; {
			case again > 0:
			case isNumber(left) && isNumber(right): // 3呃4個 is not 34 個
				clear(drop[from:i])
			case before == from && after == i && isLatin(left) && isLatin(right): // Claude呃GPT
				line[from], drop[from] = ' ', false
			}
		}
		for ; alone && i < len(line) && strings.ContainsRune("…～~", line[i]); i++ {
			drop[i] = true // 嗯……好
		}
	}
	return drop
}

// saidAgain counts the characters before a sound that are said again behind it. Without them
// 一個呃一個人 would become 一個一個人.
func saidAgain(line []rune, before, after int) int {
	for size := min(6, before, len(line)-after); size > 0; size-- {
		from := before - size
		words := folded(line[from:before])
		if words != folded(line[after:after+size]) || !isHan(line[from]) || ends(line, after+size) || strings.ContainsFunc(words, isMark) {
			continue
		}
		next := line[after+size]
		switch {
		case size == 1 && isNumber(line[from]), words == "一个", words == "一些":
			if from > 0 && (isNumber(line[from-1]) || strings.ContainsRune("週周期拜第唯統统單单", line[from-1])) || size > 1 && isNumber(next) || strings.ContainsRune("来來地的慢接", next) {
				continue // 下週五呃五點半, 第一呃一定, 一個呃一個一百塊, 一個呃一個來
			}
			return size
		case size == 1 && strings.ContainsRune("用问会对有在把被说从想", []rune(words)[0]) && next != '要' && textlayout.IsWord(line[from], next) && !again[words+folded([]rune{next})]:
			continue // 用呃用戶的回饋, 問呃問題
		case line[before-1] != '隻' && free(line, from) && (size == 1 || hollow[words] || persons[words] || isIncomplete(words) || strings.HasSuffix(words, "的")):
			return size
		}
	}
	return 0
}

func isNumber(r rune) bool { return unicode.IsDigit(r) || isNumeral(textlayout.FoldRune(r)) }

func isSound(r rune) bool { return strings.ContainsRune(hesitation+opening+realising, r) }

// told reports a sound that somebody tells about or quotes: 他說嗯, 嗯了一聲, 嗯、呃、啊, 「嗯」.
// In Taiwanese 嗯知 is 毋知.
func told(line []rune, from, to int, starts bool) bool {
	next, last := func(at int) rune {
		if at < len(line) {
			return line[at]
		}
		return 0
	}, func(at int) rune {
		if at >= 0 {
			return line[at]
		}
		return 0
	}
	before, after := last(from-1), next(to)
	word := folded(line[to:min(len(line), to+3)])
	named := slices.Contains([]string{"这个字", "这个音", "这个声", "这种声"}, word) && (to+3 == len(line) || isMark(line[to+3]) || strings.ContainsRune("就是的要怎很有在不可", line[to+3]))
	switch {
	case strings.ContainsRune("「『“\"：:（(", before) && from > 0, strings.ContainsRune("」』”\"", after) && to < len(line),
		after == '、' && isSound(next(to+1)), before == '、' && isSound(last(from-2)), // 贅詞像是嗯、呃、啊
		after == '了', after == '著', after == '着', after == '的' && next(to+1) == '一', strings.Contains(string(line[from:to]), "嗯啊"),
		strings.ContainsRune("跟和或與与", after) && isSound(next(to+1)) || strings.ContainsRune("跟和或與与", before) && isSound(last(from-2)), // 所有的嗯跟呃
		named, before == '打' && line[from] == '呃', strings.ContainsRune("一兩两幾几", after) && strings.ContainsRune("聲声", next(to+1)): // 嗯這個字, 打呃, 就嗯一聲
		return true
	case starts:
		return false
	case talked.MatchString(string(line[max(0, from-6):min(len(line), to+4)])), line[to-1] == '哼':
		return true
	}
	if at := len(string(line[:from])); slices.ContainsFunc(editing.FindAllStringIndex(string(line), -1), func(span []int) bool { return span[0] < at && at < span[1] }) {
		return true
	}
	said := strings.ContainsRune("說说答喊叫應应聲声", before)
	if to == len(line) || isMark(after) {
		clause := string(line[max(0, from-6):from])
		return said || strings.HasSuffix(clause, "一直") || strings.HasSuffix(clause, "只會") || strings.HasSuffix(clause, "只会") ||
			strings.ContainsAny(clause, "回傳传") && (strings.HasSuffix(clause, "一個") || strings.HasSuffix(clause, "一个")) || // 她每次都回我一個嗯
			line[from] == '嗯' && before == '就' && strings.ContainsRune("他她", last(from-2)) || // 他就嗯，沒有講話
			strings.ContainsRune("跟和或", before) && isSound(last(from-2))
	}
	switch after {
	case '的':
		return true
	case '跟', '和', '或':
		return said || isSound(next(to+1))
	case '知', '通', '免':
		return line[from] == '嗯'
	}
	return before == '伊'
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

// People stumble over the small words they hold on to while they think. In 25,000 lines of
// lectures that is nearly every slip the recogniser does not mark itself, so only these words
// go, and only where they cannot be the end of the word before them. Everything else may be
// meant, or two words that meet: 量產產品, 亞利桑那那邊, 研討會、會議, 跟老闆跟老闆娘.
var (
	pronouns = runeSet("我你妳他她它您")
	// small words are said twice by accident: 就就開始, 在在訓練的時候.
	small = runeSet("那就都也在從被所")
	// Behind these characters a new word begins. Behind others the small word may end one:
	// 剎那那個, 京都都是, 棉被被.
	goesOn = runeSet("我你妳他她它您們是在就都也還很把被跟從讓要會能的地得個這那對以但或再又才更最太先後然時想覺用到裡麼樣果且過著了呢啊嘛為些如像越話候")
	// people and times end no word with a small one either, but 人資 has data: 人資資料.
	people = runeSet("人家師友員間實常刻")
	// bound characters are hardly ever a word themselves, so 目目前 is a stutter. But 避避雨, 後視視角.
	bound = runeSet("目需產複協研技資知概預適媒培規準企原驚藝朋顯模政須貧潛惡確努未畢互旅危承孤閱必創歷雖")
	// again are words that do not follow their own first character.
	again = wordSet("那個 那些 那邊 那裡 那麼 那樣 那時 那是 就是 都是 也是 因為 但是 如果 而且 或者 或是 應該 怎麼 為什 每個 能夠 並且 什麼 所以 其實 其他 其中 經過 經歷 有些 有個 " +
		"還是 還有 還要 還沒 還不 還在 還可 還會 還能 還蠻 還滿 還拿 還想")
	// slips are what people say twice while they look for the next word: 能、能夠, 再、再講.
	slips = runeSet("再用做只去要能在就都也把被跟從讓想")
	// dangling words cannot end a clause, so one before a comma was started again.
	dangling = runeSet("就都也把被跟從")
	links    = foldedList("所以 然後 因為 但是 如果 其實 而且 可是 覺得 那 但 而")

	// hollow words only lead to the next one. They mean nothing twice, but 怎麼怎麼樣 does.
	hollow = wordSet("這個 那個 就是 然後 因為 所以 但是 如果 其實 可是 而且 或者 或是 還有 現在 已經 應該 這些 那些 比如 例如 只要 " +
		"比如說 譬如說 例如說 比方說 或者是 或者說 所以說 就是說 這一個 那一個 有一個 這一點 有時候 第一個 第二個 第三個 第四個 第五個")
	persons = wordSet("我們 你們 妳們 他們 她們 它們 自己 大家 有些")
	// After one of these a phrase is not complete: 我覺得，我覺得這樣好. After a thing or a person
	// it is: 我爸爸，我爸爸的朋友.
	incomplete = foldedList("是 在 把 被 跟 對 給 從 讓 會 能 要 就 也 都 還 很 更 太 再 只 這 這個 那個 一個 這些 那些 一些 每個 " +
		"覺得 認為 以為 發現 希望 想要 需要 看到 可以 可能 應該 能夠 必須 已經 現在 今天 剛剛 因為 如果 所以 但是 有沒有 是不是")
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
	if ends(line, next+size) {
		return next, false // a whole statement said twice is meant: 明天再說吧明天再說吧。
	}
	text, after, last := folded(first), textlayout.FoldRune(line[next+size]), textlayout.FoldRune(first[size-1])
	switch {
	case kind == brokenOff:
		return next, true
	case strings.ContainsRune("的们了", after), strings.ContainsAny(text, "这那第") && strings.ContainsRune("跟和与还都", after), kind != thinking && (strings.ContainsAny(text, "不没别谁哪几") || size > 2 && strings.Contains(text, "么")):
		return next, false // 我要我要的東西, 這個，這個跟這個都要, 怎麼做就怎麼做就好. A denial is repeated to insist.
	case persons[text] && kin.MatchString(string(line[next+size:])), size == 2 && last == '跟' && first[0] != '我' && pronouns[after]:
		return next, false // 你們、你們家人, 你跟你跟你
	}
	starts := opens(line, i)
	somebody := pronouns[textlayout.FoldRune(first[0])] || persons[string([]rune(text)[:2])]
	begun := starts && (persons[text] || somebody && isIncomplete(text)) // 你就，你就會發現, 大家都、大家都會
	switch {
	case kind == thinking && (hollow[text] || strings.ContainsRune("在给把被跟从有是会要能就也都太很更最", last)):
		return next, true
	case kind == thinking && starts && strings.ContainsRune("很就也都是在会有要说不没可还才", after):
		return next, true // 個性，呃，個性很好. But 他打給醫生，呃，醫生說 is no slip
	case size == 2 && kind == noPause:
		return next, hollow[text] || begun
	case kind == noPause: // 我總要我總要給它一個
		return next, isIncomplete(text) && (first[0] == '我' || first[0] == '你' || hollow[string([]rune(text)[:2])])
	}
	return next, starts && (hollow[text] || begun || size > 2 && kind != shortPause && isIncomplete(text)) // but 說明會、說明會簡報
}

func isIncomplete(text string) bool {
	return slices.ContainsFunc(incomplete, func(word string) bool { return strings.HasSuffix(text, word) })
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

// free reports the start of a word.
func free(line []rune, at int) bool {
	if at == 0 || !isHan(line[at-1]) {
		return true
	}
	before := textlayout.FoldRune(line[at-1])
	char := textlayout.FoldRune(line[at])
	if char == '跟' && before == '后' || char == '那' && before == '地' { // 腳後跟, 麥地那
		return false
	}
	return (goesOn[before] || people[before] && small[char]) && !textlayout.IsWord(before, char)
}

// ends reports a mark or the end of the line. The space before a foreign word is none.
func ends(line []rune, at int) bool {
	return at == len(line) || isMark(line[at]) && !(line[at] == ' ' && at+1 < len(line) && isLatin(line[at+1]))
}

// accidental decides about a character that follows itself.
func accidental(line []rune, first, last int) bool {
	if ends(line, last+1) || last+2 < len(line) && line[last+1] == line[last+2] {
		return false // 對對對, 有有，我有看到 and 的的確確
	}
	char, after, before := textlayout.FoldRune(line[first]), textlayout.FoldRune(line[last+1]), rune(0)
	if first > 0 {
		before = textlayout.FoldRune(line[first-1])
	}
	word := string([]rune{char, after})
	switch {
	case char == '一': // 一一一聽就, 這一一段, but 一一說明 and 二零一一年
		return last-first == 2 && strings.ContainsRune("看听说想讲问", after) || last-first == 1 && strings.ContainsRune("这那每同", before) && strings.ContainsRune("个段次句种件部张", after)
	case pronouns[char]:
		return opens(line, first) && after != '妈' // 告訴我我要做什麼, 他他媽的
	case char == '这', char == '很':
		return true // they never end a word
	case char == '的':
		return !strings.ContainsRune("话确士哥", after) && !(first > 0 && textlayout.IsWord(line[first-1], line[first])) // 真的的話, 有的的確
	case !free(line, first), char == '还' && first > 0 && isHan(line[first-1]) && !pronouns[before]: // 有借有還還算不錯
		return false
	case char == '给':
		return pronouns[before]
	case char == '跟':
		return !pronouns[after] && !strings.ContainsRune("拍单风团屁进", after) // 我跟跟我一起來的人, 跟跟拍的攝影師
	case char == '有':
		return strings.ContainsRune("些个几这那", after) // 你們有有經驗的人嗎
	case textlayout.IsWord(char, after):
		return again[word] || bound[char]
	}
	return small[char] && !slices.Contains(expressions, folded(line[first:last+2])) || again[word]
}

// After these a doubled character belongs to an expression: 在在顯示, 老神在在地.
var expressions = foldedList("在在顯 在在證 在在說 在在反 在在提 在在影 在在考 在在需 在在都 在在挑 在在凸 在在突 在在展 在在地")

// kin are people who are listed next to somebody.
var kin = regexp.MustCompile(`^(太太|先生|老[公婆闆板師师]|兒子|儿子|女兒|女儿|家人|朋友|同[事學学]|[爸媽妈哥姐姊弟妹爺爷奶])`)

// restarted decides about a character that comes again after a pause.
func restarted(line []rune, first, next int, kind pause) bool {
	if ends(line, next+1) {
		return false // 你、你、你 counts heads
	}
	char, after := textlayout.FoldRune(line[first]), textlayout.FoldRune(line[next+1])
	switch {
	case kind == brokenOff:
		return true
	case pronouns[char], char == '这', char == '那':
		return opens(line, first) && !strings.ContainsRune("的们跟和与以", after) && !kin.MatchString(string(line[next+1:])) // 給他，他就會, 你、你跟你, 因為我，我媽才生病
	case char == '很':
		return first == 0 || line[first-1] != '不'
	case !free(line, first), textlayout.IsWord(char, after) && !again[string([]rune{char, after})]:
		return false // 需要、要求, 拿起拖把，把地板擦乾淨, 棉被、被單, 不要、要的人
	case kind == shortPause:
		return slips[char] && !(strings.ContainsRune("做用去想", char) && strings.ContainsRune("得过不", after)) // 想做、做得到的事
	}
	return dangling[char]
}

var (
	taiwanWords = strings.NewReplacer("概率", "機率", "幾率", "機率", "鐳射", "雷射",
		"爲", "為", "裏", "裡", "綫", "線", "啓", "啟", "羣", "群", "牀", "床", "麪", "麵", "衞", "衛", "峯", "峰", "僞", "偽",
		"賬", "帳", "着", "著", "鈎", "鉤", "擡", "抬")

	// But 供應鏈接單, 鐵鏈接在牆上 and 資金鏈接近斷裂.
	link = regexp.MustCompile(`(^|[^應应業业塊块值物食態态鐵铁項项拉鎖锁金冷據据具鋼钢公側侧])鏈接($|[^近受著着收過过棒班])`)
	only = regexp.MustCompile(`(^|[，。？！、；：我你妳他她它們也就都還但卻而]|[^0-9零一二兩三四五六七八九十百千萬幾] )隻([有是要能會])`)
	// 周 is a week in these words and with these neighbours, but also a dynasty, a circle and a
	// family name: 西周, 四周, 周杰倫, 周六福.
	week    = regexp.MustCompile(`(^|[^西東商夏殷北後姓四圓])周([線期年末休報])`)
	weekday = regexp.MustCompile(`(^|[^西東商夏殷北後姓四圓])周([一二三四五六日])($|[，。？！、；： 早上中下晚午凌開的到至有要會就都也還是我你他她它大休公之前後以內和跟與或0-9零一二兩三四五六七八九十該再才先可能不沒請在去來收放周週])`)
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
	text = link.ReplaceAllString(taiwanWords.Replace(text), "${1}連結$2")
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

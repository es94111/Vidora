import json
import unittest

from vidora import ask_suggestions


SUGGESTIONS = {
    "similar": ["能舉例說明影片的核心觀念嗎？", "這個步驟為什麼重要？", "如何檢查自己是否理解這個觀念？"],
    "related": ["這個觀念有哪些實際應用？", "它和影片中的其他主題有什麼關聯？", "接下來可以練習什麼？"],
}


class AskSuggestionTests(unittest.TestCase):
    def assert_six_questions(self, suggestions, question):
        self.assertEqual(set(suggestions), {"similar", "related"})
        self.assertEqual([len(suggestions[key]) for key in ("similar", "related")], [3, 3])
        questions = suggestions["similar"] + suggestions["related"]
        keys = [ask_suggestions._question_key(text) for text in questions]
        self.assertEqual(len(set(keys)), 6)
        self.assertNotIn(ask_suggestions._question_key(question), keys)
        self.assertTrue(all(text.strip() and len(text) <= 160 for text in questions))

    def test_valid_questions_are_preserved(self):
        self.assertEqual(ask_suggestions.normalize(SUGGESTIONS, "影片在說什麼？"), SUGGESTIONS)

    def test_both_groups_always_have_three_distinct_questions(self):
        for value in (None, [], "invalid", {}, {"similar": []}, {"related": "invalid"}):
            with self.subTest(value=value):
                result = ask_suggestions.normalize(value, "影片在說什麼？")
                self.assert_six_questions(result, "影片在說什麼？")

    def test_duplicates_empty_values_and_long_questions_are_replaced(self):
        question = "核心觀念是什麼？"
        result = ask_suggestions.normalize({
            "similar": [question, None, "   ", "？！", "能舉例嗎？", "能 舉例 嗎!", "中" * 161],
            "related": ["能舉例嗎", 12, {}, "還有什麼應用？"],
        }, question)
        self.assert_six_questions(result, question)
        self.assertEqual(result["similar"][0], "能舉例嗎？")
        self.assertEqual(result["related"][0], "還有什麼應用？")

    def test_latin_case_and_punctuation_do_not_bypass_deduplication(self):
        result = ask_suggestions.normalize({"similar": ["WHY VIDORA!", "How does it work?", "how_does_it_work"]}, "Why Vidora?")
        self.assert_six_questions(result, "Why Vidora?")
        self.assertEqual(result["similar"][0], "How does it work?")

    def test_whitespace_is_normalized(self):
        result = ask_suggestions.normalize({"similar": ["  可以\n\t舉例嗎？  "]}, "影片在說什麼？")
        self.assertEqual(result["similar"][0], "可以 舉例嗎？")
        self.assert_six_questions(result, "影片在說什麼？")

    def test_long_original_question_still_has_short_fallbacks(self):
        question = "長問題\n" * 400
        self.assert_six_questions(ask_suggestions.normalize(None, question), question)

    def test_model_candidates_are_limited_and_supplemented(self):
        result = ask_suggestions.normalize({"similar": [None] * 20 + ["不應讀到這一題？"]}, "原問題？")
        self.assertNotIn("不應讀到這一題？", result["similar"])
        self.assert_six_questions(result, "原問題？")

    def test_json_reply_separates_markdown_and_questions(self):
        raw = json.dumps({"answer": "  **回答**\n\n- 重點  ", "suggestions": SUGGESTIONS})
        answer, suggestions = ask_suggestions.parse_reply(raw, "原問題？", "備援回答")
        self.assertEqual(answer, "**回答**\n\n- 重點")
        self.assertEqual(suggestions, SUGGESTIONS)

    def test_fenced_or_wrapped_json_is_accepted(self):
        raw = json.dumps({"answer": "回答", "suggestions": SUGGESTIONS})
        for text in (f"```json\n{raw}\n```", f"\ufeff\u200b{raw}", f"以下是回答：\n{raw}"):
            with self.subTest(text=text):
                self.assertEqual(ask_suggestions.parse_reply(text, "原問題？", "備援回答"), ("回答", SUGGESTIONS))

    def test_readable_legacy_answer_gets_fallback_questions(self):
        answer, suggestions = ask_suggestions.parse_reply("**舊供應商回答**", "原問題？", "備援回答")
        self.assertEqual(answer, "**舊供應商回答**")
        self.assert_six_questions(suggestions, "原問題？")

    def test_invalid_answers_do_not_expose_json_fragments(self):
        for raw in (None, "", "{}", "[]", '{"answer": 42}', '{"answer":"  "}',
                    '{"answer":"截斷', '```json\n{"answer":', '\ufeff{"answer":'):
            with self.subTest(raw=raw):
                answer, suggestions = ask_suggestions.parse_reply(raw, "原問題？", "備援回答")
                self.assertEqual(answer, "備援回答")
                self.assert_six_questions(suggestions, "原問題？")

    def test_missing_suggestions_do_not_discard_a_valid_answer(self):
        answer, suggestions = ask_suggestions.parse_reply('{"answer":"回答"}', "原問題？", "備援回答")
        self.assertEqual(answer, "回答")
        self.assert_six_questions(suggestions, "原問題？")


if __name__ == "__main__":
    unittest.main()

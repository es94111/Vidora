"""轉錄校正詞庫規則引擎（G05）的單元測試。"""
import unittest

from vidora import corrections


def rules(*pairs):
    return [{"source": source, "target": target} for source, target in pairs]


class FieldLengthTests(unittest.TestCase):
    def test_counts_utf16_code_units_like_javascript(self):
        self.assertEqual(corrections.field_length("cat"), 3)
        self.assertEqual(corrections.field_length("台積電"), 3)
        # A character outside the BMP is two UTF-16 code units in JavaScript.
        self.assertEqual(corrections.field_length("\U0001F600"), 2)


class CleanRulesTests(unittest.TestCase):
    def test_trims_and_drops_incomplete_rules(self):
        cleaned = corrections.clean_rules([
            {"source": "  tai   wan ", "target": " 台灣 "},
            {"source": "", "target": "x"},
            {"source": "y", "target": ""},
            "not a mapping",
        ])
        self.assertEqual(cleaned, [{"source": "tai wan", "target": "台灣", "note": ""}])

    def test_keeps_case_variants_but_drops_exact_duplicates(self):
        cleaned = corrections.clean_rules(rules(("cat", "貓"), ("Cat", "貓科"), ("cat", "again")))
        self.assertEqual([item["source"] for item in cleaned], ["cat", "Cat"])

    def test_caps_the_number_of_rules(self):
        many = [(f"term{index}", f"值{index}") for index in range(corrections.MAX_RULES + 25)]
        self.assertEqual(len(corrections.clean_rules(rules(*many))), corrections.MAX_RULES)

    def test_refuses_a_rule_longer_than_the_field_limit(self):
        too_long = "x" * (corrections.MAX_FIELD_LENGTH + 1)
        with self.assertRaises(corrections.CorrectionRuleError):
            corrections.clean_rules([{"source": too_long, "target": "y"}])
        with self.assertRaises(corrections.CorrectionRuleError):
            corrections.clean_rules([{"source": "x", "target": too_long}])
        # Exactly at the limit is accepted.
        at_limit = "x" * corrections.MAX_FIELD_LENGTH
        self.assertEqual(len(corrections.clean_rules([{"source": at_limit, "target": "y"}])), 1)


class ApplyTextTests(unittest.TestCase):
    def test_replaces_literal_text(self):
        text, counts = corrections.apply_text("歡迎來到 Vidora 的世界", rules(("Vidora", "維多拉")))
        self.assertEqual(text, "歡迎來到 維多拉 的世界")
        self.assertEqual(counts, {"Vidora": 1})

    def test_is_case_sensitive(self):
        text, counts = corrections.apply_text("Cat and cat", rules(("Cat", "貓")))
        self.assertEqual(text, "貓 and cat")
        self.assertEqual(counts, {"Cat": 1})

    def test_respects_ascii_word_boundaries(self):
        text, _ = corrections.apply_text("cat concatenate cat_1 cat!", rules(("cat", "貓")))
        self.assertEqual(text, "貓 concatenate cat_1 貓!")

    def test_a_chinese_rule_is_not_blocked_by_surrounding_han_text(self):
        text, _ = corrections.apply_text("我用台積電的晶片", rules(("台積電", "TSMC")))
        self.assertEqual(text, "我用TSMC的晶片")

    def test_prefers_the_longer_rule_at_the_same_position(self):
        text, counts = corrections.apply_text(
            "台北市與台北", rules(("台北", "Taipei"), ("台北市", "Taipei City")),
        )
        self.assertEqual(text, "Taipei City與Taipei")
        self.assertEqual(counts, {"台北市": 1, "台北": 1})

    def test_longer_rules_are_preferred_whatever_the_order(self):
        text, _ = corrections.apply_text(
            "台北市", rules(("台北市", "Taipei City"), ("台北", "Taipei")),
        )
        self.assertEqual(text, "Taipei City")

    def test_replacements_do_not_chain(self):
        # A → B then B → C must leave the replaced text at B.
        text, counts = corrections.apply_text("A", rules(("A", "B"), ("B", "C")))
        self.assertEqual(text, "B")
        self.assertEqual(counts, {"A": 1})

    def test_a_rule_can_fire_more_than_once(self):
        text, counts = corrections.apply_text("cat cat cat", rules(("cat", "貓")))
        self.assertEqual(text, "貓 貓 貓")
        self.assertEqual(counts, {"cat": 3})

    def test_non_ascii_text_and_special_characters_are_literal(self):
        text, _ = corrections.apply_text(
            "(a+b) 100% Vidora.ai", rules(("(a+b)", "sum"), ("100%", "一百"), ("Vidora.ai", "維多拉")),
        )
        self.assertEqual(text, "sum 一百 維多拉")

    def test_no_rules_leaves_the_text_untouched(self):
        self.assertEqual(corrections.apply_text("原樣", []), ("原樣", {}))
        self.assertEqual(corrections.apply_text("", rules(("a", "b"))), ("", {}))

    def test_a_match_at_the_very_start_and_end_is_valid(self):
        text, _ = corrections.apply_text("cat x cat", rules(("cat", "貓")))
        self.assertEqual(text, "貓 x 貓")


class ApplyToSegmentsTests(unittest.TestCase):
    def test_a_corrected_source_clears_its_outdated_translation(self):
        segments = [
            {"id": 1, "source_text": "Vidora", "translated_text": "Vidora"},
            {"id": 2, "source_text": "其他", "translated_text": "其他"},
        ]
        corrected, totals, changed = corrections.apply_to_segments(segments, rules(("Vidora", "維多拉")))
        self.assertEqual(changed, 1)
        self.assertEqual(totals, {"Vidora": 1})
        self.assertEqual(corrected[0]["source_text"], "維多拉")
        self.assertEqual(corrected[0]["translated_text"], "",
                         "the old translation no longer matches the corrected source")
        self.assertEqual(corrected[1]["source_text"], "其他")
        self.assertEqual(corrected[1]["translated_text"], "其他")
        self.assertEqual(segments[0]["source_text"], "Vidora", "the input must not be mutated")
        self.assertEqual(segments[0]["translated_text"], "Vidora", "the input must not be mutated")

    def test_reports_when_nothing_matched(self):
        corrected, totals, changed = corrections.apply_to_segments(
            [{"id": 1, "source_text": "沒有命中", "translated_text": ""}], rules(("cat", "貓")),
        )
        self.assertEqual(changed, 0)
        self.assertEqual(totals, {})
        self.assertIn("沒有符合", corrections.summarise(totals, changed))
        self.assertEqual(corrected[0]["source_text"], "沒有命中")

    def test_summary_counts_cues_and_occurrences(self):
        segments = [
            {"id": 1, "source_text": "cat cat", "translated_text": ""},
            {"id": 2, "source_text": "cat", "translated_text": ""},
        ]
        _, totals, changed = corrections.apply_to_segments(segments, rules(("cat", "貓")))
        self.assertEqual(changed, 2)
        self.assertEqual(corrections.summarise(totals, changed), "校正 2 段、共 3 處。")


if __name__ == "__main__":
    unittest.main()

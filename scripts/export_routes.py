#!/usr/bin/env python3
"""匯出實際的 HTTP 分派鏈，供 `docs/migration/routes.md` 與後續 Go 實作比對。

Vidora 的 HTTP 介面沒有路由表，分派是靠 `server.py` 各 `do_*` 方法裡依序執行的
`if` 條件堆出來的；同一個路徑的授權要求取決於它排在 `_require_api_access()`
之前還是之後。這種結構無法用「grep 出所有 `/api/` 字串」的方式正確描述，因此本
腳本直接讀 AST，把每一條分派條件連同順序、方法與來源行號輸出。

用法：

    python scripts/export_routes.py             # 輸出 Markdown 分派鏈
    python scripts/export_routes.py --check     # 與 routes.md 內嵌版本比對

`routes.md` 中標記 `BEGIN DISPATCH CHAIN` 的區段由本腳本產生；`--check` 會在分派
鏈變動而文件沒更新時失敗，避免文件悄悄過期。
"""

import argparse
import ast
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

from vidora import access  # noqa: E402  (需要 repo 根目錄在 sys.path 上)

ROOT = Path(__file__).resolve().parent.parent
ROUTES_DOC = ROOT / "docs" / "migration" / "routes.md"
BEGIN = "<!-- BEGIN DISPATCH CHAIN (由 scripts/export_routes.py 產生，請勿手改) -->"
END = "<!-- END DISPATCH CHAIN -->"
INDEX_BEGIN = "<!-- BEGIN ROUTE INDEX (由 scripts/export_routes.py 產生，請勿手改) -->"
INDEX_END = "<!-- END ROUTE INDEX -->"

# 每個檔案裡代表「目前請求目標」的變數；只有條件用到這些變數的 if 才算分派。
TARGETS = {
    "vidora/server.py": {"path", "self.path"},
    "vidora/admin_routes.py": {"suffix"},
    "vidora/share_routes.py": {"path", "action"},
}

# 方法由外層函式決定時使用；do_GET 之類的條件本身不會再寫 method。
IMPLIED_METHOD = {
    "do_GET": "GET",
    "do_HEAD": "HEAD",
    "do_POST": "POST",
    "do_PUT": "PUT",
    "do_DELETE": "DELETE",
    "_admin_get": "GET",
}

CHECKPOINT = "_require_api_access"

BRANCHING = (ast.If, ast.For, ast.While, ast.With, ast.Try, ast.AsyncWith, ast.AsyncFor)

# 只輸出真正的入口與子分派器；`_mutation_request` 這類裝飾器是外層包裝，寫在文件說明。
ENTRY_POINTS = {
    "do_HEAD", "do_GET", "do_POST", "do_PUT", "do_DELETE",
    "_public_share", "_admin_api", "_admin_get", "_admin_write",
    "_admin_upload_backup", "_admin_download_backup", "_admin_test_transcription",
}


def names_in(node):
    return {item.id for item in ast.walk(node) if isinstance(item, ast.Name)}


def literal_keys(value):
    """字典字面值的鍵；不是純字面值就回傳 None。"""
    if not isinstance(value, ast.Dict):
        return None
    keys = []
    for key in value.keys:
        if isinstance(key, ast.Constant) and isinstance(key.value, str):
            keys.append(key.value)
        else:
            return None
    return keys


def described_method(test, implied):
    for node in ast.walk(test):
        if not isinstance(node, ast.Compare) or len(node.ops) != 1:
            continue
        if not isinstance(node.left, ast.Name) or node.left.id != "method":
            continue
        right = node.comparators[0]
        if isinstance(node.ops[0], ast.Eq) and isinstance(right, ast.Constant):
            return right.value
        if isinstance(node.ops[0], ast.In) and isinstance(right, (ast.Set, ast.List, ast.Tuple)):
            items = [item.value for item in right.elts if isinstance(item, ast.Constant)]
            if items:
                return "/".join(items)
    return implied


def collect_env(body):
    """同一函式內的字典字面值（含 .update()）→ 鍵集合，用來展開 `suffix in single`。"""
    env = {}
    module = ast.Module(body=body, type_ignores=[])
    for node in ast.walk(module):
        if isinstance(node, ast.Assign) and len(node.targets) == 1:
            target = node.targets[0]
            if isinstance(target, ast.Name):
                keys = literal_keys(node.value)
                if keys is not None:
                    env.setdefault(target.id, []).extend(keys)
        if isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute):
            if node.func.attr == "update" and isinstance(node.func.value, ast.Name) and node.args:
                keys = literal_keys(node.args[0])
                if keys is not None:
                    env.setdefault(node.func.value.id, []).extend(keys)
    return env


def fullmatch_pattern(statement, targets):
    """`match = re.fullmatch(r"...", suffix)` → ("match", "re.fullmatch(r'...', suffix)")。"""
    if not isinstance(statement, ast.Assign) or len(statement.targets) != 1:
        return None
    target = statement.targets[0]
    value = statement.value
    if not isinstance(target, ast.Name) or not isinstance(value, ast.Call):
        return None
    if not isinstance(value.func, ast.Attribute) or value.func.attr not in {"fullmatch", "match", "match"}:
        return None
    if len(value.args) != 2 or not names_in(value.args[1]) & targets:
        return None
    return target.id, ast.unparse(value)


def describe(test, env, matches):
    """條件文字；`x in NAME` 展開成鍵集合，裸的 `match` 還原成它所比對的樣式。"""
    if isinstance(test, ast.Name) and test.id in matches:
        return matches[test.id]
    text = ast.unparse(test)
    for name, keys in env.items():
        if f"in {name}" in text and keys:
            text = text.replace(f" in {name}", " in {" + ", ".join(sorted(set(keys))) + "}")
    for name, pattern in matches.items():
        text = re.sub(rf"(?<![\w.]){re.escape(name)}\b(?!\s*[.\[])", f"({pattern} is not None)", text)
    return text


def is_dispatch(test, matches):
    """`if match:` 或帶比較的條件才算分派；`if not self._video(...)` 只是守門。"""
    if isinstance(test, ast.Name):
        return test.id in matches
    if isinstance(test, ast.UnaryOp) and isinstance(test.op, ast.Not):
        return is_dispatch(test.operand, matches)
    if isinstance(test, (ast.Compare, ast.BoolOp)):
        return True
    if isinstance(test, ast.Call):
        return isinstance(test.func, ast.Attribute) and test.func.attr in {
            "startswith", "endswith", "fullmatch", "match",
        }
    return False


GUARDS = {CHECKPOINT: "授權檢查點：未通過即回 401/403 並結束請求",
          "_require_same_origin": "同源檢查：未通過即回 403 並結束請求"}


def guard_calls(test):
    """條件裡出現的授權守衛呼叫名稱（保持穩定順序）。"""
    found = []
    for node in ast.walk(test):
        if isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute):
            if node.func.attr in GUARDS and node.func.attr not in found:
                found.append(node.func.attr)
    return found


def action_label(body):
    if not body:
        return "（空）"
    statement = body[0]
    if isinstance(statement, ast.Return) and statement.value is not None:
        return ast.unparse(statement.value).split("(")[0]
    if isinstance(statement, ast.Expr) and isinstance(statement.value, ast.Call):
        call = statement.value
        return call.func.attr if isinstance(call.func, ast.Attribute) else ast.unparse(call.func)
    return ast.unparse(statement).split("(")[0]


def calls_checkpoint(body):
    for node in body:
        for inner in ast.walk(node):
            if isinstance(inner, ast.Call) and isinstance(inner.func, ast.Attribute):
                if inner.func.attr == CHECKPOINT:
                    return True
            if isinstance(inner, ast.If) and isinstance(inner.test, ast.UnaryOp):
                for sub in ast.walk(inner.test):
                    if isinstance(sub, ast.Call) and isinstance(sub.func, ast.Attribute):
                        if sub.func.attr == CHECKPOINT:
                            return True
    return False


def one_line(text):
    return " ".join(text.split())


def walk(body, targets, implied, env, out, matches=None):
    matches = {} if matches is None else matches
    for statement in body:
        found = fullmatch_pattern(statement, targets)
        if found:
            matches[found[0]] = found[1]
        if isinstance(statement, ast.If):
            interesting = targets | set(matches)
            if is_dispatch(statement.test, matches) and names_in(statement.test) & interesting:
                out.append({
                    "guarded": calls_checkpoint(statement.body),
                    "line": statement.lineno,
                    "method": described_method(statement.test, implied),
                    "condition": describe(statement.test, env, matches),
                    "action": action_label(statement.body),
                })
                walk(statement.body, targets, implied, env, out, matches)
            else:
                guards = guard_calls(statement.test)
                if guards:
                    out.append({
                        "kind": "guard",
                        "guard": guards[0],
                        "line": statement.lineno,
                        "method": implied,
                        "condition": describe(statement.test, env, matches),
                        "action": GUARDS[guards[0]],
                    })
            walk(statement.orelse, targets, implied, env, out, matches)
        elif isinstance(statement, BRANCHING):
            for field in ("body", "orelse", "finalbody"):
                walk(getattr(statement, field, None) or [], targets, implied, env, out, matches)


def file_chain(relative):
    tree = ast.parse((ROOT / relative).read_text(encoding="utf-8"))
    targets = TARGETS[relative]
    rows = []
    for node in ast.walk(tree):
        if not isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            continue
        if node.name not in ENTRY_POINTS:
            continue
        if not any(
            isinstance(inner, ast.If) and names_in(inner.test) & targets for inner in ast.walk(node)
        ):
            continue
        collected = []
        walk(node.body, targets, IMPLIED_METHOD.get(node.name), collect_env(node.body), collected)
        rows.extend({**row, "function": node.name} for row in collected)
    rows.sort(key=lambda item: item["line"])
    return rows


def render(rows_by_file):
    lines = []
    for relative, rows in rows_by_file.items():
        lines.append(f"#### `{relative}`（{len(rows)} 條分派條件）")
        lines.append("")
        lines.append("| 序 | 行 | 方法 | 分派條件 | 進入的處理 |")
        lines.append("| --- | --- | --- | --- | --- |")
        for index, row in enumerate(rows, start=1):
            condition = one_line(row["condition"]).replace("|", "\\|").replace("`", "'")
            action = one_line(row["action"]).replace("|", "\\|").replace("`", "'")
            if row.get("kind") == "guard":
                lines.append(f"| {index} | {row['line']} | {row['method'] or '未標示'} | `{condition}` | **守衛** {action} |")
            else:
                lines.append(f"| {index} | {row['line']} | {row['method'] or '未標示'} | `{condition}` | `{action}` |")
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


LITERAL = re.compile(r"'([^']*)'")


def paths_in(condition):
    """條件裡出現的路徑樣式（字串字面值，含正規表示式）；保留原順序。"""
    return [value for value in LITERAL.findall(condition) if value.startswith(("/", "api/"))]


ROUTE_PREFIX = {
    "vidora/admin_routes.py": ("suffix", "/api/admin/"),
    "vidora/share_routes.py": ("action", "/s/{token}/"),
}


def target_literals(condition, variable):
    """條件中對 `suffix` / `action` 比對的字面值（含正規表示式樣式）。"""
    values = []
    for match in re.finditer(rf"\b{variable} == '([^']*)'", condition):
        values.append(match[1])
    for match in re.finditer(rf"\b{variable} in \{{([^}}]*)\}}", condition):
        values.extend(item.strip().strip("'") for item in match[1].split(",") if item.strip())
    for match in re.finditer(rf"re\.fullmatch\('((?:[^'\\]|\\.)*)', {variable}\b", condition):
        values.append(match[1])
    return [value for value in dict.fromkeys(values) if value]


def family_paths(relative, condition):
    rule = ROUTE_PREFIX.get(relative)
    if rule is None:
        return paths_in(condition)
    variable, prefix = rule
    return [prefix + value for value in target_literals(condition, variable)]


def concrete(suffix):
    """把 `users/([^/]+)/shares` 這類樣式換成可查表的字串；含群組時回傳 None。"""
    return None if re.search(r"[(|?]", suffix) else suffix


ACTIVITY_SUFFIXES = {"activity", "export/activity"}


def admin_capability(method, suffix):
    """`_admin_api` 對 activity 家族另外套 exports.read，其餘走 access 的對照表。"""
    if suffix in ACTIVITY_SUFFIXES or re.fullmatch(r"activity/watch/[^/]+/events", suffix):
        return "exports.read（另需 full admin）"
    return access.endpoint_capability(method, suffix) or "（未登記，只檢查管理角色）"


def admin_entries(row):
    """管理員分派列 → [(方法, [路徑], 授權, 行)]；多個字面值分開列以免授權欄混淆。"""
    method = (row["method"] or "未標示").split("/")[0]
    literals = target_literals(row["condition"], "suffix")
    plain = [value for value in literals if not re.search(r"[(\[|?]", value)]
    patterns = [value for value in literals if re.search(r"[(\[|?]", value)]
    entries = []
    if len(plain) > 1:
        capabilities = {admin_capability(method, value) for value in plain}
        if len(capabilities) > 1:
            return [(method, ["/api/admin/" + value], admin_capability(method, value), row["line"]) for value in plain]
    if plain:
        shown = ["/api/admin/" + value for value in plain]
        entries.append((method, shown, "、".join(sorted({admin_capability(method, value) for value in plain})), row["line"]))
    if patterns:
        entries.append((method, ["/api/admin/" + value for value in patterns], "管理員 capability（依路徑）", row["line"]))
    return entries


def auth_layer(relative, row, authenticated):
    joined = " ".join(paths_in(row["condition"]))
    if "/api/admin" in joined:
        return "管理員 capability"
    if "/s/" in joined:
        return "分享 token + Cookie"
    return "登入 Session" if authenticated else "公開"


def route_index(rows_by_file):
    lines = []
    for relative, rows in rows_by_file.items():
        lines.append(f"#### `{relative}`")
        lines.append("")
        lines.append("| 方法 | 路徑樣式 | 授權 | 行 |")
        lines.append("| --- | --- | --- | --- |")
        authenticated = False
        function = None
        seen = set()
        for row in rows:
            if row["function"] != function:
                function = row["function"]
                authenticated = False
            if row.get("guard") == CHECKPOINT or CHECKPOINT in row["condition"]:
                authenticated = True
                continue
            if row.get("kind") == "guard":
                continue
            if relative in ROUTE_PREFIX:
                if relative.endswith("admin_routes.py"):
                    entries = admin_entries(row)
                else:
                    paths = family_paths(relative, row["condition"])
                    if not paths or row["method"] is None:
                        continue
                    entries = [(row["method"], paths, "分享 token + Cookie", row["line"])]
            else:
                paths = paths_in(row["condition"])
                if not paths:
                    continue
                state = authenticated or row.get("guarded", False)
                entries = [(row["method"] or "未標示", paths, auth_layer(relative, row, state), row["line"])]
            for method, paths, permission, line in entries:
                signature = (method, tuple(paths), permission)
                if signature in seen:
                    continue
                seen.add(signature)
                if re.fullmatch(r"[a-z.]+(\(.*\))?", permission):
                    permission = f"`{permission}`"
                shown = "、".join(f"`{path}`" for path in paths)
                lines.append(f"| {method} | {shown} | {permission} | {line} |")
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


def build():
    chains = {relative: file_chain(relative) for relative in TARGETS}
    return render(chains), route_index(chains)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="比對 routes.md 內嵌的兩張表")
    parser.add_argument("--index", action="store_true", help="只輸出路由索引")
    parser.add_argument("--write", action="store_true", help="把生成結果寫回 routes.md")
    options = parser.parse_args(argv)
    chain, index = build()
    if options.write:
        document = ROUTES_DOC.read_text(encoding="utf-8")
        for begin, end, generated in ((BEGIN, END, chain), (INDEX_BEGIN, INDEX_END, index)):
            pattern = re.escape(begin) + r".*?" + re.escape(end)
            if not re.search(pattern, document, re.S):
                print(f"找不到標記 {begin}", file=sys.stderr)
                return 1
            document = re.sub(
                pattern,
                lambda _match, text=generated.strip("\n"), b=begin, e=end: f"{b}\n{text}\n{e}",
                document, count=1, flags=re.S,
            )
        ROUTES_DOC.write_text(document, encoding="utf-8")
        print(f"已更新 {ROUTES_DOC.relative_to(ROOT)}")
        return 0
    if not options.check:
        sys.stdout.write(index if options.index else chain)
        return 0
    if not ROUTES_DOC.exists():
        print(f"{ROUTES_DOC.relative_to(ROOT)} 不存在", file=sys.stderr)
        return 1
    document = ROUTES_DOC.read_text(encoding="utf-8")
    for begin, end, generated in ((BEGIN, END, chain), (INDEX_BEGIN, INDEX_END, index)):
        pattern = re.escape(begin) + r"\n(.*?)\n" + re.escape(end)
        match = re.search(pattern, document, re.S)
        if not match:
            print(f"找不到標記 {begin}，文件可能被手動修改", file=sys.stderr)
            return 1
        if match[1].strip() != generated.strip():
            print("routes.md 的生成區段與程式碼不一致，請重新執行 scripts/export_routes.py", file=sys.stderr)
            return 1
    print("routes.md 的生成區段與程式碼一致")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

#!/usr/bin/env python3
"""檔案版的 Docker 憑證 helper，供自架的 macOS runner 在 CI 中使用。

Docker CLI 在 macOS 上的預設憑證來源是登入鑰匙圈（`docker-credential-osxkeychain`）。
由 launchd 啟動的 runner 沒有可互動的 session，只要鑰匙圈被鎖住，任何 `docker pull`
都會失敗於：

    error getting credentials - err: exit status 1, out: `keychain cannot be accessed
    because the current session does not allow user interaction.`

工作流程因此把這個檔案以 `docker-credential-osxkeychain` 的名稱放進 `PATH` 前面，並用
`DOCKER_CONFIG` 指向一個乾淨的設定目錄；憑證改存在該目錄下的 JSON 檔，`docker login`
寫入、`docker pull` 與 `docker push` 讀取，全程不經過鑰匙圈。

helper 協定（`docker-credential-<name> <action>`）：

- `get`：伺服器網址由參數或標準輸入提供（新版 Docker 走標準輸入）。有憑證時輸出
  JSON 並以結束碼 0 結束；沒有時把 "credentials not found in native keychain" 同時
  寫到標準輸出與標準錯誤再以結束碼 1 結束，Docker 會視為匿名存取而非錯誤。
- `store`：從標準輸入讀 JSON 後寫入檔案，權限 600。
- `erase <server>`：刪除單一憑證。
- `list`：輸出全部憑證。

儲存位置可用 `DOCKER_CREDENTIAL_FILE` 覆寫，預設是 `$DOCKER_CONFIG/credentials.json`。
"""

import json
import os
import sys
import tempfile

NOT_FOUND = "credentials not found in native keychain"


def store_path():
    override = os.environ.get("DOCKER_CREDENTIAL_FILE")
    if override:
        return override
    directory = os.environ.get("DOCKER_CONFIG") or os.path.join(os.path.expanduser("~"), ".docker")
    return os.path.join(directory, "credentials.json")


def load():
    try:
        with open(store_path(), encoding="utf-8") as handle:
            data = json.load(handle)
    except (OSError, ValueError):
        return {}
    return data if isinstance(data, dict) else {}


def save(data):
    path = store_path()
    directory = os.path.dirname(path) or "."
    os.makedirs(directory, exist_ok=True)
    descriptor, temporary = tempfile.mkstemp(dir=directory, prefix=".credentials-")
    try:
        with os.fdopen(descriptor, "w", encoding="utf-8") as handle:
            json.dump(data, handle)
        os.chmod(temporary, 0o600)
        os.replace(temporary, path)
    except BaseException:
        if os.path.exists(temporary):
            os.unlink(temporary)
        raise


def get(server):
    entry = load().get(server)
    if not isinstance(entry, dict) or not entry.get("Secret"):
        print(NOT_FOUND)
        print(NOT_FOUND, file=sys.stderr)
        return 1
    print(json.dumps({
        "ServerURL": server,
        "Username": entry.get("Username", ""),
        "Secret": entry["Secret"],
    }))
    return 0


def store():
    payload = json.load(sys.stdin)
    server = payload.get("ServerURL") or ""
    if not server:
        print("missing ServerURL", file=sys.stderr)
        return 1
    data = load()
    data[server] = {
        "Username": payload.get("Username", ""),
        "Secret": payload.get("Secret", ""),
    }
    save(data)
    return 0


def erase(server):
    data = load()
    if data.pop(server, None) is not None:
        save(data)
    return 0


def main(argv):
    action = argv[1] if len(argv) > 1 else ""
    if action == "get":
        server = argv[2] if len(argv) > 2 else sys.stdin.readline().strip()
        return get(server)
    if action == "store":
        return store()
    if action == "erase":
        return erase(argv[2] if len(argv) > 2 else sys.stdin.readline().strip())
    if action == "list":
        print(json.dumps(load()))
        return 0
    print("usage: docker-credential-<name> get|store|erase|list [server]", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))

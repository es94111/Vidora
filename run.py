import os
import shlex
from pathlib import Path


def load_dotenv(path=Path(".env")):
    """Load simple KEY=VALUE entries without overriding the process environment."""
    if not path.is_file():
        return
    for line_number, raw_line in enumerate(path.read_text(encoding="utf-8").splitlines(), start=1):
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[7:].lstrip()
        key, separator, value = line.partition("=")
        key = key.strip()
        if not separator or not key.replace("_", "").isalnum() or key[0].isdigit():
            raise ValueError(f".env 第 {line_number} 行格式不正確。")
        try:
            parts = shlex.split(value, comments=True, posix=True)
        except ValueError as error:
            raise ValueError(f".env 第 {line_number} 行引號未成對。") from error
        parsed = " ".join(parts)
        os.environ.setdefault(key, parsed)


load_dotenv()

from vidora.server import main


if __name__ == "__main__":
    main()

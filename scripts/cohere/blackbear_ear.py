"""BlackBear-ASR in its own Python. Reads sound from stdin, answers one JSON line each."""
import json
import os
import sys

os.environ["HF_HUB_OFFLINE"] = "1"
os.environ["HF_HUB_DISABLE_TELEMETRY"] = "1"
answers = os.fdopen(os.dup(1), "w", encoding="utf-8")
os.dup2(2, 1)  # whatever the packages print stays out of the answers

import mlx.core as mx
import numpy as np
from blackbear_ice.api import NO_SPEECH, BlackBearASR

model = BlackBearASR.from_pretrained(sys.argv[1], decoder="mlx", encoder="mlx")
mx.set_cache_limit(2 << 30)
while line := sys.stdin.buffer.readline():
    size = json.loads(line)["bytes"]
    sound = np.frombuffer(sys.stdin.buffer.read(size), dtype="<f4")
    try:
        # Told that it is Mandarin, it takes a whole English sentence for silence.
        text = model.transcribe(sound, sample_rate=16000, language="auto").strip()
        answer = {"text": "" if text == NO_SPEECH else text}
    except Exception as failure:
        answer = {"error": type(failure).__name__}
    print(json.dumps(answer, ensure_ascii=False), file=answers, flush=True)

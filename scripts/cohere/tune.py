"""Train, compare and reload small decoder adapters on Apple Silicon."""
import argparse
import hashlib
import json
import math
import random
import unicodedata
import zipfile
from opencc import OpenCC
from dataclasses import dataclass
from pathlib import Path

from local_stt import DEFAULT_PATH, LANGUAGES, MODEL, audio_samples, load_model

FOLD = OpenCC("t2s")  # Evaluation only. Never change the transcript or training labels.
RANK = 8
LAYERS = 4


@dataclass(frozen=True)
class Example:
    path: Path
    member: str
    text: str
    language: str
    group: str
    digest: str

    def audio(self):
        with zipfile.ZipFile(self.path) as archive:
            audio = audio_samples(archive.read(self.member), 30)
        if hashlib.sha256(audio.tobytes()).hexdigest() != self.digest:
            raise ValueError("訓練資料在讀取後已變更")
        return audio


def normalized(text):
    return "".join(c for c in unicodedata.normalize("NFKC", text).casefold() if c.isalnum())


def distance(ref, hypothesis):
    previous = list(range(len(hypothesis) + 1))
    for i, char in enumerate(ref, 1):
        row = [i]
        for j, other in enumerate(hypothesis, 1):
            row.append(min(previous[j] + 1, row[-1] + 1, previous[j - 1] + (char != other)))
        previous = row
    return previous[-1]


def read_sets(paths):
    examples = []
    seen = set()
    for path in paths:
        with zipfile.ZipFile(path) as archive:
            if archive.getinfo("manifest.jsonl").file_size > 32_000_000:
                raise ValueError("清單過大")
            for line in archive.read("manifest.jsonl").decode().splitlines():
                obj = json.loads(line)
                group, text, language = obj["video_group"], obj["text"], obj["language"]
                if (obj.get("approved") is not True or obj.get("transcript_mode") != "verbatim"
                        or not group or language not in LANGUAGES or not normalized(text)
                        or "<|" in text or len(text) > 2000):
                    raise ValueError("只接受已確認的逐字稿與支援的語言")
                name = obj["audio"]
                if archive.getinfo(name).file_size > 1_000_000:
                    raise ValueError("音訊過大")
                audio = audio_samples(archive.read(name), 30)
                if len(audio) < 16000 * 3.9:
                    raise ValueError("請使用長句音訊")
                digest = hashlib.sha256(audio.tobytes()).hexdigest()
                if digest in seen:
                    raise ValueError("資料集有重複音訊")
                seen.add(digest)
                examples.append(Example(path, name, text, language, group, digest))
    if not examples:
        raise ValueError("找不到已確認的訓練樣本")
    return examples


def ensure_separate(examples, groups, digests):
    if any(row.group in groups or row.digest in digests for row in examples):
        raise ValueError("訓練、驗證與盲測必須用不同影片，且不能重複音訊")


def evaluate(model, examples):
    import mlx.core as mx
    errors = chars = exact = raw_errors = raw_chars = anomalies = 0
    for i, row in enumerate(examples):
        mx.random.seed(2000 + i)
        result = model.generate(row.audio(), language=row.language, transcript_mode="verbatim",
                                word_timestamps=True)
        raw_errors += distance(normalized(row.text), normalized(result.text))
        raw_chars += len(normalized(row.text))
        fold = FOLD.convert if row.language == "zh" else str
        target = normalized(fold(row.text))
        output = normalized(fold(result.text))
        anomalies += (not output or len(output) > max(len(target) * 2, len(target) + 20)
                      or len(result.unaligned_words or []) >= 20)
        diff = distance(target, output)
        errors += diff
        chars += len(target)
        exact += diff == 0
    return dict(cer=errors / chars, script_sensitive_cer=raw_errors / raw_chars, errors=errors,
                characters=chars, exact=exact, samples=len(examples), anomalies=anomalies)


def screen(model, paths, language):
    # Use exactly the same unlabeled long recordings for each model. These
    # numbers catch gross failures. They do not measure transcription quality.
    import mlx.core as mx
    results = []
    for i, path in enumerate(paths):
        data = path.read_bytes()
        mx.random.seed(3000 + i)
        output = model.generate(audio_samples(data), language=language,
                                transcript_mode="verbatim", word_timestamps=True)
        results.append(dict(audio=hashlib.sha256(data).hexdigest(), chars=len(normalized(output.text)),
                            longest=max((len(normalized(s["text"])) for s in output.segments), default=0),
                            unaligned=len(output.unaligned_words or [])))
    return results


def regression(before, after):
    if before["audio"] != after["audio"]:
        raise ValueError("比對兩次的錄音內容不同")
    return (after["longest"] > max(2 * before["longest"], before["longest"] + 80)
            or after["unaligned"] > before["unaligned"] + 20
            or after["chars"] > max(1.5 * before["chars"], before["chars"] + 50)
            or after["chars"] + 20 < 0.6 * before["chars"])


def failed_test(result):
    before, after = result["baseline"], result["candidate"]
    return (after.get("anomalies", 0) > 0 or after["cer"] >= before["cer"]
            or after["script_sensitive_cer"] > before["script_sensitive_cer"])


def check_reports(folder, version):
    # Do not serve a candidate contradicted by its own evaluation reports.
    for name in ("stress", "test"):
        path = folder / (name + ".json")
        if not path.exists():
            continue
        result = json.loads(path.read_text())
        if result.get("version") != version:
            raise ValueError("這個資料夾的評測與調校檔版本不同")
        if (result["failed"] if name == "stress" else failed_test(result)):
            raise ValueError("這版調校未通過評測，請維持原模型")


def stress(args):
    report = json.loads((args.output / "report.json").read_text())
    if not report["best"]:
        raise ValueError("沒有通過驗證的調校檔")
    model = load_model(DEFAULT_PATH)
    baseline = screen(model, args.stress, args.language)
    version = apply_adapter(model, args.output / report["best"])
    candidate = screen(model, args.stress, args.language)
    failed = [i for i, (a, b) in enumerate(zip(baseline, candidate)) if regression(a, b)]
    with (args.output / "stress.json").open("x") as f:
        json.dump(dict(baseline=baseline, candidate=candidate, version=version,
                       language=args.language, failed=failed), f, indent=2)
    print("長錄音檢查", len(baseline), "段，異常段數", len(failed))
    if failed:
        raise SystemExit("調校檔在長錄音出現異常，請維持原模型。")


def install(model):
    import mlx.core as mx
    import mlx.nn as nn

    class Adapted(nn.Module):
        def __init__(self, base):
            super().__init__()
            self.base = base
            out_size, in_size = base.weight.shape
            self.a = mx.random.normal((in_size, RANK)) / math.sqrt(in_size)
            self.b = mx.zeros((RANK, out_size))

        def __call__(self, x):
            delta = (x.astype(mx.float32) @ self.a @ self.b) * 2.0
            return self.base(x) + delta.astype(x.dtype)

    model.freeze()
    for layer in model.model["decoder"].layers[-LAYERS:]:
        for attention in (layer.self_attn, layer.encoder_attn):
            attention.q_proj = Adapted(attention.q_proj)
            attention.v_proj = Adapted(attention.v_proj)


def adapter_params(model):
    from mlx.utils import tree_flatten
    params = dict(tree_flatten(model.trainable_parameters()))
    if len(params) != LAYERS * 8 or any(not key.endswith((".a", ".b")) for key in params):
        raise RuntimeError("訓練參數超出預期，已停止")
    return params


def apply_adapter(model, path):
    import mlx.core as mx
    weights = mx.load(str(path))
    install(model)
    expected = adapter_params(model)
    if expected.keys() != weights.keys() or any(expected[k].shape != v.shape for k, v in weights.items()):
        raise ValueError("調校檔與模型不相容")
    if any(not bool(mx.all(mx.isfinite(v)).item()) for v in weights.values()):
        raise ValueError("調校檔數值異常")
    model.load_weights(list(weights.items()), strict=False)
    model.eval()
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()[:12]


def features(model, row):
    import mlx.core as mx
    audio = mx.array(row.audio())
    inputs, lengths = model._frontend([audio])
    encoder = model.model["encoder"]
    encoded, valid, _ = model.encode(inputs.astype(encoder.subsampler.layers[0].weight.dtype), lengths)
    memory = model.model["decoder"].proj(encoded)
    prompt = model.prompt_tokens(row.language, "verbatim")
    tokens = model._tokenizer.encode(row.text, add_special_tokens=False).ids
    if not tokens or len(tokens) >= 1024:
        raise ValueError("標註長度超過模型解碼範圍")
    ids = mx.array([prompt + tokens])
    targets = mx.array([tokens + [model.config.eos_token_id]])
    return ids, memory, valid, targets


def loss_fn(model, ids, memory, valid, targets):
    import mlx.core as mx
    import mlx.nn as nn
    # Full, causally masked teacher forcing. The prefix conditions the
    # prediction and is never a training target. Include the end token.
    logits = model.decode(ids, memory, valid, [None] * len(model.model["decoder"].layers))
    logits = logits[:, -targets.shape[1]:].astype(mx.float32)
    return nn.losses.cross_entropy(logits, targets, reduction="mean")


def train(args):
    import mlx.core as mx
    import mlx.nn as nn
    import mlx.optimizers as optim

    training, validation = read_sets(args.train), read_sets(args.validation)
    ensure_separate(validation, {e.group for e in training}, {e.digest for e in training})
    args.output.mkdir(parents=True, exist_ok=False, mode=0o700)
    model = load_model(DEFAULT_PATH)
    baseline = evaluate(model, validation)
    report = dict(model=MODEL, train=len(training), baseline=baseline, rounds=[], best=None,
                  groups=sorted({e.group for e in training + validation}),
                  audio=sorted({e.digest for e in training + validation}))
    print("驗證集基準", baseline, flush=True)
    mx.random.seed(42)
    rng = random.Random(42)
    install(model)
    adapter_params(model)
    optimizer = optim.Adam(learning_rate=args.lr)
    forward_backward = nn.value_and_grad(model, loss_fn)
    best = baseline["cer"]
    for epoch in range(1, args.epochs + 1):
        rng.shuffle(training)
        model.eval()  # deterministic frozen encoder and timing heads
        losses = []
        for row in training:
            loss, grads = forward_backward(model, *features(model, row))
            grads, _ = optim.clip_grad_norm(grads, 1.0)
            optimizer.update(model, grads)
            mx.eval(loss, model.trainable_parameters(), optimizer.state)
            if not math.isfinite(loss.item()):
                raise ValueError("訓練數值異常，停止更新")
            losses.append(loss.item())
        path = args.output / f"epoch-{epoch}.safetensors"
        mx.save_safetensors(str(path), adapter_params(model))
        score = evaluate(model, validation)
        result = dict(epoch=epoch, loss=sum(losses) / len(losses), validation=score)
        report["rounds"].append(result)
        if score["cer"] < best and not score["anomalies"] and score["script_sensitive_cer"] <= baseline["script_sensitive_cer"]:
            best, report["best"] = score["cer"], path.name
        (args.output / "report.json").write_text(json.dumps(report, indent=2))
        print("本輪", result, flush=True)
    print("驗證集建議", report["best"] or "維持原模型，沒有更低的字元錯誤率")


def test(args):
    report = json.loads((args.output / "report.json").read_text())
    examples = read_sets(args.test)
    ensure_separate(examples, set(report["groups"]), set(report["audio"]))
    model = load_model(DEFAULT_PATH)
    baseline = evaluate(model, examples)
    adapter = report["best"]
    result = dict(baseline=baseline, adapter=adapter)
    if adapter:
        result["version"] = apply_adapter(model, args.output / adapter)
        result["candidate"] = evaluate(model, examples)
    with (args.output / "test.json").open("x") as f:
        json.dump(result, f, indent=2)
    print("獨立盲測", result)
    if adapter and failed_test(result):
        raise SystemExit("獨立盲測未通過，請維持原模型。")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--output", type=Path, required=True)
    cli.add_argument("--train", type=Path, nargs="+")
    cli.add_argument("--validation", type=Path, nargs="+")
    cli.add_argument("--test", type=Path, nargs="+")
    cli.add_argument("--stress", type=Path, nargs="+", help="未標註的長錄音 WAV，每檔最長 240 秒")
    cli.add_argument("--language", choices=["auto"] + LANGUAGES, default="auto")
    cli.add_argument("--epochs", type=int, default=3)
    cli.add_argument("--lr", type=float, default=0.00005)
    args = cli.parse_args()
    if args.stress:
        if args.train or args.validation or args.test:
            cli.error("--stress 須獨立執行")
        stress(args)
    elif args.test and not (args.train or args.validation):
        test(args)
    elif args.train and args.validation and not args.test and 1 <= args.epochs <= 50 and 0 < args.lr <= 0.01:
        train(args)
    else:
        cli.error("請提供 --train 與 --validation，或單獨提供 --test。epochs 限 1–50，lr 限 0 到 0.01。")

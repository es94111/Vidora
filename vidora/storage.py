import mimetypes
import os
import shutil
from pathlib import Path

from . import backups, store


class LocalMediaStorage:
    def __init__(self, root=None):
        self.root = Path(root) if root is not None else store.DATA_DIR / "media"
        self.root.mkdir(parents=True, exist_ok=True)

    @backups.mutation_guard()
    def save(self, key, source_path, content_type):
        """Move the source file into storage. The source no longer exists afterwards."""
        destination = self._path(key)
        destination.parent.mkdir(parents=True, exist_ok=True)
        os.replace(source_path, destination)
        return key

    def _path(self, key):
        candidate = (self.root / key).resolve()
        if not candidate.is_relative_to(self.root.resolve()):
            raise ValueError("Invalid media key")
        return candidate

    def open_range(self, key, start, end, size=None):
        path = self._path(key)
        size = size if size is not None else path.stat().st_size
        stream = path.open("rb")
        stream.seek(start)
        return stream, size

    def size(self, key):
        return self._path(key).stat().st_size

    def download_to(self, key, destination):
        shutil.copyfile(self._path(key), destination)

    @backups.mutation_guard()
    def delete(self, key):
        try:
            self._path(key).unlink(missing_ok=True)
        except OSError:
            pass


class S3MediaStorage:
    def __init__(self, bucket, region):
        try:
            import boto3
        except ImportError as error:
            raise RuntimeError("S3 storage requires boto3; install requirements.txt") from error
        self.bucket = bucket
        self.client = boto3.client("s3", region_name=region)

    def save(self, key, source_path, content_type):
        self.client.upload_file(
            source_path,
            self.bucket,
            key,
            ExtraArgs={"ContentType": content_type or "application/octet-stream"},
        )
        Path(source_path).unlink(missing_ok=True)
        return key

    def open_range(self, key, start, end, size=None):
        size = size if size is not None else self.size(key)
        options = {"Bucket": self.bucket, "Key": key}
        if end is not None:
            options["Range"] = f"bytes={start}-{min(end, size - 1)}"
        elif start:
            options["Range"] = f"bytes={start}-"
        return self.client.get_object(**options)["Body"], size

    def size(self, key):
        metadata = self.client.head_object(Bucket=self.bucket, Key=key)
        return metadata["ContentLength"]

    def download_to(self, key, destination):
        self.client.download_file(self.bucket, key, destination)

    def delete(self, key):
        self.client.delete_object(Bucket=self.bucket, Key=key)


def build_storage():
    bucket = os.environ.get("VIDORA_S3_BUCKET", "").strip()
    if bucket:
        return S3MediaStorage(bucket, os.environ.get("AWS_REGION", "us-east-1"))
    return LocalMediaStorage()


def content_type_for(filename):
    return mimetypes.guess_type(filename)[0] or "application/octet-stream"

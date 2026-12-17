"""Append-only progress log per environment: seed/state/<env>/<feature>.csv.

A key whose latest status is ``ok`` or ``duplicate`` is skipped on the next run, so an
interrupted seed can simply be started again. Delete the state folder to start over.
"""
import csv
import threading
import time
from pathlib import Path
from typing import Dict

DONE_STATUSES = {"ok", "duplicate"}
FIELDS = ["key", "status", "info", "updated_at"]


class SeedState:
    def __init__(self, state_dir: Path):
        self.state_dir = state_dir
        self.state_dir.mkdir(parents=True, exist_ok=True)
        self._lock = threading.Lock()
        self._cache: Dict[str, Dict[str, dict]] = {}

    def _path(self, feature: str) -> Path:
        return self.state_dir / f"{feature}.csv"

    def entries(self, feature: str) -> Dict[str, dict]:
        if feature not in self._cache:
            latest = {}
            path = self._path(feature)
            if path.exists():
                with path.open(newline="", encoding="utf-8") as fh:
                    for record in csv.DictReader(fh):
                        latest[record["key"]] = record
            self._cache[feature] = latest
        return self._cache[feature]

    def is_done(self, feature: str, key: str) -> bool:
        entry = self.entries(feature).get(key)
        return bool(entry and entry["status"] in DONE_STATUSES)

    def done_count(self, feature: str) -> int:
        return sum(1 for e in self.entries(feature).values() if e["status"] in DONE_STATUSES)

    def infos(self, feature: str) -> Dict[str, str]:
        return {k: e["info"] for k, e in self.entries(feature).items() if e["status"] == "ok" and e["info"]}

    def record(self, feature: str, key: str, status: str, info: str = ""):
        record = {"key": key, "status": status, "info": (info or "")[:300],
                  "updated_at": time.strftime("%Y-%m-%d %H:%M:%S")}
        with self._lock:
            path = self._path(feature)
            is_new = not path.exists()
            with path.open("a", newline="", encoding="utf-8") as fh:
                writer = csv.DictWriter(fh, fieldnames=FIELDS)
                if is_new:
                    writer.writeheader()
                writer.writerow(record)
            self.entries(feature)[key] = record

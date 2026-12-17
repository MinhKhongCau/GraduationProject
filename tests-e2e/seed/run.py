"""Seed the database through the web UI with Selenium, from the CSV files in seed/data/.

Usage (from tests-e2e/):
    python -m seed.run                                   # every feature, env=local
    python -m seed.run --features patients,experts --limit 20
    python -m seed.run --env cloud --workers 3
    python -m seed.run --list                            # show features and progress

Progress is saved in seed/state/<env>/, so re-running continues where it stopped.
"""
import argparse
import csv
import math
import queue
import threading
import time
import traceback
from collections import OrderedDict

from selenium.common.exceptions import WebDriverException

from seed.config import DATA_DIR, load_config
from seed.seeders import all_seeders
from seed.state import SeedState
from seed.ui import DuplicateError, MissingDependencyError, SeedUI, create_driver


class RateLimiter:
    """Spaces batch starts across all workers to stay under the gateway rate limit."""

    def __init__(self, api_calls_per_min: int, api_cost: int):
        self.interval = 60.0 * api_cost / max(api_calls_per_min, 1)
        self.next_slot = time.monotonic()
        self.lock = threading.Lock()

    def acquire(self):
        with self.lock:
            now = time.monotonic()
            wait = self.next_slot - now
            self.next_slot = max(now, self.next_slot) + self.interval
        if wait > 0:
            time.sleep(wait)


def read_rows(feature: str):
    path = DATA_DIR / f"{feature}.csv"
    if not path.exists():
        raise SystemExit(f"Missing {path}. Run `python -m seed.generate_data` first.")
    with path.open(newline="", encoding="utf-8") as fh:
        return list(csv.DictReader(fh))


def plan_work(seeder, rows, state, workers):
    """Returns pending work units: lists of (login_key, batch_rows), one login per unit."""
    batches = OrderedDict()
    for row in rows:
        batches.setdefault(seeder.batch_key(row), []).append(row)
    pending = [b for b in batches.values() if not all(state.is_done(seeder.name, seeder.key(r)) for r in b)]

    by_login = OrderedDict()
    for batch in pending:
        by_login.setdefault(seeder.login_key(batch[0]), []).append(batch)

    # Split big groups (e.g. every admin row) so all workers get a share.
    chunk = max(1, math.ceil(len(pending) / max(workers, 1)))
    units = []
    for login_key, group in by_login.items():
        for i in range(0, len(group), chunk):
            units.append([(login_key, b) for b in group[i:i + chunk]])
    return pending, units


class Worker(threading.Thread):
    def __init__(self, index, config, seeder, units, state, limiter, progress):
        super().__init__(name=f"worker-{index}", daemon=True)
        self.config = config
        self.seeder = seeder
        self.units = units
        self.state = state
        self.limiter = limiter
        self.progress = progress
        self.ui = None

    def ensure_ui(self):
        if self.ui is None:
            self.ui = SeedUI(create_driver(self.config), self.config)
        return self.ui

    def reset_ui(self):
        if self.ui is not None:
            try:
                self.ui.driver.quit()
            except Exception:
                pass
        self.ui = None

    def run(self):
        try:
            while True:
                try:
                    unit = self.units.get_nowait()
                except queue.Empty:
                    return
                for login_key, batch in unit:
                    self.seed_with_retry(login_key, batch)
        finally:
            self.reset_ui()

    def seed_with_retry(self, login_key, batch):
        seeder, keys = self.seeder, [self.seeder.key(r) for r in batch]
        for attempt in range(1, self.config.max_retries + 1):
            self.limiter.acquire()
            try:
                ui = self.ensure_ui()
                seeder.login(ui, login_key, batch[0])
                info = seeder.seed_batch(ui, batch)
                self.finish(keys, "ok", info)
                return
            except DuplicateError as exc:
                self.finish(keys, "duplicate", str(exc))
                return
            except MissingDependencyError as exc:
                self.finish(keys, "failed", str(exc))
                return
            except Exception as exc:
                message = f"{type(exc).__name__}: {str(exc).strip().splitlines()[0] if str(exc).strip() else ''}"
                if attempt == self.config.max_retries:
                    self.finish(keys, "failed", message)
                    return
                print(f"  [{self.name}] {keys[0]} attempt {attempt} failed ({message}); retrying")
                if isinstance(exc, WebDriverException) and "session" in str(exc).lower():
                    self.reset_ui()
                elif self.ui is not None:
                    self.ui.current_user = None  # force a clean page + login on the next attempt
                time.sleep(5 * attempt)

    def finish(self, keys, status, info):
        for key in keys:
            self.state.record(self.seeder.name, key, status, info)
        self.progress(status, keys, info)


def run_feature(seeder, config, state, limit, workers):
    rows = read_rows(seeder.name)
    if limit:
        rows = rows[:limit]
    for dependency in seeder.depends_on:
        if state.done_count(dependency) == 0:
            print(f"  ! '{dependency}' has nothing seeded yet in env '{config.env_name}'; rows may fail")
    seeder.prepare(state)

    pending, units = plan_work(seeder, rows, state, workers)
    total_rows = sum(len(b) for b in pending)
    print(f"\n== {seeder.name}: {len(rows)} rows in CSV, {total_rows} pending, {len(units)} work units")
    if not pending:
        return {}

    counts = {"ok": 0, "duplicate": 0, "failed": 0}
    lock = threading.Lock()
    started = time.time()

    def progress(status, keys, info):
        with lock:
            counts[status] += len(keys)
            done = sum(counts.values())
            rate = done / max(time.time() - started, 1) * 60
            line = f"  [{seeder.name}] {done}/{total_rows} ok={counts['ok']} dup={counts['duplicate']} " \
                   f"failed={counts['failed']} ({rate:.0f} rows/min)"
            if status == "failed":
                line += f"  FAILED {keys[0]}: {info}"
            print(line, flush=True)

    work = queue.Queue()
    for unit in units:
        work.put(unit)
    limiter = RateLimiter(config.api_calls_per_min, seeder.api_cost)
    threads = [Worker(i + 1, config, seeder, work, state, limiter, progress)
               for i in range(min(workers, len(units)))]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    return counts


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--env", default="local", help="env file name in seed/env/ (default: local)")
    parser.add_argument("--features", default="all", help="comma-separated feature names, or 'all'")
    parser.add_argument("--limit", type=int, default=0, help="only seed the first N CSV rows of each feature")
    parser.add_argument("--workers", type=int, help="parallel browsers (overrides WORKERS)")
    parser.add_argument("--headed", action="store_true", help="show the browser windows")
    parser.add_argument("--list", action="store_true", help="list features and progress, then exit")
    args = parser.parse_args()

    config = load_config(args.env)
    if args.headed:
        config.headless = False
    workers = args.workers or config.workers
    state = SeedState(config.state_dir)

    seeders = all_seeders()
    if args.list:
        for s in seeders:
            print(f"  {s.name:<26} {state.done_count(s.name):>4}/{len(read_rows(s.name))} done")
        return

    if args.features != "all":
        wanted = [f.strip() for f in args.features.split(",") if f.strip()]
        unknown = set(wanted) - {s.name for s in seeders}
        if unknown:
            raise SystemExit(f"Unknown features: {', '.join(sorted(unknown))}")
        seeders = [s for s in seeders if s.name in wanted]

    summary = {}
    try:
        for seeder in seeders:
            summary[seeder.name] = run_feature(seeder, config, state, args.limit, workers)
    except KeyboardInterrupt:
        print("\nInterrupted - progress is saved, re-run the same command to continue.")
    except Exception:
        traceback.print_exc()
    print("\nSummary:")
    for name, counts in summary.items():
        print(f"  {name:<26} {counts or 'nothing pending'}")


if __name__ == "__main__":
    main()

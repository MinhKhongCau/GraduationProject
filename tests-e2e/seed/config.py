"""Seed environment config.

Values come from ``seed/env/<name>.env`` (gitignored, your real values) and fall back
to ``seed/env/<name>.env.example``. Real environment variables win over both, so a
single value can be overridden on the command line, e.g. ``BASE_URL=... python -m seed.run``.
"""
import os
from dataclasses import dataclass
from pathlib import Path

SEED_DIR = Path(__file__).resolve().parent
ENV_DIR = SEED_DIR / "env"
DATA_DIR = SEED_DIR / "data"
STATE_DIR = SEED_DIR / "state"


def _read_env_file(path: Path) -> dict:
    values = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        values[key.strip()] = value.strip().strip('"').strip("'")
    return values


@dataclass
class SeedConfig:
    env_name: str
    base_url: str
    admin_email: str
    admin_password: str
    headless: bool
    workers: int
    api_calls_per_min: int
    page_timeout: int
    max_retries: int
    chrome_binary: str
    chromedriver_path: str

    @property
    def state_dir(self) -> Path:
        return STATE_DIR / self.env_name


def load_config(env_name: str) -> SeedConfig:
    env_file = ENV_DIR / f"{env_name}.env"
    if not env_file.exists():
        env_file = ENV_DIR / f"{env_name}.env.example"
    if not env_file.exists():
        raise SystemExit(f"No env file for '{env_name}': create {ENV_DIR / (env_name + '.env')}")

    values = _read_env_file(env_file)
    values.update({k: v for k, v in os.environ.items() if k in values})

    print(f"[config] env={env_name} file={env_file.name} base_url={values['BASE_URL']}")
    return SeedConfig(
        env_name=env_name,
        base_url=values["BASE_URL"].rstrip("/"),
        admin_email=values["ADMIN_EMAIL"],
        admin_password=values["ADMIN_PASSWORD"],
        headless=values.get("HEADLESS", "true").lower() == "true",
        workers=int(values.get("WORKERS", 3)),
        api_calls_per_min=int(values.get("API_CALLS_PER_MIN", 170)),
        page_timeout=int(values.get("PAGE_TIMEOUT", 20)),
        max_retries=int(values.get("MAX_RETRIES", 3)),
        chrome_binary=values.get("CHROME_BINARY", ""),
        chromedriver_path=values.get("CHROMEDRIVER_PATH", ""),
    )

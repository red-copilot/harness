"""Environment-owned service configuration."""

from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]


def _path(value: str, default: Path) -> Path:
    raw = os.environ.get(value, "").strip()
    if not raw:
        return default
    candidate = Path(raw).expanduser()
    if not candidate.is_absolute():
        candidate = REPO_ROOT / candidate
    return candidate


def _int(value: str, default: int, minimum: int = 1) -> int:
    raw = os.environ.get(value, "").strip()
    if not raw:
        return default
    try:
        parsed = int(raw)
    except ValueError as err:
        raise ValueError(f"{value} must be an integer") from err
    if parsed < minimum:
        raise ValueError(f"{value} must be >= {minimum}")
    return parsed


@dataclass(frozen=True)
class Settings:
    """Service settings resolved from the environment once at startup."""

    db_path: Path
    state_path: Path
    presets_dir: Path
    workspace_root: Path
    web_dist: Path
    max_sessions: int = 4
    max_queued: int = 8
    write_token: str = ""
    cors_origins: tuple[str, ...] = (
        "http://127.0.0.1:5173",
        "http://localhost:5173",
        "http://127.0.0.1:4173",
        "http://localhost:4173",
    )

    @classmethod
    def from_env(cls) -> "Settings":
        origins = tuple(
            origin.strip()
            for origin in os.environ.get(
                "HARNESS_SAAS_CORS_ORIGINS",
                "http://127.0.0.1:5173,http://localhost:5173,"
                "http://127.0.0.1:4173,http://localhost:4173",
            ).split(",")
            if origin.strip()
        )
        return cls(
            db_path=_path("HARNESS_SAAS_DB", REPO_ROOT / ".harness/saas/saas.db"),
            state_path=_path(
                "HARNESS_SAAS_STATE", REPO_ROOT / ".harness/saas/state.json"
            ),
            presets_dir=_path("HARNESS_SAAS_PRESETS", REPO_ROOT / "saas/presets"),
            workspace_root=_path(
                "HARNESS_SAAS_WORKSPACES",
                REPO_ROOT / ".harness/saas/workspaces",
            ),
            web_dist=_path("HARNESS_SAAS_WEB_DIST", REPO_ROOT / "saas/web/dist"),
            max_sessions=_int("HARNESS_SAAS_MAX_SESSIONS", 4),
            max_queued=_int("HARNESS_SAAS_MAX_QUEUED", 8),
            write_token=os.environ.get("HARNESS_SAAS_TOKEN", "").strip(),
            cors_origins=origins,
        )

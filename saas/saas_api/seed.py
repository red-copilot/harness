"""First-run local targets so the MVP works without manual setup."""

from __future__ import annotations

from .state import SidecarStore, utc_now

DEFAULT_TARGETS = (
    {
        "id": "scripted-local",
        "name": "本地脚本闭环靶场",
        "addresses": ["127.0.0.1:18080"],
        "notes": "scripted-smoke 预设的本地回环 HTTP fixture（需在环回地址上，未占用 18080）",
    },
    {
        "id": "local-target",
        "name": "本地目标 8080",
        "addresses": ["127.0.0.1:8080"],
        "notes": "示例外部目标；地址是操作员授权声明，不是网络 ACL",
    },
)


def seed_targets(sidecar: SidecarStore) -> None:
    if sidecar.is_seeded():
        return
    for item in DEFAULT_TARGETS:
        if sidecar.get_target(item["id"]) is None:
            now = utc_now()
            sidecar.put_target(
                {
                    **item,
                    "etag": f"seed-{item['id']}",
                    "created_at": now,
                    "updated_at": now,
                }
            )
    sidecar.mark_seeded()

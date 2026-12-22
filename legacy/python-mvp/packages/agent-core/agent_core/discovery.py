from __future__ import annotations

from dataclasses import dataclass
from typing import Any

from .auth import AuthSession, KillSwitchRegistry


@dataclass(frozen=True)
class DiscoveryResult:
    status: str  # matched | unauthorized | ambiguous | not_found | disabled
    matched_modules: list[dict[str, Any]]
    upstream_modules: list[dict[str, Any]]
    downstream_hints: list[str]
    message: str


class ModuleDiscoverer:
    """Permission-first module discovery over compiled pack index."""

    def __init__(
        self,
        index_data: dict[str, Any],
        kill_switches: KillSwitchRegistry | None = None,
    ) -> None:
        self.system_id = index_data["system_id"]
        self.modules: dict[str, dict[str, Any]] = {
            item["module_id"]: item for item in index_data.get("modules", [])
        }
        self.kill_switches = kill_switches or KillSwitchRegistry()

    def list_accessible_modules(self, session: AuthSession) -> list[dict[str, Any]]:
        visible: list[dict[str, Any]] = []
        for mod in self.modules.values():
            if self.kill_switches.is_blocked(mod["module_id"]):
                continue
            if session.has_all_permissions(mod.get("required_permissions", [])):
                visible.append(
                    {
                        "module_id": mod["module_id"],
                        "title": mod["title"],
                        "kind": mod["kind"],
                        "status": mod["status"],
                    }
                )
        return visible

    def discover(self, session: AuthSession, query: str, limit: int = 3) -> DiscoveryResult:
        q = query.strip().lower()
        if not q:
            return DiscoveryResult("not_found", [], [], [], "查询意图不能为空。")

        scored_authorized: list[tuple[int, dict[str, Any]]] = []
        scored_unauthorized_explain: list[tuple[int, dict[str, Any]]] = []

        for mod in self.modules.values():
            score = self._score_module(mod, q)
            if score <= 0:
                continue

            module_id = mod["module_id"]
            if self.kill_switches.is_blocked(module_id):
                continue

            if session.has_all_permissions(mod.get("required_permissions", [])):
                scored_authorized.append((score, mod))
            elif mod.get("unauthorized_policy", "explain") == "explain":
                scored_unauthorized_explain.append((score, mod))

        if not scored_authorized:
            if scored_unauthorized_explain:
                scored_unauthorized_explain.sort(key=lambda item: item[0], reverse=True)
                target = scored_unauthorized_explain[0][1]
                missing = ", ".join(target.get("required_permissions", []))
                return DiscoveryResult(
                    status="unauthorized",
                    matched_modules=[],
                    upstream_modules=[],
                    downstream_hints=[],
                    message=f"当前账号缺少 `{target['module_id']}` 所需权限（{missing}），请联系管理员开通。",
                )
            return DiscoveryResult(
                status="not_found",
                matched_modules=[],
                upstream_modules=[],
                downstream_hints=[],
                message="未在当前可见能力范围内找到匹配模块。",
            )

        scored_authorized.sort(key=lambda item: item[0], reverse=True)
        top_modules = [item[1] for item in scored_authorized[:limit]]

        # Resolve authorized upstream dependencies automatically so AI never misses prerequisites.
        seen_ids = {mod["module_id"] for mod in top_modules}
        upstreams: list[dict[str, Any]] = []
        downstreams: list[str] = []
        for mod in top_modules:
            for up_id in mod.get("upstream", []):
                if up_id in seen_ids or up_id not in self.modules:
                    continue
                up_mod = self.modules[up_id]
                if (
                    not self.kill_switches.is_blocked(up_id)
                    and session.has_all_permissions(up_mod.get("required_permissions", []))
                ):
                    seen_ids.add(up_id)
                    upstreams.append(up_mod)
            for down_id in mod.get("downstream", []):
                if down_id not in downstreams:
                    downstreams.append(down_id)

        return DiscoveryResult(
            status="matched",
            matched_modules=top_modules,
            upstream_modules=upstreams,
            downstream_hints=downstreams,
            message=f"已匹配 {len(top_modules)} 个核心模块及 {len(upstreams)} 个前置依赖模块。",
        )

    @staticmethod
    def _score_module(mod: dict[str, Any], query: str) -> int:
        score = 0
        for kw in mod.get("keywords", []):
            kw_low = kw.lower()
            if kw_low == query:
                score += 10
            elif kw_low in query or query in kw_low:
                score += 5
        title = mod.get("title", "").lower()
        if title and (title in query or query in title):
            score += 4
        return score

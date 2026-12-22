from __future__ import annotations

import hashlib
import json
import secrets
from collections.abc import Callable
from dataclasses import dataclass, field
from typing import Any

from .auth import AuthSession, KillSwitchRegistry


class InvocationError(RuntimeError):
    pass


@dataclass
class ChangePlan:
    change_id: str
    module_id: str
    module_version: str
    contract_digest: str
    actor_id: str
    site_id: str
    arguments: dict[str, Any]
    snapshot_hash: str
    diff_summary: dict[str, Any]
    risk_notice: str
    status: str = "awaiting_approval"  # awaiting_input | awaiting_approval | applied | uncertain | rejected
    approval_url: str = ""
    readback: dict[str, Any] | None = None


def stable_hash(payload: Any) -> str:
    raw = json.dumps(payload, sort_keys=True, ensure_ascii=False, separators=(",", ":"))
    return hashlib.sha256(raw.encode("utf-8")).hexdigest()[:16]


def redact_pii(data: Any, pii_fields: set[str]) -> Any:
    """Server-side field redaction so sensitive buyer/bank data never leaks to external LLMs."""
    if not pii_fields:
        return data
    if isinstance(data, list):
        return [redact_pii(item, pii_fields) for item in data]
    if isinstance(data, dict):
        redacted: dict[str, Any] = {}
        for k, v in data.items():
            if k in pii_fields and v is not None:
                text = str(v)
                redacted[k] = f"{text[:2]}***{text[-2:]}" if len(text) > 4 else "***"
            else:
                redacted[k] = redact_pii(v, pii_fields)
        return redacted
    return data


class PackInvoker:
    """Reference runtime invoker enforcing tenant binding, PII redaction, and stage->approve->apply."""

    def __init__(
        self,
        modules: dict[str, dict[str, Any]],
        kill_switches: KillSwitchRegistry | None = None,
        approval_base_url: str = "https://ops.company.internal/ui/approve",
    ) -> None:
        self.modules = modules
        self.kill_switches = kill_switches or KillSwitchRegistry()
        self.approval_base_url = approval_base_url.rstrip("/")
        self._plans: dict[str, ChangePlan] = {}
        self._valid_approval_tokens: dict[str, str] = {}  # change_id -> single-use token

    def _require_access(self, session: AuthSession, module_id: str, is_write: bool) -> dict[str, Any]:
        if module_id not in self.modules:
            raise InvocationError(f"未知模块: {module_id}")
        if not session.active_site_id:
            raise InvocationError("缺少显式门店/主体绑定 (active_site_id)，拒绝执行。")
        if self.kill_switches.is_blocked(module_id):
            raise InvocationError(f"模块 {module_id} 已被运维熔断停用。")
        if is_write and self.kill_switches.is_readonly(module_id):
            raise InvocationError(f"模块 {module_id} 当前处于只读降级模式，暂停写入。")

        mod = self.modules[module_id]
        if not session.has_all_permissions(mod.get("required_permissions", [])):
            raise InvocationError(f"账号 {session.actor_id} 无权调用 {module_id}。")
        if is_write and mod.get("status") != "runtime_validated":
            raise InvocationError(f"模块 {module_id} 尚未通过 runtime_validated 门禁，禁止写入。")
        return mod

    def execute_read(
        self,
        session: AuthSession,
        module_id: str,
        arguments: dict[str, Any],
        backend_fn: Callable[[str, dict[str, Any]], dict[str, Any]],
    ) -> dict[str, Any]:
        mod = self._require_access(session, module_id, is_write=False)
        raw = backend_fn(session.active_site_id or "", arguments)
        pii_fields = set(mod.get("pii_fields", []))
        sanitized = redact_pii(raw, pii_fields)
        records = sanitized.get("records")
        projection = {
            "total_count": sanitized.get("total_count", len(records) if isinstance(records, list) else 1),
            "returned_count": len(records) if isinstance(records, list) else 1,
            "truncated": bool(sanitized.get("truncated", False)),
            "site_id": session.active_site_id,
        }
        return {"data": sanitized, "projection": projection}

    def stage_mutation(
        self,
        session: AuthSession,
        module_id: str,
        arguments: dict[str, Any],
        snapshot_fn: Callable[[str, dict[str, Any]], dict[str, Any]],
    ) -> ChangePlan:
        mod = self._require_access(session, module_id, is_write=True)
        snapshot = snapshot_fn(session.active_site_id or "", arguments)
        change_id = f"chg_{secrets.token_hex(6)}"
        approval_token = secrets.token_urlsafe(16)
        self._valid_approval_tokens[change_id] = approval_token

        plan = ChangePlan(
            change_id=change_id,
            module_id=module_id,
            module_version=mod.get("version", "1.0.0"),
            contract_digest=mod.get("contract_digest", "dev"),
            actor_id=session.actor_id,
            site_id=session.active_site_id or "",
            arguments=arguments,
            snapshot_hash=stable_hash(snapshot),
            diff_summary={"before": snapshot, "proposed": arguments},
            risk_notice=mod.get("risk_notice", "该操作将修改线上业务状态，请仔细核对。"),
            approval_url=f"{self.approval_base_url}/{change_id}?token={approval_token}",
        )
        self._plans[change_id] = plan
        return plan

    def issue_approval_token_for_host(self, change_id: str) -> str:
        """Used only by trusted hosted UI / sese-bot approval endpoint after human click."""
        if change_id not in self._valid_approval_tokens:
            raise InvocationError("审批令牌不存在或已消费。")
        return self._valid_approval_tokens[change_id]

    def apply_with_human_approval(
        self,
        session: AuthSession,
        change_id: str,
        approval_token: str,
        snapshot_fn: Callable[[str, dict[str, Any]], dict[str, Any]],
        apply_fn: Callable[[str, dict[str, Any]], dict[str, Any]],
        readback_fn: Callable[[str, dict[str, Any]], dict[str, Any]],
    ) -> ChangePlan:
        plan = self._plans.get(change_id)
        if plan is None:
            raise InvocationError(f"变更计划不存在或已过期: {change_id}")
        if plan.actor_id != session.actor_id or plan.site_id != session.active_site_id:
            raise InvocationError("审批身份或站点与暂存时不匹配。")
        if plan.status in {"applied", "uncertain"}:
            raise InvocationError(f"变更 {change_id} 状态为 {plan.status}，禁止重复提交。")

        expected_token = self._valid_approval_tokens.get(change_id)
        if not expected_token or not secrets.compare_digest(expected_token, approval_token):
            raise InvocationError("缺少有效的人工二次确认令牌，拒绝执行。")

        # Re-verify real-time permissions and kill switches right before mutation.
        mod = self._require_access(session, plan.module_id, is_write=True)
        if mod.get("version", "1.0.0") != plan.module_version:
            raise InvocationError("模块版本已升级，请重新暂存。")

        # Single-use token: consume immediately regardless of downstream outcome.
        self._valid_approval_tokens.pop(change_id, None)

        latest_snapshot = snapshot_fn(plan.site_id, plan.arguments)
        if stable_hash(latest_snapshot) != plan.snapshot_hash:
            plan.status = "rejected"
            raise InvocationError("业务对象状态已发生变化（快照校验不匹配），已中止写入。")

        try:
            apply_res = apply_fn(plan.site_id, plan.arguments)
        except TimeoutError as exc:
            plan.status = "uncertain"
            plan.readback = readback_fn(plan.site_id, plan.arguments)
            raise InvocationError(f"写入超时（状态 uncertain，禁止重试），已回读最新状态。") from exc

        plan.readback = readback_fn(plan.site_id, apply_res)
        plan.status = "applied"
        return plan

    def get_change_status(self, change_id: str) -> ChangePlan:
        if change_id not in self._plans:
            raise InvocationError(f"变更计划不存在: {change_id}")
        return self._plans[change_id]

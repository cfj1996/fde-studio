from __future__ import annotations

from dataclasses import dataclass, field


@dataclass(frozen=True)
class AuthSession:
    """Platform-issued identity and per-account granted module permissions."""

    actor_id: str
    actor_name: str
    active_site_id: str | None
    granted_permissions: frozenset[str]
    revoked: bool = False
    client_kind: str = "external_mcp"  # sese_bot | external_mcp | cli

    def has_all_permissions(self, required: list[str]) -> bool:
        if self.revoked:
            return False
        return all(perm in self.granted_permissions for perm in required)


@dataclass
class KillSwitchRegistry:
    """In-memory representation of seconds-level SRE kill switches."""

    disabled_modules: set[str] = field(default_factory=set)
    readonly_modules: set[str] = field(default_factory=set)

    def is_blocked(self, module_id: str) -> bool:
        return module_id in self.disabled_modules

    def is_readonly(self, module_id: str) -> bool:
        return module_id in self.readonly_modules

#!/usr/bin/env python3
"""Validate platform pack integrity: unique module_ids, links, keywords, and ui-spec."""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path

MODULE_ID_RE = re.compile(r"^[a-z0-9-]+\.[a-z0-9-]+\.[a-z0-9-]+$")
VALID_STATUSES = {"draft", "source_confirmed", "tested", "runtime_validated", "published", "deprecated"}


def lint_pack(pack_dir: Path) -> list[str]:
    errors: list[str] = []
    manifest_path = pack_dir / "manifest.json"
    if not manifest_path.exists():
        return [f"Missing manifest.json in {pack_dir}"]

    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    system_id = manifest.get("system_id")
    modules_dir = pack_dir / "modules"
    if not modules_dir.exists():
        return [f"Missing modules/ directory in {pack_dir}"]

    loaded: dict[str, tuple[Path, dict]] = {}
    keyword_owners: dict[str, list[str]] = {}

    for mod_path in sorted(modules_dir.rglob("module.json")):
        mod_dir = mod_path.parent
        mod = json.loads(mod_path.read_text(encoding="utf-8"))
        module_id = mod.get("module_id", "")

        if not MODULE_ID_RE.match(module_id):
            errors.append(f"Invalid module_id format '{module_id}' in {mod_path}")
            continue
        if module_id in loaded:
            errors.append(f"Duplicate module_id '{module_id}' in {mod_path}")
            continue
        if system_id and not module_id.startswith(f"{system_id}."):
            errors.append(f"module_id '{module_id}' must start with '{system_id}.'")
        if mod.get("status") not in VALID_STATUSES:
            errors.append(f"Invalid status '{mod.get('status')}' for {module_id}")
        if not (mod_dir / "guide.md").exists():
            errors.append(f"Missing guide.md for {module_id}")
        if not mod.get("required_permissions"):
            errors.append(f"Missing required_permissions for {module_id}")

        for kw in mod.get("keywords", []):
            keyword_owners.setdefault(kw.lower(), []).append(module_id)

        ui_spec_path = mod_dir / "ui-spec.json"
        if ui_spec_path.exists():
            ui_spec = json.loads(ui_spec_path.read_text(encoding="utf-8"))
            if ui_spec.get("module_id") != module_id:
                errors.append(f"ui-spec module_id mismatch in {ui_spec_path}")
            targets = ui_spec.get("targets", {})
            for req_target in ("native_react", "hosted_web", "text_fallback"):
                if req_target not in targets:
                    errors.append(f"ui-spec missing target '{req_target}' in {ui_spec_path}")

        loaded[module_id] = (mod_dir, mod)

    # Intra-pack referential integrity for upstream/downstream
    for module_id, (_, mod) in loaded.items():
        for ref_type in ("upstream", "downstream"):
            for target_id in mod.get(ref_type, []):
                if target_id.startswith(f"{system_id}.") and target_id not in loaded:
                    errors.append(f"Broken {ref_type} reference '{target_id}' in {module_id}")

    # Intra-pack exact keyword collision check
    for kw, owners in keyword_owners.items():
        if len(owners) > 1:
            errors.append(f"Keyword collision '{kw}' across modules: {', '.join(owners)}")

    return errors


def main() -> int:
    if len(sys.argv) < 2:
        print("Usage: lint_pack.py <pack_dir>", file=sys.stderr)
        return 2
    pack_dir = Path(sys.argv[1]).resolve()
    errors = lint_pack(pack_dir)
    if errors:
        for err in errors:
            print(f"ERROR: {err}", file=sys.stderr)
        return 1
    print(f"Lint passed for {pack_dir.name}.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

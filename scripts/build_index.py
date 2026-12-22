#!/usr/bin/env python3
"""Compile modules/*/module.json into registry/modules.index.json and checksums.json."""

from __future__ import annotations

import hashlib
import json
import sys
from pathlib import Path


def sha256_file(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def build_pack_index(pack_dir: Path) -> tuple[dict, dict]:
    manifest_path = pack_dir / "manifest.json"
    if not manifest_path.exists():
        raise FileNotFoundError(f"Missing manifest.json in {pack_dir}")
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))

    modules_dir = pack_dir / "modules"
    modules: list[dict] = []
    checksums: dict[str, str] = {"manifest.json": sha256_file(manifest_path)}

    for mod_json_path in sorted(modules_dir.rglob("module.json")):
        mod_dir = mod_json_path.parent
        mod = json.loads(mod_json_path.read_text(encoding="utf-8"))
        rel_dir = mod_dir.relative_to(pack_dir).as_posix()

        entry = dict(mod)
        entry["path"] = rel_dir
        guide_path = mod_dir / "guide.md"
        ui_spec_path = mod_dir / "ui-spec.json"
        contract_path = mod_dir / "contract.json"

        entry["has_guide"] = guide_path.exists()
        entry["has_ui_spec"] = ui_spec_path.exists()
        entry["has_contract"] = contract_path.exists()
        modules.append(entry)

        for file_path in sorted(mod_dir.rglob("*")):
            if file_path.is_file():
                rel_file = file_path.relative_to(pack_dir).as_posix()
                checksums[rel_file] = sha256_file(file_path)

    index_data = {
        "pack_name": manifest["pack_name"],
        "system_id": manifest["system_id"],
        "version": manifest["version"],
        "module_count": len(modules),
        "modules": modules,
    }
    registry_dir = pack_dir / "registry"
    registry_dir.mkdir(parents=True, exist_ok=True)
    (registry_dir / "modules.index.json").write_text(
        json.dumps(index_data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    (registry_dir / "checksums.json").write_text(
        json.dumps(checksums, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    return index_data, checksums


def main() -> int:
    if len(sys.argv) < 2:
        print("Usage: build_index.py <pack_dir>", file=sys.stderr)
        return 2
    pack_dir = Path(sys.argv[1]).resolve()
    index_data, _ = build_pack_index(pack_dir)
    print(f"Built index for {index_data['pack_name']} ({index_data['module_count']} modules).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

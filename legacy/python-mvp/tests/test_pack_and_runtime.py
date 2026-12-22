from __future__ import annotations

import sys
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(REPO_ROOT / "packages" / "agent-core"))
sys.path.insert(0, str(REPO_ROOT / "scripts"))

from agent_core import AuthSession, KillSwitchRegistry, ModuleDiscoverer, PackInvoker  # noqa: E402
from agent_core.invoker import InvocationError  # noqa: E402
from build_index import build_pack_index  # noqa: E402
from lint_pack import lint_pack  # noqa: E402

MALL_PACK = REPO_ROOT / "packs" / "mall-agent-pack"


class TestPackAndRuntime(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.index_data, _ = build_pack_index(MALL_PACK)
        cls.modules = {m["module_id"]: m for m in cls.index_data["modules"]}

    def test_mall_pack_lint_passes(self) -> None:
        self.assertEqual(lint_pack(MALL_PACK), [])

    def test_permission_first_discovery_clerk_vs_manager(self) -> None:
        discoverer = ModuleDiscoverer(self.index_data)

        clerk = AuthSession(
            actor_id="u_clerk",
            actor_name="小王",
            active_site_id="site_1",
            granted_permissions=frozenset({"mall:orders:read"}),
        )
        # Clerk asks for refund -> explain policy clearly tells what permission is missing
        res_clerk = discoverer.discover(clerk, "我要给订单退款")
        self.assertEqual(res_clerk.status, "unauthorized")
        self.assertIn("mall.orders.refund", res_clerk.message)

        # Clerk asks for hidden FDE admin module -> completely invisible
        res_fde = discoverer.discover(clerk, "FDE权限管理")
        self.assertEqual(res_fde.status, "not_found")

        # Manager with full refund perms gets refund module + both authorized upstreams
        manager = AuthSession(
            actor_id="u_mgr",
            actor_name="店长",
            active_site_id="site_1",
            granted_permissions=frozenset(
                {"mall:orders:read", "mall:orders:refund:read", "mall:orders:refund:create"}
            ),
        )
        res_mgr = discoverer.discover(manager, "我要给订单退款")
        self.assertEqual(res_mgr.status, "matched")
        self.assertEqual(res_mgr.matched_modules[0]["module_id"], "mall.orders.refund")
        upstream_ids = {m["module_id"] for m in res_mgr.upstream_modules}
        self.assertEqual(upstream_ids, {"mall.orders.detail", "mall.orders.refund-options"})

    def test_pii_redaction_and_two_phase_approval_flow(self) -> None:
        invoker = PackInvoker(self.modules)
        manager = AuthSession(
            actor_id="u_mgr",
            actor_name="店长",
            active_site_id="site_1",
            granted_permissions=frozenset(
                {"mall:orders:read", "mall:orders:refund:read", "mall:orders:refund:create"}
            ),
        )

        # 1. Read order detail -> buyer_phone & receiver_address are redacted before LLM sees them
        read_res = invoker.execute_read(
            manager,
            "mall.orders.detail",
            {"order_no": "ORD-123"},
            lambda site_id, args: {
                "order_no": args["order_no"],
                "buyer_phone": "13800138000",
                "receiver_address": "浙江省杭州市西湖区某某路1号",
                "total_count": 1,
            },
        )
        self.assertEqual(read_res["data"]["buyer_phone"], "13***00")
        self.assertNotIn("西湖区", read_res["data"]["receiver_address"])
        self.assertEqual(read_res["projection"]["site_id"], "site_1")

        # 2. Stage refund mutation -> generates change_id + snapshot hash
        snapshot_state = {"order_no": "ORD-123", "refundable": 100.0, "status": "paid"}
        plan = invoker.stage_mutation(
            manager,
            "mall.orders.refund",
            {"order_no": "ORD-123", "suborder_id": "SUB-1", "refund_mode": "partial", "refund_amount": 50.0, "reason_code": "R01"},
            lambda site_id, args: dict(snapshot_state),
        )
        self.assertEqual(plan.status, "awaiting_approval")

        # 3. Attempting apply with wrong/forged token is rejected
        with self.assertRaises(InvocationError):
            invoker.apply_with_human_approval(
                manager,
                plan.change_id,
                "forged-token",
                lambda *_: dict(snapshot_state),
                lambda *_: {"refund_id": "RF-999"},
                lambda *_: {"refund_id": "RF-999", "refund_status": "success"},
            )

        # 4. Human clicks Approve -> host issues valid token -> applies once and reads back
        token = invoker.issue_approval_token_for_host(plan.change_id)
        applied = invoker.apply_with_human_approval(
            manager,
            plan.change_id,
            token,
            lambda *_: dict(snapshot_state),
            lambda *_: {"refund_id": "RF-999"},
            lambda *_: {"refund_id": "RF-999", "refund_status": "success", "refunded_amount": 50.0},
        )
        self.assertEqual(applied.status, "applied")
        self.assertEqual(applied.readback["refund_id"], "RF-999")

        # 5. Replaying same change_id is rejected
        with self.assertRaises(InvocationError):
            invoker.apply_with_human_approval(
                manager,
                plan.change_id,
                token,
                lambda *_: dict(snapshot_state),
                lambda *_: {"refund_id": "RF-999"},
                lambda *_: {"refund_id": "RF-999"},
            )

    def test_kill_switch_blocks_module_immediately(self) -> None:
        ks = KillSwitchRegistry(readonly_modules={"mall.orders.refund"})
        invoker = PackInvoker(self.modules, kill_switches=ks)
        manager = AuthSession(
            actor_id="u_mgr",
            actor_name="店长",
            active_site_id="site_1",
            granted_permissions=frozenset({"mall:orders:refund:create"}),
        )
        with self.assertRaises(InvocationError):
            invoker.stage_mutation(manager, "mall.orders.refund", {}, lambda *_: {})


if __name__ == "__main__":
    unittest.main()

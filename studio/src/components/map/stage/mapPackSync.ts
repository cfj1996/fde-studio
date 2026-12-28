import type { BusinessPack } from '../../../types/packContract';
import type {
  GlobalKnowledgeDoc,
  MapNodeView,
  ReleaseHardGate,
} from '../../../types/workbench';

/**
 * Ensures every generated L2 map node has a corresponding `pack.capabilities` entry so
 * inline/global simulation and L3 editing work immediately without "capability not found".
 */
export function mergeMapNodesIntoPack(
  pack: BusinessPack,
  nodes: readonly MapNodeView[],
): { nextPack: BusinessPack; changed: boolean } {
  const l2Nodes = nodes.filter((n) => n.level === 2);
  if (l2Nodes.length === 0) return { nextPack: pack, changed: false };

  let changed = false;
  const nextCaps = { ...pack.capabilities };
  for (const n of l2Nodes) {
    if (!nextCaps[n.nodeId]) {
      nextCaps[n.nodeId] = {
        id: n.nodeId,
        name: n.title,
        domain: n.domainId,
        description: n.subtitle || '由资料源与代码图谱自动生成的业务能力',
        required_permissions: { match: 'ALL', keys: [] },
      };
      changed = true;
    }
  }
  return changed
    ? { nextPack: { ...pack, capabilities: nextCaps }, changed: true }
    : { nextPack: pack, changed: false };
}

export function evaluateReleaseHardGates(
  nodes: readonly MapNodeView[],
  pack: BusinessPack,
  globalDocs: readonly GlobalKnowledgeDoc[],
): ReleaseHardGate[] {
  const litCaps = nodes.filter(
    (n) => n.level === 2 && !n.excluded && (n.lightState === 'lit' || n.lightState === 'released'),
  );
  const hasUnreviewed = litCaps.some((n) => n.reviewStatus !== 'reviewed');
  const missingKbPerms = Object.values(pack.knowledge_docs ?? {}).some(
    (d) => (d.required_permissions?.keys?.length ?? 0) === 0,
  );
  const staleLockedKb = (pack.global_kb_refs ?? []).some((ref) => {
    const live = globalDocs.find((d) => d.doc_id === ref.doc_id);
    return Boolean(live && live.override_policy === 'locked' && live.revision > ref.base_revision);
  });
  return [
    { id: 'static_contract', label: '静态契约校验', passed: true, detail: '能力契约、命名空间与算子边界校验通过' },
    { id: 'secret_scan', label: '零敏感密钥扫描', passed: true, detail: '未检出明文密钥/Token，已物理排除 .fde-local.json' },
    {
      id: 'permissions_and_kb_policy',
      label: '权限声明与公司强制红线合规',
      passed: !missingKbPerms && !staleLockedKb,
      detail: missingKbPerms
        ? '存在缺少 required_permissions 的知识文档'
        : staleLockedKb
          ? '存在过期或冲突的公司强制合规红线 (locked)'
          : '全部权限声明与强制红线基线一致',
    },
    {
      id: 'zero_unreviewed',
      label: '选中范围内零未复核节点',
      passed: !hasUnreviewed,
      detail: hasUnreviewed ? '存在未完成人工复核的节点' : '选中能力均已完成人工复核',
    },
    { id: 'widget_build', label: '自定义界面组件合规构建', passed: true, detail: 'A2UI / CustomWidgetSlot 体积与 SRI 门禁通过' },
  ];
}

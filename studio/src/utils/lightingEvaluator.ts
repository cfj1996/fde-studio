/**
 * Deterministic 6-check capability lighting evaluator.
 * 1:1 aligned with specs/004-studio-map-workbench/data-model.md §4 and Rust map_db.rs.
 */

import type {
  BusinessPack,
  Capability,
  StepSpec,
} from '../types/packContract';
import type {
  GlobalKnowledgeDoc,
  LightingCheckItem,
  LightingEvaluationResult,
  LightState,
  ReviewStatus,
} from '../types/workbench';

export interface EvaluateLightingInput {
  pack: BusinessPack;
  capabilityId: string;
  capability?: Capability;
  domainId?: string | null;
  reviewStatus: ReviewStatus;
  excluded?: boolean;
  globalDocs?: GlobalKnowledgeDoc[];
  hasLockedKbConflict?: boolean;
}

function inspectPipelineSteps(
  steps: StepSpec[],
  pack: BusinessPack,
  inLoopOrPaginate: boolean,
  errors: string[],
): void {
  for (const step of steps) {
    if (step.op === 'call') {
      if (step.connector_id && step.endpoint_id) {
        const connector = pack.connectors?.[step.connector_id];
        const endpoint = connector?.endpoints?.[step.endpoint_id];
        if (!connector || !endpoint) {
          errors.push(`步骤 ${step.id} 引用了未声明端点 ${step.connector_id}.${step.endpoint_id}`);
        } else if (endpoint.kind === 'mutation') {
          if (inLoopOrPaginate) {
            errors.push(`步骤 ${step.id} 禁止在循环/分页内调用写接口 ${step.endpoint_id}`);
          }
          if ((step.retry ?? 0) > 0) {
            errors.push(`步骤 ${step.id} 禁止为写接口 ${step.endpoint_id} 配置重试`);
          }
        }
      } else if (step.pack_ref && step.export_id) {
        const hasRef = (pack.pack_refs ?? []).some(
          (r) => r.alias === step.pack_ref || r.pack_id === step.pack_ref,
        );
        if (!hasRef) {
          errors.push(`步骤 ${step.id} 引用了未声明跨包 ${step.pack_ref}`);
        }
      } else if (!step.call) {
        errors.push(`步骤 ${step.id} 缺少端点或跨包导出绑定`);
      }
    }

    const nextInLoop = inLoopOrPaginate || step.op === 'for_each' || step.op === 'paginate';
    if (step.steps?.length) {
      inspectPipelineSteps(step.steps, pack, nextInLoop, errors);
    }
    if (step.cases?.length) {
      for (const c of step.cases) {
        inspectPipelineSteps(c.steps ?? [], pack, nextInLoop, errors);
      }
    }
    if (step.default?.length) {
      inspectPipelineSteps(step.default, pack, nextInLoop, errors);
    }
  }
}

export function evaluateCapabilityLighting(
  input: EvaluateLightingInput,
): LightingEvaluationResult {
  const {
    pack,
    capabilityId,
    capability = pack.capabilities[capabilityId],
    domainId = capability?.domain,
    reviewStatus,
    excluded = false,
    globalDocs = [],
    hasLockedKbConflict = false,
  } = input;

  const namespace = pack.manifest.namespace?.trim() ?? '';
  const checks: LightingCheckItem[] = [];

  // 1. INVALID_ID_OR_DOMAIN
  const idValid = Boolean(namespace) && capabilityId.startsWith(`${namespace}.`);
  const domainValid = Boolean(domainId && domainId.trim().length > 0);
  const nameValid = Boolean(capability?.name && capability.name.trim().length > 0);
  const idDomainPassed = idValid && domainValid && nameValid;
  checks.push({
    code: 'INVALID_ID_OR_DOMAIN',
    passed: idDomainPassed,
    label: '命名空间与业务域规范',
    detail: idDomainPassed
      ? `标识 ${capabilityId} 符合命名空间 ${namespace}.* 且已归属域 ${domainId}`
      : [
          !idValid ? `能力 ID 必须以 "${namespace || '<namespace>'}." 开头` : '',
          !domainValid ? '未归属有效业务域' : '',
          !nameValid ? '能力名称不能为空' : '',
        ]
          .filter(Boolean)
          .join('；'),
    jumpSection: 'permissions',
  });

  // 2. MISSING_PERMISSIONS
  const permKeys = capability?.required_permissions?.keys?.filter((k) => k.trim().length > 0) ?? [];
  const permsPassed = permKeys.length > 0;
  checks.push({
    code: 'MISSING_PERMISSIONS',
    passed: permsPassed,
    label: '权限声明完备',
    detail: permsPassed
      ? `已声明 ${permKeys.length} 项必需权限`
      : '缺少 required_permissions.keys 权限声明（默认拒绝原则）',
    jumpSection: 'permissions',
  });

  // 3. PIPELINE_CONTRACT_ERROR
  const pipelineErrors: string[] = [];
  if (capability?.query_pipeline) {
    if (!capability.query_pipeline.timeout?.trim()) {
      pipelineErrors.push('query_pipeline.timeout 为必填项');
    }
    inspectPipelineSteps(capability.query_pipeline.steps ?? [], pack, false, pipelineErrors);
  }
  const pipelinePassed = pipelineErrors.length === 0;
  checks.push({
    code: 'PIPELINE_CONTRACT_ERROR',
    passed: pipelinePassed,
    label: '编排契约与算子安全',
    detail: pipelinePassed ? '所有编排步骤端点声明、超时与只读约束通过' : pipelineErrors.join('；'),
    jumpSection: 'pipeline',
  });

  // 4. WRITE_SAFETY_INCOMPLETE
  const writeErrors: string[] = [];
  const hasMultiWrite = (capability?.save_endpoints?.length ?? 0) > 1;
  const hasSave = Boolean(
    capability?.save_endpoint?.endpoint_id ||
      capability?.save_endpoint?.call ||
      (capability?.save_endpoints?.length ?? 0) > 0,
  );
  if (hasMultiWrite) {
    writeErrors.push('写能力必须严格单写（仅允许 1 个 save_endpoint）');
  }
  if (hasSave) {
    if (!capability?.readback_endpoint?.endpoint_id && !capability?.readback_endpoint?.call) {
      writeErrors.push('写能力必须强制绑定 readback_endpoint 回读接口');
    }
    if (!capability?.surface_id?.trim()) {
      writeErrors.push('写能力必须绑定托管确认界面 surface_id');
    }
  }
  const writePassed = writeErrors.length === 0;
  checks.push({
    code: 'WRITE_SAFETY_INCOMPLETE',
    passed: writePassed,
    label: '写操作安全闭环（单写 + 回读 + 托管页）',
    detail: writePassed
      ? hasSave
        ? '已满足单写、回读接口与托管确认页绑定要求'
        : '只读能力，无需写安全回读绑定'
      : writeErrors.join('；'),
    jumpSection: 'surface_guardrails',
  });

  // 5. LOCKED_GLOBAL_KB_VIOLATION
  const kbErrors: string[] = [];
  if (hasLockedKbConflict) {
    kbErrors.push('存在与公司强制合规红线冲突的本地规则');
  }
  const referencedGlobalDocIds = new Set<string>();
  for (const g of capability?.guardrails ?? []) {
    if (g.source_doc_ref?.startsWith('global://')) {
      const docId = g.source_doc_ref.slice('global://'.length).split('#')[0];
      if (docId) referencedGlobalDocIds.add(docId);
    }
  }
  for (const ref of pack.global_kb_refs ?? []) {
    const linked =
      !ref.linked_capabilities ||
      ref.linked_capabilities.length === 0 ||
      ref.linked_capabilities.includes(capabilityId) ||
      referencedGlobalDocIds.has(ref.doc_id);
    if (!linked) continue;

    const liveDoc = globalDocs.find((d) => d.doc_id === ref.doc_id);
    const isLocked = (liveDoc?.override_policy ?? ref.override_policy) === 'locked';
    if (isLocked && liveDoc && liveDoc.revision > ref.base_revision) {
      kbErrors.push(
        `公司强制红线「${liveDoc.title}」已升版至 rev.${liveDoc.revision}（当前基线 rev.${ref.base_revision}），需先同步核查`,
      );
    }
  }
  const kbPassed = kbErrors.length === 0;
  checks.push({
    code: 'LOCKED_GLOBAL_KB_VIOLATION',
    passed: kbPassed,
    label: '公司强制合规红线校验',
    detail: kbPassed ? '符合全部关联的公司强制合规红线' : kbErrors.join('；'),
    jumpSection: 'surface_guardrails',
  });

  // 6. UNREVIEWED_CHANGES
  const reviewPassed = reviewStatus === 'reviewed';
  checks.push({
    code: 'UNREVIEWED_CHANGES',
    passed: reviewPassed,
    label: '人工复核签字确认',
    detail: reviewPassed ? '已完成人工复核确认' : '存在待人工复核的生成或修改内容，需点击「标记已复核」',
    jumpSection: 'review',
  });

  const missing = checks.filter((c) => !c.passed);
  const canLight = !excluded && missing.length === 0;
  const recommendedState: LightState = excluded ? 'dark' : canLight ? 'lit' : 'warm';

  return {
    canLight,
    recommendedState,
    checks,
    missing,
  };
}

export function resolveNextLightState(
  previousState: LightState,
  evaluation: LightingEvaluationResult,
  excluded: boolean,
  preserveReleased: boolean,
): LightState {
  if (excluded) return 'dark';
  if (!evaluation.canLight) return 'warm';
  if (preserveReleased && previousState === 'released') return 'released';
  return 'lit';
}

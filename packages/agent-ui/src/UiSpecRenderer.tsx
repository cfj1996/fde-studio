import React, { useEffect, useMemo, useRef, useState } from "react";
import type { ChangePlanStatus, UiField, UiSpec } from "@fde/protocol";

export interface UiOption {
  label: string;
  value: string | number | boolean;
}

/**
 * Safely resolves a dot-separated binding path (e.g. "upstream.refund_options.max_amount"
 * or "readback.refund_id") against a context object.
 * Supports contexts both with and without the leading "upstream." / "readback." wrapper.
 */
export function resolveBindingPath(
  context: Record<string, unknown> | null | undefined,
  bindingPath: string,
): unknown {
  if (!context || !bindingPath) return undefined;

  const walk = (root: unknown, parts: string[]): unknown => {
    let cur: unknown = root;
    for (const part of parts) {
      if (cur === null || cur === undefined || typeof cur !== "object") {
        return undefined;
      }
      cur = (cur as Record<string, unknown>)[part];
    }
    return cur;
  };

  const parts = bindingPath.split(".");
  const direct = walk(context, parts);
  if (direct !== undefined) return direct;

  if ((parts[0] === "upstream" || parts[0] === "readback") && parts.length > 1) {
    return walk(context, parts.slice(1));
  }
  return undefined;
}

function normalizeOptions(raw: unknown): UiOption[] {
  if (!Array.isArray(raw)) return [];
  const result: UiOption[] = [];
  for (const item of raw) {
    if (typeof item === "string" || typeof item === "number" || typeof item === "boolean") {
      result.push({ label: String(item), value: item });
    } else if (item && typeof item === "object") {
      const rec = item as Record<string, unknown>;
      const value = rec.value ?? rec.code ?? rec.id;
      const label = rec.label ?? rec.name ?? value;
      if (
        (typeof value === "string" || typeof value === "number" || typeof value === "boolean") &&
        label !== undefined
      ) {
        result.push({ label: String(label), value });
      }
    }
  }
  return result;
}

function isFieldVisible(field: UiField, values: Record<string, unknown>): boolean {
  if (!field.visible_when) return true;
  return values[field.visible_when.field] === field.visible_when.equals;
}

function formatDisplayValue(val: unknown): string {
  if (val === null) return "null（未核实）";
  if (val === undefined || val === "") return "—";
  if (typeof val === "boolean") return val ? "是" : "否";
  if (typeof val === "object") return JSON.stringify(val);
  return String(val);
}

/* ============================================================================
 * 1. SeseForm — Declarative input form (no business API calls)
 * ============================================================================ */

export interface SeseFormProps {
  title: string;
  fields: UiField[];
  upstreamContext: Record<string, unknown>;
  initialValues?: Record<string, unknown>;
  isSubmitting?: boolean;
  onSubmitInput: (values: Record<string, unknown>) => void | Promise<void>;
}

export const SeseForm: React.FC<SeseFormProps> = ({
  title,
  fields,
  upstreamContext,
  initialValues,
  isSubmitting = false,
  onSubmitInput,
}) => {
  const [values, setValues] = useState<Record<string, unknown>>(() => {
    const init: Record<string, unknown> = { ...(initialValues ?? {}) };
    for (const field of fields) {
      if (init[field.id] === undefined) {
        if (field.type === "checkbox") {
          init[field.id] = false;
        } else if (field.type === "radio" && field.options && field.options.length > 0) {
          init[field.id] = field.options[0].value;
        }
      }
    }
    return init;
  });

  const [validationError, setValidationError] = useState<string | null>(null);

  // Reset form state when initialValues identity changes (e.g., switching scenarios)
  useEffect(() => {
    const next: Record<string, unknown> = { ...(initialValues ?? {}) };
    for (const field of fields) {
      if (next[field.id] === undefined) {
        if (field.type === "checkbox") {
          next[field.id] = false;
        } else if (field.type === "radio" && field.options && field.options.length > 0) {
          next[field.id] = field.options[0].value;
        }
      }
    }
    setValues(next);
    setValidationError(null);
  }, [fields, initialValues]);

  // Evaluate visible fields, resolved max_from / options_from, and null_policy blocks
  const fieldStates = useMemo(() => {
    return fields.map((field) => {
      const visible = isFieldVisible(field, values);
      const resolvedMaxRaw = field.max_from
        ? resolveBindingPath(upstreamContext, field.max_from)
        : undefined;
      const resolvedOptionsRaw = field.options_from
        ? resolveBindingPath(upstreamContext, field.options_from)
        : undefined;

      const options: UiOption[] = field.options_from
        ? normalizeOptions(resolvedOptionsRaw)
        : (field.options ?? []);

      const maxNumber =
        typeof resolvedMaxRaw === "number" && Number.isFinite(resolvedMaxRaw)
          ? resolvedMaxRaw
          : undefined;

      const hasNullBlock =
        visible &&
        field.null_policy === "block_with_alert" &&
        ((Boolean(field.max_from) && (resolvedMaxRaw === null || resolvedMaxRaw === undefined)) ||
          (Boolean(field.options_from) &&
            (resolvedOptionsRaw === null || resolvedOptionsRaw === undefined)));

      return {
        field,
        visible,
        options,
        maxNumber,
        resolvedMaxRaw,
        hasNullBlock,
      };
    });
  }, [fields, upstreamContext, values]);

  const blockedFields = fieldStates.filter((s) => s.hasNullBlock);
  const isBlockedByNullPolicy = blockedFields.length > 0;

  const setFieldValue = (id: string, val: unknown) => {
    setValues((prev) => ({ ...prev, [id]: val }));
    setValidationError(null);
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (isBlockedByNullPolicy || isSubmitting) return;

    const payload: Record<string, unknown> = {};
    for (const state of fieldStates) {
      if (!state.visible) continue;
      const { field, maxNumber } = state;
      const rawVal = values[field.id];

      if (field.required) {
        if (
          rawVal === undefined ||
          rawVal === null ||
          rawVal === "" ||
          (field.type === "number" && Number.isNaN(Number(rawVal)))
        ) {
          setValidationError(`请填写必填项：${field.label}`);
          return;
        }
      }

      if (field.type === "number" && rawVal !== undefined && rawVal !== "") {
        const num = Number(rawVal);
        if (!Number.isFinite(num)) {
          setValidationError(`${field.label} 必须为有效数字`);
          return;
        }
        if (field.min !== undefined && num < field.min) {
          setValidationError(`${field.label} 不能小于 ${field.min}`);
          return;
        }
        if (maxNumber !== undefined && num > maxNumber) {
          setValidationError(`${field.label} 不能超过服务端权威上限 ${maxNumber}`);
          return;
        }
        payload[field.id] = num;
      } else {
        payload[field.id] = rawVal;
      }
    }

    await onSubmitInput(payload);
  };

  return (
    <form className="ui-card sese-form" onSubmit={handleSubmit}>
      <div className="ui-card-header">
        <div>
          <span className="badge badge-info">SeseForm</span>
          <h3>{title}</h3>
        </div>
        <span className="muted-text">声明式表单 · 仅提交至审批中心</span>
      </div>

      {isBlockedByNullPolicy && (
        <div className="alert-banner alert-danger" role="alert">
          <strong>未核实/数据缺失，禁止提交</strong>
          <p>
            上游权威字段返回 <code>null</code> 或缺失（
            {blockedFields.map((b) => b.field.max_from ?? b.field.options_from).join(", ")}
            ）。按 <code>null_policy: block_with_alert</code> 规则，禁止将空值视为 0，请人工核查后再操作。
          </p>
        </div>
      )}

      {validationError && (
        <div className="alert-banner alert-warning" role="alert">
          {validationError}
        </div>
      )}

      <div className="form-fields">
        {fieldStates.map(({ field, visible, options, maxNumber, hasNullBlock }) => {
          if (!visible) return null;

          return (
            <div className="form-field" key={field.id}>
              <label className="field-label" htmlFor={`field-${field.id}`}>
                <span>
                  {field.label}
                  {field.required && <span className="required-star"> *</span>}
                </span>
                {field.max_from && (
                  <span className={`binding-pill ${hasNullBlock ? "binding-pill-error" : ""}`}>
                    上限来源: {field.max_from} ={" "}
                    {maxNumber !== undefined ? maxNumber : "null (未核实)"}
                  </span>
                )}
              </label>

              {field.type === "radio" && (
                <div className="radio-group" role="radiogroup" aria-label={field.label}>
                  {options.map((opt) => {
                    const checked = values[field.id] === opt.value;
                    return (
                      <label
                        key={String(opt.value)}
                        className={`radio-pill ${checked ? "radio-pill-active" : ""}`}
                      >
                        <input
                          type="radio"
                          name={field.id}
                          checked={checked}
                          onChange={() => setFieldValue(field.id, opt.value)}
                          disabled={isSubmitting}
                        />
                        <span>{opt.label}</span>
                      </label>
                    );
                  })}
                </div>
              )}

              {field.type === "number" && (
                <input
                  id={`field-${field.id}`}
                  className="text-input"
                  type="number"
                  step="0.01"
                  min={field.min}
                  max={maxNumber}
                  value={
                    values[field.id] === undefined || values[field.id] === null
                      ? ""
                      : String(values[field.id])
                  }
                  placeholder={
                    maxNumber !== undefined
                      ? `请输入金额（${field.min ?? 0} ~ ${maxNumber}）`
                      : "上游上限未核实"
                  }
                  disabled={isSubmitting || hasNullBlock}
                  onChange={(e) =>
                    setFieldValue(field.id, e.target.value === "" ? "" : Number(e.target.value))
                  }
                />
              )}

              {field.type === "select" && (
                <select
                  id={`field-${field.id}`}
                  className="text-input"
                  value={values[field.id] !== undefined ? String(values[field.id]) : ""}
                  disabled={isSubmitting || hasNullBlock}
                  onChange={(e) => setFieldValue(field.id, e.target.value)}
                >
                  <option value="">请选择...</option>
                  {options.map((opt) => (
                    <option key={String(opt.value)} value={String(opt.value)}>
                      {opt.label}
                    </option>
                  ))}
                </select>
              )}

              {field.type === "checkbox" && (
                <label className="checkbox-row">
                  <input
                    id={`field-${field.id}`}
                    type="checkbox"
                    checked={Boolean(values[field.id])}
                    disabled={isSubmitting}
                    onChange={(e) => setFieldValue(field.id, e.target.checked)}
                  />
                  <span>{field.label}</span>
                </label>
              )}

              {(field.type === "text" || field.type === "date" || field.type === "oss_media") && (
                <input
                  id={`field-${field.id}`}
                  className="text-input"
                  type={field.type === "date" ? "date" : "text"}
                  value={values[field.id] !== undefined ? String(values[field.id]) : ""}
                  disabled={isSubmitting}
                  onChange={(e) => setFieldValue(field.id, e.target.value)}
                />
              )}
            </div>
          );
        })}
      </div>

      <div className="card-actions">
        <button
          type="submit"
          className="btn btn-primary"
          disabled={isBlockedByNullPolicy || isSubmitting}
        >
          {isSubmitting ? "提交中..." : "提交并生成审批确认卡"}
        </button>
      </div>
    </form>
  );
};

/* ============================================================================
 * 2. ApprovalCard — Human-in-the-loop confirmation card (anti-double-click)
 * ============================================================================ */

export interface ApprovalCardMeta {
  change_id: string;
  module_id: string;
  module_version: string;
  contract_digest: string;
  snapshot_hash: string;
  site_id: string;
  actor_id: string;
  client_id?: string;
  idempotent?: boolean;
  expires_at?: string;
}

export interface ApprovalCardProps {
  title: string;
  diffFields: string[];
  riskNotice: string;
  beforeValues: Record<string, unknown>;
  proposedValues: Record<string, unknown>;
  meta: ApprovalCardMeta;
  isSubmitting?: boolean;
  onConfirm: () => void | Promise<void>;
  onReject: (reason: string) => void | Promise<void>;
}

export const ApprovalCard: React.FC<ApprovalCardProps> = ({
  title,
  diffFields,
  riskNotice,
  beforeValues,
  proposedValues,
  meta,
  isSubmitting = false,
  onConfirm,
  onReject,
}) => {
  const [rejectReason, setRejectReason] = useState("");
  const [localBusy, setLocalBusy] = useState(false);
  const submittedRef = useRef(false);

  const locked = isSubmitting || localBusy;

  const handleConfirm = async () => {
    if (locked || submittedRef.current) return;
    submittedRef.current = true;
    setLocalBusy(true);
    try {
      await onConfirm();
    } finally {
      setLocalBusy(false);
      submittedRef.current = false;
    }
  };

  const handleReject = async () => {
    if (locked || submittedRef.current) return;
    submittedRef.current = true;
    setLocalBusy(true);
    try {
      await onReject(rejectReason.trim() || "审批人主动驳回");
    } finally {
      setLocalBusy(false);
      submittedRef.current = false;
    }
  };

  return (
    <div className="ui-card approval-card">
      <div className="ui-card-header">
        <div>
          <span className="badge badge-warn">ApprovalCard</span>
          <h3>{title}</h3>
        </div>
        <span className={`badge ${meta.idempotent === false ? "badge-danger" : "badge-ok"}`}>
          {meta.idempotent === false ? "非幂等写入 · 最多一次" : "支持幂等"}
        </span>
      </div>

      <div className="meta-grid">
        <div className="meta-item">
          <span className="meta-key">审批单号</span>
          <code>{meta.change_id}</code>
        </div>
        <div className="meta-item">
          <span className="meta-key">门店 (site)</span>
          <code>{meta.site_id}</code>
        </div>
        <div className="meta-item">
          <span className="meta-key">操作人 (actor)</span>
          <code>{meta.actor_id}</code>
        </div>
        <div className="meta-item">
          <span className="meta-key">模块版本</span>
          <code>
            {meta.module_id}@{meta.module_version}
          </code>
        </div>
        <div className="meta-item">
          <span className="meta-key">契约摘要 (digest)</span>
          <code>{meta.contract_digest}</code>
        </div>
        <div className="meta-item">
          <span className="meta-key">快照哈希 (snapshot)</span>
          <code>{meta.snapshot_hash}</code>
        </div>
      </div>

      <div className="diff-table-wrap">
        <table className="diff-table">
          <thead>
            <tr>
              <th>字段</th>
              <th>变更前 / 上游快照</th>
              <th>本次拟提交值</th>
            </tr>
          </thead>
          <tbody>
            {diffFields.map((fieldKey) => {
              const beforeVal = beforeValues[fieldKey];
              const proposedVal = proposedValues[fieldKey];
              const changed = beforeVal !== proposedVal;
              return (
                <tr key={fieldKey} className={changed ? "diff-row-changed" : ""}>
                  <td>
                    <code>{fieldKey}</code>
                  </td>
                  <td className="muted-text">{formatDisplayValue(beforeVal)}</td>
                  <td>
                    <strong>{formatDisplayValue(proposedVal)}</strong>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>

      <div className="alert-banner alert-danger" role="alert">
        <strong>高风险提示（Risk Notice）</strong>
        <p>{riskNotice}</p>
      </div>

      <div className="reject-reason-row">
        <input
          type="text"
          className="text-input"
          placeholder="可选：填写驳回原因（仅点击驳回时使用）"
          value={rejectReason}
          disabled={locked}
          onChange={(e) => setRejectReason(e.target.value)}
        />
      </div>

      <div className="card-actions">
        <button
          type="button"
          className="btn btn-secondary"
          disabled={locked}
          onClick={handleReject}
        >
          {locked ? "处理中..." : "驳回变更"}
        </button>
        <button
          type="button"
          className="btn btn-danger"
          disabled={locked}
          onClick={handleConfirm}
        >
          {locked ? "执行中（防重复点击锁定）..." : "确认并执行写入"}
        </button>
      </div>
    </div>
  );
};

/* ============================================================================
 * 3. InfoCard — Authoritative readback & uncertain/manual_review warning card
 * ============================================================================ */

export interface InfoCardProps {
  title: string;
  status: ChangePlanStatus;
  truthBindings: string[];
  readback: Record<string, unknown> | null;
  rejectionReason?: string;
  changeId?: string;
}

export const InfoCard: React.FC<InfoCardProps> = ({
  title,
  status,
  truthBindings,
  readback,
  rejectionReason,
  changeId,
}) => {
  const isUncertainOrManual = status === "uncertain" || status === "manual_review";

  const statusBadgeClass =
    status === "applied"
      ? "badge-ok"
      : isUncertainOrManual
        ? "badge-danger"
        : "badge-warn";

  return (
    <div className="ui-card info-card">
      <div className="ui-card-header">
        <div>
          <span className="badge badge-info">InfoCard</span>
          <h3>{title}</h3>
        </div>
        <span className={`badge ${statusBadgeClass}`}>{status}</span>
      </div>

      {isUncertainOrManual && (
        <div className="alert-banner alert-danger" role="alert">
          <strong>写入超时/人工处置中，禁止重试</strong>
          <p>
            当前审批单{changeId ? `（${changeId}）` : ""}状态为 <code>{status}</code>
            。业务对象已加锁，严禁重复提交写请求，请由 FDE 或业务负责人通过回读接口人工对账处置。
          </p>
        </div>
      )}

      {status === "rejected" && (
        <div className="alert-banner alert-warning" role="alert">
          <strong>变更已驳回 / 未执行</strong>
          <p>{rejectionReason ?? "该审批单已被驳回或未通过执行前校验。"}</p>
        </div>
      )}

      <div className="truth-grid">
        {truthBindings.map((binding) => {
          const val = resolveBindingPath(readback, binding);
          return (
            <div className="truth-item" key={binding}>
              <span className="meta-key">{binding}</span>
              <span className="truth-value">{formatDisplayValue(val)}</span>
            </div>
          );
        })}
      </div>
    </div>
  );
};

/* ============================================================================
 * Unified UiSpecRenderer — switches view strictly by ChangePlanStatus
 * ============================================================================ */

export interface UiSpecRendererProps {
  spec: UiSpec;
  status: ChangePlanStatus;
  upstreamContext: Record<string, unknown>;
  argumentsData: Record<string, unknown>;
  beforeValues?: Record<string, unknown>;
  readback?: Record<string, unknown> | null;
  rejectionReason?: string;
  meta: ApprovalCardMeta;
  isSubmitting?: boolean;
  onSubmitInput: (values: Record<string, unknown>) => void | Promise<void>;
  onConfirm: () => void | Promise<void>;
  onReject: (reason: string) => void | Promise<void>;
}

export const UiSpecRenderer: React.FC<UiSpecRendererProps> = ({
  spec,
  status,
  upstreamContext,
  argumentsData,
  beforeValues = {},
  readback = null,
  rejectionReason,
  meta,
  isSubmitting = false,
  onSubmitInput,
  onConfirm,
  onReject,
}) => {
  if (status === "awaiting_input" && spec.views.input_form) {
    return (
      <SeseForm
        title={spec.views.input_form.title}
        fields={spec.views.input_form.fields}
        upstreamContext={upstreamContext}
        initialValues={argumentsData}
        isSubmitting={isSubmitting}
        onSubmitInput={onSubmitInput}
      />
    );
  }

  if (status === "awaiting_approval" && spec.views.approval_card) {
    return (
      <ApprovalCard
        title={spec.views.approval_card.title}
        diffFields={spec.views.approval_card.diff_fields}
        riskNotice={spec.views.approval_card.risk_notice}
        beforeValues={beforeValues}
        proposedValues={argumentsData}
        meta={meta}
        isSubmitting={isSubmitting}
        onConfirm={onConfirm}
        onReject={onReject}
      />
    );
  }

  if (spec.views.result_card) {
    return (
      <InfoCard
        title={spec.views.result_card.title}
        status={status}
        truthBindings={spec.views.result_card.truth_bindings}
        readback={readback}
        rejectionReason={rejectionReason}
        changeId={meta.change_id}
      />
    );
  }

  return (
    <div className="ui-card">
      <p className="muted-text">当前状态 {status} 无匹配的声明式视图。</p>
    </div>
  );
};

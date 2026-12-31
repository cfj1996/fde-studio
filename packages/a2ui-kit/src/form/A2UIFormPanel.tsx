import React, { useState } from 'react';
import { isSafeLegacyPageUrl } from '../security/safeUrl';
import type {
  A2UIForm,
  A2UIRuntimeCallbacks,
  DraftRowPatch,
} from '../types';
import { A2UIFieldRenderer } from './A2UIFieldRenderer';
import { LayoutGroupRenderer } from './LayoutGroupRenderer';
import { useDraftPatchQueue } from './useDraftPatchQueue';

export interface A2UIFormPanelProps extends A2UIRuntimeCallbacks {
  form: A2UIForm;
  busy?: boolean;
  debounceMs?: number;
  onPatchDraft: (
    expectedRevision: number,
    sectionAspect: string,
    values: Record<string, unknown>,
  ) => Promise<number | void> | number | void;
  onPatchRows?: (
    expectedRevision: number,
    patches: DraftRowPatch[],
  ) => Promise<number | void> | number | void;
  onFinishDraft: () => Promise<void> | void;
  onCancel?: () => void;
}

export const A2UIFormPanel: React.FC<A2UIFormPanelProps> = ({
  form,
  busy = false,
  debounceMs = 250,
  onPatchDraft,
  onPatchRows,
  onFinishDraft,
  onCancel,
  onQueryValueSet,
  onUploadMedia,
  onOpenLegacyPage,
}) => {
  const [finishing, setFinishing] = useState(false);

  const queue = useDraftPatchQueue({
    form,
    debounceMs,
    onPatch: onPatchDraft,
    onPatchRows,
  });

  const totalMissing = form.sections.reduce((acc, s) => acc + (s.missing?.length ?? 0), 0);
  const totalRuleErrors = form.sections.reduce((acc, s) => acc + (s.rule_errors?.length ?? 0), 0);

  const handleFinishClick = async () => {
    setFinishing(true);
    try {
      await queue.flushNow();
      await onFinishDraft();
    } finally {
      setFinishing(false);
    }
  };

  return (
    <div
      className={`a2ui-form-panel a2ui-surface-${form.preferred_surface || 'inline_card'}`}
      data-testid="a2ui-form-panel"
      data-surface={form.preferred_surface}
    >
      <div className="a2ui-form-header">
        <div>
          <span className="a2ui-badge">v{form.revision}</span>
          {queue.syncing && <span className="a2ui-sync-hint">正在同步草稿…</span>}
          {!queue.syncing && queue.pendingCount > 0 && (
            <span className="a2ui-sync-hint">待保存 {queue.pendingCount} 项更改</span>
          )}
        </div>
        {onCancel && (
          <button type="button" className="a2ui-btn-link" onClick={onCancel}>
            收起表单
          </button>
        )}
      </div>

      {queue.syncError && (
        <div className="a2ui-banner a2ui-banner-danger" role="alert">
          草稿同步失败：{queue.syncError}
        </div>
      )}

      {form.sections.map((section) => (
        <section
          key={`${section.op_id}-${section.aspect}`}
          className="a2ui-section"
          data-aspect={section.aspect}
        >
          <div className="a2ui-section-header">
            <h4 className="a2ui-section-title">{section.title}</h4>
            {section.missing.length > 0 && (
              <span className="a2ui-badge a2ui-badge-warn">
                待补齐 {section.missing.length} 项必填
              </span>
            )}
          </div>

          {section.rule_errors.length > 0 && (
            <div className="a2ui-banner a2ui-banner-danger" role="alert">
              {section.rule_errors.map((err) => (
                <div key={err.rule_id}>{err.message}</div>
              ))}
            </div>
          )}

          <LayoutGroupRenderer
            layout={section.layout}
            fields={section.fields}
            renderField={(field) => (
              <A2UIFieldRenderer
                key={field.name}
                field={field}
                sectionAspect={section.aspect}
                value={queue.getValue(section.aspect, field.name, field.value)}
                sectionValues={queue.getSectionValues(section.aspect)}
                disabled={busy || finishing}
                onChange={(val, imm) =>
                  queue.enqueueFieldChange(section.aspect, field.name, val, imm)
                }
                onPatchRow={onPatchRows ? (patch) => queue.enqueueRowPatch(patch) : undefined}
                onQueryValueSet={onQueryValueSet}
                onUploadMedia={onUploadMedia}
              />
            )}
          />

          {section.legacy_pages && section.legacy_pages.length > 0 && (
            <div className="a2ui-legacy-pages">
              <div className="a2ui-legacy-title">如需更多高级配置，可前往原业务系统页面：</div>
              <div className="a2ui-legacy-links">
                {section.legacy_pages.map((page) => {
                  const safe = isSafeLegacyPageUrl(page.path);
                  if (!safe) return null;
                  return (
                    <a
                      key={page.id}
                      href={page.path}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="a2ui-legacy-link"
                      onClick={(e) => {
                        if (onOpenLegacyPage) {
                          e.preventDefault();
                          onOpenLegacyPage(page);
                        }
                      }}
                    >
                      {page.title} ↗
                    </a>
                  );
                })}
              </div>
            </div>
          )}
        </section>
      ))}

      <div className="a2ui-form-footer">
        <div className="a2ui-footer-status">
          {totalMissing > 0
            ? `还有 ${totalMissing} 个必填项待完成`
            : totalRuleErrors > 0
              ? `存在 ${totalRuleErrors} 条业务规则校验未通过`
              : '表单已就绪，点击下方按钮生成确认差异卡'}
        </div>
        <button
          type="button"
          className="a2ui-btn-primary"
          disabled={busy || finishing || totalRuleErrors > 0}
          onClick={() => void handleFinishClick()}
        >
          {finishing ? '正在生成确认卡…' : '完成填写'}
        </button>
      </div>
    </div>
  );
};

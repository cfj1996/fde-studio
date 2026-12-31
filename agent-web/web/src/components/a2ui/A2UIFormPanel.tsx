import { useEffect, useState } from 'react';
import { AlertTriangle, CheckCircle2, ExternalLink, Layers, X } from 'lucide-react';
import type {
  A2UIForm,
  A2UISection,
  MediaUploadHandler,
  RemoteOptionFetcher,
} from '../../api/bizSessionTypes';
import { A2UIFieldRenderer } from './A2UIFieldRenderer';

export interface A2UIFormPanelProps {
  form: A2UIForm;
  onPatchDraft: (sectionAspect: string, values: Record<string, unknown>, expectedRevision: number) => void | Promise<void>;
  onFinishDraft: () => void | Promise<void>;
  mobileMode?: boolean;
  submitting?: boolean;
  onUploadMedia?: MediaUploadHandler;
  onSearchRemote?: RemoteOptionFetcher;
  onClose?: () => void;
}

function useResolvedMobileMode(override?: boolean): boolean {
  const [narrow, setNarrow] = useState(() => (typeof window !== 'undefined' ? window.innerWidth <= 768 : false));

  useEffect(() => {
    if (override !== undefined || typeof window === 'undefined') return;
    const onResize = () => setNarrow(window.innerWidth <= 768);
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, [override]);

  return override ?? narrow;
}

function SectionRuleErrorsAndLinks({ section, mobileMode }: { section: A2UISection; mobileMode: boolean }) {
  return (
    <>
      {section.rule_errors.length > 0 && (
        <div className="a2ui-rule-errors" role="alert">
          <div className="a2ui-rule-errors-title">
            <AlertTriangle size={14} aria-hidden="true" />
            <span>校验未通过（{section.rule_errors.length}）</span>
          </div>
          <ul>
            {section.rule_errors.map((err) => (
              <li key={`${err.rule_id}-${err.message}`}>
                <strong>{err.rule_id}</strong>: {err.message}
              </li>
            ))}
          </ul>
        </div>
      )}
      {section.legacy_pages && section.legacy_pages.length > 0 && (
        <div className="a2ui-legacy-links">
          {section.legacy_pages.map((page) => (
            <a key={page.id} href={page.path} target="_blank" rel="noopener noreferrer" className="a2ui-legacy-link">
              <ExternalLink size={13} aria-hidden="true" />
              <span>{page.title}</span>
              {mobileMode && page.mobile_hint && <small>（{page.mobile_hint}）</small>}
            </a>
          ))}
        </div>
      )}
    </>
  );
}

interface SectionBlockProps {
  section: A2UISection;
  index: number;
  revision: number;
  mobileMode: boolean;
  onPatchDraft: A2UIFormPanelProps['onPatchDraft'];
  onUploadMedia?: MediaUploadHandler;
  onSearchRemote?: RemoteOptionFetcher;
}

function A2UISectionBlock({
  section, index, revision, mobileMode, onPatchDraft, onUploadMedia, onSearchRemote,
}: SectionBlockProps) {
  const handleFieldChange = (fieldName: string, nextValue: unknown) => {
    void onPatchDraft(section.aspect, { [fieldName]: nextValue }, revision);
  };

  return (
    <section className="a2ui-section" data-section-aspect={section.aspect}>
      {index > 0 && <hr className="a2ui-section-divider" />}
      <header className="a2ui-section-header">
        <div className="a2ui-section-title-row">
          <h4 className="a2ui-section-title">{section.title}</h4>
          <span className="a2ui-section-aspect">{section.aspect}</span>
        </div>
        {section.missing.length > 0 && <span className="a2ui-missing-badge">待补 {section.missing.length} 项</span>}
      </header>
      <div className="a2ui-section-fields">
        {section.fields.map((field) => (
          <A2UIFieldRenderer
            key={`${section.aspect}.${field.name}`}
            field={field}
            value={field.value}
            onChange={handleFieldChange}
            mobileMode={mobileMode}
            onUploadMedia={onUploadMedia}
            onSearchRemote={onSearchRemote}
          />
        ))}
      </div>
      <SectionRuleErrorsAndLinks section={section} mobileMode={mobileMode} />
    </section>
  );
}

/**
 * D26 Redline Form Panel:
 * Composes 1..N sections into a single unified draft form.
 * Strictly emits ONLY `onPatchDraft` and `onFinishDraft` — NEVER directly invokes write/execute APIs.
 */
export function A2UIFormPanel({
  form, onPatchDraft, onFinishDraft, mobileMode, submitting = false, onUploadMedia, onSearchRemote, onClose,
}: A2UIFormPanelProps) {
  const resolvedMobile = useResolvedMobileMode(mobileMode);
  const totalRuleErrors = form.sections.reduce((acc, s) => acc + s.rule_errors.length, 0);
  const isMultiSection = form.sections.length > 1;

  return (
    <aside className={`a2ui-form-panel${resolvedMobile ? ' is-mobile' : ''}`} data-testid="a2ui-form-panel">
      <header className="a2ui-panel-header">
        <div className="a2ui-panel-title-group">
          <div className="a2ui-panel-title">
            <Layers size={16} aria-hidden="true" />
            <span>{isMultiSection ? `复合表单（${form.sections.length} 模块）` : (form.sections[0]?.title ?? '草稿表单')}</span>
          </div>
          <div className="a2ui-panel-meta">
            <span>草稿 {form.draft_id}</span>
            <span className="a2ui-revision-pill">v{form.revision}</span>
          </div>
        </div>
        {onClose && (
          <button type="button" className="a2ui-icon-btn" aria-label="关闭表单面板" onClick={onClose}>
            <X size={16} />
          </button>
        )}
      </header>
      <div className="a2ui-panel-body">
        {form.sections.map((section, idx) => (
          <A2UISectionBlock
            key={`${section.op_id}-${section.aspect}`}
            section={section}
            index={idx}
            revision={form.revision}
            mobileMode={resolvedMobile}
            onPatchDraft={onPatchDraft}
            onUploadMedia={onUploadMedia}
            onSearchRemote={onSearchRemote}
          />
        ))}
      </div>
      <footer className="a2ui-panel-footer">
        <div className="a2ui-footer-hint">
          {totalRuleErrors > 0 ? `存在 ${totalRuleErrors} 条业务规则校验提示，建议修正后再确认` : '提交仅生成会话差异确认卡，绝不直接写入业务系统'}
        </div>
        <button type="button" className="a2ui-finish-btn" disabled={submitting} onClick={() => void onFinishDraft()}>
          <CheckCircle2 size={15} aria-hidden="true" />
          <span>完成填写</span>
        </button>
      </footer>
    </aside>
  );
}

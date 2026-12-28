import React from 'react';
import type { GlobalKBOverridePolicy } from '../../types/packContract';

export interface KnowledgeDocEditorProps {
  docId: string;
  title: string;
  category: string;
  overridePolicy: GlobalKBOverridePolicy;
  content: string;
  permKeysText: string;
  dataScopesText: string;
  changeNote: string;
  isAdmin: boolean;
  isOffline: boolean;
  errorMessage: string | null;
  statusMessage: string | null;
  onDocIdChange: (v: string) => void;
  onTitleChange: (v: string) => void;
  onCategoryChange: (v: string) => void;
  onOverridePolicyChange: (v: GlobalKBOverridePolicy) => void;
  onContentChange: (v: string) => void;
  onPermKeysChange: (v: string) => void;
  onDataScopesChange: (v: string) => void;
  onChangeNoteChange: (v: string) => void;
  onSubmitDraft: () => void;
  onDirectPublish?: () => void;
}

export const KnowledgeDocEditor: React.FC<KnowledgeDocEditorProps> = ({
  docId,
  title,
  category,
  overridePolicy,
  content,
  permKeysText,
  dataScopesText,
  changeNote,
  isAdmin,
  isOffline,
  errorMessage,
  statusMessage,
  onDocIdChange,
  onTitleChange,
  onCategoryChange,
  onOverridePolicyChange,
  onContentChange,
  onPermKeysChange,
  onDataScopesChange,
  onChangeNoteChange,
  onSubmitDraft,
  onDirectPublish,
}) => (
  <section className="card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
    <div className="form-grid-2">
      <label>
        <span>文档 ID *</span>
        <input
          type="text"
          className="mono"
          data-testid="kb-doc-id-input"
          value={docId}
          onChange={(e) => onDocIdChange(e.target.value)}
        />
      </label>
      <label>
        <span>文档标题 *</span>
        <input
          type="text"
          data-testid="kb-doc-title-input"
          value={title}
          onChange={(e) => onTitleChange(e.target.value)}
        />
      </label>
    </div>

    <div className="form-grid-2">
      <label>
        <span>知识分类</span>
        <select
          data-testid="kb-doc-category-select"
          value={category}
          onChange={(e) => onCategoryChange(e.target.value)}
        >
          <option value="compliance">合规红线 (compliance)</option>
          <option value="terminology">业务术语 (terminology)</option>
          <option value="workflow">通用流程 (workflow)</option>
          <option value="general">其他规范 (general)</option>
        </select>
      </label>
      <label>
        <span>覆盖策略（合规红线管控）</span>
        <select
          data-testid="kb-override-policy-select"
          value={overridePolicy}
          onChange={(e) => onOverridePolicyChange(e.target.value as GlobalKBOverridePolicy)}
        >
          <option value="locked">强制红线（locked · 项目不可绕过）</option>
          <option value="overridable">默认指引（overridable · 允许项目补充）</option>
        </select>
      </label>
    </div>

    <div className="form-grid-2">
      <label>
        <span>必需访问权限 keys（逗号分隔，必填）*</span>
        <input
          type="text"
          className="mono"
          data-testid="kb-permissions-input"
          value={permKeysText}
          onChange={(e) => onPermKeysChange(e.target.value)}
          placeholder="order:refund, finance:read"
        />
      </label>
      <label>
        <span>数据范围 data_scopes（逗号分隔）</span>
        <input
          type="text"
          className="mono"
          data-testid="kb-data-scopes-input"
          value={dataScopesText}
          onChange={(e) => onDataScopesChange(e.target.value)}
          placeholder="store_ids, region_ids"
        />
      </label>
    </div>

    <label>
      <span>Markdown 规则正文</span>
      <textarea
        rows={9}
        className="mono"
        data-testid="kb-content-textarea"
        value={content}
        onChange={(e) => onContentChange(e.target.value)}
      />
    </label>

    <label>
      <span>变更说明</span>
      <input
        type="text"
        data-testid="kb-change-note-input"
        placeholder="简述本次新增或修订的合规条款"
        value={changeNote}
        onChange={(e) => onChangeNoteChange(e.target.value)}
      />
    </label>

    {errorMessage && (
      <div className="notice-danger" role="alert" data-testid="kb-form-error">
        {errorMessage}
      </div>
    )}
    {statusMessage && (
      <div className="notice-ok" data-testid="kb-status-message">
        {statusMessage}
      </div>
    )}

    <div className="button-strip" style={{ justifyContent: 'flex-end' }}>
      <button
        type="button"
        className={isAdmin ? 'btn-secondary' : ''}
        data-testid="kb-submit-draft-btn"
        disabled={isOffline}
        onClick={onSubmitDraft}
      >
        提交草稿待审核
      </button>

      {isAdmin && onDirectPublish && (
        <button
          type="button"
          data-testid="kb-direct-publish-btn"
          disabled={isOffline}
          onClick={onDirectPublish}
        >
          定版发布 / 热更生效
        </button>
      )}
    </div>
  </section>
);

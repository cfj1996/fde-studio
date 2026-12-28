import React, { useState } from 'react';
import { BENCHMARK_TEMPLATES } from '../../data/benchmarkTemplates';
import { NAMESPACE_PATTERN } from '../../ipc/studioEngineBridge';
import type { CreateProjectInput } from '../../types/workbench';

export interface CreateProjectModalProps {
  open: boolean;
  tenantId: string;
  tenantName: string;
  onClose: () => void;
  onCreate: (input: CreateProjectInput) => Promise<void> | void;
}

export function deriveNamespaceFromName(rawName: string): string {
  const ascii = rawName
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '');
  if (ascii && /^[a-z]/.test(ascii)) {
    return ascii.slice(0, 32);
  }
  return ascii ? `p-${ascii.slice(0, 28)}` : 'biz-pack';
}

export const CreateProjectModal: React.FC<CreateProjectModalProps> = ({
  open,
  tenantId,
  tenantName,
  onClose,
  onCreate,
}) => {
  const [name, setName] = useState('');
  const [namespace, setNamespace] = useState('');
  const [namespaceTouched, setNamespaceTouched] = useState(false);
  const [packDir, setPackDir] = useState('./packs/new-project');
  const [dirTouched, setDirTouched] = useState(false);
  const [mode, setMode] = useState<'blank' | 'template'>('blank');
  const [templateId, setTemplateId] = useState<string>(BENCHMARK_TEMPLATES[0].id);
  const [description, setDescription] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  if (!open) return null;

  const handleNameChange = (val: string) => {
    setName(val);
    if (!namespaceTouched) {
      const derived = deriveNamespaceFromName(val);
      setNamespace(derived);
      if (!dirTouched) {
        setPackDir(`./packs/${derived}`);
      }
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmedName = name.trim();
    const trimmedNs = namespace.trim();
    const trimmedDir = packDir.trim();

    if (!trimmedName) {
      setError('请填写项目名称');
      return;
    }
    if (!NAMESPACE_PATTERN.test(trimmedNs)) {
      setError('命名空间必须以小写字母开头，仅含小写字母、数字、- 或 _');
      return;
    }
    if (!trimmedDir || trimmedDir.includes('..')) {
      setError('请填写合法的本地保存目录（不可包含 ..）');
      return;
    }

    setError(null);
    setSubmitting(true);
    try {
      await onCreate({
        tenantId,
        name: trimmedName,
        namespace: trimmedNs,
        packDir: trimmedDir,
        templateId: mode === 'template' ? templateId : undefined,
        description: description.trim() || undefined,
      });
      setName('');
      setNamespace('');
      setNamespaceTouched(false);
      setDirTouched(false);
      setDescription('');
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="新增项目"
      data-testid="create-project-modal"
    >
      <div className="modal-panel" style={{ maxWidth: 580 }}>
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 18 }}>新增能力地图项目</h2>
            <div className="small muted">归属公司：{tenantName}（1 项目 = 1 张全景能力地图 = 1 个能力包）</div>
          </div>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="create-project-close-btn"
            onClick={onClose}
          >
            关闭
          </button>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <label>
            <span>项目名称 *</span>
            <input
              type="text"
              data-testid="create-project-name-input"
              placeholder="例如：商城售后与履约系统"
              value={name}
              onChange={(e) => handleNameChange(e.target.value)}
            />
          </label>

          <div className="form-grid-2">
            <label>
              <span>能力命名空间（Namespace）*</span>
              <input
                type="text"
                className="mono"
                data-testid="create-project-namespace-input"
                placeholder="mall"
                value={namespace}
                onChange={(e) => {
                  setNamespaceTouched(true);
                  setNamespace(e.target.value);
                }}
              />
            </label>

            <label>
              <span>本地工作区目录 *</span>
              <input
                type="text"
                className="mono"
                data-testid="create-project-dir-input"
                value={packDir}
                onChange={(e) => {
                  setDirTouched(true);
                  setPackDir(e.target.value);
                }}
              />
            </label>
          </div>

          <label>
            <span>项目简介（可选）</span>
            <input
              type="text"
              data-testid="create-project-desc-input"
              placeholder="覆盖核心业务域与能力范围说明"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </label>

          <div className="sub-card">
            <div className="small muted" style={{ marginBottom: 8 }}>
              初始化方式
            </div>
            <div className="button-strip">
              <button
                type="button"
                data-testid="create-mode-blank-btn"
                className={mode === 'blank' ? 'btn-sm' : 'btn-secondary btn-sm'}
                onClick={() => setMode('blank')}
              >
                从空白地图开始
              </button>
              <button
                type="button"
                data-testid="create-mode-template-btn"
                className={mode === 'template' ? 'btn-sm' : 'btn-secondary btn-sm'}
                onClick={() => setMode('template')}
              >
                从标杆模板初始化
              </button>
            </div>

            {mode === 'template' && (
              <label className="top-gap">
                <span>选择标杆模板</span>
                <select
                  data-testid="create-template-select"
                  value={templateId}
                  onChange={(e) => setTemplateId(e.target.value)}
                >
                  {BENCHMARK_TEMPLATES.map((tpl) => (
                    <option key={tpl.id} value={tpl.id}>
                      {tpl.zhName} ({tpl.packId})
                    </option>
                  ))}
                </select>
              </label>
            )}
          </div>

          {error && (
            <div className="notice-danger" role="alert" data-testid="create-project-error">
              {error}
            </div>
          )}

          <div className="button-strip" style={{ justifyContent: 'flex-end' }}>
            <button type="button" className="btn-secondary" onClick={onClose}>
              取消
            </button>
            <button type="submit" data-testid="create-project-submit-btn" disabled={submitting}>
              {submitting ? '初始化中...' : '创建并进入全屏地图'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};

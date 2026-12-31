import { useMemo, useState } from 'react';
import {
  A2UIFormPanel,
  A2UIViewRenderer,
  getCatalogComponentsByCategory,
  type A2UIField,
  type A2UIForm,
  type A2UIView,
} from '@fde/a2ui-kit';
import '@fde/a2ui-kit/styles.css';
import type {
  BizObjectDraft,
  BizOperationDraft,
  BizUISectionDraft,
  BizUIViewDraft,
} from '../bizPackStudioTypes';
import { IconCode, IconMessage, IconMonitor, IconPhone } from './StudioIcons';

export interface UiDesignerPaneProps {
  object: BizObjectDraft;
  operations: BizOperationDraft[];
  uiSections: BizUISectionDraft[];
  uiViews: BizUIViewDraft[];
  onSaveUISection?: (section: BizUISectionDraft) => void | Promise<void>;
  onSaveUIView?: (view: BizUIViewDraft) => void | Promise<void>;
}

type DesignerKind = 'ui_section' | 'ui_view';
type PreviewViewport = 'desktop' | 'mobile' | 'degraded';

const INPUT_WIDGETS = [
  ...getCatalogComponentsByCategory('input'),
  ...getCatalogComponentsByCategory('composite_input'),
];

const VIEW_BLOCKS = getCatalogComponentsByCategory('view');

function inferDefaultWidget(fieldType: string): string {
  switch (fieldType.toLowerCase()) {
    case 'money':
    case 'decimal':
      return 'decimal_input';
    case 'integer':
    case 'number':
      return 'number_input';
    case 'boolean':
      return 'switch';
    case 'array':
      return 'record_list';
    default:
      return 'text_input';
  }
}

export function UiDesignerPane({
  object,
  operations,
  uiSections,
  uiViews,
  onSaveUISection,
  onSaveUIView,
}: UiDesignerPaneProps) {
  const [kind, setKind] = useState<DesignerKind>('ui_section');
  const [viewport, setViewport] = useState<PreviewViewport>('desktop');
  const [showYaml, setShowYaml] = useState(false);
  const [selectedOpId, setSelectedOpId] = useState<string>(operations[0]?.id ?? `${object.id}.create`);
  const [surface, setSurface] = useState<string>(
    uiSections.find((s) => s.forOperation === selectedOpId)?.preferredSurface ?? 'side_panel',
  );
  const [widgetMap, setWidgetMap] = useState<Record<string, string>>(() => {
    const out: Record<string, string> = {};
    for (const f of object.fields) out[f.name] = inferDefaultWidget(f.type);
    return out;
  });
  const [viewBlockTypes, setViewBlockTypes] = useState<string[]>(['kpi_grid', 'chart', 'data_table']);
  const [savedNotice, setSavedNotice] = useState<string | null>(null);

  const previewForm: A2UIForm = useMemo(() => {
    const fields: A2UIField[] = object.fields.map((f) => {
      const widget = widgetMap[f.name] ?? inferDefaultWidget(f.type);
      const base: A2UIField = {
        name: f.name,
        label: f.title || f.name,
        type: f.type,
        widget,
        required: Boolean(f.required),
        value: widget === 'record_list' ? [{ _row_id: 'r_1', item: '示例明细', qty: 1 }] : '',
      };
      if (widget === 'record_list') {
        base.record_columns = [
          { name: 'item', label: '明细项', type: 'string', widget: 'text_input', required: true },
          { name: 'qty', label: '数量', type: 'integer', widget: 'number_input' },
          {
            name: 'details',
            label: '扩展子项',
            nested_mode: 'sub_drawer',
            sub_columns: [{ name: 'note', label: '备注', type: 'string' }],
          },
        ];
      }
      return base;
    });
    return {
      draft_id: 'preview_draft',
      revision: 1,
      preferred_surface: surface,
      submit_action: 'finish_draft',
      sections: [
        {
          op_id: selectedOpId,
          aspect: 'default',
          title: `${object.title} · 表单设计预览`,
          preferred_surface: surface,
          fields,
          missing: [],
          rule_errors: [],
        },
      ],
    };
  }, [object, selectedOpId, surface, widgetMap]);

  const previewView: A2UIView = useMemo(
    () => ({
      view_id: `${object.id}.view`,
      title: `${object.title} · 只读视图预览`,
      preferred_surface: surface,
      blocks: viewBlockTypes.map((bt, idx) => ({
        id: `blk_${idx}_${bt}`,
        type: bt,
        title: `${bt} 示例块`,
        chart_type: bt === 'chart' ? 'bar' : undefined,
        x_field: bt === 'chart' ? 'day' : undefined,
        y_fields: bt === 'chart' ? [{ field: 'val', label: '指标' }] : undefined,
        items:
          bt === 'kpi_grid'
            ? [{ label: '总记录数', value: '128', delta: '+8%' }]
            : bt === 'choice_cards'
              ? [{ id: 'c1', title: '方案 A', subtitle: '低成本优先', badge: '推荐' }]
              : undefined,
        rows:
          bt === 'chart'
            ? [
                { day: '周一', val: 42 },
                { day: '周二', val: 68 },
              ]
            : bt === 'data_table'
              ? [{ id: 'ROW-1', name: object.title, status: '正常' }]
              : undefined,
        content: bt === 'markdown_block' || bt === 'alert_banner' ? '声明式只读内容预览' : undefined,
      })),
    }),
    [object, surface, viewBlockTypes],
  );

  const sectionDraft: BizUISectionDraft = useMemo(() => {
    const fieldsOverride: Record<string, Record<string, unknown>> = {};
    for (const f of object.fields) {
      const w = widgetMap[f.name] ?? inferDefaultWidget(f.type);
      fieldsOverride[f.name] = w === 'record_list'
        ? {
            widget: 'record_list',
            nested_mode: 'sub_drawer',
            record_columns: [
              { name: 'item', label: '明细项', type: 'string', widget: 'text_input' },
              { name: 'qty', label: '数量', type: 'integer', widget: 'number_input' },
            ],
          }
        : { widget: w };
    }
    return {
      id: `ui.${selectedOpId}`,
      forOperation: selectedOpId,
      extends: 'auto',
      title: `${object.title}表单`,
      preferredSurface: surface,
      overrides: { fields: fieldsOverride },
    };
  }, [object, selectedOpId, surface, widgetMap]);

  const viewDraft: BizUIViewDraft = useMemo(
    () => ({
      id: `view.${selectedOpId}`,
      forOperation: selectedOpId,
      title: `${object.title}视图`,
      preferredSurface: surface,
      blocks: previewView.blocks.map((b) => ({
        id: b.id,
        type: b.type,
        title: b.title,
        ...(b.chart_type ? { chart_type: b.chart_type, x_field: b.x_field, y_fields: b.y_fields } : {}),
      })),
    }),
    [object.title, previewView.blocks, selectedOpId, surface],
  );

  const handleSave = async () => {
    if (kind === 'ui_section' && onSaveUISection) {
      await onSaveUISection(sectionDraft);
      setSavedNotice(`已落盘 ui/${sectionDraft.id}.yaml`);
    } else if (kind === 'ui_view' && onSaveUIView) {
      await onSaveUIView(viewDraft);
      setSavedNotice(`已落盘 ui/${viewDraft.id}.yaml`);
    }
  };

  const deviceClass =
    viewport === 'mobile'
      ? 'bp-preview-device-mobile'
      : viewport === 'degraded'
        ? 'bp-preview-device-degraded'
        : 'bp-preview-device-desktop';

  return (
    <div className="step-panel" data-testid="a2ui-designer-pane" aria-label="A2UI 声明式设计器">
      <div className="inline-header">
        <div className="bp-segmented-tabs">
          <button type="button" className={`bp-tab ${kind === 'ui_section' ? 'active' : ''}`} onClick={() => setKind('ui_section')}>
            表单覆盖 (ui_section · {uiSections.length})
          </button>
          <button type="button" className={`bp-tab ${kind === 'ui_view' ? 'active' : ''}`} onClick={() => setKind('ui_view')}>
            只读视图 (ui_view · {uiViews.length})
          </button>
        </div>
        <div className="button-strip">
          <div className="bp-segmented-tabs">
            <button type="button" className={`bp-tab ${viewport === 'desktop' ? 'active' : ''}`} onClick={() => setViewport('desktop')}>
              <IconMonitor size={13} />
              <span>桌面端</span>
            </button>
            <button type="button" className={`bp-tab ${viewport === 'mobile' ? 'active' : ''}`} onClick={() => setViewport('mobile')}>
              <IconPhone size={13} />
              <span>移动端 375px</span>
            </button>
            <button type="button" className={`bp-tab ${viewport === 'degraded' ? 'active' : ''}`} onClick={() => setViewport('degraded')}>
              <IconMessage size={13} />
              <span>纯对话降级</span>
            </button>
          </div>
          <button type="button" className="btn-ghost btn-sm" onClick={() => setShowYaml((v) => !v)}>
            <IconCode size={13} />
            <span>{showYaml ? '隐藏配置' : '查看配置'}</span>
          </button>
          <button type="button" className="btn-sm" onClick={() => void handleSave()}>保存至 ui/*.yaml</button>
        </div>
      </div>

      {savedNotice && <div className="notice-ok small">{savedNotice}</div>}

      <div className="bp-designer-grid">
        <div className="bp-designer-controls">
          <label className="small">
            关联操作
            <select className="a2ui-select" aria-label="关联操作" value={selectedOpId} onChange={(e) => setSelectedOpId(e.target.value)}>
              {operations.length > 0 ? operations.map((op) => (
                <option key={op.id} value={op.id}>{op.title} ({op.id})</option>
              )) : <option value={`${object.id}.create`}>{object.id}.create</option>}
            </select>
          </label>

          <label className="small">
            推荐展示形态 (preferred_surface)
            <select className="a2ui-select" aria-label="推荐展示形态" value={surface} onChange={(e) => setSurface(e.target.value)}>
              <option value="inline_card">inline_card（对话内嵌短卡片）</option>
              <option value="side_panel">side_panel（右侧协同抽屉）</option>
              <option value="hosted_view">hosted_view（宽画布工作台）</option>
            </select>
          </label>

          {kind === 'ui_section' ? (
            <div className="step-panel">
              <strong className="small">字段组件覆盖（core-v1 标准目录）</strong>
              <div className="bp-field-table">
                {object.fields.map((f) => (
                  <div key={f.name} className="bp-field-row small" style={{ display: 'flex', justifyContent: 'space-between' }}>
                    <span>{f.title} <code className="mono muted">{f.name}</code></span>
                    <select
                      aria-label={`组件 ${f.name}`}
                      value={widgetMap[f.name] ?? inferDefaultWidget(f.type)}
                      onChange={(e) => setWidgetMap((prev) => ({ ...prev, [f.name]: e.target.value }))}
                      style={{ width: 'auto' }}
                    >
                      {INPUT_WIDGETS.map((w) => (
                        <option key={w.id} value={w.id}>{w.id}</option>
                      ))}
                    </select>
                  </div>
                ))}
              </div>
            </div>
          ) : (
            <div className="step-panel">
              <strong className="small">只读展示块（点击增删）</strong>
              <div className="bp-chip-row">
                {VIEW_BLOCKS.map((b) => {
                  const active = viewBlockTypes.includes(b.id);
                  return (
                    <button
                      key={b.id}
                      type="button"
                      className={active ? 'btn-sm' : 'btn-secondary btn-sm'}
                      onClick={() =>
                        setViewBlockTypes((prev) =>
                          active ? prev.filter((x) => x !== b.id) : [...prev, b.id],
                        )
                      }
                    >
                      {active ? '✓ ' : '+ '}
                      {b.id}
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {showYaml && (
            <pre className="preview-code mono small" style={{ maxHeight: 200, overflow: 'auto', margin: 0 }}>
              {JSON.stringify(kind === 'ui_section' ? sectionDraft : viewDraft, null, 2)}
            </pre>
          )}
        </div>

        <div className="bp-preview-stage">
          <div className={deviceClass} data-testid="a2ui-live-preview" data-viewport={viewport}>
            <div className="inline-header small" style={{ marginBottom: 10 }}>
              <span className="muted">实时 A2UI 预览（@fde/a2ui-kit）</span>
              <span className="bp-version-tag">{viewport}</span>
            </div>
            {viewport === 'degraded' ? (
              <div className="bp-action-row-card small">
                <strong>纯对话降级预览：</strong>
                {object.fields.map((f, idx) => (
                  <div key={f.name} className="muted">第 {idx + 1} 轮追问：请输入「{f.title}」</div>
                ))}
              </div>
            ) : kind === 'ui_section' ? (
              <A2UIFormPanel
                form={previewForm}
                onPatchDraft={() => {}}
                onFinishDraft={() => {}}
              />
            ) : (
              <A2UIViewRenderer view={previewView} />
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

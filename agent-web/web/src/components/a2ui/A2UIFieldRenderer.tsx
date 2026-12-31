import type { A2UIField, MediaUploadHandler, RemoteOptionFetcher } from '../../api/bizSessionTypes';
import { MediaGalleryWidget } from './widgets/MediaGalleryWidget';
import { RemoteSelectWidget } from './widgets/RemoteSelectWidget';
import { SpecMatrixWidget } from './widgets/SpecMatrixWidget';
import { TableEditorWidget } from './widgets/TableEditorWidget';
import { TreeSelectWidget } from './widgets/TreeSelectWidget';

export interface A2UIFieldRendererProps {
  field: A2UIField;
  value: unknown;
  onChange: (fieldName: string, nextValue: unknown) => void;
  mobileMode?: boolean;
  onUploadMedia?: MediaUploadHandler;
  onSearchRemote?: RemoteOptionFetcher;
}

function renderNumericInput(field: A2UIField, inputId: string, value: unknown, locked: boolean, onEmit: (v: unknown) => void) {
  const step = field.widget === 'decimal_input' ? (field.scale ? String(10 ** -field.scale) : '0.01') : '1';
  return (
    <div className="a2ui-input-unit-wrap">
      <input
        id={inputId}
        className="a2ui-input"
        type="number"
        step={step}
        disabled={locked}
        readOnly={field.read_only}
        placeholder={field.placeholder}
        value={value === undefined || value === null ? '' : String(value)}
        onChange={(e) => onEmit(e.target.value)}
      />
      {field.unit && <span className="a2ui-unit">{field.unit}</span>}
    </div>
  );
}

function renderBasicControl(field: A2UIField, inputId: string, value: unknown, locked: boolean, onEmit: (v: unknown) => void) {
  if (field.widget === 'select') {
    return (
      <select id={inputId} className="a2ui-input" disabled={locked} value={String(value ?? '')} onChange={(e) => onEmit(e.target.value)}>
        <option value="">{field.placeholder || `请选择${field.label}`}</option>
        {(field.options ?? []).map((opt) => (
          <option key={opt.value} value={opt.value}>{opt.label}</option>
        ))}
      </select>
    );
  }
  if (field.widget === 'switch') {
    return (
      <label className="a2ui-switch">
        <input id={inputId} type="checkbox" role="switch" disabled={locked} checked={Boolean(value)} onChange={(e) => onEmit(e.target.checked)} />
        <span>{Boolean(value) ? '已开启' : '未开启'}</span>
      </label>
    );
  }
  if (field.widget === 'textarea') {
    return (
      <textarea id={inputId} className="a2ui-textarea" rows={3} disabled={locked} readOnly={field.read_only} placeholder={field.placeholder} value={String(value ?? '')} onChange={(e) => onEmit(e.target.value)} />
    );
  }
  if (field.widget === 'decimal_input' || field.widget === 'number_input') {
    return renderNumericInput(field, inputId, value, locked, onEmit);
  }
  return (
    <input id={inputId} className="a2ui-input" type="text" disabled={locked} readOnly={field.read_only} placeholder={field.placeholder} value={value === undefined || value === null ? '' : String(value)} onChange={(e) => onEmit(e.target.value)} />
  );
}

function renderWidgetControl(props: A2UIFieldRendererProps, inputId: string, locked: boolean, onEmit: (v: unknown) => void) {
  const { field, value, mobileMode, onUploadMedia, onSearchRemote } = props;
  switch (field.widget) {
    case 'table_editor':
      return <TableEditorWidget field={field} value={value} onChange={onEmit} disabled={locked} mobileMode={mobileMode} />;
    case 'spec_matrix':
      return <SpecMatrixWidget field={field} value={value} onChange={onEmit} disabled={locked} mobileMode={mobileMode} />;
    case 'tree_select':
      return <TreeSelectWidget field={field} value={value} onChange={onEmit} disabled={locked} />;
    case 'remote_select':
      return <RemoteSelectWidget field={field} value={value} onChange={onEmit} disabled={locked} onSearchRemote={onSearchRemote} />;
    case 'media_gallery':
      return <MediaGalleryWidget field={field} value={value} onChange={onEmit} onUpload={onUploadMedia} disabled={locked} />;
    default:
      return renderBasicControl(field, inputId, value, locked, onEmit);
  }
}

export function A2UIFieldRenderer(props: A2UIFieldRendererProps) {
  const { field, onChange } = props;
  if (field.hidden) return null;

  const inputId = `a2ui-field-${field.name}`;
  const locked = Boolean(field.disabled || field.read_only);
  const onEmit = (nextVal: unknown) => onChange(field.name, nextVal);

  return (
    <div className={`a2ui-field${field.disabled ? ' is-disabled' : ''}`} data-field={field.name}>
      <div className="a2ui-field-head">
        <label className="a2ui-field-label" htmlFor={inputId}>
          {field.label}
          {field.required && <span className="a2ui-required" aria-hidden="true">*</span>}
        </label>
        <div className="a2ui-field-badges">
          {field.read_only && <span className="a2ui-badge-muted">只读</span>}
          {field.disabled && <span className="a2ui-badge-warn">已禁用</span>}
        </div>
      </div>
      {renderWidgetControl(props, inputId, locked, onEmit)}
      {field.disabled && field.disabled_reason && <div className="a2ui-disabled-reason">{field.disabled_reason}</div>}
      {field.help && <div className="a2ui-field-help">{field.help}</div>}
    </div>
  );
}

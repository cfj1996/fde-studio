import React from 'react';
import { normalizeWidgetId } from '../catalog';
import type {
  A2UIField,
  A2UIRuntimeCallbacks,
  DraftRowPatch,
} from '../types';
import { AtomicInputs } from './AtomicInputs';
import { PrefillReviewBadge } from '../protocol/PrefillReviewBadge';
import { MatrixEditorWidget } from './widgets/MatrixEditorWidget';
import { MediaGalleryWidget } from './widgets/MediaGalleryWidget';
import { RecordListWidget } from './widgets/RecordListWidget';
import { RemoteSelectWidget } from './widgets/RemoteSelectWidget';
import { TreeSelectWidget } from './widgets/TreeSelectWidget';

export interface A2UIFieldRendererProps extends A2UIRuntimeCallbacks {
  field: A2UIField;
  sectionAspect?: string;
  value: unknown;
  sectionValues?: Record<string, unknown>;
  disabled?: boolean;
  onChange: (value: unknown, immediate?: boolean) => void;
  onPatchRow?: (patch: DraftRowPatch) => void;
}

export const A2UIFieldRenderer: React.FC<A2UIFieldRendererProps> = ({
  field,
  sectionAspect,
  value,
  sectionValues,
  disabled = false,
  onChange,
  onPatchRow,
  onQueryValueSet,
  onUploadMedia,
}) => {
  if (field.hidden) return null;

  const widget = normalizeWidgetId(field.widget);
  const effectiveDisabled = disabled || Boolean(field.disabled) || Boolean(field.read_only);

  const renderControl = () => {
    switch (widget) {
      case 'remote_select':
        return (
          <RemoteSelectWidget
            field={field}
            value={value}
            sectionValues={sectionValues}
            disabled={effectiveDisabled}
            onChange={onChange}
            onQueryValueSet={onQueryValueSet}
          />
        );
      case 'tree_select':
        return (
          <TreeSelectWidget
            field={field}
            value={value}
            disabled={effectiveDisabled}
            onChange={onChange}
            onQueryValueSet={onQueryValueSet}
          />
        );
      case 'media_gallery':
        return (
          <MediaGalleryWidget
            field={field}
            value={value}
            disabled={effectiveDisabled}
            onChange={(urls, imm) => onChange(urls, imm)}
            onUploadMedia={onUploadMedia}
          />
        );
      case 'matrix_editor':
        return (
          <MatrixEditorWidget
            field={field}
            value={value}
            disabled={effectiveDisabled}
            onChange={(val, imm) => onChange(val, imm)}
          />
        );
      case 'record_list':
        return (
          <RecordListWidget
            field={field}
            sectionAspect={sectionAspect}
            value={value}
            disabled={effectiveDisabled}
            onChange={(rows, imm) => onChange(rows, imm)}
            onPatchRow={onPatchRow}
            onQueryValueSet={onQueryValueSet}
          />
        );
      default:
        return (
          <AtomicInputs
            field={field}
            widget={widget}
            value={value}
            disabled={effectiveDisabled}
            onChange={onChange}
          />
        );
    }
  };

  return (
    <div className="a2ui-field" data-field-name={field.name} data-widget={widget}>
      <div className="a2ui-field-header">
        <label className="a2ui-field-label">
          {field.label}
          {field.required && <span className="a2ui-required">*</span>}
        </label>
        {field.disabled && field.disabled_reason && (
          <span className="a2ui-disabled-tag">{field.disabled_reason}</span>
        )}
        {field.prefill_low_confidence && (
          <PrefillReviewBadge confidence={field.prefill_confidence} />
        )}
      </div>
      {renderControl()}
      {field.help && <div className="a2ui-field-help">{field.help}</div>}
    </div>
  );
};

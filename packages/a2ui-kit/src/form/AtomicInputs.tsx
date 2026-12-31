import React, { useState } from 'react';
import type { A2UIField } from '../types';

export interface AtomicInputProps {
  field: A2UIField;
  widget: string;
  value: unknown;
  disabled?: boolean;
  onChange: (value: unknown, immediate?: boolean) => void;
}

function TagsInputControl({
  field,
  value,
  disabled,
  onChange,
}: Omit<AtomicInputProps, 'widget'>) {
  const tags = Array.isArray(value) ? value.map(String) : [];
  const [draft, setDraft] = useState('');

  const addTag = () => {
    const t = draft.trim();
    if (!t || tags.includes(t)) return;
    onChange([...tags, t], true);
    setDraft('');
  };

  return (
    <div className="a2ui-tags-input" data-testid={`a2ui-tags-${field.name}`}>
      <div className="a2ui-tags-chips">
        {tags.map((tag) => (
          <span key={tag} className="a2ui-tag-chip">
            {tag}
            {!disabled && (
              <button
                type="button"
                className="a2ui-tag-remove"
                aria-label={`移除标签 ${tag}`}
                onClick={() => onChange(tags.filter((x) => x !== tag), true)}
              >
                ×
              </button>
            )}
          </span>
        ))}
      </div>
      {!disabled && (
        <div className="a2ui-tags-add-row">
          <input
            type="text"
            className="a2ui-input"
            value={draft}
            placeholder={field.placeholder ?? '输入标签后按回车'}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                addTag();
              }
            }}
          />
          <button type="button" className="a2ui-btn-secondary" onClick={addTag}>
            添加
          </button>
        </div>
      )}
    </div>
  );
}

function DateRangeControl({
  field,
  value,
  disabled,
  onChange,
}: Omit<AtomicInputProps, 'widget'>) {
  const obj =
    value && typeof value === 'object' && !Array.isArray(value)
      ? (value as { start?: string; end?: string })
      : {};
  const start = String(obj.start ?? '');
  const end = String(obj.end ?? '');

  return (
    <div className="a2ui-date-range" data-testid={`a2ui-date-range-${field.name}`}>
      <input
        type="date"
        className="a2ui-input"
        aria-label={`${field.label} 开始日期`}
        value={start}
        disabled={disabled}
        onChange={(e) => onChange({ start: e.target.value, end }, true)}
      />
      <span className="a2ui-date-sep">至</span>
      <input
        type="date"
        className="a2ui-input"
        aria-label={`${field.label} 结束日期`}
        value={end}
        disabled={disabled}
        onChange={(e) => onChange({ start, end: e.target.value }, true)}
      />
    </div>
  );
}

export const AtomicInputs: React.FC<AtomicInputProps> = ({
  field,
  widget,
  value,
  disabled = false,
  onChange,
}) => {
  const isDisabled = disabled || field.disabled || field.read_only;

  if (widget === 'textarea') {
    return (
      <textarea
        className="a2ui-textarea"
        aria-label={field.label}
        rows={3}
        value={value === undefined || value === null ? '' : String(value)}
        placeholder={field.placeholder}
        disabled={isDisabled}
        onChange={(e) => onChange(e.target.value)}
      />
    );
  }

  if (widget === 'switch') {
    return (
      <label className="a2ui-switch-row">
        <input
          type="checkbox"
          aria-label={field.label}
          checked={Boolean(value)}
          disabled={isDisabled}
          onChange={(e) => onChange(e.target.checked, true)}
        />
        <span>{Boolean(value) ? '已开启' : '未开启'}</span>
      </label>
    );
  }

  if (widget === 'decimal_input') {
    return (
      <div className="a2ui-input-unit">
        <input
          type="text"
          inputMode="decimal"
          className="a2ui-input"
          aria-label={field.label}
          value={value === undefined || value === null ? '' : String(value)}
          placeholder={field.placeholder ?? '0.00'}
          disabled={isDisabled}
          onChange={(e) => onChange(e.target.value)}
        />
        {field.unit && <span className="a2ui-unit">{field.unit}</span>}
      </div>
    );
  }

  if (widget === 'number_input') {
    return (
      <div className="a2ui-input-unit">
        <input
          type="number"
          className="a2ui-input"
          aria-label={field.label}
          value={value === undefined || value === null ? '' : String(value)}
          placeholder={field.placeholder}
          disabled={isDisabled}
          onChange={(e) => {
            const raw = e.target.value;
            onChange(raw === '' ? '' : Number(raw));
          }}
        />
        {field.unit && <span className="a2ui-unit">{field.unit}</span>}
      </div>
    );
  }

  if (widget === 'select') {
    const opts = field.options ?? [];
    if (field.display === 'radio') {
      return (
        <div className="a2ui-radio-group" role="radiogroup" aria-label={field.label}>
          {opts.map((opt) => (
            <label key={opt.value} className="a2ui-radio-item">
              <input
                type="radio"
                name={`a2ui-${field.name}`}
                value={opt.value}
                checked={String(value ?? '') === opt.value}
                disabled={isDisabled}
                onChange={() => onChange(opt.value, true)}
              />
              <span>{opt.label}</span>
            </label>
          ))}
        </div>
      );
    }
    return (
      <select
        className="a2ui-select"
        aria-label={field.label}
        value={value === undefined || value === null ? '' : String(value)}
        disabled={isDisabled}
        onChange={(e) => onChange(e.target.value, true)}
      >
        <option value="">请选择</option>
        {opts.map((opt) => (
          <option key={opt.value} value={opt.value}>
            {opt.label}
          </option>
        ))}
      </select>
    );
  }

  if (widget === 'multi_select') {
    const selected = Array.isArray(value) ? value.map(String) : [];
    const opts = field.options ?? [];
    return (
      <div className="a2ui-multi-select" aria-label={field.label}>
        {opts.map((opt) => {
          const checked = selected.includes(opt.value);
          return (
            <label key={opt.value} className="a2ui-check-chip">
              <input
                type="checkbox"
                checked={checked}
                disabled={isDisabled}
                onChange={() => {
                  const next = checked
                    ? selected.filter((v) => v !== opt.value)
                    : [...selected, opt.value];
                  onChange(next, true);
                }}
              />
              <span>{opt.label}</span>
            </label>
          );
        })}
      </div>
    );
  }

  if (widget === 'date_picker') {
    return (
      <input
        type="date"
        className="a2ui-input"
        aria-label={field.label}
        value={value === undefined || value === null ? '' : String(value)}
        disabled={isDisabled}
        onChange={(e) => onChange(e.target.value, true)}
      />
    );
  }

  if (widget === 'date_range_picker') {
    return <DateRangeControl field={field} value={value} disabled={isDisabled} onChange={onChange} />;
  }

  if (widget === 'tags_input') {
    return <TagsInputControl field={field} value={value} disabled={isDisabled} onChange={onChange} />;
  }

  return (
    <div className="a2ui-input-unit">
      <input
        type="text"
        className="a2ui-input"
        aria-label={field.label}
        value={value === undefined || value === null ? '' : String(value)}
        placeholder={field.placeholder}
        disabled={isDisabled}
        onChange={(e) => onChange(e.target.value)}
      />
      {field.unit && <span className="a2ui-unit">{field.unit}</span>}
    </div>
  );
};

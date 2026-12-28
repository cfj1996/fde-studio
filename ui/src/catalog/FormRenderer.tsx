import { useId } from 'react';
import type { DataModel } from '../types/a2ui';
import { useI18n } from '../i18n';
import { Badge } from './Badge';

export type FieldKind = 'text' | 'number' | 'currency' | 'select' | 'textarea' | 'checkbox' | 'date';

export interface FormFieldOption {
  label: string;
  value: string;
}

export interface FormFieldSchema {
  name: string;
  label: string;
  kind?: FieldKind;
  placeholder?: string;
  helperText?: string;
  required?: boolean;
  readOnly?: boolean;
  min?: number;
  max?: number;
  step?: number;
  options?: FormFieldOption[];
}

export interface FormFieldProps {
  field: FormFieldSchema;
  value: unknown;
  readOnly?: boolean;
  error?: string;
  onChange?: (name: string, value: unknown) => void;
}

export function FormField({ field, value, readOnly = false, error, onChange }: FormFieldProps) {
  const { t } = useI18n();
  const inputId = useId();
  const isDisabled = readOnly || field.readOnly;
  const kind = field.kind ?? 'text';

  return (
    <div className="fde-stack" style={{ gap: 4 }}>
      <label
        htmlFor={inputId}
        style={{ fontSize: 12, fontWeight: 600, color: 'var(--fde-text-secondary)', display: 'flex', gap: 6 }}
      >
        <span>
          {field.label}
          {field.required && <span style={{ color: 'var(--fde-danger)', marginLeft: 2 }}>*</span>}
        </span>
        {isDisabled && <Badge tone="neutral">{t('common.readOnly')}</Badge>}
      </label>

      {kind === 'textarea' ? (
        <textarea
          id={inputId}
          name={field.name}
          className="fde-textarea"
          rows={3}
          disabled={isDisabled}
          placeholder={field.placeholder}
          value={value === undefined || value === null ? '' : String(value)}
          onChange={(e) => onChange?.(field.name, e.target.value)}
        />
      ) : kind === 'select' ? (
        <select
          id={inputId}
          name={field.name}
          className="fde-select"
          disabled={isDisabled}
          value={value === undefined || value === null ? '' : String(value)}
          onChange={(e) => onChange?.(field.name, e.target.value)}
        >
          <option value="">{t('common.selectPlaceholder')}</option>
          {(field.options ?? []).map((opt) => (
            <option key={opt.value} value={opt.value}>
              {opt.label}
            </option>
          ))}
        </select>
      ) : kind === 'checkbox' ? (
        <label style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 13 }}>
          <input
            id={inputId}
            name={field.name}
            type="checkbox"
            disabled={isDisabled}
            checked={Boolean(value)}
            onChange={(e) => onChange?.(field.name, e.target.checked)}
          />
          <span>{field.placeholder ?? field.label}</span>
        </label>
      ) : (
        <input
          id={inputId}
          name={field.name}
          type={kind === 'currency' ? 'number' : kind}
          className="fde-input"
          disabled={isDisabled}
          placeholder={field.placeholder}
          min={field.min}
          max={field.max}
          step={field.step ?? (kind === 'currency' ? 0.01 : undefined)}
          value={value === undefined || value === null ? '' : String(value)}
          onChange={(e) => {
            if (kind === 'number' || kind === 'currency') {
              const raw = e.target.value;
              onChange?.(field.name, raw === '' ? '' : Number(raw));
            } else {
              onChange?.(field.name, e.target.value);
            }
          }}
        />
      )}

      {error ? (
        <span style={{ fontSize: 11, color: 'var(--fde-danger)' }} role="alert">
          {error}
        </span>
      ) : (
        field.helperText && <span className="fde-muted">{field.helperText}</span>
      )}
    </div>
  );
}

export interface FormRendererProps {
  title?: string;
  description?: string;
  fields: FormFieldSchema[];
  values: DataModel;
  readOnly?: boolean;
  columns?: 1 | 2;
  errors?: Record<string, string>;
  onFieldChange?: (fieldName: string, value: unknown) => void;
}

export function FormRenderer({
  title,
  description,
  fields,
  values,
  readOnly = false,
  columns = 2,
  errors = {},
  onFieldChange,
}: FormRendererProps) {
  return (
    <div className="fde-card" data-testid="form-renderer">
      {(title || description) && (
        <div style={{ marginBottom: 12 }}>
          {title && <h4 className="fde-card-title">{title}</h4>}
          {description && <div className="fde-muted">{description}</div>}
        </div>
      )}
      <div className={columns === 2 ? 'fde-grid-2' : 'fde-stack'}>
        {fields.map((field) => (
          <FormField
            key={field.name}
            field={field}
            value={values[field.name]}
            readOnly={readOnly}
            error={errors[field.name]}
            onChange={onFieldChange}
          />
        ))}
      </div>
    </div>
  );
}

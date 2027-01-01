import type { UIDataTableColumn } from '../types';

function escapeCsvCell(value: unknown): string {
  if (value === null || value === undefined) return '';
  const text = typeof value === 'object' ? JSON.stringify(value) : String(value);
  if (/[",\r\n]/.test(text)) {
    return `"${text.replace(/"/g, '""')}"`;
  }
  return text;
}

export function buildUtf8BomCsv(
  columns: UIDataTableColumn[],
  rows: Record<string, unknown>[],
): string {
  const headerLine = columns.map((c) => escapeCsvCell(c.label ?? c.field)).join(',');
  const dataLines = rows.map((row) =>
    columns.map((c) => escapeCsvCell(row[c.field])).join(','),
  );
  return `\uFEFF${[headerLine, ...dataLines].join('\r\n')}\r\n`;
}

export function downloadCsvFile(csvContent: string, fileName = 'export.csv'): void {
  const safeName = fileName.endsWith('.csv') ? fileName : `${fileName}.csv`;
  const blob = new Blob([csvContent], { type: 'text/csv;charset=utf-8;' });
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = safeName;
  document.body.appendChild(link);
  link.click();
  document.body.removeChild(link);
  URL.revokeObjectURL(url);
}

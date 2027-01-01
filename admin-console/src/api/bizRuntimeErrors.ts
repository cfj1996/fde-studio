import type { DiffChange, DiffReport } from './bizRuntimeTypes';

export class BizRuntimeApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly breakingChanges?: DiffChange[];
  readonly diffSummary?: DiffReport;

  constructor(
    code: string,
    message: string,
    status: number,
    breakingChanges?: DiffChange[],
    diffSummary?: DiffReport,
  ) {
    super(message);
    this.name = 'BizRuntimeApiError';
    this.code = code;
    this.status = status;
    this.breakingChanges = breakingChanges;
    this.diffSummary = diffSummary;
  }
}

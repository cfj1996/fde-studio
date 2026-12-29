/**
 * Minimal type-only compatibility shim after retiring legacy 1,103-line `MultiTierSimulator.tsx` (T049).
 * Real whitelisted verification is implemented in `studio/src/components/workbench/LiveVerifyRunner.tsx`.
 */
export interface SimulationRegressionSummary {
  capabilityId: string;
  ranAt: string;
  total: number;
  passed: number;
  failed: number;
  blocked?: boolean;
  results?: unknown[];
}

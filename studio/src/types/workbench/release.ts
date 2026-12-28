/**
 * Subset release closure, hard gates, and dual-layer version history types
 * (contracts/tauri-ipc.md §4).
 */

import type {
  GlobalKBRef,
  HubSubmissionResult,
  PackageReport,
} from '../packContract';

export interface DanglingEdgeNotice {
  from: string;
  to: string;
  reason: string;
}

export interface ReleaseClosurePreview {
  includedCapabilities: string[];
  includedConnectors: string[];
  includedSurfaces: string[];
  includedPackDocs: string[];
  includedGlobalKBRefs: GlobalKBRef[];
  strippedDanglingEdges: DanglingEdgeNotice[];
}

export interface ReleaseHardGate {
  id:
    | 'static_contract'
    | 'secret_scan'
    | 'permissions_and_kb_policy'
    | 'zero_unreviewed'
    | 'widget_build';
  label: string;
  passed: boolean;
  detail: string;
}

export interface ReleaseRecord {
  version: string;
  releasedAt: string;
  releaseNotes: string;
  capabilityIds: string[];
  sourcesDigest: string;
  globalKBRefs: GlobalKBRef[];
  archivePath: string;
  sha256: string;
  hubSubmissionId?: string | null;
  hubReviewUrl?: string | null;
}

export interface DraftSnapshotRecord {
  snapshotId: string;
  commitHash: string;
  message: string;
  createdAt: string;
  author?: string;
  changedFiles: string[];
}

export interface ReleaseHistoryResult {
  drafts: DraftSnapshotRecord[];
  releases: ReleaseRecord[];
}

export interface ReleasePackageInput {
  packDir: string;
  version: string;
  capabilityIds: string[];
  releaseNotes: string;
  outPath: string;
  submitToHub?: boolean;
  hubUrl?: string;
  hubToken?: string;
}

export interface ReleasePackageResult {
  release: ReleaseRecord | null;
  packageReport: PackageReport;
  hubSubmission?: HubSubmissionResult;
}

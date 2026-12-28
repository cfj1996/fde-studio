/**
 * In-memory subset release packaging & version history fallback
 * (contracts/tauri-ipc.md §4).
 */

import type { BusinessPack, GlobalKBRef } from '../../types/packContract';
import type {
  ProjectCardSummary,
  ReleaseClosurePreview,
  ReleaseHistoryResult,
  ReleasePackageInput,
  ReleasePackageResult,
  ReleaseRecord,
} from '../../types/workbench';
import { recomputeStats, type InMemoryStoreContext } from './fallbackState';

export function createReleaseFallback(ctx: InMemoryStoreContext) {
  return {
    async releasePreviewClosure(input: {
      packDir: string;
      capabilityIds: string[];
    }): Promise<ReleaseClosurePreview> {
      const ws = ctx.requireWorkspace(input.packDir);
      const selectedSet = new Set(input.capabilityIds);
      const connectors = new Set<string>();
      const surfaces = new Set<string>();
      const packDocs = new Set<string>();
      const globalKBRefs: GlobalKBRef[] = [];
      const strippedDanglingEdges: ReleaseClosurePreview['strippedDanglingEdges'] = [];

      for (const capId of input.capabilityIds) {
        const cap = ws.pack.capabilities[capId];
        if (!cap) continue;
        if (cap.save_endpoint?.connector_id) connectors.add(cap.save_endpoint.connector_id);
        if (cap.readback_endpoint?.connector_id) connectors.add(cap.readback_endpoint.connector_id);
        for (const step of cap.query_pipeline?.steps ?? []) {
          if (step.connector_id) connectors.add(step.connector_id);
        }
        if (cap.surface_id) surfaces.add(cap.surface_id);
        for (const g of cap.guardrails ?? []) {
          if (g.source_doc_ref?.startsWith('global://')) {
            const docId = g.source_doc_ref.slice('global://'.length).split('#')[0];
            const ref = (ws.pack.global_kb_refs ?? []).find((r) => r.doc_id === docId);
            if (ref && !globalKBRefs.some((r) => r.doc_id === ref.doc_id)) {
              globalKBRefs.push(ref);
            }
          } else if (g.source_doc_ref) {
            const docId = g.source_doc_ref.replace(/^pack:\/\//, '').split('#')[0];
            if (docId) packDocs.add(docId);
          }
        }
        for (const edge of cap.handoff_edges ?? []) {
          const targetInPack = Boolean(ws.pack.capabilities[edge.target]);
          if (targetInPack && !selectedSet.has(edge.target)) {
            strippedDanglingEdges.push({ from: capId, to: edge.target, reason: 'target_not_lit' });
          }
        }
      }

      for (const edge of ws.edges) {
        if (
          edge.edgeKind === 'handoff' &&
          selectedSet.has(edge.sourceNodeId) &&
          !selectedSet.has(edge.targetNodeId) &&
          !strippedDanglingEdges.some(
            (d) => d.from === edge.sourceNodeId && d.to === edge.targetNodeId,
          )
        ) {
          strippedDanglingEdges.push({
            from: edge.sourceNodeId,
            to: edge.targetNodeId,
            reason: 'target_not_lit',
          });
        }
      }

      return {
        includedCapabilities: [...input.capabilityIds],
        includedConnectors: Array.from(connectors),
        includedSurfaces: Array.from(surfaces),
        includedPackDocs: Array.from(packDocs),
        includedGlobalKBRefs: globalKBRefs,
        strippedDanglingEdges,
      };
    },

    async releasePackageAndRecord(input: ReleasePackageInput): Promise<ReleasePackageResult> {
      const ws = ctx.requireWorkspace(input.packDir);
      if (input.capabilityIds.length === 0) {
        throw new Error('请至少选择一个已点亮的能力再执行打包发布');
      }
      const now = new Date().toISOString();
      const sha = `sha256-${input.version.replace(/[^a-z0-9]/gi, '')}-${Date.now().toString(16)}`;
      const release: ReleaseRecord = {
        version: input.version,
        releasedAt: now,
        releaseNotes: input.releaseNotes,
        capabilityIds: [...input.capabilityIds],
        sourcesDigest: `sha256:sources-${ws.sources.size}`,
        globalKBRefs: ws.pack.global_kb_refs ?? [],
        archivePath: input.outPath,
        sha256: sha,
        hubSubmissionId: input.submitToHub ? `sub_${Date.now()}` : null,
        hubReviewUrl: input.submitToHub ? `/hub/submissions/sub_${Date.now()}` : null,
      };

      for (const capId of input.capabilityIds) {
        const node = ws.nodes.get(capId);
        if (node) {
          node.lightState = 'released';
          node.lastReleasedVersion = input.version;
          node.updatedAt = now;
        }
      }
      ws.releases.unshift(release);
      ws.summary.latestReleaseVersion = input.version;
      ws.summary.updatedAt = now;
      recomputeStats(ws);

      return {
        release,
        packageReport: {
          ok: true,
          archive_path: input.outPath,
          sha256: sha,
          files_count: 3 + input.capabilityIds.length,
          checks: [
            { name: 'static_contract', passed: true },
            { name: 'secret_scan', passed: true },
            { name: 'permissions_and_kb_policy', passed: true },
            { name: 'zero_unreviewed', passed: true },
            { name: 'widget_build', passed: true },
          ],
          errors: [],
        },
        hubSubmission: input.submitToHub
          ? {
              id: release.hubSubmissionId!,
              pack_id: ws.pack.manifest.id,
              status: 'pending_review',
              sha256: sha,
              review_url: release.hubReviewUrl!,
              knowledge_conflicts: [],
            }
          : undefined,
      };
    },

    async releaseListHistory(input: { packDir: string }): Promise<ReleaseHistoryResult> {
      const ws = ctx.requireWorkspace(input.packDir);
      return { drafts: [...ws.drafts], releases: [...ws.releases] };
    },

    async releaseCheckoutFork(input: {
      tenantId: string;
      packDir: string;
      version: string;
      mode: 'readonly_preview' | 'fork_new';
      targetDir?: string;
      newName?: string;
    }): Promise<{ ok?: boolean; targetDir?: string; readOnly: boolean; project?: ProjectCardSummary }> {
      const readOnly = input.mode === 'readonly_preview';
      return {
        ok: true,
        targetDir: input.targetDir || `${input.packDir}-${input.version}`,
        readOnly,
      };
    },

    async getProjectPack(packDir: string): Promise<BusinessPack | null> {
      return ctx.workspacesByDir.get(packDir)?.pack ?? null;
    },

    async saveProjectPack(packDir: string, pack: BusinessPack): Promise<void> {
      const ws = ctx.requireWorkspace(packDir);
      ws.pack = pack;
      ws.summary.updatedAt = new Date().toISOString();
    },
  };
}

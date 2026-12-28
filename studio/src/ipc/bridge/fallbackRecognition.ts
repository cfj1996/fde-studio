/**
 * In-memory fallback for 005-frontend-skeleton-recognition commands (Vitest / browser preview only).
 */

import type {
  EffectiveSourceRole,
  FeatureDetail,
  MapRebuildResult,
  OperationLightResult,
  RecognitionApplyResult,
  RecognitionPreview,
  RecognitionPreviewRequest,
  RecognitionReport,
  RecognitionSettings,
  SourceRecord,
  SourceRole,
} from '../../types/workbench';
import type { InMemoryStoreContext } from './fallbackState';

function emptyReport(): RecognitionReport {
  return {
    files: { parsed: 0, textFallback: 0, excluded: 0, failed: 0, unparsedByExt: {} },
    callSites: { total: 0, uniqueOperations: 0, dynamic: 0, methodUnknown: 0 },
    routes: { total: 0, features: 0, subpages: 0, titleFromRoute: 0, duplicateConflicts: 0 },
    binding: { ownedOperations: 0, unassignedOperations: 0, bindingRate: 0 },
    naming: { duplicateTitleRate: 0, verbOnlyTitles: 0 },
    contracts: { confirmed: 0, draft: 0 },
    entry: { entryFiles: [], routerFiles: [], fallbackHeuristic: false },
  };
}

function resolveRole(kind: SourceRecord['kind'], role?: SourceRole): EffectiveSourceRole {
  if (role && role !== 'auto') return role;
  if (kind === 'code_repo') return 'structure';
  if (kind === 'openapi') return 'contract';
  if (kind === 'mcp_dev') return 'tooling';
  return 'knowledge';
}

export function createRecognitionFallback(ctx: InMemoryStoreContext) {
  const settingsByPack = new Map<string, RecognitionSettings>();
  const permByNode = new Map<string, string>();
  const opLightByKey = new Map<string, 'dark' | 'warm' | 'lit'>();

  return {
    async recognitionPreview(request: RecognitionPreviewRequest): Promise<RecognitionPreview> {
      const ws = ctx.requireWorkspace(request.packDir);
      const l2 = Array.from(ws.nodes.values()).filter((n) => n.level === 2);
      return {
        previewId: `prev_${Date.now().toString(36)}`,
        domains: [],
        unassignedOperations: [],
        report: emptyReport(),
        warnings: [],
        isExistingMap: l2.length > 0,
      };
    },

    async recognitionApply(packDir: string, _previewId: string): Promise<RecognitionApplyResult> {
      ctx.requireWorkspace(packDir);
      return {
        createdNodes: 0,
        updatedNodes: 0,
        preservedManualNodes: 0,
        proposalsCreated: 0,
        appliedMode: 'initialize',
      };
    },

    async mapRebuild(packDir: string): Promise<MapRebuildResult> {
      ctx.requireWorkspace(packDir);
      return {
        replacedNodes: 0,
        preservedManualNodes: 0,
        proposalsCreated: 0,
        report: emptyReport(),
      };
    },

    async featureGetDetail(packDir: string, nodeId: string): Promise<FeatureDetail> {
      const ws = ctx.requireWorkspace(packDir);
      const node = ws.nodes.get(nodeId);
      return {
        nodeId,
        key: `feat:${node?.routePath ?? nodeId}`,
        title: node?.title ?? nodeId,
        titleSource: 'route_title',
        routePath: node?.routePath ?? '',
        permissionKey: permByNode.get(nodeId) ?? node?.permissionKey ?? undefined,
        lockedFields: node?.lockedFields ?? [],
        subPages: [],
        operations: [],
        knowledge: [],
      };
    },

    async featureUpdatePermissionKey(
      packDir: string,
      nodeId: string,
      permissionKey: string,
    ): Promise<{ permissionKey: string; lockedFields: string[] }> {
      const ws = ctx.requireWorkspace(packDir);
      const clean = permissionKey.trim();
      permByNode.set(nodeId, clean);
      const node = ws.nodes.get(nodeId);
      if (node) {
        node.permissionKey = clean || null;
        if (!node.lockedFields.includes('permissionKey')) {
          node.lockedFields = [...node.lockedFields, 'permissionKey'];
        }
        if (clean) {
          node.missing = node.missing.filter((m) => m.code !== 'MISSING_PERMISSIONS');
        } else if (!node.missing.some((m) => m.code === 'MISSING_PERMISSIONS')) {
          node.missing = [
            ...node.missing,
            {
              code: 'MISSING_PERMISSIONS',
              passed: false,
              label: '缺权限标识',
              detail: '缺少权限声明',
              jumpSection: 'permissions',
            },
          ];
        }
        node.missingCount = node.missing.filter((m) => !m.passed).length;
        if (node.lightState !== 'dark') {
          node.lightState =
            node.missingCount === 0 && node.reviewStatus === 'reviewed'
              ? node.lightState === 'released'
                ? 'released'
                : 'lit'
              : 'warm';
        }
      }
      return { permissionKey: clean, lockedFields: node?.lockedFields ?? ['permissionKey'] };
    },

    async operationSetLight(
      packDir: string,
      nodeId: string,
      opKey: string,
      lit: boolean,
    ): Promise<OperationLightResult> {
      ctx.requireWorkspace(packDir);
      const state: 'dark' | 'lit' = lit ? 'lit' : 'dark';
      opLightByKey.set(`${nodeId}:${opKey}`, state);
      return {
        opKey,
        lightState: state,
        featureLightState: state,
        featureLitCount: lit ? 1 : 0,
        featureTotalCount: 1,
      };
    },

    async sourceSetRole(
      packDir: string,
      sourceId: string,
      role: SourceRole,
    ): Promise<SourceRecord> {
      const ws = ctx.requireWorkspace(packDir);
      const src = ws.sources.get(sourceId);
      if (!src) throw new Error(`SOURCE_NOT_FOUND: ${sourceId}`);
      src.role = role;
      src.effectiveRole = resolveRole(src.kind, role);
      return { ...src };
    },

    async recognitionSettingsGet(packDir: string): Promise<RecognitionSettings> {
      ctx.requireWorkspace(packDir);
      return (
        settingsByPack.get(packDir) ?? {
          langRules: [],
          aliases: {},
          entryFiles: [],
          docExcludeGlobs: [
            '**/code-review/**',
            '**/AI_CONTEXT.md',
            '**/CHANGELOG*',
            '**/CLAUDE.md',
            '**/AGENTS.md',
          ],
        }
      );
    },

    async recognitionSettingsSet(
      packDir: string,
      settings: RecognitionSettings,
    ): Promise<RecognitionSettings> {
      ctx.requireWorkspace(packDir);
      settingsByPack.set(packDir, settings);
      return settings;
    },
  };
}

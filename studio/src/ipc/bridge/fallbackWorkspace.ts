/**
 * In-memory workspace management fallback methods (contracts/tauri-ipc.md §1).
 */

import {
  createPackFromTemplate,
  type BenchmarkTemplateId,
} from '../../data/benchmarkTemplates';
import type {
  CreateProjectInput,
  ImportArchiveInput,
  ImportArchiveResult,
  OpenProjectResult,
  ProjectCardSummary,
} from '../../types/workbench';
import {
  NAMESPACE_PATTERN,
  buildNodesFromPack,
  createEmptyPack,
  recomputeStats,
  type InMemoryProjectWorkspace,
  type InMemoryStoreContext,
} from './fallbackState';

export function createWorkspaceFallback(ctx: InMemoryStoreContext) {
  return {
    async workspaceListProjects(tenantId: string): Promise<{ projects: ProjectCardSummary[] }> {
      const projects = Array.from(ctx.workspacesByDir.values())
        .filter((ws) => ws.summary.tenantId === tenantId)
        .map((ws) => ({ ...ws.summary }))
        .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
      return { projects };
    },

    async workspaceCreateProject(input: CreateProjectInput): Promise<{ project: ProjectCardSummary }> {
      if (!NAMESPACE_PATTERN.test(input.namespace)) {
        throw new Error(`命名空间 "${input.namespace}" 不合法，必须匹配 ^[a-z][a-z0-9_-]*$`);
      }
      if (input.packDir.includes('..')) {
        throw new Error('项目目录路径不允许包含目录穿越 (..)');
      }
      const now = new Date().toISOString();
      const pack = input.templateId
        ? createPackFromTemplate(input.templateId as BenchmarkTemplateId)
        : createEmptyPack(input.name, input.namespace, input.description);
      pack.manifest.name = input.name;
      pack.manifest.namespace = input.namespace;
      if (input.description) pack.manifest.description = input.description;

      const generated = buildNodesFromPack(pack, now);
      const ws: InMemoryProjectWorkspace = {
        summary: {
          projectId: `proj_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
          tenantId: input.tenantId,
          name: input.name,
          namespace: input.namespace,
          packDir: input.packDir,
          description: input.description,
          sourceCount: 0,
          sourceSummary: input.templateId ? '标杆模板初始化' : '尚未接入资料源',
          litCount: 0,
          totalCount: 0,
          pendingProposalCount: 0,
          latestReleaseVersion: null,
          updatedAt: now,
        },
        pack,
        nodes: generated.nodes,
        edges: generated.edges,
        sources: new Map(),
        facts: new Map(),
        proposals: new Map(),
        releases: [],
        drafts: [
          {
            snapshotId: 'snap_001',
            commitHash: 'init001',
            message: input.templateId
              ? `feat: 从模板 ${input.templateId} 初始化项目`
              : 'chore: 创建空白能力地图项目',
            createdAt: now,
            author: 'FDE Developer',
            changedFiles: ['pack.yaml', '.fde/workspace.json'],
          },
        ],
        jobs: new Map(),
      };
      recomputeStats(ws);
      ctx.workspacesByDir.set(input.packDir, ws);
      return { project: { ...ws.summary } };
    },

    async workspaceOpenProject(tenantId: string, packDir: string): Promise<OpenProjectResult> {
      const ws = ctx.requireWorkspace(packDir);
      if (ws.summary.tenantId !== tenantId && ws.summary.tenantId !== 'default') {
        throw new Error(`无权打开跨租户项目（当前租户 ${tenantId}）`);
      }
      return {
        project: { ...ws.summary },
        viewport: { x: 0, y: 0, zoom: 0.75 },
      };
    },

    async workspaceImportArchive(input: ImportArchiveInput): Promise<ImportArchiveResult> {
      const now = new Date().toISOString();
      const baseName =
        input.newName?.trim() ||
        input.archivePath.split('/').pop()?.replace(/\.fdepack\.tar\.gz$/, '') ||
        'imported-pack';
      const namespace = baseName
        .toLowerCase()
        .replace(/[^a-z0-9_-]/g, '-')
        .replace(/^[^a-z]+/, 'p');
      const readOnly = input.mode === 'readonly_preview';
      const packDir =
        input.targetDir?.trim() ||
        (readOnly
          ? `~/.fde-studio/tenants/${input.tenantId}/previews/${namespace}`
          : `./packs/${namespace}`);

      const pack = createPackFromTemplate('order-refund-pack');
      pack.manifest.name = baseName;
      pack.manifest.namespace = namespace;
      const generated = buildNodesFromPack(pack, now);

      const ws: InMemoryProjectWorkspace = {
        summary: {
          projectId: `proj_imp_${Date.now()}`,
          tenantId: input.tenantId,
          name: readOnly ? `${baseName}（只读预览）` : baseName,
          namespace,
          packDir,
          sourceCount: 1,
          sourceSummary: `导入自 ${input.archivePath}`,
          litCount: 0,
          totalCount: 0,
          pendingProposalCount: 0,
          latestReleaseVersion: '1.0.0',
          readOnly,
          updatedAt: now,
        },
        pack,
        nodes: generated.nodes,
        edges: generated.edges,
        sources: new Map(),
        facts: new Map(),
        proposals: new Map(),
        releases: [
          {
            version: '1.0.0',
            releasedAt: now,
            releaseNotes: `从历史归档 ${input.archivePath} 导入`,
            capabilityIds: Object.keys(pack.capabilities),
            sourcesDigest: 'sha256:archive-import',
            globalKBRefs: pack.global_kb_refs ?? [],
            archivePath: input.archivePath,
            sha256: 'sha256:archive100',
          },
        ],
        drafts: [],
        jobs: new Map(),
      };
      recomputeStats(ws);
      ctx.workspacesByDir.set(packDir, ws);
      return {
        project: { ...ws.summary },
        readOnly,
        viewport: { x: 0, y: 0, zoom: 0.75 },
      };
    },

    async workspaceRenameProject(
      tenantId: string,
      projectId: string,
      newName: string,
    ): Promise<{ project: ProjectCardSummary }> {
      const trimmed = newName.trim();
      if (!trimmed) throw new Error('项目名称不能为空');
      for (const ws of ctx.workspacesByDir.values()) {
        if (ws.summary.tenantId === tenantId && ws.summary.projectId === projectId) {
          ws.summary.name = trimmed;
          ws.pack.manifest.name = trimmed;
          ws.summary.updatedAt = new Date().toISOString();
          return { project: { ...ws.summary } };
        }
      }
      throw new Error(`未找到项目 ${projectId}`);
    },

    async workspaceRemoveProject(
      tenantId: string,
      projectId: string,
    ): Promise<{ removed: boolean }> {
      for (const [dir, ws] of ctx.workspacesByDir.entries()) {
        if (ws.summary.tenantId === tenantId && ws.summary.projectId === projectId) {
          ctx.workspacesByDir.delete(dir);
          return { removed: true };
        }
      }
      return { removed: false };
    },
  };
}

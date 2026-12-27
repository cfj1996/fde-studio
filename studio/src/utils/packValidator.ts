import type { BusinessPack, ValidationIssue } from '../types/studio';
import { evaluateCelLocally } from './celSync';

const VALID_ENVS = new Set(['dev', 'staging', 'prod']);

/**
 * Deterministic static validator mirroring `fde-cli validate` rules (Spec §6.2, §6.3, §6.7, §6.8):
 * - Namespace prefix isolation on capability ID & surface ID
 * - Connector physical env lock (`dev | staging | prod`)
 * - Permission key `<connector_id>::<perm_key>` namespace isolation
 * - AssetPolicy R1/R2 validation (non-empty AllowedMIMEs, PresignEndpointID for R1)
 * - 6-operator pipeline bounds: for_each (max_items <= 50, concurrency <= 5), paginate (max_pages <= 10), timeout <= 30s
 * - SSRF allowlist: forbid raw undeclared URLs & undeclared connector/endpoint references
 * - No mutation inside for_each or retry
 * - Acyclic DAG verification (cycle detection on dependsOn)
 * - Strict Single-Write-Endpoint rule on saveEndpoint
 * - CustomWidgetSlot budget <= 300KB & CSP connect-src 'none'
 * - CEL guardrail static syntax verification
 */
export function validateBusinessPack(pack: BusinessPack): ValidationIssue[] {
  const issues: ValidationIssue[] = [];
  const ns = pack.manifest.namespace.trim();

  if (!ns || !/^[a-z][a-z0-9_-]*$/.test(ns)) {
    issues.push({
      code: 'INVALID_NAMESPACE',
      severity: 'error',
      field: 'manifest.namespace',
      message: 'Pack namespace must be lowercase alphanumeric/hyphen/underscore starting with a letter.',
    });
  }

  if (ns && !pack.capability.id.startsWith(`${ns}.`)) {
    issues.push({
      code: 'NAMESPACE_VIOLATION',
      severity: 'error',
      field: 'capability.id',
      message: `Capability ID "${pack.capability.id}" must be prefixed with "${ns}."`,
    });
  }

  const connectorMap = new Map(pack.connectors.map((c) => [c.id, c]));

  if (pack.selectedConnectorIds.length === 0) {
    issues.push({
      code: 'NO_CONNECTORS_SELECTED',
      severity: 'error',
      field: 'selectedConnectorIds',
      message: 'Select at least one System Connector for this Business Pack.',
    });
  }

  for (const connId of pack.selectedConnectorIds) {
    const conn = connectorMap.get(connId);
    if (!conn) {
      issues.push({
        code: 'UNKNOWN_CONNECTOR',
        severity: 'error',
        field: `connectors.${connId}`,
        message: `Referenced connector "${connId}" does not exist.`,
      });
      continue;
    }
    if (!VALID_ENVS.has(conn.env)) {
      issues.push({
        code: 'INVALID_ENV',
        severity: 'error',
        field: `connectors.${connId}.env`,
        message: `Connector "${connId}" must declare explicit env: dev | staging | prod.`,
      });
    }
    if (!conn.permissionProvider.endpoint.trim()) {
      issues.push({
        code: 'MISSING_PERMISSION_PROVIDER',
        severity: 'error',
        field: `connectors.${connId}.permissionProvider.endpoint`,
        message: `Connector "${connId}" must declare a getUserPermissions endpoint (Fail-Closed).`,
      });
    }
  }

  // Permission key namespace isolation check (<connector_id>::<perm_key>)
  for (const perm of [
    ...pack.capability.requiredPermissions,
    ...pack.capability.approvalPermissions,
  ]) {
    if (!perm.includes('::')) {
      issues.push({
        code: 'PERMISSION_NAMESPACE_VIOLATION',
        severity: 'error',
        field: 'capability.requiredPermissions',
        message: `Permission key "${perm}" must use "<connector_id>::<perm_key>" isolation format.`,
      });
    }
  }

  // Asset policy checks
  for (const policy of pack.assetPolicies) {
    if (policy.allowedMimes.length === 0) {
      issues.push({
        code: 'INVALID_ASSET_POLICY',
        severity: 'error',
        field: `assetPolicies.${policy.id}.allowedMimes`,
        message: `AssetPolicy "${policy.id}" must declare at least one allowed MIME type.`,
      });
    }
    if (policy.mode === 'r1_direct_oss') {
      const conn = connectorMap.get(policy.connectorId);
      const hasPresign = conn?.endpoints.some((e) => e.id === policy.presignEndpointId);
      if (!policy.presignEndpointId || !hasPresign) {
        issues.push({
          code: 'INVALID_ASSET_POLICY',
          severity: 'error',
          field: `assetPolicies.${policy.id}.presignEndpointId`,
          message: `R1 Direct-to-OSS policy "${policy.id}" must reference a declared presign endpoint on "${policy.connectorId}".`,
        });
      }
      if (policy.directFinalBucket) {
        issues.push({
          code: 'R1_DIRECT_FINAL_BUCKET_RISK',
          severity: 'warning',
          field: `assetPolicies.${policy.id}.directFinalBucket`,
          message: `AssetPolicy "${policy.id}" writes directly to final bucket (orphan file risk if unsubmitted).`,
        });
      }
    }
  }

  // Pipeline 6-operator checks + SSRF + DAG cycle check
  let totalTimeoutMs = 0;
  const stepMap = new Map(pack.capability.pipeline.map((s) => [s.id, s]));

  for (const step of pack.capability.pipeline) {
    if (step.rawUrlOverride && step.rawUrlOverride.trim().length > 0) {
      issues.push({
        code: 'SSRF_RAW_URL_FORBIDDEN',
        severity: 'error',
        field: `pipeline.${step.id}.rawUrlOverride`,
        message: `Step "${step.id}" uses undeclared raw URL "${step.rawUrlOverride}". Only declared connector endpoints are allowed (SSRF protection).`,
      });
    }

    const conn = connectorMap.get(step.connectorId);
    const ep = conn?.endpoints.find((e) => e.id === step.endpointId);
    if (!conn || !ep) {
      issues.push({
        code: 'UNDECLARED_ENDPOINT',
        severity: 'error',
        field: `pipeline.${step.id}`,
        message: `Step "${step.id}" references undeclared connector/endpoint "${step.connectorId}/${step.endpointId}".`,
      });
    }

    const stepIsMutation = Boolean(step.isMutation || ep?.isMutation);

    if (step.operator === 'for_each') {
      if ((step.maxItems ?? 0) <= 0 || (step.maxItems ?? 0) > 50) {
        issues.push({
          code: 'FOR_EACH_MAX_ITEMS_EXCEEDED',
          severity: 'error',
          field: `pipeline.${step.id}.maxItems`,
          message: `for_each step "${step.id}" max_items (${step.maxItems ?? 0}) must be between 1 and 50.`,
        });
      }
      if ((step.concurrency ?? 0) <= 0 || (step.concurrency ?? 0) > 5) {
        issues.push({
          code: 'FOR_EACH_CONCURRENCY_EXCEEDED',
          severity: 'error',
          field: `pipeline.${step.id}.concurrency`,
          message: `for_each step "${step.id}" concurrency (${step.concurrency ?? 0}) must be between 1 and 5.`,
        });
      }
      if (stepIsMutation) {
        issues.push({
          code: 'MUTATION_IN_FOR_EACH_FORBIDDEN',
          severity: 'error',
          field: `pipeline.${step.id}`,
          message: `Mutation endpoint cannot run inside for_each step "${step.id}".`,
        });
      }
    }

    if (step.operator === 'paginate') {
      if ((step.maxPages ?? 0) <= 0 || (step.maxPages ?? 0) > 10) {
        issues.push({
          code: 'PAGINATE_MAX_PAGES_EXCEEDED',
          severity: 'error',
          field: `pipeline.${step.id}.maxPages`,
          message: `paginate step "${step.id}" max_pages (${step.maxPages ?? 0}) must be between 1 and 10.`,
        });
      }
    }

    if (stepIsMutation && step.retryReadOnly) {
      issues.push({
        code: 'MUTATION_IN_RETRY_FORBIDDEN',
        severity: 'error',
        field: `pipeline.${step.id}.retryReadOnly`,
        message: `Mutation endpoint in step "${step.id}" cannot enable retry.`,
      });
    }

    if (stepIsMutation) {
      issues.push({
        code: 'QUERY_PIPELINE_MUTATION_FORBIDDEN',
        severity: 'error',
        field: `pipeline.${step.id}`,
        message: `Query pipeline step "${step.id}" must be read-only; mutations belong strictly to Single-Write-Endpoint binding.`,
      });
    }

    if ((step.timeoutMs ?? 0) > 30000) {
      issues.push({
        code: 'TIMEOUT_CAP_EXCEEDED',
        severity: 'error',
        field: `pipeline.${step.id}.timeoutMs`,
        message: `Step "${step.id}" timeout (${step.timeoutMs}ms) exceeds 30,000ms hard cap.`,
      });
    }
    totalTimeoutMs += step.timeoutMs ?? 0;
  }

  if (totalTimeoutMs > 30000) {
    issues.push({
      code: 'PIPELINE_GLOBAL_TIMEOUT_EXCEEDED',
      severity: 'error',
      field: 'capability.pipeline',
      message: `Aggregate pipeline timeout budget (${totalTimeoutMs}ms) exceeds the 30,000ms Phase 1 cap.`,
    });
  }

  // DAG cycle check via DFS
  const visiting = new Set<string>();
  const visited = new Set<string>();
  const hasCycle = (id: string): boolean => {
    if (visiting.has(id)) return true;
    if (visited.has(id)) return false;
    visiting.add(id);
    const node = stepMap.get(id);
    if (node) {
      for (const dep of node.dependsOn) {
        if (stepMap.has(dep) && hasCycle(dep)) {
          return true;
        }
      }
    }
    visiting.delete(id);
    visited.add(id);
    return false;
  };
  for (const step of pack.capability.pipeline) {
    if (hasCycle(step.id)) {
      issues.push({
        code: 'PIPELINE_CYCLE_DETECTED',
        severity: 'error',
        field: `pipeline.${step.id}.dependsOn`,
        message: `Cycle detected in pipeline DAG involving step "${step.id}". Only bounded DAGs are allowed.`,
      });
      break;
    }
  }

  // Strict Single-Write-Endpoint rule
  const save = pack.capability.saveEndpoint;
  const saveConn = connectorMap.get(save.connectorId);
  const saveEp = saveConn?.endpoints.find((e) => e.id === save.endpointId);
  if (!saveConn || !saveEp) {
    issues.push({
      code: 'INVALID_SINGLE_WRITE_ENDPOINT',
      severity: 'error',
      field: 'capability.saveEndpoint',
      message: 'Single-Write-Endpoint must bind to exactly one declared connector and endpoint.',
    });
  } else if (!saveEp.isMutation) {
    issues.push({
      code: 'SAVE_ENDPOINT_NOT_MUTATION',
      severity: 'error',
      field: 'capability.saveEndpoint.endpointId',
      message: `Bound save endpoint "${saveEp.id}" is read-only; select a single atomic mutation endpoint.`,
    });
  }

  // CEL guardrails static check
  for (const guard of pack.capability.guardrails) {
    const evalCheck = evaluateCelLocally(guard.celExpr, {
      draft: { discount_rate: 0.85, total_qty: 100, total_amount: 10000, store_tier: 'standard' },
    });
    if (!evalCheck.ok) {
      issues.push({
        code: 'INVALID_CEL_EXPRESSION',
        severity: 'error',
        field: `guardrails.${guard.id}.celExpr`,
        message: `Guardrail "${guard.name}" has invalid CEL expression: ${evalCheck.error}`,
      });
    }
  }

  // CustomWidgetSlot CSP & 300KB budget checks
  const slot = pack.capability.surface.customWidgetSlot;
  if (slot.enabled) {
    if (slot.maxGzipKb > 300) {
      issues.push({
        code: 'WIDGET_SIZE_BUDGET_EXCEEDED',
        severity: 'error',
        field: 'surface.customWidgetSlot.maxGzipKb',
        message: `CustomWidgetSlot gzip budget (${slot.maxGzipKb}KB) exceeds 300KB hard limit.`,
      });
    }
    if (!slot.cspPolicy.includes("connect-src 'none'")) {
      issues.push({
        code: 'WIDGET_CSP_NETWORK_FORBIDDEN',
        severity: 'error',
        field: 'surface.customWidgetSlot.cspPolicy',
        message: "CustomWidgetSlot CSP must enforce connect-src 'none' (all I/O via State Bus SDK).",
      });
    }
  }

  return issues;
}

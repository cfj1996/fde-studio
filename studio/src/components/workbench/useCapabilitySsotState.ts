import { useEffect, useState } from 'react';
import type { ActionKind, ExecutionMode } from '../../types/workbench/ir';
import type {
  CapabilityYamlDocument,
  EscalationReasonView,
  InputMappingRow,
  OutputMappingRow,
  PermissionUnionView,
  ProposalPipelineStep,
  SideEffectClass,
} from '../../types/workbench/enrollment';
import {
  parseContractYamlToStrategy,
  serializeStrategyToContractYaml,
  type StrategyModel,
} from './dualLayerSync';

function readParsedArray<T>(parsed: Record<string, unknown> | undefined, key: string): T[] {
  const val = parsed?.[key];
  return Array.isArray(val) ? (val as T[]) : [];
}

export interface UseCapabilitySsotStateParams {
  packDir: string;
  capabilityId: string;
  actionKind: ActionKind;
  initialStrategy: StrategyModel;
  initialExecutionMode: ExecutionMode;
  onLoadCapabilityYaml?: (packDir: string, capabilityId: string) => Promise<CapabilityYamlDocument>;
  onSaveCapabilityYaml?: (
    packDir: string,
    capabilityId: string,
    yamlText: string,
    lockedFields?: string[],
  ) => Promise<CapabilityYamlDocument>;
}

/**
 * Disk SSOT YAML load/save + lossless L1/L2 dual-layer sync state hook for CapabilityWorkbench.
 */
export function useCapabilitySsotState({
  packDir,
  capabilityId,
  actionKind,
  initialStrategy,
  initialExecutionMode,
  onLoadCapabilityYaml,
  onSaveCapabilityYaml,
}: UseCapabilitySsotStateParams) {
  const [strategy, setStrategy] = useState<StrategyModel>(initialStrategy);
  const [yamlText, setYamlText] = useState<string>(() =>
    serializeStrategyToContractYaml(initialStrategy),
  );
  const [yamlPath, setYamlPath] = useState<string>(`capabilities/${capabilityId}.yaml`);
  const [specHash, setSpecHash] = useState<string>('');
  const [lockedFields, setLockedFields] = useState<string[]>([]);
  const [sideEffectClass, setSideEffectClass] = useState<SideEffectClass>(
    actionKind === 'mutation' ? 'mutation' : 'read_only',
  );
  const [postReadOnlyConfirmed, setPostReadOnlyConfirmed] = useState(false);
  const [escalationReasons, setEscalationReasons] = useState<EscalationReasonView[]>([]);
  const [pipelineSteps, setPipelineSteps] = useState<ProposalPipelineStep[]>([]);
  const [permissionUnion, setPermissionUnion] = useState<PermissionUnionView | null>(null);
  const [inputMappings, setInputMappings] = useState<InputMappingRow[]>([]);
  const [outputMappings, setOutputMappings] = useState<OutputMappingRow[]>([]);
  const [prunedFieldCount, setPrunedFieldCount] = useState(0);
  const [executionMode, setExecutionMode] = useState<ExecutionMode>(initialExecutionMode);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saveNotice, setSaveNotice] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setDirty(false);
    setSaveNotice(null);
    if (!onLoadCapabilityYaml) return;
    void onLoadCapabilityYaml(packDir, capabilityId)
      .then((doc) => {
        if (cancelled) return;
        setYamlPath(doc.yamlPath || `capabilities/${capabilityId}.yaml`);
        setYamlText(doc.yamlText);
        setSpecHash(doc.specHash);
        setStrategy((prev) => parseContractYamlToStrategy(doc.yamlText, prev));
        setLockedFields(doc.lockedFields ?? []);
        setSideEffectClass(doc.sideEffectClass);
        setPostReadOnlyConfirmed(Boolean(doc.postReadOnlyConfirmed));
        setEscalationReasons(doc.escalationReasons ?? []);
        if (doc.escalationReasons?.length > 0) setExecutionMode('managed_mcp');
        setPipelineSteps(readParsedArray<ProposalPipelineStep>(doc.parsed, 'pipelineSteps'));
        setInputMappings(readParsedArray<InputMappingRow>(doc.parsed, 'inputMappings'));
        setOutputMappings(readParsedArray<OutputMappingRow>(doc.parsed, 'outputMappings'));
        setPermissionUnion((doc.parsed?.permissionUnion as PermissionUnionView | undefined) ?? null);
        setPrunedFieldCount(Number(doc.parsed?.prunedFieldCount ?? 0));
      })
      .catch(() => {
        // Keep safe initial defaults if disk YAML is not yet materialized
      });
    return () => {
      cancelled = true;
    };
  }, [packDir, capabilityId, onLoadCapabilityYaml]);

  const handleStrategyChange = (next: StrategyModel) => {
    setStrategy(next);
    setYamlText(serializeStrategyToContractYaml(next));
    setDirty(true);
    setSaveNotice(null);
  };

  const handleYamlChange = (nextYaml: string) => {
    setYamlText(nextYaml);
    setStrategy((prev) => parseContractYamlToStrategy(nextYaml, prev));
    setDirty(true);
    setSaveNotice(null);
  };

  const handleToggleLockField = (fieldPath: string) => {
    setLockedFields((prev) =>
      prev.includes(fieldPath) ? prev.filter((f) => f !== fieldPath) : [...prev, fieldPath],
    );
    setDirty(true);
  };

  const handleSaveSsotYaml = async () => {
    if (!onSaveCapabilityYaml) return;
    setSaving(true);
    setSaveNotice(null);
    try {
      const saved = await onSaveCapabilityYaml(packDir, capabilityId, yamlText, lockedFields);
      setYamlPath(saved.yamlPath);
      setSpecHash(saved.specHash);
      setLockedFields(saved.lockedFields ?? lockedFields);
      setDirty(false);
      setSaveNotice(`已保存到磁盘 SSOT (${saved.yamlPath})`);
    } finally {
      setSaving(false);
    }
  };

  return {
    strategy, yamlText, yamlPath, specHash, lockedFields, sideEffectClass,
    postReadOnlyConfirmed, setPostReadOnlyConfirmed, escalationReasons,
    pipelineSteps, permissionUnion, inputMappings, outputMappings, prunedFieldCount,
    executionMode, setExecutionMode, dirty, saving, saveNotice,
    handleStrategyChange, handleYamlChange, handleToggleLockField, handleSaveSsotYaml,
  };
}

export type CapabilitySensitivity = '' | 'pii' | 'confidential' | 'opaque';

export interface CapabilityStubFieldSpec {
  type: string;
  required?: boolean;
  sensitivity?: CapabilitySensitivity | string;
  fields?: Record<string, CapabilityStubFieldSpec>;
  elem?: CapabilityStubFieldSpec;
}

export interface CapabilityExportStub {
  effect: 'read' | string;
  inputs?: Record<string, CapabilityStubFieldSpec>;
  output?: Record<string, CapabilityStubFieldSpec>;
  output_type?: string;
  worst_case_read_calls: number;
  deprecated?: string;
  summary?: string;
  example_mock?: unknown;
}

export interface PackContractStub {
  pack_id: string;
  version: string;
  bundle_sha256?: string;
  exported_contract_sha256?: string;
  exports: Record<string, CapabilityExportStub>;
}

export interface CapabilityGrantItem {
  id: string;
  tenant_id: string;
  consumer_pack_id: string;
  provider_pack_id: string;
  provider_version?: string;
  allowed_exports: string[];
  granted_by: string;
  granted_at: string;
  revoked_at?: string;
  revoked_by?: string;
  revoked_reason?: string;
}

export interface CreateCapabilityGrantInput {
  consumer_pack_id: string;
  provider_pack_id: string;
  provider_version?: string;
  allowed_exports: string[];
}

export interface ListCapabilityGrantsParams {
  consumer_pack_id?: string;
  provider_pack_id?: string;
  include_revoked?: boolean;
}

import type { AtomicAction, DataModel } from '../types/a2ui';
import { containsRawBase64Media } from '../bus/base64Guard';

/**
 * Typed async postMessage StateBus bridge protocol between the FDE Host and
 * `<iframe sandbox="allow-scripts">` CustomWidgetSlot sandboxes (Spec §5.2).
 */
export const WIDGET_BRIDGE_PROTOCOL = 'fde-widget-bridge/v1' as const;

export const WIDGET_MESSAGE_TYPES = [
  'fde:widget:init',
  'fde:widget:state',
  'fde:widget:action',
  'fde:widget:handoff',
  'fde:widget:error',
] as const;

export type WidgetBridgeMessageType = (typeof WIDGET_MESSAGE_TYPES)[number];

interface WidgetEnvelopeBase {
  protocol?: typeof WIDGET_BRIDGE_PROTOCOL;
  widgetId: string;
  channelId?: string;
  requestId?: string;
}

export interface WidgetInitPayload {
  workspaceId?: string;
  namespace?: string;
  readOnly?: boolean;
  version?: number;
  baseSnapshot?: DataModel;
  draftState?: DataModel;
  config?: Record<string, unknown>;
  /** Sent as `true` by the sandboxed widget when ready to receive state. */
  ready?: boolean;
}

export interface WidgetStatePayload {
  version: number;
  baseSnapshot?: DataModel;
  draftState: DataModel;
  readOnly?: boolean;
}

export type WidgetActionPayload = Omit<AtomicAction, 'baseVersion'>;

export interface WidgetHandoffPayload {
  capabilityId: string;
  packId?: string;
  title?: string;
  mappedParams?: Record<string, unknown>;
  reason?: string;
}

export interface WidgetErrorPayload {
  message: string;
  code?: string;
  stack?: string;
  fatal?: boolean;
}

export interface WidgetInitEnvelope extends WidgetEnvelopeBase {
  type: 'fde:widget:init';
  payload: WidgetInitPayload;
}

export interface WidgetStateEnvelope extends WidgetEnvelopeBase {
  type: 'fde:widget:state';
  payload: WidgetStatePayload;
}

export interface WidgetActionEnvelope extends WidgetEnvelopeBase {
  type: 'fde:widget:action';
  payload: WidgetActionPayload;
}

export interface WidgetHandoffEnvelope extends WidgetEnvelopeBase {
  type: 'fde:widget:handoff';
  payload: WidgetHandoffPayload;
}

export interface WidgetErrorEnvelope extends WidgetEnvelopeBase {
  type: 'fde:widget:error';
  payload: WidgetErrorPayload;
}

export type WidgetPostMessageEnvelope =
  | WidgetInitEnvelope
  | WidgetStateEnvelope
  | WidgetActionEnvelope
  | WidgetHandoffEnvelope
  | WidgetErrorEnvelope;

export interface WidgetMessageValidationOptions {
  /** Expected widget slot ID; mismatches are rejected. */
  expectedWidgetId?: string;
  /** Expected per-mount bridge channel nonce; if supplied on message, must match. */
  expectedChannelId?: string;
  /** When true, messages without a matching `channelId` are rejected. */
  requireChannelId?: boolean;
  /** Expected MessageEvent.source window (typically `iframe.contentWindow`). */
  expectedSource?: MessageEventSource | null;
  /**
   * Allowed MessageEvent origins. Defaults to opaque sandboxed iframe origin `'null'`
   * (plus empty string `''` produced by jsdom synthetic MessageEvents).
   */
  allowedOrigins?: readonly string[];
  /** Optional allowlist of message types permitted for this direction. */
  allowedTypes?: readonly WidgetBridgeMessageType[];
}

export type WidgetMessageValidationResult =
  | { ok: true; envelope: WidgetPostMessageEnvelope }
  | { ok: false; reason: string };

const MESSAGE_TYPE_SET: ReadonlySet<string> = new Set(WIDGET_MESSAGE_TYPES);
const FORBIDDEN_KEYS = new Set(['__proto__', 'constructor', 'prototype']);

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return false;
  }
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

function hasForbiddenKeysDeep(value: unknown, depth = 0): boolean {
  if (depth > 16 || value === null || typeof value !== 'object') {
    return false;
  }
  if (Array.isArray(value)) {
    return value.some((item) => hasForbiddenKeysDeep(item, depth + 1));
  }
  for (const key of Object.keys(value as Record<string, unknown>)) {
    if (FORBIDDEN_KEYS.has(key)) {
      return true;
    }
    if (hasForbiddenKeysDeep((value as Record<string, unknown>)[key], depth + 1)) {
      return true;
    }
  }
  return false;
}

function isOptionalString(value: unknown): value is string | undefined {
  return value === undefined || typeof value === 'string';
}

function isOptionalBoolean(value: unknown): value is boolean | undefined {
  return value === undefined || typeof value === 'boolean';
}

function isOptionalPlainObject(value: unknown): value is Record<string, unknown> | undefined {
  return value === undefined || isPlainObject(value);
}

/**
 * Strictly validates an arbitrary incoming postMessage payload against the
 * `WidgetPostMessageEnvelope` contract, rejecting unknown message types,
 * protocol mismatches, prototype-pollution keys, malformed payloads, and raw
 * base64 media blobs.
 */
export function validateWidgetMessage(
  raw: unknown,
  options: WidgetMessageValidationOptions = {},
): WidgetMessageValidationResult {
  if (!isPlainObject(raw)) {
    return { ok: false, reason: 'Widget bridge message must be a plain object' };
  }

  if (hasForbiddenKeysDeep(raw)) {
    return { ok: false, reason: 'Widget bridge message contains forbidden prototype keys' };
  }

  if (raw.protocol !== undefined && raw.protocol !== WIDGET_BRIDGE_PROTOCOL) {
    return {
      ok: false,
      reason: `Unsupported widget bridge protocol "${String(raw.protocol)}"`,
    };
  }

  if (typeof raw.type !== 'string' || !MESSAGE_TYPE_SET.has(raw.type)) {
    return { ok: false, reason: `Unknown widget bridge message type "${String(raw.type)}"` };
  }

  const msgType = raw.type as WidgetBridgeMessageType;
  if (options.allowedTypes && !options.allowedTypes.includes(msgType)) {
    return { ok: false, reason: `Widget bridge message type "${msgType}" is not permitted` };
  }

  if (typeof raw.widgetId !== 'string' || raw.widgetId.trim().length === 0) {
    return { ok: false, reason: 'Widget bridge message requires non-empty string widgetId' };
  }

  if (options.expectedWidgetId && raw.widgetId !== options.expectedWidgetId) {
    return {
      ok: false,
      reason: `Widget ID mismatch (expected "${options.expectedWidgetId}", got "${raw.widgetId}")`,
    };
  }

  if (!isOptionalString(raw.channelId) || !isOptionalString(raw.requestId)) {
    return { ok: false, reason: 'channelId and requestId must be strings when provided' };
  }

  if (options.expectedChannelId) {
    if (options.requireChannelId && raw.channelId !== options.expectedChannelId) {
      return { ok: false, reason: 'Missing or mismatched widget bridge channelId' };
    }
    if (raw.channelId !== undefined && raw.channelId !== options.expectedChannelId) {
      return { ok: false, reason: 'Widget bridge channelId mismatch' };
    }
  }

  if (!isPlainObject(raw.payload)) {
    return { ok: false, reason: 'Widget bridge message payload must be a plain object' };
  }

  const payload = raw.payload;

  switch (msgType) {
    case 'fde:widget:init': {
      if (
        !isOptionalString(payload.workspaceId) ||
        !isOptionalString(payload.namespace) ||
        !isOptionalBoolean(payload.readOnly) ||
        !isOptionalBoolean(payload.ready) ||
        !isOptionalPlainObject(payload.baseSnapshot) ||
        !isOptionalPlainObject(payload.draftState) ||
        !isOptionalPlainObject(payload.config)
      ) {
        return { ok: false, reason: 'Malformed fde:widget:init payload' };
      }
      if (
        payload.version !== undefined &&
        (typeof payload.version !== 'number' || !Number.isFinite(payload.version))
      ) {
        return { ok: false, reason: 'fde:widget:init version must be a finite number' };
      }
      return {
        ok: true,
        envelope: {
          protocol: WIDGET_BRIDGE_PROTOCOL,
          type: 'fde:widget:init',
          widgetId: raw.widgetId,
          ...(raw.channelId ? { channelId: raw.channelId } : {}),
          ...(raw.requestId ? { requestId: raw.requestId } : {}),
          payload: payload as WidgetInitPayload,
        },
      };
    }

    case 'fde:widget:state': {
      if (
        typeof payload.version !== 'number' ||
        !Number.isFinite(payload.version) ||
        !isPlainObject(payload.draftState) ||
        !isOptionalPlainObject(payload.baseSnapshot) ||
        !isOptionalBoolean(payload.readOnly)
      ) {
        return { ok: false, reason: 'Malformed fde:widget:state payload' };
      }
      return {
        ok: true,
        envelope: {
          protocol: WIDGET_BRIDGE_PROTOCOL,
          type: 'fde:widget:state',
          widgetId: raw.widgetId,
          ...(raw.channelId ? { channelId: raw.channelId } : {}),
          ...(raw.requestId ? { requestId: raw.requestId } : {}),
          payload: payload as unknown as WidgetStatePayload,
        },
      };
    }

    case 'fde:widget:action': {
      if (
        typeof payload.type !== 'string' ||
        payload.type.trim().length === 0 ||
        !isPlainObject(payload.payload) ||
        !isOptionalString(payload.targetId) ||
        !isOptionalString(payload.clientRequestId)
      ) {
        return { ok: false, reason: 'Malformed fde:widget:action payload' };
      }
      if (containsRawBase64Media(payload.payload)) {
        return {
          ok: false,
          reason: 'Raw base64 media payloads are forbidden in fde:widget:action messages',
        };
      }
      return {
        ok: true,
        envelope: {
          protocol: WIDGET_BRIDGE_PROTOCOL,
          type: 'fde:widget:action',
          widgetId: raw.widgetId,
          ...(raw.channelId ? { channelId: raw.channelId } : {}),
          ...(raw.requestId ? { requestId: raw.requestId } : {}),
          payload: {
            type: payload.type,
            ...(payload.targetId !== undefined ? { targetId: payload.targetId } : {}),
            ...(payload.clientRequestId !== undefined
              ? { clientRequestId: payload.clientRequestId }
              : {}),
            payload: payload.payload,
          },
        },
      };
    }

    case 'fde:widget:handoff': {
      if (
        typeof payload.capabilityId !== 'string' ||
        payload.capabilityId.trim().length === 0 ||
        !isOptionalString(payload.packId) ||
        !isOptionalString(payload.title) ||
        !isOptionalString(payload.reason) ||
        !isOptionalPlainObject(payload.mappedParams)
      ) {
        return { ok: false, reason: 'Malformed fde:widget:handoff payload' };
      }
      return {
        ok: true,
        envelope: {
          protocol: WIDGET_BRIDGE_PROTOCOL,
          type: 'fde:widget:handoff',
          widgetId: raw.widgetId,
          ...(raw.channelId ? { channelId: raw.channelId } : {}),
          ...(raw.requestId ? { requestId: raw.requestId } : {}),
          payload: {
            capabilityId: payload.capabilityId.trim(),
            ...(payload.packId !== undefined ? { packId: payload.packId } : {}),
            ...(payload.title !== undefined ? { title: payload.title } : {}),
            ...(payload.reason !== undefined ? { reason: payload.reason } : {}),
            ...(payload.mappedParams !== undefined ? { mappedParams: payload.mappedParams } : {}),
          },
        },
      };
    }

    case 'fde:widget:error': {
      if (
        typeof payload.message !== 'string' ||
        payload.message.trim().length === 0 ||
        !isOptionalString(payload.code) ||
        !isOptionalString(payload.stack) ||
        !isOptionalBoolean(payload.fatal)
      ) {
        return { ok: false, reason: 'Malformed fde:widget:error payload' };
      }
      return {
        ok: true,
        envelope: {
          protocol: WIDGET_BRIDGE_PROTOCOL,
          type: 'fde:widget:error',
          widgetId: raw.widgetId,
          ...(raw.channelId ? { channelId: raw.channelId } : {}),
          ...(raw.requestId ? { requestId: raw.requestId } : {}),
          payload: {
            message: payload.message,
            ...(payload.code !== undefined ? { code: payload.code } : {}),
            ...(payload.stack !== undefined ? { stack: payload.stack } : {}),
            ...(payload.fatal !== undefined ? { fatal: payload.fatal } : {}),
          },
        },
      };
    }
  }
}

/**
 * Validates a DOM `MessageEvent` from a sandboxed `<iframe sandbox="allow-scripts">`,
 * checking source window identity, opaque sandbox origin (`'null'`), and envelope schema.
 */
export function validateWidgetMessageEvent(
  event: MessageEvent,
  options: WidgetMessageValidationOptions = {},
): WidgetMessageValidationResult {
  if (options.expectedSource !== undefined && options.expectedSource !== null) {
    if (event.source !== options.expectedSource) {
      return { ok: false, reason: 'Rejected postMessage from non-sandbox window source' };
    }
  }

  const allowedOrigins = options.allowedOrigins ?? ['null', ''];
  if (!allowedOrigins.includes(event.origin)) {
    return {
      ok: false,
      reason: `Rejected postMessage from disallowed origin "${event.origin}"`,
    };
  }

  return validateWidgetMessage(event.data, options);
}

export function isWidgetPostMessageEnvelope(raw: unknown): raw is WidgetPostMessageEnvelope {
  return validateWidgetMessage(raw).ok;
}

export function createWidgetInitEnvelope(
  widgetId: string,
  payload: WidgetInitPayload,
  meta: { channelId?: string; requestId?: string } = {},
): WidgetInitEnvelope {
  return {
    protocol: WIDGET_BRIDGE_PROTOCOL,
    type: 'fde:widget:init',
    widgetId,
    ...(meta.channelId ? { channelId: meta.channelId } : {}),
    ...(meta.requestId ? { requestId: meta.requestId } : {}),
    payload,
  };
}

export function createWidgetStateEnvelope(
  widgetId: string,
  payload: WidgetStatePayload,
  meta: { channelId?: string; requestId?: string } = {},
): WidgetStateEnvelope {
  return {
    protocol: WIDGET_BRIDGE_PROTOCOL,
    type: 'fde:widget:state',
    widgetId,
    ...(meta.channelId ? { channelId: meta.channelId } : {}),
    ...(meta.requestId ? { requestId: meta.requestId } : {}),
    payload,
  };
}

export function createWidgetActionEnvelope(
  widgetId: string,
  payload: WidgetActionPayload,
  meta: { channelId?: string; requestId?: string } = {},
): WidgetActionEnvelope {
  return {
    protocol: WIDGET_BRIDGE_PROTOCOL,
    type: 'fde:widget:action',
    widgetId,
    ...(meta.channelId ? { channelId: meta.channelId } : {}),
    ...(meta.requestId ? { requestId: meta.requestId } : {}),
    payload,
  };
}

export function createWidgetHandoffEnvelope(
  widgetId: string,
  payload: WidgetHandoffPayload,
  meta: { channelId?: string; requestId?: string } = {},
): WidgetHandoffEnvelope {
  return {
    protocol: WIDGET_BRIDGE_PROTOCOL,
    type: 'fde:widget:handoff',
    widgetId,
    ...(meta.channelId ? { channelId: meta.channelId } : {}),
    ...(meta.requestId ? { requestId: meta.requestId } : {}),
    payload,
  };
}

export function createWidgetErrorEnvelope(
  widgetId: string,
  payload: WidgetErrorPayload,
  meta: { channelId?: string; requestId?: string } = {},
): WidgetErrorEnvelope {
  return {
    protocol: WIDGET_BRIDGE_PROTOCOL,
    type: 'fde:widget:error',
    widgetId,
    ...(meta.channelId ? { channelId: meta.channelId } : {}),
    ...(meta.requestId ? { requestId: meta.requestId } : {}),
    payload,
  };
}

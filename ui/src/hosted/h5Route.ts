export type H5RouteKind = 'home' | 'approval' | 'draft' | 'bind';

export interface ParsedH5Route {
  kind: H5RouteKind;
  approvalId: string;
  draftId: string;
  sessionId: string;
  packId: string;
  opId: string;
  bindCode: string;
  legacyBindRejected: boolean;
  oauthCode: string;
  oauthState: string;
  oauthIss: string;
  resumeApprovalId: string;
}

export function parseH5Route(locationLike?: { pathname: string; search: string }): ParsedH5Route {
  const loc =
    locationLike ??
    (typeof window !== 'undefined'
      ? { pathname: window.location.pathname, search: window.location.search }
      : { pathname: '/h5/', search: '' });

  const sp = new URLSearchParams(loc.search);
  const path = loc.pathname.replace(/\/+$/, '');

  const approvalMatch = /\/approvals\/([^/]+)$/.exec(path);
  const draftMatch = /\/draft\/([^/]+)$/.exec(path);
  const isBindPath = /\/bind$/.test(path);

  const approvalId = (approvalMatch ? decodeURIComponent(approvalMatch[1]) : sp.get('approval_id') ?? '').trim();
  const draftId = (draftMatch ? decodeURIComponent(draftMatch[1]) : sp.get('draft_id') ?? '').trim();
  const sessionId = (sp.get('session_id') ?? '').trim();
  const packId = (sp.get('pack_id') ?? '').trim();
  const opId = (sp.get('op_id') ?? '').trim();
  const bindCode = (sp.get('bind_code') ?? '').trim();
  const legacyBindImUser = (sp.get('bind_im_user') ?? '').trim();
  const legacyBindRejected = Boolean(legacyBindImUser);
  const oauthCode = (sp.get('code') ?? '').trim();
  const oauthState = (sp.get('state') ?? '').trim();
  const oauthIss = (sp.get('iss') ?? '').trim();
  const resumeApprovalId = (sp.get('resume_approval_id') ?? '').trim();

  let kind: H5RouteKind = 'home';
  if (isBindPath || bindCode || legacyBindRejected) {
    kind = 'bind';
  } else if (approvalId) {
    kind = 'approval';
  } else if (draftId || sessionId || packId) {
    kind = 'draft';
  }

  return {
    kind,
    approvalId,
    draftId,
    sessionId,
    packId,
    opId,
    bindCode,
    legacyBindRejected,
    oauthCode,
    oauthState,
    oauthIss,
    resumeApprovalId,
  };
}

export function detectImEnvironment(): 'wecom' | 'dingtalk' | 'feishu' | null {
  if (typeof navigator === 'undefined') return null;
  const ua = navigator.userAgent.toLowerCase();
  if (ua.includes('wxwork')) return 'wecom';
  if (ua.includes('dingtalk')) return 'dingtalk';
  if (ua.includes('lark') || ua.includes('feishu')) return 'feishu';
  return null;
}

export function stripOAuthParamsFromUrl(): void {
  if (typeof window === 'undefined') return;
  const url = new URL(window.location.href);
  url.searchParams.delete('code');
  url.searchParams.delete('state');
  url.searchParams.delete('iss');
  window.history.replaceState({}, '', `${url.pathname}${url.search}${url.hash}`);
}

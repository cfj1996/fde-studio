import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Drawer,
  Form,
  Input,
  InputNumber,
  message,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  Check,
  Copy,
  KeyRound,
  LogOut,
  MailPlus,
  RefreshCw,
  RotateCcw,
  ShieldBan,
  Trash2,
  UserCog,
  X,
} from 'lucide-react';

type AccountRole = 'tenant_admin' | 'operator' | 'auditor' | 'fde_developer' | 'member';

interface UserRow {
  user_id: string;
  tenant_id: string;
  email: string;
  display_name: string;
  role: AccountRole;
  status: 'invited' | 'active' | 'disabled';
  auth_source: string;
  last_login_at?: string;
  created_at: string;
}

interface InviteRow {
  invite_id: string;
  email: string;
  display_name?: string;
  role: AccountRole;
  invited_by: string;
  expires_at: string;
  accepted_at?: string;
  revoked_at?: string;
  created_at: string;
}

interface DevTokenRow {
  token_id: string;
  user_id: string;
  name: string;
  scopes: string[];
  expires_at: string;
  revoked_at?: string;
  created_at: string;
}

interface AccessRequestRow {
  request_id: string;
  user_id: string;
  module_id: string;
  requested_actions: string[];
  reason?: string;
  status: 'pending' | 'approved' | 'rejected';
  decided_by?: string;
  created_at: string;
}

interface SessionRow {
  session_id: string;
  device_name?: string;
  user_agent?: string;
  ip_addr?: string;
  last_active_at: string;
  expires_at: string;
}

const ROLE_META: Record<AccountRole, { label: string; color: string }> = {
  tenant_admin: { label: '主管理员', color: 'blue' },
  operator: { label: '子管理员', color: 'cyan' },
  auditor: { label: '审计员', color: 'purple' },
  fde_developer: { label: 'Studio 开发者', color: 'geekblue' },
  member: { label: '业务员工', color: 'default' },
};

const DEMO_USERS: UserRow[] = [
  {
    user_id: 'usr_demo_admin',
    tenant_id: 'default',
    email: 'admin@acme.com',
    display_name: '陈管理员',
    role: 'tenant_admin',
    status: 'active',
    auth_source: 'local',
    created_at: '2026-12-28T01:00:00Z',
  },
  {
    user_id: 'usr_demo_dev',
    tenant_id: 'default',
    email: 'dev@acme.com',
    display_name: '林研发',
    role: 'fde_developer',
    status: 'active',
    auth_source: 'local',
    created_at: '2026-12-28T01:15:00Z',
  },
  {
    user_id: 'usr_demo_member',
    tenant_id: 'default',
    email: 'sales@acme.com',
    display_name: '周运营',
    role: 'member',
    status: 'active',
    auth_source: 'feishu',
    created_at: '2026-12-28T01:30:00Z',
  },
];

const DEMO_INVITES: InviteRow[] = [
  {
    invite_id: 'inv_demo_01',
    email: 'ops@acme.com',
    display_name: '王运维',
    role: 'operator',
    invited_by: 'usr_demo_admin',
    expires_at: '2026-12-31T01:00:00Z',
    created_at: '2026-12-28T02:00:00Z',
  },
];

const DEMO_REQUESTS: AccessRequestRow[] = [
  {
    request_id: 'areq_demo_01',
    user_id: 'usr_demo_member',
    module_id: 'mall.orders.refund',
    requested_actions: ['read', 'stage'],
    reason: '双十二售后值班需要发起退款草稿',
    status: 'pending',
    created_at: '2026-12-28T02:10:00Z',
  },
];

export interface AccountsPageProps {
  accessToken?: string | null;
  mode: 'live' | 'demo';
}

export function AccountsPage({ accessToken, mode }: AccountsPageProps) {
  const [users, setUsers] = useState<UserRow[]>([]);
  const [invites, setInvites] = useState<InviteRow[]>([]);
  const [tokens, setTokens] = useState<DevTokenRow[]>([]);
  const [requests, setRequests] = useState<AccessRequestRow[]>([]);
  const [sessions, setSessions] = useState<SessionRow[]>([]);
  const [loading, setLoading] = useState(false);

  const [inviteOpen, setInviteOpen] = useState(false);
  const [inviteResult, setInviteResult] = useState<{ url: string; token: string } | null>(null);
  const [resetResult, setResetResult] = useState<{ email: string; url: string } | null>(null);
  const [tokenOpen, setTokenOpen] = useState<UserRow | null>(null);
  const [tokenResult, setTokenResult] = useState<string | null>(null);
  const [editUser, setEditUser] = useState<UserRow | null>(null);
  const [inviteForm] = Form.useForm();
  const [tokenForm] = Form.useForm();
  const [editForm] = Form.useForm();
  const [pwdForm] = Form.useForm();

  const authHeaders = useCallback((): HeadersInit => {
    const h: Record<string, string> = { 'Content-Type': 'application/json' };
    if (accessToken) {
      h.Authorization = `Bearer ${accessToken}`;
    }
    return h;
  }, [accessToken]);

  const loadAll = useCallback(async () => {
    if (mode === 'demo' || !accessToken) {
      setUsers(DEMO_USERS);
      setInvites(DEMO_INVITES);
      setTokens([
        {
          token_id: 'dtok_demo_01',
          user_id: 'usr_demo_dev',
          name: 'MacBook Studio',
          scopes: ['pack:submit', 'catalog:read'],
          expires_at: '2027-01-28T01:00:00Z',
          created_at: '2026-12-28T01:20:00Z',
        },
      ]);
      setRequests(DEMO_REQUESTS);
      setSessions([
        {
          session_id: 'sid_demo_01',
          device_name: 'Chrome on macOS',
          ip_addr: '127.0.0.1',
          last_active_at: '2026-12-28T02:30:00Z',
          expires_at: '2027-01-11T02:30:00Z',
        },
      ]);
      return;
    }
    setLoading(true);
    try {
      const [uRes, iRes, tRes, rRes, sRes] = await Promise.all([
        fetch('/hub/api/control/v1/accounts/users', { headers: authHeaders() }),
        fetch('/hub/api/control/v1/accounts/invites', { headers: authHeaders() }),
        fetch('/hub/api/control/v1/accounts/developer-tokens', { headers: authHeaders() }),
        fetch('/hub/api/control/v1/accounts/access-requests', { headers: authHeaders() }),
        fetch('/hub/api/api/v1/auth/sessions', { headers: authHeaders() }),
      ]);
      const [uData, iData, tData, rData, sData] = await Promise.all([
        uRes.json(),
        iRes.json(),
        tRes.json(),
        rRes.json(),
        sRes.json(),
      ]);
      setUsers(uData.users ?? []);
      setInvites(iData.invites ?? []);
      setTokens(tData.tokens ?? []);
      setRequests(rData.requests ?? []);
      setSessions(sData.sessions ?? []);
    } catch {
      message.error('加载账号数据失败');
    } finally {
      setLoading(false);
    }
  }, [accessToken, authHeaders, mode]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const copyText = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success('已复制到剪贴板');
    } catch {
      message.info('请手动复制');
    }
  };

  const handleCreateInvite = async (values: {
    email: string;
    display_name?: string;
    role: AccountRole;
    ttl_hours: number;
  }) => {
    if (mode === 'demo' || !accessToken) {
      const fakeId = `inv_${Date.now().toString(36)}`;
      const fakeTok = `invtok_demo_${Math.random().toString(36).slice(2, 10)}`;
      setInvites((prev) => [
        {
          invite_id: fakeId,
          email: values.email,
          display_name: values.display_name,
          role: values.role,
          invited_by: 'usr_demo_admin',
          expires_at: new Date(Date.now() + values.ttl_hours * 3600_000).toISOString(),
          created_at: new Date().toISOString(),
        },
        ...prev,
      ]);
      setInviteResult({
        url: `${window.location.origin}/hub/?invite_id=${fakeId}&token=${fakeTok}`,
        token: fakeTok,
      });
      setInviteOpen(false);
      inviteForm.resetFields();
      return;
    }
    const resp = await fetch('/hub/api/control/v1/accounts/invites', {
      method: 'POST',
      headers: authHeaders(),
      body: JSON.stringify(values),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '创建邀请失败');
      return;
    }
    const url = data.invite_url
      ? `${window.location.origin}${data.invite_url}`
      : `${window.location.origin}/hub/?invite_id=${data.invite.invite_id}&token=${data.invite_token}`;
    setInviteResult({ url, token: data.invite_token });
    setInviteOpen(false);
    inviteForm.resetFields();
    void loadAll();
  };

  const handleResendInvite = async (invite: InviteRow) => {
    if (mode === 'demo' || !accessToken) {
      const fakeId = `inv_${Date.now().toString(36)}`;
      const fakeTok = `invtok_demo_${Math.random().toString(36).slice(2, 10)}`;
      const nowIso = new Date().toISOString();
      setInvites((prev) => [
        {
          invite_id: fakeId,
          email: invite.email,
          display_name: invite.display_name,
          role: invite.role,
          invited_by: 'usr_demo_admin',
          expires_at: new Date(Date.now() + 72 * 3600_000).toISOString(),
          created_at: nowIso,
        },
        ...prev.map((item) =>
          item.invite_id === invite.invite_id ? { ...item, revoked_at: nowIso } : item,
        ),
      ]);
      setInviteResult({
        url: `${window.location.origin}/hub/?tenant_id=default&invite_id=${fakeId}&token=${fakeTok}`,
        token: fakeTok,
      });
      message.success('已作废旧邀请并生成新链接（演示模式）');
      return;
    }
    const resp = await fetch(`/hub/api/control/v1/accounts/invites/${invite.invite_id}/resend`, {
      method: 'POST',
      headers: authHeaders(),
      body: JSON.stringify({ ttl_hours: 72 }),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '重发邀请失败');
      return;
    }
    const url = data.invite_url
      ? `${window.location.origin}${data.invite_url}`
      : `${window.location.origin}/hub/?invite_id=${data.invite.invite_id}&token=${data.invite_token}`;
    setInviteResult({ url, token: data.invite_token });
    message.success('已作废旧邀请并生成新一次性链接');
    void loadAll();
  };

  const handleDisableUser = async (userId: string) => {
    if (mode === 'demo' || !accessToken) {
      setUsers((prev) =>
        prev.map((u) => (u.user_id === userId ? { ...u, status: 'disabled' } : u)),
      );
      message.success('已禁用账号并递增 pe（演示模式）');
      return;
    }
    const resp = await fetch(`/hub/api/control/v1/accounts/users/${userId}/disable`, {
      method: 'POST',
      headers: authHeaders(),
    });
    if (!resp.ok) {
      message.error('禁用账号失败');
      return;
    }
    message.success('已禁用账号，已吊销其全部开发者令牌并递增 pe');
    void loadAll();
  };

  const handleIssueToken = async (values: { name: string; ttl_days: number }) => {
    if (!tokenOpen) return;
    if (mode === 'demo' || !accessToken) {
      const fakeTok = `fdetok_demo_${Math.random().toString(36).slice(2, 16)}`;
      setTokenResult(fakeTok);
      setTokenOpen(null);
      tokenForm.resetFields();
      return;
    }
    const resp = await fetch(
      `/hub/api/control/v1/accounts/users/${tokenOpen.user_id}/developer-tokens`,
      {
        method: 'POST',
        headers: authHeaders(),
        body: JSON.stringify(values),
      },
    );
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '签发令牌失败');
      return;
    }
    setTokenResult(data.plaintext_token);
    setTokenOpen(null);
    tokenForm.resetFields();
    void loadAll();
  };

  const handleDecideRequest = async (requestId: string, approve: boolean) => {
    if (mode === 'demo' || !accessToken) {
      setRequests((prev) =>
        prev.map((r) =>
          r.request_id === requestId
            ? { ...r, status: approve ? 'approved' : 'rejected', decided_by: 'usr_demo_admin' }
            : r,
        ),
      );
      message.success(approve ? '已通过权限申请（演示）' : '已拒绝申请（演示）');
      return;
    }
    const resp = await fetch(
      `/hub/api/control/v1/accounts/access-requests/${requestId}/decide`,
      {
        method: 'POST',
        headers: authHeaders(),
        body: JSON.stringify({ approve }),
      },
    );
    if (!resp.ok) {
      message.error('审批失败');
      return;
    }
    message.success(approve ? '已通过申请' : '已拒绝申请');
    void loadAll();
  };

  const handleUpdateUser = async (values: {
    display_name: string;
    role: AccountRole;
    status: UserRow['status'];
  }) => {
    if (!editUser) return;
    if (mode === 'demo' || !accessToken) {
      setUsers((prev) =>
        prev.map((u) => (u.user_id === editUser.user_id ? { ...u, ...values } : u)),
      );
      message.success('已更新成员信息（演示模式）');
      setEditUser(null);
      return;
    }
    const resp = await fetch(`/hub/api/control/v1/accounts/users/${editUser.user_id}`, {
      method: 'PATCH',
      headers: authHeaders(),
      body: JSON.stringify(values),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '更新成员失败');
      return;
    }
    message.success('已更新成员信息');
    setEditUser(null);
    void loadAll();
  };

  const handleRevokeInvite = async (inviteId: string) => {
    if (mode === 'demo' || !accessToken) {
      setInvites((prev) =>
        prev.map((inv) =>
          inv.invite_id === inviteId ? { ...inv, revoked_at: new Date().toISOString() } : inv,
        ),
      );
      message.success('已作废邀请（演示模式）');
      return;
    }
    const resp = await fetch(`/hub/api/control/v1/accounts/invites/${inviteId}/revoke`, {
      method: 'POST',
      headers: authHeaders(),
    });
    if (!resp.ok) {
      message.error('作废邀请失败');
      return;
    }
    message.success('已作废邀请');
    void loadAll();
  };

  const handleRevokeToken = async (tokenId: string) => {
    if (mode === 'demo' || !accessToken) {
      setTokens((prev) =>
        prev.map((tok) =>
          tok.token_id === tokenId ? { ...tok, revoked_at: new Date().toISOString() } : tok,
        ),
      );
      message.success('已吊销开发者令牌（演示模式）');
      return;
    }
    const resp = await fetch(`/hub/api/control/v1/accounts/developer-tokens/${tokenId}`, {
      method: 'DELETE',
      headers: authHeaders(),
    });
    if (!resp.ok) {
      message.error('吊销令牌失败');
      return;
    }
    message.success('已吊销开发者令牌');
    void loadAll();
  };

  const handleKickSession = async (sessionId: string) => {
    if (mode === 'demo' || !accessToken) {
      setSessions((prev) => prev.filter((s) => s.session_id !== sessionId));
      message.success('已踢出设备会话（演示模式）');
      return;
    }
    const resp = await fetch(`/hub/api/api/v1/auth/sessions/${sessionId}`, {
      method: 'DELETE',
      headers: authHeaders(),
    });
    if (!resp.ok) {
      message.error('踢出设备失败');
      return;
    }
    message.success('已踢出该设备');
    void loadAll();
  };

  const handleRevokeAllSessions = async () => {
    if (mode === 'demo' || !accessToken) {
      setSessions([]);
      message.success('已退出全部设备并递增 pe（演示模式）');
      return;
    }
    const resp = await fetch('/hub/api/api/v1/auth/sessions/revoke-all', {
      method: 'POST',
      headers: authHeaders(),
      credentials: 'include',
    });
    if (!resp.ok) {
      message.error('操作失败');
      return;
    }
    message.success('已退出全部设备并递增 pe');
    setSessions([]);
  };

  const handleIssuePasswordReset = async (u: UserRow) => {
    if (mode === 'demo' || !accessToken) {
      const fakeId = `rst_${Date.now().toString(36)}`;
      const fakeTok = `rsttok_demo_${Math.random().toString(36).slice(2, 10)}`;
      setResetResult({
        email: u.email,
        url: `${window.location.origin}/hub/?reset_id=${fakeId}&token=${fakeTok}`,
      });
      return;
    }
    const resp = await fetch(`/hub/api/control/v1/accounts/users/${u.user_id}/password-reset`, {
      method: 'POST',
      headers: authHeaders(),
      body: JSON.stringify({ ttl_hours: 24 }),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '生成重置密码链接失败');
      return;
    }
    setResetResult({
      email: u.email,
      url: `${window.location.origin}${data.reset_url}`,
    });
  };

  const handleChangeOwnPassword = async (values: {
    current_password: string;
    new_password: string;
    confirm_password: string;
  }) => {
    if (values.new_password !== values.confirm_password) {
      message.error('两次输入的新密码不一致');
      return;
    }
    if (mode === 'demo' || !accessToken) {
      pwdForm.resetFields();
      message.success('密码已修改，历史设备会话已下线（演示模式）');
      return;
    }
    const resp = await fetch('/hub/api/api/v1/auth/password/change', {
      method: 'POST',
      headers: authHeaders(),
      credentials: 'include',
      body: JSON.stringify({
        current_password: values.current_password,
        new_password: values.new_password,
      }),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '修改密码失败');
      return;
    }
    pwdForm.resetFields();
    message.success('密码修改成功，所有设备会话已下线，请重新登录');
  };

  const userColumns: ColumnsType<UserRow> = [
    {
      title: '成员',
      dataIndex: 'display_name',
      render: (_, r) => (
        <div>
          <div style={{ fontWeight: 600 }}>{r.display_name}</div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {r.email}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: '角色',
      dataIndex: 'role',
      render: (role: AccountRole) => {
        const m = ROLE_META[role] ?? { label: role, color: 'default' };
        return <Tag color={m.color}>{m.label}</Tag>;
      },
    },
    {
      title: '来源',
      dataIndex: 'auth_source',
      render: (src: string) => <Tag>{src}</Tag>,
    },
    {
      title: '状态',
      dataIndex: 'status',
      render: (st: UserRow['status']) => (
        <Tag color={st === 'active' ? 'success' : st === 'disabled' ? 'error' : 'warning'}>
          {st === 'active' ? '正常' : st === 'disabled' ? '已禁用' : '待激活'}
        </Tag>
      ),
    },
    {
      title: '操作',
      key: 'actions',
      render: (_, r) => (
        <Space size={4}>
          <Button
            size="small"
            icon={<UserCog size={13} />}
            onClick={() => {
              setEditUser(r);
              editForm.setFieldsValue({
                display_name: r.display_name,
                role: r.role,
                status: r.status,
              });
            }}
          >
            编辑
          </Button>
          <Button
            size="small"
            icon={<KeyRound size={13} />}
            onClick={() => void handleIssuePasswordReset(r)}
          >
            重置密码
          </Button>
          {r.status === 'active' && (r.role === 'fde_developer' || r.role === 'tenant_admin') && (
            <Button
              size="small"
              icon={<KeyRound size={13} />}
              onClick={() => setTokenOpen(r)}
            >
              签发令牌
            </Button>
          )}
          {r.status === 'active' && r.role !== 'tenant_admin' && (
            <Popconfirm
              title="确定禁用该账号？"
              description="禁用后将立即吊销其开发者令牌并递增 pe 强制踢下线。"
              onConfirm={() => handleDisableUser(r.user_id)}
            >
              <Button size="small" danger icon={<ShieldBan size={13} />}>
                禁用
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ];

  const inviteColumns: ColumnsType<InviteRow> = [
    { title: '被邀请邮箱', dataIndex: 'email' },
    { title: '姓名', dataIndex: 'display_name', render: (v) => v || '-' },
    {
      title: '角色',
      dataIndex: 'role',
      render: (role: AccountRole) => {
        const m = ROLE_META[role] ?? { label: role, color: 'default' };
        return <Tag color={m.color}>{m.label}</Tag>;
      },
    },
    {
      title: '状态',
      key: 'state',
      render: (_, r) => {
        if (r.accepted_at) return <Tag color="success">已激活</Tag>;
        if (r.revoked_at) return <Tag color="error">已作废</Tag>;
        if (new Date(r.expires_at).getTime() <= Date.now()) {
          return <Tag color="warning">已过期</Tag>;
        }
        return <Tag color="processing">待激活</Tag>;
      },
    },
    {
      title: '过期时间',
      dataIndex: 'expires_at',
      render: (v: string) => new Date(v).toLocaleString('zh-CN'),
    },
    {
      title: '操作',
      key: 'ops',
      render: (_, r) =>
        !r.accepted_at ? (
          <Space size={4}>
            <Popconfirm
              title="确定重新生成邀请链接？"
              description="旧邀请链接将立即失效，并生成一条新的 72 小时一次性链接。"
              onConfirm={() => handleResendInvite(r)}
            >
              <Button size="small" icon={<RotateCcw size={13} />}>
                重发
              </Button>
            </Popconfirm>
            {!r.revoked_at && (
              <Popconfirm title="确定作废该邀请链接？" onConfirm={() => handleRevokeInvite(r.invite_id)}>
                <Button size="small" danger icon={<Trash2 size={13} />}>
                  作废
                </Button>
              </Popconfirm>
            )}
          </Space>
        ) : null,
    },
  ];

  const requestColumns: ColumnsType<AccessRequestRow> = [
    { title: '申请人 ID', dataIndex: 'user_id', render: (v) => <code>{v}</code> },
    { title: '申请模块', dataIndex: 'module_id', render: (v) => <code>{v}</code> },
    {
      title: '动作',
      dataIndex: 'requested_actions',
      render: (acts: string[]) => acts.map((a) => <Tag key={a}>{a}</Tag>),
    },
    { title: '申请理由', dataIndex: 'reason', render: (v) => v || '-' },
    {
      title: '状态',
      dataIndex: 'status',
      render: (st: AccessRequestRow['status']) => (
        <Tag color={st === 'approved' ? 'success' : st === 'rejected' ? 'error' : 'warning'}>
          {st === 'approved' ? '已通过' : st === 'rejected' ? '已拒绝' : '待审批'}
        </Tag>
      ),
    },
    {
      title: '操作',
      key: 'ops',
      render: (_, r) =>
        r.status === 'pending' ? (
          <Space size={4}>
            <Button
              size="small"
              type="primary"
              icon={<Check size={13} />}
              onClick={() => handleDecideRequest(r.request_id, true)}
            >
              通过
            </Button>
            <Button
              size="small"
              danger
              icon={<X size={13} />}
              onClick={() => handleDecideRequest(r.request_id, false)}
            >
              拒绝
            </Button>
          </Space>
        ) : (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {r.decided_by || '-'}
          </Typography.Text>
        ),
    },
  ];

  const tokenColumns: ColumnsType<DevTokenRow> = [
    { title: '名称', dataIndex: 'name' },
    { title: '所属用户', dataIndex: 'user_id', render: (v) => <code>{v}</code> },
    {
      title: '作用域',
      dataIndex: 'scopes',
      render: (ss: string[]) => ss.map((s) => <Tag key={s}>{s}</Tag>),
    },
    {
      title: '状态',
      key: 'status',
      render: (_, r) =>
        r.revoked_at ? <Tag color="error">已吊销</Tag> : <Tag color="success">有效</Tag>,
    },
    {
      title: '过期时间',
      dataIndex: 'expires_at',
      render: (v: string) => new Date(v).toLocaleString('zh-CN'),
    },
    {
      title: '操作',
      key: 'ops',
      render: (_, r) =>
        !r.revoked_at ? (
          <Popconfirm
            title="确定吊销该开发者令牌？"
            description="吊销后 FDE Studio 使用该令牌将立即返回 401。"
            onConfirm={() => handleRevokeToken(r.token_id)}
          >
            <Button size="small" danger icon={<Trash2 size={13} />}>
              吊销
            </Button>
          </Popconfirm>
        ) : null,
    },
  ];

  const sessionColumns: ColumnsType<SessionRow> = [
    {
      title: '设备',
      dataIndex: 'device_name',
      render: (v, r) => (
        <div>
          <div style={{ fontWeight: 600 }}>{v || '未知设备'}</div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {r.ip_addr || '-'}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: '最近活跃',
      dataIndex: 'last_active_at',
      render: (v: string) => new Date(v).toLocaleString('zh-CN'),
    },
    {
      title: '过期时间',
      dataIndex: 'expires_at',
      render: (v: string) => new Date(v).toLocaleString('zh-CN'),
    },
    {
      title: '操作',
      key: 'ops',
      render: (_, r) => (
        <Popconfirm title="确定踢出该设备？" onConfirm={() => handleKickSession(r.session_id)}>
          <Button size="small" danger icon={<LogOut size={13} />}>
            踢出
          </Button>
        </Popconfirm>
      ),
    },
  ];

  return (
    <Space direction="vertical" size={16} style={{ width: '100%' }}>
      <Card>
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            flexWrap: 'wrap',
            gap: 12,
          }}
        >
          <div>
            <Typography.Title level={4} style={{ margin: 0 }}>
              账号与邀请管理
            </Typography.Title>
            <Typography.Text type="secondary">
              统一管理企业子管理员、FDE Studio 开发者令牌、员工邀请与模块权限申请
            </Typography.Text>
          </div>
          <Space>
            <Button icon={<RefreshCw size={14} />} onClick={() => void loadAll()}>
              刷新
            </Button>
            <Button
              type="primary"
              icon={<MailPlus size={14} />}
              onClick={() => setInviteOpen(true)}
            >
              邀请成员 / 开发者
            </Button>
          </Space>
        </div>
      </Card>

      {mode === 'demo' && (
        <Alert
          type="info"
          showIcon
          message="当前处于本地演示模式（Demo），所有邀请、禁用与审批操作仅更新内存演示数据。"
        />
      )}

      <Card>
        <Tabs
          items={[
            {
              key: 'users',
              label: `成员与子账号 (${users.length})`,
              children: (
                <Table
                  rowKey="user_id"
                  loading={loading}
                  columns={userColumns}
                  dataSource={users}
                  pagination={{ pageSize: 10 }}
                />
              ),
            },
            {
              key: 'invites',
              label: `邀请记录 (${invites.length})`,
              children: (
                <Table
                  rowKey="invite_id"
                  loading={loading}
                  columns={inviteColumns}
                  dataSource={invites}
                  pagination={{ pageSize: 10 }}
                />
              ),
            },
            {
              key: 'tokens',
              label: `Studio 开发者令牌 (${tokens.length})`,
              children: (
                <Table
                  rowKey="token_id"
                  loading={loading}
                  columns={tokenColumns}
                  dataSource={tokens}
                  pagination={{ pageSize: 10 }}
                />
              ),
            },
            {
              key: 'requests',
              label: `权限申请审批 (${requests.filter((r) => r.status === 'pending').length})`,
              children: (
                <Table
                  rowKey="request_id"
                  loading={loading}
                  columns={requestColumns}
                  dataSource={requests}
                  pagination={{ pageSize: 10 }}
                />
              ),
            },
            {
              key: 'sessions',
              label: `安全与设备 (${sessions.length})`,
              children: (
                <Space orientation="vertical" style={{ width: '100%' }} size={16}>
                  <Card size="small" title="修改我的密码">
                    <Form
                      form={pwdForm}
                      layout="inline"
                      onFinish={handleChangeOwnPassword}
                      style={{ rowGap: 12 }}
                    >
                      <Form.Item
                        name="current_password"
                        rules={[{ required: true, message: '请输入当前密码' }]}
                      >
                        <Input.Password placeholder="当前密码" />
                      </Form.Item>
                      <Form.Item
                        name="new_password"
                        rules={[
                          { required: true, message: '请输入新密码' },
                          { min: 8, message: '至少 8 位' },
                        ]}
                      >
                        <Input.Password placeholder="新密码（至少 8 位）" />
                      </Form.Item>
                      <Form.Item
                        name="confirm_password"
                        rules={[{ required: true, message: '请确认新密码' }]}
                      >
                        <Input.Password placeholder="确认新密码" />
                      </Form.Item>
                      <Form.Item>
                        <Button type="primary" htmlType="submit">
                          更新密码
                        </Button>
                      </Form.Item>
                    </Form>
                  </Card>
                  <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
                    <Popconfirm
                      title="确定退出全部设备？"
                      description="将吊销全部活跃会话并递增 pe，所有设备需重新登录。"
                      onConfirm={handleRevokeAllSessions}
                    >
                      <Button danger icon={<LogOut size={14} />}>
                        一键退出全部设备
                      </Button>
                    </Popconfirm>
                  </div>
                  <Table
                    rowKey="session_id"
                    loading={loading}
                    columns={sessionColumns}
                    dataSource={sessions}
                    pagination={{ pageSize: 10 }}
                  />
                </Space>
              ),
            },
          ]}
        />
      </Card>

      {/* Edit User Drawer */}
      <Drawer
        title={`编辑成员 · ${editUser?.email ?? ''}`}
        open={Boolean(editUser)}
        onClose={() => setEditUser(null)}
        extra={
          <Button type="primary" onClick={() => editForm.submit()}>
            保存
          </Button>
        }
      >
        <Form form={editForm} layout="vertical" onFinish={handleUpdateUser}>
          <Form.Item
            label="显示名称"
            name="display_name"
            rules={[{ required: true, message: '请输入显示名称' }]}
          >
            <Input />
          </Form.Item>
          <Form.Item label="角色" name="role" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'tenant_admin', label: '主管理员 (tenant_admin)' },
                { value: 'operator', label: '子管理员 (operator)' },
                { value: 'auditor', label: '审计员 (auditor)' },
                { value: 'fde_developer', label: 'Studio 开发者 (fde_developer)' },
                { value: 'member', label: '业务员工 (member)' },
              ]}
            />
          </Form.Item>
          <Form.Item label="状态" name="status" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'active', label: '正常' },
                { value: 'disabled', label: '禁用（立即撤权并递增 pe）' },
              ]}
            />
          </Form.Item>
        </Form>
      </Drawer>

      {/* Invite Modal */}
      <Modal
        title="创建一次性邀请链接"
        open={inviteOpen}
        onCancel={() => setInviteOpen(false)}
        onOk={() => inviteForm.submit()}
        okText="生成邀请链接"
      >
        <Form
          form={inviteForm}
          layout="vertical"
          initialValues={{ role: 'fde_developer', ttl_hours: 72 }}
          onFinish={handleCreateInvite}
        >
          <Form.Item
            label="工作邮箱"
            name="email"
            rules={[
              { required: true, message: '请输入邮箱' },
              { type: 'email', message: '请输入有效邮箱' },
            ]}
          >
            <Input placeholder="name@company.com" />
          </Form.Item>
          <Form.Item label="姓名（可选）" name="display_name">
            <Input placeholder="例如：李四" />
          </Form.Item>
          <Form.Item label="分配角色" name="role" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'tenant_admin', label: '主管理员 (tenant_admin)' },
                { value: 'operator', label: '子管理员 (operator)' },
                { value: 'auditor', label: '审计员 (auditor)' },
                { value: 'fde_developer', label: 'FDE Studio 开发者 (fde_developer)' },
                { value: 'member', label: '普通业务员工 (member)' },
              ]}
            />
          </Form.Item>
          <Form.Item label="有效期（小时）" name="ttl_hours">
            <InputNumber min={1} max={720} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      {/* One-time Invite Link Result */}
      <Modal
        title="邀请链接已生成（仅展示一次）"
        open={Boolean(inviteResult)}
        onCancel={() => setInviteResult(null)}
        footer={[
          <Button
            key="copy"
            type="primary"
            icon={<Copy size={14} />}
            onClick={() => inviteResult && void copyText(inviteResult.url)}
          >
            复制激活链接
          </Button>,
          <Button key="close" onClick={() => setInviteResult(null)}>
            关闭
          </Button>,
        ]}
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <Alert
            type="warning"
            showIcon
            message="系统数据库仅存储令牌 SHA-256 摘要，关闭后无法再次查看明文。"
          />
          <Input.TextArea value={inviteResult?.url} readOnly autoSize={{ minRows: 2 }} />
        </Space>
      </Modal>

      {/* Issue Studio Developer Token Modal */}
      <Modal
        title={`签发 Studio 开发者令牌 · ${tokenOpen?.display_name ?? ''}`}
        open={Boolean(tokenOpen)}
        onCancel={() => setTokenOpen(null)}
        onOk={() => tokenForm.submit()}
        okText="立即签发"
      >
        <Form
          form={tokenForm}
          layout="vertical"
          initialValues={{ name: 'MacBook Studio', ttl_days: 30 }}
          onFinish={handleIssueToken}
        >
          <Form.Item
            label="令牌名称"
            name="name"
            rules={[{ required: true, message: '请输入令牌名称' }]}
          >
            <Input placeholder="例如：张三 MacBook Pro" />
          </Form.Item>
          <Form.Item label="有效期（天）" name="ttl_days">
            <InputNumber min={1} max={365} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      {/* One-time Password Reset Link Result */}
      <Modal
        title={`密码重置链接已生成 · ${resetResult?.email ?? ''}`}
        open={Boolean(resetResult)}
        onCancel={() => setResetResult(null)}
        footer={[
          <Button
            key="copy"
            type="primary"
            icon={<Copy size={14} />}
            onClick={() => resetResult && void copyText(resetResult.url)}
          >
            复制重置链接
          </Button>,
          <Button key="close" onClick={() => setResetResult(null)}>
            关闭
          </Button>,
        ]}
      >
        <Space orientation="vertical" style={{ width: '100%' }} size={12}>
          <Alert
            type="warning"
            showIcon
            title="链接 24 小时内单次有效；关闭后无法再次查看明文令牌。"
          />
          <Input.TextArea value={resetResult?.url} readOnly autoSize={{ minRows: 2 }} />
        </Space>
      </Modal>

      {/* One-time Developer Token Result */}
      <Modal
        title="开发者令牌已签发（仅展示一次）"
        open={Boolean(tokenResult)}
        onCancel={() => setTokenResult(null)}
        footer={[
          <Button
            key="copy"
            type="primary"
            icon={<Copy size={14} />}
            onClick={() => tokenResult && void copyText(tokenResult)}
          >
            复制令牌
          </Button>,
          <Button key="close" onClick={() => setTokenResult(null)}>
            关闭
          </Button>,
        ]}
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <Alert
            type="warning"
            showIcon
            message="请将此 fdetok_* 令牌填入 FDE Studio 的 Hub 连接设置中，关闭后不可找回。"
          />
          <Input value={tokenResult ?? ''} readOnly />
        </Space>
      </Modal>
    </Space>
  );
}

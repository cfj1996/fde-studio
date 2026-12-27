import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import {
  ChatIntentView,
  FdeWorkspaceApp,
  McpAppRoot,
  createDemoMessages,
  type MultimodalHandoff,
} from '../index';

describe('Unified 4-in-1 End-User Views & MCP Apps (ui://) Bootstrap', () => {
  it('View 1 (Chat / Multimodal Intent Bar): sends text and triggers voice/photo/barcode structured handoff hooks', async () => {
    const user = userEvent.setup();
    const onSend = vi.fn();
    const onHandoff = vi.fn();
    const voiceHook = vi.fn(
      async (): Promise<MultimodalHandoff> => ({
        kind: 'voice',
        transcript: 'Order 20 cases of fresh milk',
        extractedFields: { skuId: 'SKU-MILK-001', qty: 20 },
        timestamp: '2026-12-27T02:50:00Z',
      }),
    );
    const barcodeHook = vi.fn(
      async (): Promise<MultimodalHandoff> => ({
        kind: 'barcode',
        barcodeValue: '6908888777766',
        extractedFields: { skuId: 'SKU-YOGURT-009' },
        timestamp: '2026-12-27T02:51:00Z',
      }),
    );

    render(
      <ChatIntentView
        messages={createDemoMessages()}
        onSendTextIntent={onSend}
        onVoiceHandoff={voiceHook}
        onBarcodeHandoff={barcodeHook}
        onMultimodalHandoff={onHandoff}
      />,
    );

    const input = screen.getByLabelText('Intent message input');
    await user.type(input, 'Check low stock milk');
    await user.click(screen.getByRole('button', { name: /Send Intent/i }));
    expect(onSend).toHaveBeenCalledWith('Check low stock milk');

    await user.click(screen.getByRole('button', { name: /Voice ASR/i }));
    expect(voiceHook).toHaveBeenCalledTimes(1);
    expect(onHandoff).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'voice', transcript: 'Order 20 cases of fresh milk' }),
    );

    await user.click(screen.getByRole('button', { name: /Scan Barcode/i }));
    expect(barcodeHook).toHaveBeenCalledTimes(1);
    expect(onHandoff).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'barcode', barcodeValue: '6908888777766' }),
    );
  });

  it('View 2 (Collaborative Workspace): switches tabs, edits field, undoes/redoes, inspects Diff, and stages for approval', async () => {
    const user = userEvent.setup();
    render(<FdeWorkspaceApp initialView="workspace" />);

    expect(screen.getByTestId('view-collaborative-workspace')).toBeInTheDocument();

    // Switch tab from Store SH-018 to Mall Floor #3
    const mallTab = screen.getByRole('tab', { name: /Mall Floor #3 Listing/i });
    await user.click(mallTab);
    expect(mallTab).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByTestId('floor-slot-board')).toBeInTheDocument();

    // Edit floor title, then undo
    const titleInput = screen.getByLabelText(/Floor Display Title/i);
    await user.clear(titleInput);
    await user.type(titleInput, 'Spring Deals');
    expect(titleInput).toHaveValue('Spring Deals');

    await user.click(screen.getByRole('button', { name: 'Undo' }));
    expect(titleInput).not.toHaveValue('Spring Deals');

    // Open Diff drawer
    await user.click(screen.getByRole('button', { name: /Review Diff/i }));
    expect(screen.getByRole('dialog', { name: /Workspace Diff/i })).toBeInTheDocument();
    await user.click(screen.getByLabelText('Close drawer'));

    // Submit / Stage for approval -> transitions to Actionable Inbox
    await user.click(screen.getByRole('button', { name: /Stage & Submit for Approval/i }));
    await user.click(screen.getByRole('button', { name: 'Stage Change Plan' }));
    expect(screen.getByTestId('view-actionable-inbox')).toBeInTheDocument();
  });

  it('View 3 (Actionable Inbox): renders My Drafts, frozen read-only Pending Approvals with CEL guardrail block, and Proactive Alerts', async () => {
    const user = userEvent.setup();
    render(<FdeWorkspaceApp initialView="inbox" />);

    // Tab 1: My Drafts
    expect(screen.getByTestId('inbox-tab-drafts')).toBeInTheDocument();
    expect(screen.getByText('Store SH-018 Replenishment')).toBeInTheDocument();

    // Tab 2: Pending My Approval (frozen read-only snapshot)
    await user.click(screen.getByRole('tab', { name: /Pending My Approval/i }));
    expect(screen.getByTestId('frozen-approval-review')).toBeInTheDocument();
    expect(screen.getByText(/Frozen Read-Only Snapshot/i)).toBeInTheDocument();

    // Select the CEL-blocked approval item -> Confirm button MUST be disabled
    await user.click(screen.getByRole('button', { name: /Illegal 50% Clearance/i }));
    expect(screen.getByText(/Submission Blocked by CEL Hard Guardrail/i)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Confirm & Execute Write/i })).toBeDisabled();

    // Tab 3: Proactive Alert Inbox -> Open pre-filled draft switches to workspace
    await user.click(screen.getByRole('tab', { name: /Proactive Alert Inbox/i }));
    expect(screen.getByTestId('inbox-tab-alerts')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Open Pre-filled Draft/i }));
    expect(screen.getByTestId('view-collaborative-workspace')).toBeInTheDocument();
  });

  it('View 4 (Execution & Audit History): displays approval progress, readback verification, and manual_review object lock', async () => {
    const user = userEvent.setup();
    render(<FdeWorkspaceApp initialView="audit" />);

    expect(screen.getByTestId('view-execution-audit')).toBeInTheDocument();
    expect(screen.getByText('Readback Verified')).toBeInTheDocument();
    expect(screen.getByText('Manual Review Locked')).toBeInTheDocument();
    expect(screen.getAllByText(/wms:batch:2026-12:STORE-SH-018/).length).toBeGreaterThan(0);

    // Filter to manual_review only
    const statusSelect = screen.getByLabelText('Status');
    await user.selectOptions(statusSelect, 'manual_review');
    expect(screen.getByTestId('execution-record-exec-9002')).toBeInTheDocument();
    expect(screen.queryByTestId('execution-record-exec-9001')).not.toBeInTheDocument();

    // Inspect audit drawer
    await user.click(screen.getByRole('button', { name: /Inspect Audit/i }));
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(screen.getByText(/Immutable Audit Diff Snapshot/i)).toBeInTheDocument();
  });

  it('MCP Apps (ui://) standalone entry mounts the shared React 19 A2UI renderer', () => {
    render(
      <McpAppRoot
        config={{
          resourceUri: 'ui://fde-hub/a2ui/ws-store-018',
          workspaceId: 'ws-store-018',
          transportMode: 'local',
        }}
      />,
    );

    const root = screen.getByTestId('mcp-app-root');
    expect(root).toHaveAttribute('data-resource-uri', 'ui://fde-hub/a2ui/ws-store-018');
    expect(screen.getByTestId('a2ui-surface-store.replenish.surface.v1')).toBeInTheDocument();
  });
});

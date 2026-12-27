import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { App } from '../App';
import { createAgentClient } from '../api/agentClient';

describe('HomeView — Command & Task Workbench (default landing, NOT blank chat)', () => {
  it('renders top Global Assistant Command Bar and 3 structured zero-typing cards by default', async () => {
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="home" />);

    await waitFor(() => {
      expect(screen.getByTestId('backend-mode-badge')).toBeInTheDocument();
    });

    expect(screen.getByTestId('home-view')).toBeInTheDocument();
    expect(screen.getByLabelText('全局业务指令输入框')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '语音 ASR 输入' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '拍照 OCR / 扫码上传' })).toBeInTheDocument();

    // 3 structured zero-typing workbench cards
    expect(screen.getByTestId('card-pending-inbox')).toBeInTheDocument();
    expect(screen.getByTestId('card-active-drafts')).toBeInTheDocument();
    expect(screen.getByTestId('card-capabilities')).toBeInTheDocument();
    expect(screen.getByText('华东旗舰店·效期调价与补货草稿')).toBeInTheDocument();
  });

  it('supports Voice ASR hook, Photo OCR R2 upload, approval action, and zero-typing entry into 70/30 Workspace', async () => {
    const user = userEvent.setup();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="home" />);

    // 1. Voice ASR populates structured transcript in Command Bar
    await user.click(screen.getByRole('button', { name: '语音 ASR 输入' }));
    const input = screen.getByLabelText('全局业务指令输入框') as HTMLInputElement;
    expect(input.value).toContain('临期 2 天以内');

    // 2. Photo OCR uploads via R2 AssetRef (zero Base64)
    const file = new File(['mock-jpeg-bytes'], 'milk-barcode.jpg', { type: 'image/jpeg' });
    await user.upload(screen.getByTestId('home-photo-ocr-input'), file);
    await waitFor(() => {
      expect(screen.getByTestId('home-attached-assets')).toHaveTextContent('r2_hub_staging');
    });

    // 3. Approve a pending approval item without typing
    const approvalCard = screen.getByTestId('approval-chg-appr-901');
    await user.click(approvalCard.querySelector('button.wb-btn-primary')!);
    await waitFor(() => {
      expect(approvalCard).toHaveTextContent('已批准');
    });

    // 4. Zero-typing 1-click resume from Active Draft into 70/30 WorkspaceCopilotView
    const draftCard = screen.getByTestId('draft-ws-mall-002');
    await user.click(draftCard.querySelector('button.wb-btn-primary')!);
    expect(screen.getByTestId('workspace-copilot-view')).toBeInTheDocument();
    expect(screen.getByTestId('workspace-isolation-badge')).toHaveTextContent(
      '单据隔离上下文 · ws-mall-002',
    );
  });
});

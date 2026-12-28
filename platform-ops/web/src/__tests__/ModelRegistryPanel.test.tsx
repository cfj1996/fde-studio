import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ModelRegistryPanel } from '../components/ModelRegistryPanel';

describe('ModelRegistryPanel (Ant Design Multimodal Registry & CNY Pricing)', () => {
  it('renders provider accounts, remote catalog, FX (CNY), and scene routing tabs', async () => {
    const onNotify = vi.fn();
    render(<ModelRegistryPanel mode="demo" role="vendor_super_admin" onNotify={onNotify} />);

    expect(await screen.findByTestId('multimodal-registry-panel')).toBeInTheDocument();
    expect(await screen.findByText('Gemini 主账号')).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /模型目录/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /汇率配置（CNY 基准）/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /场景路由/ })).toBeInTheDocument();
  });
});

import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { ConnectorsPage } from '../pages/ConnectorsPage';

describe('ConnectorsPage — KMS key rotation, permission probe & connector config', () => {
  it('rotates KMS envelope key_version via confirmation guard and displays updated version', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo' });
    const onMutated = vi.fn();

    render(<ConnectorsPage client={client} onDataMutated={onMutated} />);

    // Wait for initial connector list
    const keyVersionCell = await screen.findByTestId('key-version-mall-api');
    expect(keyVersionCell).toHaveTextContent('v4');

    // Trigger KMS key rotation for mall-api
    await user.click(screen.getByRole('button', { name: 'Rotate KMS key for mall-api' }));
    const dialog = screen.getByRole('dialog', { name: /Rotate KMS Envelope Key/i });
    await user.click(within(dialog).getByRole('button', { name: 'Confirm KMS Key Rotation' }));

    // Banner and updated key_version v5 appear
    const banner = await screen.findByTestId('kms-rotation-banner');
    expect(banner).toHaveTextContent('mall-api');
    expect(banner).toHaveTextContent('v4');
    expect(banner).toHaveTextContent('v5');
    expect(screen.getByTestId('key-version-mall-api')).toHaveTextContent('v5');
    expect(onMutated).toHaveBeenCalled();
  });

  it('runs getUserPermissions live probe for both healthy and Fail-Closed degraded connectors', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo' });

    render(<ConnectorsPage client={client} onDataMutated={vi.fn()} />);
    await screen.findByTestId('connector-row-mall-api');

    // Probe healthy mall-api
    await user.click(screen.getByRole('button', { name: 'Run Permission Probe' }));
    const healthyResult = await screen.findByTestId('permission-probe-result');
    expect(healthyResult).toHaveTextContent('OK (Cache Bypassed)');
    expect(healthyResult).toHaveTextContent('mall-api::mall:sku:publish');
    expect(healthyResult).toHaveTextContent('STORE-SH-001');

    // Switch to degraded pos-legacy-api and verify Fail-Closed denial
    await user.selectOptions(
      screen.getByLabelText('Target Connector'),
      'pos-legacy-api',
    );
    await user.click(screen.getByRole('button', { name: 'Run Permission Probe' }));

    const failClosedResult = await screen.findByTestId('permission-probe-result');
    expect(failClosedResult).toHaveTextContent('DENIED · FAIL-CLOSED');
    expect(failClosedResult).toHaveTextContent('UPSTREAM_DOWN');
  });

  it('registers a new connector with 3-mode auth and resilience thresholds', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo' });

    render(<ConnectorsPage client={client} onDataMutated={vi.fn()} />);
    await screen.findByTestId('connector-row-mall-api');

    await user.click(screen.getByRole('button', { name: /Register Connector/i }));
    const modal = screen.getByRole('dialog', { name: 'Configure Connector' });

    await user.type(within(modal).getByLabelText('Connector ID'), 'crm-api');
    await user.type(within(modal).getByLabelText('Display Name'), 'CRM Member Hub');
    await user.selectOptions(within(modal).getByLabelText('Physical Env Lock'), 'staging');
    await user.selectOptions(within(modal).getByLabelText('Downstream Auth Mode'), 'service_account');
    await user.click(within(modal).getByRole('button', { name: 'Save Connector' }));

    const newRow = await screen.findByTestId('connector-row-crm-api');
    expect(newRow).toHaveTextContent('CRM Member Hub');
    expect(newRow).toHaveTextContent('STAGING');
    expect(newRow).toHaveTextContent('Mode 3 · Service Account');
  });
});

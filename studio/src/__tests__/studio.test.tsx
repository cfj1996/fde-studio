import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { App } from '../App';
import { ERR_PROD_WRITE_FORBIDDEN } from '../ipc/fdeCliBridge';

describe('FDE Studio 4-Step Guided Delivery Workbench', () => {
  it('Step 1: manages connectors, physical env lock badge, permission keys, and R1/R2 asset_policy', async () => {
    const user = userEvent.setup();
    render(<App />);

    expect(screen.getByRole('heading', { name: /Step 1 · Connectors/i })).toBeInTheDocument();
    expect(screen.getByTestId('env-badge-wms-api')).toHaveTextContent(/STAGING/i);

    // Switch wms-api env to prod and verify physical env lock badge updates
    const envSelect = screen.getByLabelText('Target env for wms-api');
    await user.selectOptions(envSelect, 'prod');
    expect(screen.getByTestId('env-badge-wms-api')).toHaveTextContent(/PROD · LOCAL WRITE LOCKED/i);
    expect(screen.getByTestId('topbar-env-badge')).toHaveTextContent(/SAVE ENV: PROD/i);

    // Add a federated permission key
    const permInput = screen.getByLabelText('Add required permission key');
    await user.type(permInput, 'mall-api::mall:sku:read');
    await user.click(screen.getByRole('button', { name: 'Add Key' }));
    expect(screen.getByTestId('required-permissions-list')).toHaveTextContent(
      'mall-api::mall:sku:read',
    );

    // Switch asset policy to R1 Direct-to-OSS
    const policySelect = screen.getByLabelText('Select active asset policy');
    await user.selectOptions(policySelect, 'r1-mall-banner');
    expect(screen.getByLabelText('Asset policy mode')).toHaveValue('r1_direct_oss');
  });

  it('Step 2: builds 6-op bounded pipeline, enforces <=50/<=5/<=10 caps, and binds single write endpoint', async () => {
    const user = userEvent.setup();
    render(<App />);

    await user.click(screen.getByRole('button', { name: /2\. Business Flow/i }));
    expect(
      screen.getByRole('heading', { name: /Step 2 · 6-Operator Bounded Pipeline/i }),
    ).toBeInTheDocument();

    // Violate for_each max_items > 50 and verify immediate inline alert + topbar lint error
    const maxItemsInput = screen.getByLabelText('max_items for step_enrich_cost');
    await user.clear(maxItemsInput);
    await user.type(maxItemsInput, '75');

    expect(screen.getByRole('alert')).toHaveTextContent(/for_each max_items must be 1\.\.50/i);
    expect(screen.getByTestId('topbar-lint-status')).toHaveTextContent(/1 Error\(s\)/i);

    // Restore valid cap
    await user.clear(maxItemsInput);
    await user.type(maxItemsInput, '40');
    expect(screen.getByTestId('topbar-lint-status')).toHaveTextContent(/0 Errors/i);

    // Add a parallel step & domain atomic action
    await user.click(screen.getByRole('button', { name: '+ parallel' }));
    expect(screen.getByText(/New parallel step/i)).toBeInTheDocument();

    await user.type(screen.getByLabelText('New atomic action label'), 'Lock Shelf Slot');
    await user.click(screen.getByRole('button', { name: /\+ Add Atomic Action/i }));
    expect(screen.getByText(/Lock Shelf Slot/i)).toBeInTheDocument();

    // Verify Single-Write-Endpoint binding card is rendered
    expect(screen.getByTestId('single-write-endpoint-card')).toHaveTextContent(
      /Strict Single-Write-Endpoint Binding/i,
    );
  });

  it('Step 3: syncs Visual Condition Builder <-> cel-go Code Dual View bidirectionally and launches IDE scaffold', async () => {
    const user = userEvent.setup();
    render(<App />);

    await user.click(screen.getByRole('button', { name: /3\. A2UI & CEL Guardrails/i }));
    const celTextarea = screen.getByLabelText('cel-go expression code') as HTMLTextAreaElement;
    expect(celTextarea.value).toBe('draft.discount_rate >= 0.8 && draft.total_qty <= 500');

    // Visual -> cel-go sync: change first condition value from 0.8 to 0.85
    const cond1Value = screen.getByLabelText('Condition 1 value');
    await user.clear(cond1Value);
    await user.type(cond1Value, '0.85');
    expect(celTextarea.value).toBe('draft.discount_rate >= 0.85 && draft.total_qty <= 500');

    // cel-go -> Visual sync: edit CEL code directly and confirm visual block updates
    await user.clear(celTextarea);
    await user.type(celTextarea, 'draft.discount_rate >= 0.9 && draft.total_qty <= 300');
    expect(screen.getByLabelText('Condition 1 value')).toHaveValue('0.9');
    expect(screen.getByLabelText('Condition 2 value')).toHaveValue('300');

    // Evaluate CEL expression locally
    await user.click(screen.getByRole('button', { name: /Evaluate via fde-cli eval-cel/i }));
    expect(screen.getByTestId('cel-eval-result')).toHaveTextContent(/Result: false \(bool\)/i);

    // Generate CustomWidgetSlot scaffold & launch VS Code
    await user.click(screen.getByRole('button', { name: /Open in VS Code/i }));
    expect(screen.getByTestId('ide-launch-status')).toHaveTextContent(/widget\.manifest\.json/i);
  });

  it('Step 4: switches L0/L2/L3 simulator tiers, renders Step Inspector trace, and exports Git pack & review bundle', async () => {
    const user = userEvent.setup();
    render(<App />);

    await user.click(screen.getByRole('button', { name: /4\. Simulator & Publish/i }));

    // L3 -> L2 -> L0 tier switching
    expect(screen.getByTestId('l3-preview')).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'L2' }));
    expect(screen.getByTestId('l2-preview')).toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'L0' }));
    expect(screen.getByTestId('l0-preview')).toBeInTheDocument();

    // Run local query pipeline --trace
    await user.click(screen.getByRole('button', { name: /Run Local Query Pipeline/i }));
    const inspector = screen.getByTestId('step-inspector');
    expect(inspector).toHaveTextContent(/SIMULATION PASSED/i);

    // Verify Step Inspector expands input, output, duration, null fields, fallback flag, and CEL trace
    const fallbackCard = within(inspector).getByTestId('trace-step-step_dc_fallback');
    expect(fallbackCard).toHaveTextContent(/FALLBACK USED/i);
    expect(fallbackCard).toHaveTextContent(/dcSecondaryStock/i);
    expect(fallbackCard).toHaveTextContent(/Step Input/i);
    expect(fallbackCard).toHaveTextContent(/Step Output/i);

    const switchCard = within(inspector).getByTestId('trace-step-step_margin_switch');
    expect(within(switchCard).getByTestId('cel-trace-step_margin_switch')).toHaveTextContent(
      /CEL Trace:/i,
    );

    // Export Git Pack & Submit for Review
    await user.click(screen.getByRole('button', { name: /Export Git Pack Files/i }));
    expect(screen.getByTestId('exported-git-files')).toHaveTextContent(/pack\.yaml/i);

    await user.click(
      screen.getByRole('button', { name: /Submit Pack for Review to Hub Admin Console/i }),
    );
    expect(screen.getByTestId('review-submission-receipt')).toHaveTextContent(
      /Review Bundle Ready for Hub Admin Console/i,
    );
  });

  it('Step 4: shows explicit PROD lock banner and physically blocks local prod mutation runs', async () => {
    const user = userEvent.setup();
    render(<App />);

    // Lock wms-api (bound save connector) to prod in Step 1
    await user.selectOptions(screen.getByLabelText('Target env for wms-api'), 'prod');

    // Navigate to Step 4
    await user.click(screen.getByRole('button', { name: /4\. Simulator & Publish/i }));

    // Explicit banner must be immediately visible
    const lockBanner = screen.getByTestId('prod-mutation-lock-banner');
    expect(lockBanner).toHaveTextContent(ERR_PROD_WRITE_FORBIDDEN);

    // Attempting mutation execution returns ErrProdWriteForbiddenInLocalMode
    await user.click(screen.getByTestId('simulate-mutation-btn'));
    expect(screen.getByTestId('simulation-error-banner')).toHaveTextContent(
      ERR_PROD_WRITE_FORBIDDEN,
    );
  });

  it('AI Draft Assistant Drawer enforces fde-cli validate gate before Apply Draft is enabled', async () => {
    const user = userEvent.setup();
    render(<App />);

    await user.click(screen.getByTestId('open-ai-drawer-btn'));
    const drawer = screen.getByTestId('ai-draft-drawer');
    expect(drawer).toBeInTheDocument();

    // 1. Draft an unsafe candidate -> Apply must stay disabled even after running validate
    await user.click(within(drawer).getByRole('button', { name: /Draft Unsafe Candidate/i }));
    const applyBtn = within(drawer).getByTestId('ai-apply-draft-btn');
    expect(applyBtn).toBeDisabled();

    await user.click(within(drawer).getByTestId('ai-validate-draft-btn'));
    expect(within(drawer).getByTestId('ai-validation-status')).toHaveTextContent(
      /FOR_EACH_MAX_ITEMS_EXCEEDED/i,
    );
    expect(within(drawer).getByTestId('ai-validation-status')).toHaveTextContent(
      /SSRF_RAW_URL_FORBIDDEN/i,
    );
    expect(applyBtn).toBeDisabled();

    // 2. Draft a valid candidate -> Apply starts disabled until fde-cli validate passes
    await user.click(
      within(drawer).getByRole('button', { name: /Draft Pipeline \/ CEL \/ A2UI YAML/i }),
    );
    expect(within(drawer).getByTestId('ai-apply-draft-btn')).toBeDisabled();

    await user.click(within(drawer).getByTestId('ai-validate-draft-btn'));
    expect(within(drawer).getByTestId('ai-validation-status')).toHaveTextContent(
      /Validation passed/i,
    );
    expect(within(drawer).getByTestId('ai-apply-draft-btn')).toBeEnabled();

    await user.click(within(drawer).getByTestId('ai-apply-draft-btn'));
    expect(drawer).toHaveTextContent(/Validated draft applied to Business Pack/i);
  });
});

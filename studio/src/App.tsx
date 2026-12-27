import React, { useMemo, useState } from 'react';
import { INITIAL_SAMPLE_PACK } from './data/samplePack';
import type { BusinessPack } from './types/studio';
import { validateBusinessPack } from './utils/packValidator';
import { isTauriRuntime } from './ipc/fdeCliBridge';
import { Step1ConnectorsPolicies } from './components/Step1ConnectorsPolicies';
import { Step2BusinessFlow } from './components/Step2BusinessFlow';
import { Step3SurfaceGuardrails } from './components/Step3SurfaceGuardrails';
import { Step4SimulatorPublish } from './components/Step4SimulatorPublish';
import { AiDraftDrawer } from './components/AiDraftDrawer';

type GuidedStep = 1 | 2 | 3 | 4;

const STEPS: Array<{ id: GuidedStep; title: string; subtitle: string }> = [
  { id: 1, title: '1. Connectors & Policies', subtitle: 'Env Lock · Perm Keys · R1/R2' },
  { id: 2, title: '2. Business Flow & 6-Op', subtitle: 'Bounded DAG · Single Write' },
  { id: 3, title: '3. A2UI & CEL Guardrails', subtitle: 'Visual ↔ CEL · Widget Slot' },
  { id: 4, title: '4. Simulator & Publish', subtitle: 'L0–L3 · Step Inspector · Git' },
];

export const App: React.FC = () => {
  const [pack, setPack] = useState<BusinessPack>(() => structuredClone(INITIAL_SAMPLE_PACK));
  const [activeStep, setActiveStep] = useState<GuidedStep>(1);
  const [aiDrawerOpen, setAiDrawerOpen] = useState(false);

  const liveIssues = useMemo(() => validateBusinessPack(pack), [pack]);
  const errorCount = liveIssues.filter((i) => i.severity === 'error').length;
  const saveConnector = pack.connectors.find(
    (c) => c.id === pack.capability.saveEndpoint.connectorId,
  );
  const runtimeMode = isTauriRuntime() ? 'Tauri 2 Desktop · fde-cli Sidecar' : 'Zero-Backend Local Mode';

  return (
    <div className="workbench-shell">
      <header className="topbar">
        <div className="topbar-brand">
          <div className="brand-mark">FDE</div>
          <div>
            <h1>FDE Studio Workbench</h1>
            <div className="small muted">
              {pack.manifest.packId} (<code>{pack.manifest.namespace}</code> · v
              {pack.manifest.version}) · {runtimeMode}
            </div>
          </div>
        </div>

        <div className="topbar-actions">
          <span
            className={`env-lock-badge env-${saveConnector?.env ?? 'dev'}`}
            data-testid="topbar-env-badge"
          >
            SAVE ENV: {(saveConnector?.env ?? 'dev').toUpperCase()}
          </span>
          <span
            className={`pill ${errorCount === 0 ? 'pill-ok' : 'pill-danger'}`}
            data-testid="topbar-lint-status"
          >
            {errorCount === 0 ? 'Static Lint: 0 Errors' : `Static Lint: ${errorCount} Error(s)`}
          </span>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="open-ai-drawer-btn"
            onClick={() => setAiDrawerOpen(true)}
          >
            AI Draft Assistant (BYO Key)
          </button>
        </div>
      </header>

      <nav className="stepper-nav" aria-label="4-Step Guided Delivery Flow">
        {STEPS.map((s) => (
          <button
            key={s.id}
            type="button"
            className={`stepper-btn ${activeStep === s.id ? 'active' : ''}`}
            aria-current={activeStep === s.id ? 'step' : undefined}
            onClick={() => setActiveStep(s.id)}
          >
            <strong>{s.title}</strong>
            <span className="small muted">{s.subtitle}</span>
          </button>
        ))}
      </nav>

      <main className="workbench-main">
        {activeStep === 1 && <Step1ConnectorsPolicies pack={pack} onChange={setPack} />}
        {activeStep === 2 && <Step2BusinessFlow pack={pack} onChange={setPack} />}
        {activeStep === 3 && <Step3SurfaceGuardrails pack={pack} onChange={setPack} />}
        {activeStep === 4 && <Step4SimulatorPublish pack={pack} />}
      </main>

      <footer className="workbench-footer">
        <button
          type="button"
          className="btn-secondary"
          disabled={activeStep === 1}
          onClick={() => setActiveStep((prev) => Math.max(1, prev - 1) as GuidedStep)}
        >
          ← Previous Step
        </button>
        <span className="small muted">
          Zero-Backend FDE Studio · Prod keys &amp; approval power stay in Enterprise Hub Admin Console
        </span>
        <button
          type="button"
          className="btn-primary"
          disabled={activeStep === 4}
          onClick={() => setActiveStep((prev) => Math.min(4, prev + 1) as GuidedStep)}
        >
          Next Step →
        </button>
      </footer>

      <AiDraftDrawer
        open={aiDrawerOpen}
        pack={pack}
        onClose={() => setAiDrawerOpen(false)}
        onApplyDraft={(nextPack) => {
          setPack(nextPack);
        }}
      />
    </div>
  );
};

export default App;

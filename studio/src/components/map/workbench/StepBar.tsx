import React from 'react';
import { useI18n } from '../../../i18n';

export interface StepBarProps {
  projectName: string;
  sourcesCount: number;
  totalNodes: number;
  litCount: number;
  releasedCount: number;
  unreleasedLitCount: number;
  configMissingNodes: number;
  unreviewedOnlyNodes: number;
  pendingProposals: number;
  simulatedPassedInSession: boolean;
  onBackToProjects: () => void;
  onOpenSources: () => void;
  onGenerateOrFitMap: () => void;
  onFocusProblems: () => void;
  onOpenSimulate: () => void;
  onOpenRelease: () => void;
  onOpenCommandPalette: () => void;
  onOpenSettings: () => void;
}

type StepState = 'done' | 'active' | 'pending';

export const StepBar: React.FC<StepBarProps> = ({
  projectName,
  sourcesCount,
  totalNodes,
  litCount,
  releasedCount,
  unreleasedLitCount,
  configMissingNodes,
  unreviewedOnlyNodes,
  pendingProposals,
  simulatedPassedInSession,
  onBackToProjects,
  onOpenSources,
  onGenerateOrFitMap,
  onFocusProblems,
  onOpenSimulate,
  onOpenRelease,
  onOpenCommandPalette,
  onOpenSettings,
}) => {
  const { t } = useI18n();

  const stepDone = [
    sourcesCount > 0,
    totalNodes > 0,
    configMissingNodes === 0 &&
      unreviewedOnlyNodes === 0 &&
      pendingProposals === 0 &&
      litCount + releasedCount > 0,
    simulatedPassedInSession,
    releasedCount > 0 && unreleasedLitCount === 0 && pendingProposals === 0,
  ];

  const firstUndone = stepDone.findIndex((d) => !d);
  const activeStep = firstUndone === -1 ? 4 : firstUndone;

  const steps: Array<{
    num: number;
    label: string;
    state: StepState;
    onClick: () => void;
  }> = [
    { num: 1, label: t('ide.step.sources'), state: stepDone[0] ? 'done' : activeStep === 0 ? 'active' : 'pending', onClick: onOpenSources },
    { num: 2, label: t('ide.step.map'), state: stepDone[1] ? 'done' : activeStep === 1 ? 'active' : 'pending', onClick: onGenerateOrFitMap },
    { num: 3, label: t('ide.step.confirm'), state: stepDone[2] ? 'done' : activeStep === 2 ? 'active' : 'pending', onClick: onFocusProblems },
    { num: 4, label: t('ide.step.simulate'), state: stepDone[3] ? 'done' : activeStep === 3 ? 'active' : 'pending', onClick: onOpenSimulate },
    { num: 5, label: t('ide.step.release'), state: stepDone[4] ? 'done' : activeStep === 4 ? 'active' : 'pending', onClick: onOpenRelease },
  ];

  const primaryCta = (() => {
    if (activeStep === 0) return { label: t('ide.step.sources'), onClick: onOpenSources };
    if (activeStep === 1) return { label: t('ide.step.map'), onClick: onGenerateOrFitMap };
    if (activeStep === 2) return { label: `${t('ide.action.nextProblem')} ⏎`, onClick: onFocusProblems };
    if (activeStep === 3) return { label: `▶ ${t('ide.action.simulate')}`, onClick: onOpenSimulate };
    return { label: t('ide.action.release'), onClick: onOpenRelease };
  })();

  return (
    <header
      data-testid="ide-step-bar"
      style={{
        height: 44,
        background: '#ffffff',
        color: '#0f172a',
        borderBottom: '1px solid #cbd5e1',
        padding: '0 12px',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        gap: 10,
        flexShrink: 0,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="step-bar-back-btn"
          title={t('ide.cmd.backProjects')}
          onClick={onBackToProjects}
        >
          ←
        </button>
        <strong
          style={{
            fontSize: 13.5,
            whiteSpace: 'nowrap',
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            maxWidth: 200,
          }}
        >
          {projectName}
        </strong>
        <span className="pill pill-ok mono" data-testid="map-lighting-counter" style={{ fontSize: 11 }}>
          {t('ide.status.lit')} {litCount} / {totalNodes}
        </span>
      </div>

      <nav aria-label="工作流步骤" style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
        {steps.map((step, i) => (
          <React.Fragment key={step.num}>
            <button
              type="button"
              data-testid={`step-bar-step-${step.num}`}
              data-step-state={step.state}
              onClick={step.onClick}
              style={{
                border: step.state === 'active' ? '1px solid #2563eb' : '1px solid transparent',
                background:
                  step.state === 'active'
                    ? '#eff6ff'
                    : step.state === 'done'
                      ? '#f0fdf4'
                      : 'transparent',
                color:
                  step.state === 'active'
                    ? '#1d4ed8'
                    : step.state === 'done'
                      ? '#15803d'
                      : '#475569',
                borderRadius: 999,
                padding: '3px 10px',
                fontSize: 12,
                fontWeight: step.state === 'active' ? 600 : 500,
                cursor: 'pointer',
              }}
            >
              {step.num}. {step.label} {step.state === 'done' ? '✓' : step.state === 'active' ? '●' : ''}
            </button>
            {i < steps.length - 1 && <span style={{ color: '#cbd5e1', fontSize: 11 }}>—</span>}
          </React.Fragment>
        ))}
      </nav>

      <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
        <button
          type="button"
          className="btn-sm"
          data-testid="step-bar-primary-cta"
          onClick={primaryCta.onClick}
        >
          {primaryCta.label}
        </button>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="map-search-trigger"
          onClick={onOpenCommandPalette}
        >
          ⌘K
        </button>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="step-bar-settings-btn"
          title={t('ide.cmd.settings')}
          onClick={onOpenSettings}
        >
          ⚙
        </button>
      </div>
    </header>
  );
};

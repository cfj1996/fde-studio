import React, { useState } from 'react';
import {
  BENCHMARK_TEMPLATES,
  type BenchmarkTemplate,
  type BenchmarkTemplateId,
} from '../../data/benchmarkTemplates';
import type { PackEnvTarget } from '../../types/packContract';

export interface HubConnectionConfig {
  hubUrl: string;
  profile: PackEnvTarget;
  submitterToken: string;
}

export interface ProjectLauncherProps {
  templates?: BenchmarkTemplate[];
  hubConfig: HubConnectionConfig;
  recentLocalPaths?: string[];
  isLoading?: boolean;
  errorMessage?: string | null;
  onHubConfigChange: (next: HubConnectionConfig) => void;
  onOpenLocalPack: (localPath: string) => void;
  onCreateFromTemplate: (templateId: BenchmarkTemplateId) => void;
  onTestHubCatalogSync?: (config: HubConnectionConfig) => void;
}

const PROFILE_OPTIONS: Array<{ value: PackEnvTarget; label: string; hint: string }> = [
  { value: 'dev', label: 'DEV Profile', hint: 'Read-only dev catalog snapshot' },
  { value: 'staging', label: 'STAGING Profile', hint: 'Read-only staging catalog snapshot' },
  { value: 'prod', label: 'PROD Profile (Read-Only)', hint: 'Catalog read-only; local writes locked' },
];

export const ProjectLauncher: React.FC<ProjectLauncherProps> = ({
  templates = BENCHMARK_TEMPLATES,
  hubConfig,
  recentLocalPaths = [],
  isLoading = false,
  errorMessage = null,
  onHubConfigChange,
  onOpenLocalPack,
  onCreateFromTemplate,
  onTestHubCatalogSync,
}) => {
  const [localPath, setLocalPath] = useState(recentLocalPaths[0] ?? './packs/order-refund-pack');

  const handleOpenSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = localPath.trim();
    if (!trimmed) return;
    onOpenLocalPack(trimmed);
  };

  return (
    <div
      className="project-launcher"
      data-testid="project-launcher"
      style={{
        minHeight: '100vh',
        background: 'var(--bg)',
        color: 'var(--text)',
        padding: '32px 24px',
      }}
    >
      <div style={{ maxWidth: 1200, margin: '0 auto', display: 'flex', flexDirection: 'column', gap: 20 }}>
        {/* Header & Authoring Boundary Banner */}
        <header
          className="card"
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            gap: 16,
            flexWrap: 'wrap',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
            <div className="brand-mark">FDE</div>
            <div>
              <h1 style={{ margin: 0, fontSize: 22 }}>FDE Studio Workbench</h1>
              <p className="muted small" style={{ margin: '4px 0 0 0' }}>
                Context-Driven Business Pack Authoring &amp; Local Simulation Desk
              </p>
            </div>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <span className="pill pill-info">Authoring &amp; Submit Only</span>
            <span className="pill">Draft Mode · 0.0.0-draft</span>
          </div>
        </header>

        <div
          className="sub-card"
          role="note"
          data-testid="studio-boundary-notice"
          style={{
            borderColor: '#1e3a5f',
            background: '#111c30',
            fontSize: 12,
            color: '#bfdbfe',
          }}
        >
          <strong>Governance Boundary:</strong> FDE Studio handles local authoring, read-only Hub catalog sync,
          local-override simulation, and draft submission (<span className="mono">pack_submitter</span>). Formal Semver
          versioning, release/canary/rollback, and multi-environment distribution are governed exclusively by Enterprise
          Hub Admin Console.
        </div>

        {errorMessage && (
          <div className="notice-danger" role="alert">
            {errorMessage}
          </div>
        )}

        {/* Top 2-column row: Local Git Pack + Read-Only Hub Catalog Config */}
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fit, minmax(340px, 1fr))',
            gap: 16,
          }}
        >
          {/* Open Local Git Pack */}
          <section className="card" aria-label="Open Local Git Pack">
            <div className="card-header-row">
              <h2 style={{ margin: 0, fontSize: 16 }}>Open Local Git Pack</h2>
              <span className="pill">Local Git Repo</span>
            </div>
            <p className="muted small" style={{ marginTop: 0 }}>
              Open an existing modular Business Pack directory (<span className="mono">pack.yaml</span> +{' '}
              <span className="mono">capabilities/</span>, <span className="mono">knowledge/</span>,{' '}
              <span className="mono">surfaces/</span>).
            </p>
            <form onSubmit={handleOpenSubmit} style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              <label>
                <span>Local Git Pack Directory Path</span>
                <input
                  type="text"
                  data-testid="launcher-local-path-input"
                  value={localPath}
                  onChange={(e) => setLocalPath(e.target.value)}
                  placeholder="/path/to/my-business-pack"
                />
              </label>
              <div className="button-strip">
                <button
                  type="submit"
                  data-testid="launcher-open-local-btn"
                  disabled={isLoading || !localPath.trim()}
                >
                  Open Local Git Pack
                </button>
              </div>
            </form>

            {recentLocalPaths.length > 0 && (
              <div style={{ marginTop: 12 }}>
                <div className="muted small" style={{ marginBottom: 6 }}>
                  Recent Local Repositories
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  {recentLocalPaths.map((path) => (
                    <button
                      key={path}
                      type="button"
                      className="btn-secondary btn-sm mono"
                      style={{ textAlign: 'left' }}
                      onClick={() => {
                        setLocalPath(path);
                        onOpenLocalPack(path);
                      }}
                    >
                      {path}
                    </button>
                  ))}
                </div>
              </div>
            )}
          </section>

          {/* Hub Read-Only Catalog & pack_submitter Token Config */}
          <section className="card" aria-label="Hub Read-Only Catalog Configuration">
            <div className="card-header-row">
              <h2 style={{ margin: 0, fontSize: 16 }}>Hub Read-Only Catalog &amp; Submitter Auth</h2>
              <span className="pill pill-ok">Read-Only Catalog</span>
            </div>
            <p className="muted small" style={{ marginTop: 0 }}>
              Sync read-only connector schemas, cross-pack exports, and live Rule KB docs, and submit draft archives via{' '}
              <span className="mono">pack_submitter</span> role.
            </p>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              <label>
                <span>Enterprise Hub URL (Read-Only Catalog)</span>
                <input
                  type="text"
                  data-testid="launcher-hub-url-input"
                  value={hubConfig.hubUrl}
                  onChange={(e) => onHubConfigChange({ ...hubConfig, hubUrl: e.target.value })}
                  placeholder="https://hub.internal.example.com"
                />
              </label>

              <div className="form-grid-2">
                <label>
                  <span>Catalog Profile</span>
                  <select
                    data-testid="launcher-hub-profile-select"
                    value={hubConfig.profile}
                    onChange={(e) =>
                      onHubConfigChange({ ...hubConfig, profile: e.target.value as PackEnvTarget })
                    }
                  >
                    {PROFILE_OPTIONS.map((opt) => (
                      <option key={opt.value} value={opt.value}>
                        {opt.label}
                      </option>
                    ))}
                  </select>
                </label>

                <label>
                  <span>
                    <span className="mono">pack_submitter</span> Token (OS Keychain / Memory)
                  </span>
                  <input
                    type="password"
                    data-testid="launcher-submitter-token-input"
                    value={hubConfig.submitterToken}
                    onChange={(e) =>
                      onHubConfigChange({ ...hubConfig, submitterToken: e.target.value })
                    }
                    placeholder="pat_submitter_..."
                    autoComplete="off"
                  />
                </label>
              </div>

              <div className="inline-header" style={{ marginBottom: 0 }}>
                <span className="muted small">
                  {PROFILE_OPTIONS.find((p) => p.value === hubConfig.profile)?.hint}
                </span>
                {onTestHubCatalogSync && (
                  <button
                    type="button"
                    className="btn-secondary btn-sm"
                    data-testid="launcher-test-hub-sync-btn"
                    disabled={isLoading || !hubConfig.hubUrl.trim()}
                    onClick={() => onTestHubCatalogSync(hubConfig)}
                  >
                    Sync Catalog Snapshot
                  </button>
                )}
              </div>
            </div>
          </section>
        </div>

        {/* Benchmark Templates Grid */}
        <section className="card" aria-label="Create from Benchmark Templates">
          <div className="card-header-row">
            <div>
              <h2 style={{ margin: 0, fontSize: 17 }}>Create from Benchmark Templates</h2>
              <p className="muted small" style={{ margin: '2px 0 0 0' }}>
                Go-validated multi-file Business Pack blueprints ready for L1 graph modeling and local simulation.
              </p>
            </div>
            <span className="pill pill-info">{templates.length} Templates</span>
          </div>

          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(auto-fit, minmax(300px, 1fr))',
              gap: 14,
            }}
          >
            {templates.map((tpl) => (
              <article
                key={tpl.id}
                className="sub-card"
                data-testid={`template-card-${tpl.id}`}
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  justifyContent: 'space-between',
                  gap: 12,
                }}
              >
                <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                  <div className="card-header-row" style={{ marginBottom: 0 }}>
                    <div>
                      <div style={{ fontWeight: 700, fontSize: 15 }}>
                        {tpl.zhName}{' '}
                        <span className="muted small" style={{ fontWeight: 500 }}>
                          ({tpl.name})
                        </span>
                      </div>
                      <div className="mono muted small">{tpl.packId}</div>
                    </div>
                    <span className="pill pill-info mono">ns: {tpl.namespace}</span>
                  </div>

                  <p className="small" style={{ margin: 0, color: '#cbd5e1' }}>
                    {tpl.subtitle}
                  </p>

                  <div className="tag-list" style={{ marginBottom: 0 }}>
                    {tpl.capabilityIds.map((capId) => (
                      <span key={capId} className="tag mono">
                        {capId}
                      </span>
                    ))}
                  </div>

                  <ul
                    className="small muted"
                    style={{ margin: '4px 0 0 18px', padding: 0, display: 'flex', flexDirection: 'column', gap: 3 }}
                  >
                    {tpl.highlights.map((item) => (
                      <li key={item}>{item}</li>
                    ))}
                  </ul>
                </div>

                <button
                  type="button"
                  data-testid={`create-template-${tpl.id}`}
                  disabled={isLoading}
                  onClick={() => onCreateFromTemplate(tpl.id)}
                  style={{ width: '100%' }}
                >
                  Create Pack from {tpl.packId}
                </button>
              </article>
            ))}
          </div>
        </section>
      </div>
    </div>
  );
};

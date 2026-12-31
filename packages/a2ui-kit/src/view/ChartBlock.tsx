import React from 'react';
import type { A2UIViewBlock, UIChartSeries } from '../types';

export interface ChartBlockProps {
  block: A2UIViewBlock;
}

const PALETTE = ['#2563eb', '#10b981', '#f59e0b', '#8b5cf6', '#ef4444', '#06b6d4'];

function toNum(v: unknown): number {
  const n = Number(v);
  return Number.isFinite(n) ? n : 0;
}

function renderPieChart(
  rows: Record<string, unknown>[],
  xField: string,
  metricField: string,
): React.ReactNode {
  const slices = rows.map((r, i) => ({
    label: String(r[xField] ?? `#${i + 1}`),
    val: Math.max(0, toNum(r[metricField])),
    color: PALETTE[i % PALETTE.length],
  }));
  const total = slices.reduce((acc, s) => acc + s.val, 0) || 1;
  let angle = -Math.PI / 2;
  const cx = 110;
  const cy = 95;
  const radius = 72;

  return (
    <div className="a2ui-pie-layout">
      <svg viewBox="0 0 220 190" className="a2ui-chart-svg" role="img" aria-label="饼图">
        {slices.map((s, idx) => {
          const sweep = (s.val / total) * Math.PI * 2;
          const x1 = cx + radius * Math.cos(angle);
          const y1 = cy + radius * Math.sin(angle);
          angle += sweep;
          const x2 = cx + radius * Math.cos(angle);
          const y2 = cy + radius * Math.sin(angle);
          const largeArc = sweep > Math.PI ? 1 : 0;
          const d = `M ${cx} ${cy} L ${x1} ${y1} A ${radius} ${radius} 0 ${largeArc} 1 ${x2} ${y2} Z`;
          return (
            <path key={idx} d={d} fill={s.color}>
              <title>{`${s.label}: ${s.val}`}</title>
            </path>
          );
        })}
      </svg>
      <div className="a2ui-chart-legend">
        {slices.map((s, idx) => (
          <div key={idx} className="a2ui-legend-item">
            <span className="a2ui-legend-swatch" style={{ background: s.color }} />
            <span>
              {s.label}: {s.val} ({Math.round((s.val / total) * 100)}%)
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}

export const ChartBlock: React.FC<ChartBlockProps> = ({ block }) => {
  const rows = block.rows ?? block.items ?? [];
  const chartType = block.chart_type ?? 'bar';
  const xField = block.x_field ?? 'label';
  const series: UIChartSeries[] =
    block.y_fields && block.y_fields.length > 0
      ? block.y_fields
      : [{ field: 'value', label: '数值' }];

  if (rows.length === 0) {
    return (
      <div className="a2ui-view-block" data-block-type="chart">
        {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
        <div className="a2ui-empty-hint">暂无图表数据</div>
      </div>
    );
  }

  if (chartType === 'pie') {
    return (
      <div className="a2ui-view-block" data-block-type="chart" data-chart-type="pie">
        {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
        {renderPieChart(rows, xField, series[0].field)}
      </div>
    );
  }

  const width = 480;
  const height = 210;
  const padL = 42;
  const padR = 16;
  const padT = 16;
  const padB = 34;
  const plotW = width - padL - padR;
  const plotH = height - padT - padB;

  const maxVal = Math.max(
    1,
    ...rows.map((r) =>
      chartType === 'stacked_bar'
        ? series.reduce((sum, s) => sum + Math.max(0, toNum(r[s.field])), 0)
        : Math.max(...series.map((s) => Math.max(0, toNum(r[s.field])))),
    ),
  );
  const stepX = plotW / Math.max(1, rows.length);

  return (
    <div className="a2ui-view-block" data-block-type="chart" data-chart-type={chartType}>
      {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
      <svg
        viewBox={`0 0 ${width} ${height}`}
        className="a2ui-chart-svg"
        role="img"
        aria-label={block.title ?? '数据图表'}
      >
        <line x1={padL} y1={padT + plotH} x2={padL + plotW} y2={padT + plotH} stroke="#cbd5e1" />
        <line x1={padL} y1={padT} x2={padL} y2={padT + plotH} stroke="#cbd5e1" />

        {chartType === 'line' || chartType === 'area'
          ? series.map((s, sIdx) => {
              const color = PALETTE[sIdx % PALETTE.length];
              const pts = rows.map((r, rIdx) => {
                const x = padL + stepX * rIdx + stepX / 2;
                const y = padT + plotH - (toNum(r[s.field]) / maxVal) * plotH;
                return { x, y, val: toNum(r[s.field]), label: String(r[xField] ?? rIdx) };
              });
              const poly = pts.map((p) => `${p.x},${p.y}`).join(' ');
              const areaD =
                pts.length > 0
                  ? `M ${pts[0].x} ${padT + plotH} ` +
                    pts.map((p) => `L ${p.x} ${p.y}`).join(' ') +
                    ` L ${pts[pts.length - 1].x} ${padT + plotH} Z`
                  : '';
              return (
                <g key={s.field}>
                  {chartType === 'area' && <path d={areaD} fill={color} fillOpacity={0.18} />}
                  <polyline fill="none" stroke={color} strokeWidth={2.2} points={poly} />
                  {pts.map((p, i) => (
                    <circle key={i} cx={p.x} cy={p.y} r={3.5} fill={color}>
                      <title>{`${p.label} · ${s.label ?? s.field}: ${p.val}`}</title>
                    </circle>
                  ))}
                </g>
              );
            })
          : rows.map((r, rIdx) => {
              const baseX = padL + stepX * rIdx + stepX * 0.15;
              const groupW = stepX * 0.7;
              if (chartType === 'stacked_bar') {
                let accY = padT + plotH;
                return (
                  <g key={rIdx}>
                    {series.map((s, sIdx) => {
                      const val = Math.max(0, toNum(r[s.field]));
                      const h = (val / maxVal) * plotH;
                      accY -= h;
                      return (
                        <rect
                          key={s.field}
                          x={baseX}
                          y={accY}
                          width={groupW}
                          height={h}
                          fill={PALETTE[sIdx % PALETTE.length]}
                          rx={2}
                        >
                          <title>{`${String(r[xField] ?? rIdx)} · ${s.label ?? s.field}: ${val}`}</title>
                        </rect>
                      );
                    })}
                  </g>
                );
              }
              const barW = groupW / series.length;
              return (
                <g key={rIdx}>
                  {series.map((s, sIdx) => {
                    const val = Math.max(0, toNum(r[s.field]));
                    const h = (val / maxVal) * plotH;
                    return (
                      <rect
                        key={s.field}
                        x={baseX + barW * sIdx}
                        y={padT + plotH - h}
                        width={Math.max(4, barW - 2)}
                        height={h}
                        fill={PALETTE[sIdx % PALETTE.length]}
                        rx={2}
                      >
                        <title>{`${String(r[xField] ?? rIdx)} · ${s.label ?? s.field}: ${val}`}</title>
                      </rect>
                    );
                  })}
                </g>
              );
            })}

        {rows.map((r, rIdx) => (
          <text
            key={rIdx}
            x={padL + stepX * rIdx + stepX / 2}
            y={height - 10}
            textAnchor="middle"
            fontSize="10"
            fill="#64748b"
          >
            {String(r[xField] ?? '').slice(0, 10)}
          </text>
        ))}
      </svg>

      <div className="a2ui-chart-legend">
        {series.map((s, sIdx) => (
          <div key={s.field} className="a2ui-legend-item">
            <span className="a2ui-legend-swatch" style={{ background: PALETTE[sIdx % PALETTE.length] }} />
            <span>{s.label ?? s.field}</span>
          </div>
        ))}
      </div>
    </div>
  );
};

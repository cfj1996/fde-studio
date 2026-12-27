import { TrendingDown, TrendingUp } from 'lucide-react';
import { Badge, type BadgeTone } from './Badge';

export interface MetricKpiCardProps {
  label: string;
  value: string | number;
  unit?: string;
  delta?: string;
  trend?: 'up' | 'down' | 'flat';
  tone?: BadgeTone;
  subtitle?: string;
}

export function MetricKpiCard({
  label,
  value,
  unit,
  delta,
  trend = 'flat',
  tone = 'neutral',
  subtitle,
}: MetricKpiCardProps) {
  return (
    <div className="fde-card" style={{ padding: 14 }}>
      <div className="fde-row-between" style={{ marginBottom: 6 }}>
        <span className="fde-muted" style={{ fontWeight: 600 }}>
          {label}
        </span>
        {delta && (
          <Badge tone={tone}>
            {trend === 'up' && <TrendingUp size={11} />}
            {trend === 'down' && <TrendingDown size={11} />}
            {delta}
          </Badge>
        )}
      </div>
      <div style={{ display: 'flex', alignItems: 'baseline', gap: 4, fontVariantNumeric: 'tabular-nums' }}>
        <span style={{ fontSize: 22, fontWeight: 700, letterSpacing: '-0.02em' }}>{value}</span>
        {unit && <span className="fde-muted">{unit}</span>}
      </div>
      {subtitle && (
        <div className="fde-muted" style={{ marginTop: 4 }}>
          {subtitle}
        </div>
      )}
    </div>
  );
}

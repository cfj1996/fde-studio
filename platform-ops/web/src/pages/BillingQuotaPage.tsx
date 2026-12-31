import { useMemo } from 'react';
import { ConfigProvider, Tabs } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { ShieldCheck } from 'lucide-react';
import { createOpsBillingApi } from '../api/billingClient';
import type { PlatformApiClient } from '../api/platformClient';
import { OpsOrdersReviewPanel } from '../components/billing/OpsOrdersReviewPanel';
import { OpsPricingPackagesPanel } from '../components/billing/OpsPricingPackagesPanel';
import { OpsProfitLedgerPanel } from '../components/billing/OpsProfitLedgerPanel';
import { QuotaBreakerPanel } from '../components/billing/QuotaBreakerPanel';
import { useI18n } from '../i18n';
import type { UsageSummaryResponse, VendorRole } from '../types/platform';

interface BillingQuotaPageProps {
  client: PlatformApiClient;
  role: VendorRole;
  usage: UsageSummaryResponse | null;
  onRefresh: () => Promise<void>;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

export function BillingQuotaPage({
  client,
  role,
  usage,
  onRefresh,
  onNotify,
}: BillingQuotaPageProps) {
  const { t } = useI18n();
  const billingApi = useMemo(() => createOpsBillingApi(client), [client]);

  return (
    <section aria-label={t('billing.sectionAria')}>
      <div className="page-header">
        <div>
          <h2 className="page-title">{t('billing.title')}</h2>
          <p className="page-desc">{t('billing.desc')}</p>
        </div>
        <span className="badge badge-green">
          <ShieldCheck size={13} />
          <span>{t('billing.ledgerBadge')}</span>
        </span>
      </div>

      <ConfigProvider locale={zhCN}>
        <Tabs
          defaultActiveKey="quota"
          destroyOnHidden
          items={[
            {
              key: 'quota',
              label: '预算熔断与配额',
              children: (
                <QuotaBreakerPanel
                  client={client}
                  role={role}
                  usage={usage}
                  onRefresh={onRefresh}
                  onNotify={onNotify}
                />
              ),
            },
            {
              key: 'profit',
              label: 'CNY 账本与毛利',
              children: <OpsProfitLedgerPanel api={billingApi} role={role} onNotify={onNotify} />,
            },
            {
              key: 'pricing',
              label: '场景零售定价与套餐',
              children: <OpsPricingPackagesPanel api={billingApi} role={role} onNotify={onNotify} />,
            },
            {
              key: 'orders',
              label: '对公订单审核',
              children: <OpsOrdersReviewPanel api={billingApi} role={role} onNotify={onNotify} />,
            },
          ]}
        />
      </ConfigProvider>
    </section>
  );
}

import { useCallback } from 'react';
import type { PlatformApiClient } from '../api/platformClient';
import { ModelRegistryPanel } from '../components/ModelRegistryPanel';
import { useI18n } from '../i18n';
import type {
  LLMProvider,
  ProviderHealth,
  RoutingPolicy,
  Tenant,
  VendorRole,
} from '../types/platform';

interface ModelGatewayPageProps {
  client: PlatformApiClient;
  role: VendorRole;
  providers: LLMProvider[];
  healthList: ProviderHealth[];
  policies: RoutingPolicy[];
  tenants: Tenant[];
  onRefresh: () => Promise<void>;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

export function ModelGatewayPage({
  client,
  role,
  onNotify,
}: ModelGatewayPageProps) {
  const { t } = useI18n();
  const getToken = useCallback(() => client.getToken(), [client]);

  return (
    <section aria-label={t('gateway.sectionAria')}>
      <div className="page-header">
        <div>
          <h2 className="page-title">{t('gateway.title')}</h2>
          <p className="page-desc">
            统一管理多模态服务商凭证、远程模型目录、CNY 基准计价版本与场景路由。
          </p>
        </div>
      </div>

      <ModelRegistryPanel
        mode={client.getMode()}
        role={role}
        getToken={getToken}
        onNotify={onNotify}
      />
    </section>
  );
}

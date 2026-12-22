-- 002_seed_mall_demo.sql
-- Idempotent seed data for the Mall demo organization hierarchy and grants.

INSERT INTO org_nodes (id, name, type, parent_id, legacy_roles)
VALUES
  ('org_company', 'Company', 'company', NULL, NULL),
  ('org_bu_retail', 'Retail BU', 'bu', 'org_company', NULL),
  ('org_mall', 'Mall Platform', 'platform', 'org_bu_retail', NULL),
  ('team_ops', 'Mall Operations Team', 'team', 'org_mall', NULL),
  ('u_manager', 'Store Manager', 'user', 'team_ops', '["mall_store_manager", "mall_refund_operator"]'::jsonb),
  ('u_clerk', 'Store Clerk', 'user', 'team_ops', '["mall_store_clerk"]'::jsonb)
ON CONFLICT (id) DO NOTHING;

-- Cascading grants from company -> bu -> platform -> team -> u_manager
INSERT INTO org_grants (grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at)
VALUES
  ('seed_org_company_mall.orders.detail', 'org_company', 'mall.orders.detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_company_mall.orders.refund-options', 'org_company', 'mall.orders.refund-options', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_company_mall.orders.refund', 'org_company', 'mall.orders.refund', '["stage"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_company_mall.orders.after-sale-detail', 'org_company', 'mall.orders.after-sale-detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),

  ('seed_org_bu_retail_mall.orders.detail', 'org_bu_retail', 'mall.orders.detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_bu_retail_mall.orders.refund-options', 'org_bu_retail', 'mall.orders.refund-options', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_bu_retail_mall.orders.refund', 'org_bu_retail', 'mall.orders.refund', '["stage"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_bu_retail_mall.orders.after-sale-detail', 'org_bu_retail', 'mall.orders.after-sale-detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),

  ('seed_org_mall_mall.orders.detail', 'org_mall', 'mall.orders.detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_mall_mall.orders.refund-options', 'org_mall', 'mall.orders.refund-options', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_mall_mall.orders.refund', 'org_mall', 'mall.orders.refund', '["stage"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_org_mall_mall.orders.after-sale-detail', 'org_mall', 'mall.orders.after-sale-detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),

  ('seed_team_ops_mall.orders.detail', 'team_ops', 'mall.orders.detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_team_ops_mall.orders.refund-options', 'team_ops', 'mall.orders.refund-options', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_team_ops_mall.orders.refund', 'team_ops', 'mall.orders.refund', '["stage"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_team_ops_mall.orders.after-sale-detail', 'team_ops', 'mall.orders.after-sale-detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),

  ('seed_u_manager_mall.orders.detail', 'u_manager', 'mall.orders.detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_u_manager_mall.orders.refund-options', 'u_manager', 'mall.orders.refund-options', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_u_manager_mall.orders.refund', 'u_manager', 'mall.orders.refund', '["stage"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),
  ('seed_u_manager_mall.orders.after-sale-detail', 'u_manager', 'mall.orders.after-sale-detail', '["read"]'::jsonb, '["site_001", "site_002"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z'),

  -- u_clerk has only mall.orders.detail:read on site_001
  ('seed_u_clerk_mall.orders.detail', 'u_clerk', 'mall.orders.detail', '["read"]'::jsonb, '["site_001"]'::jsonb, 'system_seed', '2026-12-22T00:00:00.000Z')
ON CONFLICT (grant_id) DO NOTHING;

INSERT INTO user_policy_epochs (user_id, policy_epoch)
VALUES
  ('u_manager', 0),
  ('u_clerk', 0)
ON CONFLICT (user_id) DO NOTHING;

import coreCatalog from '../catalog/core-v1.json';

export type CatalogCategory = 'layout' | 'input' | 'composite_input' | 'view' | 'protocol';

export interface CatalogComponentDef {
  id: string;
  category: CatalogCategory;
  when_to_use: string;
}

export interface A2UICatalogSpec {
  version: string;
  protocol_version: string;
  surfaces: string[];
  aliases: Record<string, string>;
  components: CatalogComponentDef[];
}

export const CORE_CATALOG: A2UICatalogSpec = coreCatalog as A2UICatalogSpec;

const componentById = new Map<string, CatalogComponentDef>(
  CORE_CATALOG.components.map((c) => [c.id, c]),
);

export function normalizeWidgetId(raw?: string): string {
  const key = (raw ?? '').trim();
  if (!key) return 'text_input';
  return CORE_CATALOG.aliases[key] ?? key;
}

export function isValidCoreWidget(raw?: string): boolean {
  const id = normalizeWidgetId(raw);
  return componentById.has(id);
}

export function getCatalogComponent(raw?: string): CatalogComponentDef | undefined {
  return componentById.get(normalizeWidgetId(raw));
}

export function getCatalogComponentsByCategory(category: CatalogCategory): CatalogComponentDef[] {
  return CORE_CATALOG.components.filter((c) => c.category === category);
}

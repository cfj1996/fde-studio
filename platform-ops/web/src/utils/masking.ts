/**
 * Masks sensitive API keys so plaintext secrets are NEVER rendered in UI tables,
 * tooltips, or audit logs. Example: "sk-proj-secret12349a2f" -> "sk-...9a2f".
 */
export function maskSecret(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) {
    return '***';
  }
  if (trimmed.length <= 8) {
    return '***';
  }
  const suffix = trimmed.slice(-4);
  const dashIdx = trimmed.indexOf('-');
  if (dashIdx > 0 && dashIdx <= 6) {
    const prefix = trimmed.slice(0, dashIdx + 1);
    return `${prefix}...${suffix}`;
  }
  const prefix = trimmed.slice(0, 3);
  return `${prefix}...${suffix}`;
}

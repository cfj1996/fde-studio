export const DEFAULT_MALL_PII_FIELDS = [
  "buyer_phone",
  "receiver_mobile",
  "receiver_address",
] as const;

function maskValue(key: string, value: string): string {
  const lowerKey = key.toLowerCase();
  const trimmed = value.trim();
  if (trimmed.length === 0) return value;

  if (lowerKey.includes("phone") || lowerKey.includes("mobile")) {
    if (trimmed.length >= 7) {
      return `${trimmed.slice(0, 3)}****${trimmed.slice(-4)}`;
    }
    return "****";
  }

  if (lowerKey.includes("address")) {
    if (trimmed.length > 6) {
      return `${trimmed.slice(0, 6)}****`;
    }
    return "****";
  }

  if (trimmed.length > 4) {
    return `${trimmed.slice(0, 2)}****${trimmed.slice(-2)}`;
  }
  return "****";
}

function redactRecursive(value: unknown, fieldSet: Set<string>): unknown {
  if (Array.isArray(value)) {
    return value.map((item) => redactRecursive(item, fieldSet));
  }
  if (value !== null && typeof value === "object") {
    const input = value as Record<string, unknown>;
    const output: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(input)) {
      if (fieldSet.has(k) && typeof v === "string") {
        output[k] = maskValue(k, v);
      } else {
        output[k] = redactRecursive(v, fieldSet);
      }
    }
    return output;
  }
  return value;
}

export function redactPii<T>(data: T, piiFields: readonly string[] = DEFAULT_MALL_PII_FIELDS): T {
  const fieldSet = new Set(piiFields);
  return redactRecursive(data, fieldSet) as T;
}

export interface VariableDraft {
  key: string;
  value: string;
}

export function parseGroupVariables(text: string): Record<string, unknown> {
  if (!text.trim()) return {};
  let data: unknown = JSON.parse(text);
  if (typeof data === 'string') data = JSON.parse(data);
  if (data === null) return {};
  if (typeof data !== 'object' || Array.isArray(data)) throw new Error('Expected a JSON object');
  return data as Record<string, unknown>;
}

export function parseVariableValue(text: string): unknown {
  try {
    const value: unknown = JSON.parse(text);
    if (typeof value !== 'number' || Number.isFinite(value)) return value;
  } catch {
    // Unquoted strings are valid variable values.
  }
  return text;
}

export function formatVariableValue(value: unknown): string {
  if (value === undefined) return '';
  if (typeof value === 'string' && parseVariableValue(value) === value && !/[\r\n]/.test(value)) return value;
  return JSON.stringify(value);
}

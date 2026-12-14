import i18n from "@/i18n";

const numberFormats = new Map<string, Intl.NumberFormat>();

function nf(lang: string, max: number) {
  const key = `${lang}:${max}`;
  let f = numberFormats.get(key);
  if (!f) {
    f = new Intl.NumberFormat(lang, { maximumFractionDigits: max });
    numberFormats.set(key, f);
  }
  return f;
}

const FLOAT_TYPES = new Set(["Float", "Double"]);

/** Formats a metric value for display. */
export function formatValue(value: unknown, dataType?: string): string {
  if (value === null || value === undefined) return "—";
  const lang = i18n.language;
  if (typeof value === "boolean") return value ? "true" : "false";
  if (dataType === "DateTime" && typeof value === "number") {
    return new Date(value).toLocaleString(lang, { dateStyle: "short", timeStyle: "medium" });
  }
  if (typeof value === "number") {
    if (!Number.isFinite(value)) return String(value);
    if (dataType && FLOAT_TYPES.has(dataType)) return nf(lang, Math.abs(value) >= 1000 ? 2 : 4).format(value);
    return nf(lang, 0).format(value);
  }
  if (typeof value === "string") return value;
  return JSON.stringify(value);
}

/** Short relative time ("hace 5 s", "5s ago"). */
export function formatRelative(iso: string | number | undefined, now = Date.now()): string {
  if (!iso) return "—";
  const t = typeof iso === "number" ? iso : Date.parse(iso);
  if (!t || t < 0 || new Date(t).getUTCFullYear() < 2000) return "—";
  const sec = Math.round((t - now) / 1000);
  const rtf = new Intl.RelativeTimeFormat(i18n.language, { numeric: "auto", style: "short" });
  const abs = Math.abs(sec);
  if (abs < 60) return rtf.format(sec, "second");
  if (abs < 3600) return rtf.format(Math.round(sec / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(sec / 3600), "hour");
  return rtf.format(Math.round(sec / 86400), "day");
}

export function formatDateTime(iso: string | number | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() < 2000) return "—";
  return d.toLocaleString(i18n.language, { dateStyle: "short", timeStyle: "medium" });
}

const NUMERIC = new Set([
  "Int8",
  "Int16",
  "Int32",
  "Int64",
  "UInt8",
  "UInt16",
  "UInt32",
  "UInt64",
  "Float",
  "Double",
]);

export function isNumericType(dt: string): boolean {
  return NUMERIC.has(dt);
}

const INT_RANGES: Record<string, [number, number]> = {
  Int8: [-128, 127],
  Int16: [-32768, 32767],
  Int32: [-2147483648, 2147483647],
  UInt8: [0, 255],
  UInt16: [0, 65535],
  UInt32: [0, 4294967295],
  Int64: [Number.MIN_SAFE_INTEGER, Number.MAX_SAFE_INTEGER],
  UInt64: [0, Number.MAX_SAFE_INTEGER],
};

/**
 * Parses user input for a write to a metric of type dt. Returns the value
 * to send, or an error key.
 */
export function parseWriteValue(input: string, dt: string): { value: unknown } | { error: string } {
  const s = input.trim();
  if (dt === "Boolean") {
    if (["true", "1", "on"].includes(s.toLowerCase())) return { value: true };
    if (["false", "0", "off"].includes(s.toLowerCase())) return { value: false };
    return { error: "invalid" };
  }
  if (isNumericType(dt)) {
    if (s === "") return { error: "invalid" };
    const n = Number(s.replace(",", "."));
    if (!Number.isFinite(n)) return { error: "invalid" };
    if (dt in INT_RANGES) {
      if (!Number.isInteger(n)) return { error: "integer" };
      const [lo, hi] = INT_RANGES[dt];
      if (n < lo || n > hi) return { error: "range" };
    }
    return { value: n };
  }
  return { value: input };
}

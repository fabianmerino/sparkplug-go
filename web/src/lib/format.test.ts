import { describe, expect, it } from "vitest";
import { formatDateTime, formatRelative, formatValue, isNumericType, parseWriteValue } from "./format";

describe("formatValue", () => {
  it("formats by type", () => {
    expect(formatValue(null)).toBe("—");
    expect(formatValue(true)).toBe("true");
    expect(formatValue(1234567, "UInt32")).toBe("1.234.567");
    expect(formatValue(1.234567, "Double")).toBe("1,2346");
    expect(formatValue(12345.678, "Float")).toBe("12.345,68");
    expect(formatValue("RUNNING", "String")).toBe("RUNNING");
  });

  it("formats DateTime metrics as dates, not numbers", () => {
    const out = formatValue(Date.UTC(2026, 0, 2, 3, 4, 5), "DateTime");
    expect(out).toMatch(/2026|26/);
    expect(out).not.toMatch(/^\d{1,3}(\.\d{3})+$/);
  });
});

describe("parseWriteValue", () => {
  it("parses booleans", () => {
    expect(parseWriteValue("ON", "Boolean")).toEqual({ value: true });
    expect(parseWriteValue("0", "Boolean")).toEqual({ value: false });
    expect(parseWriteValue("maybe", "Boolean")).toEqual({ error: "invalid" });
  });

  it("enforces integer ranges", () => {
    expect(parseWriteValue("65535", "UInt16")).toEqual({ value: 65535 });
    expect(parseWriteValue("65536", "UInt16")).toEqual({ error: "range" });
    expect(parseWriteValue("-1", "UInt8")).toEqual({ error: "range" });
    expect(parseWriteValue("-32768", "Int16")).toEqual({ value: -32768 });
    expect(parseWriteValue("1.5", "Int32")).toEqual({ error: "integer" });
    expect(parseWriteValue("", "Int32")).toEqual({ error: "invalid" });
  });

  it("accepts decimal commas for floats", () => {
    expect(parseWriteValue(" 2,5 ", "Float")).toEqual({ value: 2.5 });
    expect(parseWriteValue("abc", "Double")).toEqual({ error: "invalid" });
  });

  it("passes strings through untrimmed", () => {
    expect(parseWriteValue(" hi ", "String")).toEqual({ value: " hi " });
  });
});

describe("time formatting", () => {
  it("formats relative times", () => {
    const now = Date.UTC(2026, 5, 1, 12, 0, 0);
    expect(formatRelative(now - 5_000, now)).toMatch(/5/);
    expect(formatRelative(now - 2 * 3600_000, now)).toMatch(/2/);
    expect(formatRelative(undefined)).toBe("—");
    // Zero time values from the server (Go zero time) are treated as unknown.
    expect(formatRelative("0001-01-01T00:00:00Z")).toBe("—");
    expect(formatDateTime("0001-01-01T00:00:00Z")).toBe("—");
  });

  it("knows numeric types", () => {
    expect(isNumericType("UInt64")).toBe(true);
    expect(isNumericType("String")).toBe(false);
  });
});

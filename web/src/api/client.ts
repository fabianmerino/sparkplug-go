import createClient, { type Middleware } from "openapi-fetch";
import type { components, paths } from "./schema";

export type Schemas = components["schemas"];
export type Metric = Schemas["Metric"];
export type Node = Schemas["Node"];
export type Device = Schemas["Device"];
export type Summary = Schemas["Summary"];
export type Host = Schemas["Host"];
export type Info = Schemas["Info"];
export type Session = Schemas["Session"];
export type Role = Schemas["Role"];
export type AuditEntry = Schemas["AuditEntry"];
export type User = Schemas["User"];
export type Series = Schemas["Series"];
export type MetricWrite = Schemas["MetricWrite"];

/** Error raised for non-2xx answers, with the server's message. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

let csrfToken: string | undefined;
let onUnauthorized: (() => void) | undefined;

/** Remembers the CSRF token of the current session (from login or /me). */
export function setCsrfToken(token: string | undefined) {
  csrfToken = token;
}

/** Called when the server answers 401 outside the login flow. */
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

const SAFE = new Set(["GET", "HEAD", "OPTIONS"]);

const auth: Middleware = {
  onRequest({ request }) {
    if (!SAFE.has(request.method) && csrfToken) {
      request.headers.set("X-CSRF-Token", csrfToken);
    }
    return request;
  },
  onResponse({ request, response }) {
    if (response.status === 401 && !new URL(request.url).pathname.startsWith("/api/auth/")) {
      onUnauthorized?.();
    }
    return response;
  },
};

export const api = createClient<paths>({ baseUrl: "/", credentials: "same-origin" });
api.use(auth);

/** Unwraps an openapi-fetch result or throws an ApiError. */
export function unwrap<T>(r: { data?: T; error?: unknown; response: Response }): T {
  if (r.error !== undefined || !r.response.ok) {
    const e = r.error as { error?: string; message?: string } | undefined;
    throw new ApiError(r.response.status, e?.error ?? e?.message ?? r.response.statusText);
  }
  return r.data as T;
}

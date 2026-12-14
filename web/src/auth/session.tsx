import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { ApiError, api, type Role, type Session, setCsrfToken, unwrap } from "@/api/client";
import { keys } from "@/api/queries";
import { liveStore } from "@/live/store";

const rank: Record<Role, number> = { viewer: 1, operator: 2, admin: 3 };

/** Whether role grants at least min. */
export function allows(role: Role | undefined, min: Role): boolean {
  return !!role && rank[role] >= rank[min];
}

/** Fetches the current session; resolves to null when logged out. */
export async function fetchSession(): Promise<Session | null> {
  const r = await api.GET("/api/auth/me");
  if (r.response.status === 401) return null;
  const s = unwrap(r);
  setCsrfToken(s.csrf_token);
  return s;
}

export function useSession() {
  return useQuery({ queryKey: keys.me, queryFn: fetchSession, staleTime: 60_000, retry: false });
}

/** The logged-in session; only call below an authenticated route. */
export function useCurrentUser(): Session {
  const { data } = useSession();
  return data ?? { username: "", role: "viewer" };
}

export function useCan(min: Role): boolean {
  return allows(useSession().data?.role, min);
}

export function useLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (c: { username: string; password: string }) =>
      unwrap(await api.POST("/api/auth/login", { body: c })),
    onSuccess: (s) => {
      setCsrfToken(s.csrf_token);
      qc.setQueryData(keys.me, s);
    },
  });
}

export function useLogout() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  return useMutation({
    mutationFn: async () => {
      await api.POST("/api/auth/logout");
    },
    onSettled: () => {
      setCsrfToken(undefined);
      liveStore.clear();
      qc.clear();
      qc.setQueryData(keys.me, null);
      void navigate({ to: "/login", search: { redirect: undefined } });
    },
  });
}

export function useChangePassword() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { current_password: string; new_password: string }) => {
      const r = await api.POST("/api/auth/password", { body: b });
      if (!r.response.ok) unwrap(r);
      return r.data;
    },
    onSuccess: (s) => {
      if (s) {
        setCsrfToken(s.csrf_token);
        qc.setQueryData(keys.me, s);
      }
    },
  });
}

export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) return e.message;
  if (e instanceof Error) return e.message;
  return String(e);
}

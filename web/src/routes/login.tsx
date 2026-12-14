import { useNavigate } from "@tanstack/react-router";
import { Zap } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError } from "@/api/client";
import { useInfo } from "@/api/queries";
import { useLogin } from "@/auth/session";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";

export function LoginPage({ redirect }: { redirect?: string }) {
  const { t } = useTranslation();
  const info = useInfo();
  const login = useLogin();
  const navigate = useNavigate();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");

  const error = login.error
    ? login.error instanceof ApiError && login.error.status === 429
      ? t("login.locked")
      : login.error instanceof ApiError && login.error.status === 401
        ? t("login.invalid")
        : login.error.message
    : null;

  return (
    <div className="flex min-h-full items-center justify-center bg-[radial-gradient(ellipse_at_top,var(--color-accent),transparent_60%)] p-4">
      <div className="w-full max-w-sm">
        <div className="mb-6 flex flex-col items-center gap-2 text-center">
          <div className="rounded-xl bg-primary/15 p-3">
            <Zap className="size-7 text-primary" />
          </div>
          <h1 className="text-xl font-semibold">{info.data?.title ?? "Sparkplug Console"}</h1>
          <p className="text-sm text-muted-foreground">{t("login.subtitle")}</p>
        </div>
        <Card>
          <CardContent className="pt-5">
            <form
              className="grid gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                login.mutate(
                  { username, password },
                  {
                    onSuccess: () => navigate({ to: redirect?.startsWith("/") ? redirect : "/" }),
                  },
                );
              }}
            >
              <div className="grid gap-2">
                <Label htmlFor="username">{t("login.username")}</Label>
                <Input
                  id="username"
                  autoComplete="username"
                  autoFocus
                  required
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                />
              </div>
              <div className="grid gap-2">
                <Label htmlFor="password">{t("login.password")}</Label>
                <Input
                  id="password"
                  type="password"
                  autoComplete="current-password"
                  required
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
              </div>
              {error && (
                <p role="alert" className="text-sm text-destructive">
                  {error}
                </p>
              )}
              <Button type="submit" disabled={login.isPending} className="w-full">
                {t("login.submit")}
              </Button>
            </form>
          </CardContent>
        </Card>
        <p className="mt-4 text-center text-xs text-muted-foreground">v{info.data?.version}</p>
      </div>
    </div>
  );
}

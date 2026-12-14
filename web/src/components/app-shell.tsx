import { Link, useRouterState } from "@tanstack/react-router";
import {
  Activity,
  Bell,
  Check,
  KeyRound,
  Languages,
  LayoutDashboard,
  LogOut,
  Moon,
  Network,
  Settings,
  Sun,
  UserRound,
  Users,
  Zap,
} from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { useAlarmSummary } from "@/api/alarms";
import { useHost, useInfo } from "@/api/queries";
import { allows, useChangePassword, useCurrentUser, useLogout } from "@/auth/session";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Input, Label } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { toast } from "@/components/ui/toast";
import { Tooltip } from "@/components/ui/tooltip";
import { type Language, languages, setLanguage } from "@/i18n";
import { applyTheme, currentTheme } from "@/lib/theme";
import { cn } from "@/lib/utils";
import { useLive } from "@/live/provider";

function NavLink({
  to,
  icon,
  children,
  badge,
}: {
  to: string;
  icon: ReactNode;
  children: ReactNode;
  badge?: ReactNode;
}) {
  const path = useRouterState({ select: (s) => s.location.pathname });
  const active =
    to === "/"
      ? path === "/" || path.startsWith("/nodes") || path.startsWith("/metrics")
      : path.startsWith(to);
  return (
    <Link
      to={to}
      className={cn(
        "flex items-center gap-3 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground [&_svg]:size-4",
        active && "bg-accent text-foreground",
      )}
    >
      {icon}
      <span className="hidden lg:inline">{children}</span>
      {badge}
    </Link>
  );
}

function ConnectionIndicator() {
  const { t } = useTranslation();
  const { state } = useLive();
  const host = useHost();
  const mqtt = host.data?.mqtt_connected;
  const label =
    state === "open" ? t("conn.live") : state === "connecting" ? t("conn.connecting") : t("conn.offline");
  return (
    <div className="flex items-center gap-3 text-xs" data-testid="connection">
      <Tooltip content={mqtt === false ? t("conn.mqttDown") : t("conn.mqttUp")}>
        <span className="flex items-center gap-1.5 text-muted-foreground">
          <Network className={cn("size-3.5", mqtt === false ? "text-bad" : "text-ok")} />
          MQTT
        </span>
      </Tooltip>
      <span className="flex items-center gap-1.5" data-state={state}>
        <span
          className={cn(
            "size-2 rounded-full",
            state === "open" ? "animate-pulse bg-ok" : state === "connecting" ? "bg-warn" : "bg-bad",
          )}
        />
        <span className="text-muted-foreground">{label}</span>
      </span>
    </div>
  );
}

function PasswordDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const { t } = useTranslation();
  const change = useChangePassword();
  const [form, setForm] = useState({ current: "", next: "", repeat: "" });
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        onOpenChange(o);
        setForm({ current: "", next: "", repeat: "" });
        setError(null);
      }}
    >
      <DialogContent>
        <DialogTitle>{t("user.changePassword")}</DialogTitle>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (form.next !== form.repeat) {
              setError(t("user.mismatch"));
              return;
            }
            change.mutate(
              { current_password: form.current, new_password: form.next },
              {
                onSuccess: () => {
                  toast(t("user.changed"), { type: "success" });
                  onOpenChange(false);
                },
                onError: (err) => setError(err.message),
              },
            );
          }}
        >
          {(["current", "next", "repeat"] as const).map((k) => (
            <div key={k} className="grid gap-2">
              <Label htmlFor={`pw-${k}`}>
                {t(k === "current" ? "user.current" : k === "next" ? "user.new" : "user.repeat")}
              </Label>
              <Input
                id={`pw-${k}`}
                type="password"
                autoComplete={k === "current" ? "current-password" : "new-password"}
                required
                minLength={k === "current" ? 1 : 8}
                value={form[k]}
                onChange={(e) => setForm({ ...form, [k]: e.target.value })}
              />
            </div>
          ))}
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button type="submit" disabled={change.isPending}>
              {t("common.save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function UserMenu() {
  const { t, i18n } = useTranslation();
  const me = useCurrentUser();
  const logout = useLogout();
  const info = useInfo();
  const [pwOpen, setPwOpen] = useState(false);
  const [theme, setTheme] = useState(currentTheme());
  return (
    <>
      <Menu>
        <MenuTrigger
          render={
            <Button variant="ghost" size="sm" aria-label={t("user.menu")} data-testid="user-menu">
              <UserRound />
              <span className="hidden sm:inline">{me.username}</span>
            </Button>
          }
        />
        <MenuContent>
          <MenuLabel>
            {me.username} · {t(`roles.${me.role}`)}
          </MenuLabel>
          <MenuSeparator />
          {info.data?.auth_enabled && (
            <MenuItem onClick={() => setPwOpen(true)}>
              <KeyRound />
              {t("user.changePassword")}
            </MenuItem>
          )}
          <MenuItem
            onClick={() => {
              const next = theme === "dark" ? "light" : "dark";
              applyTheme(next);
              setTheme(next);
            }}
          >
            {theme === "dark" ? <Sun /> : <Moon />}
            {t("user.theme")}: {theme === "dark" ? t("user.light") : t("user.dark")}
          </MenuItem>
          <MenuSeparator />
          <MenuLabel className="flex items-center gap-2">
            <Languages className="size-3.5" />
            {t("user.language")}
          </MenuLabel>
          {(Object.keys(languages) as Language[]).map((l) => (
            <MenuItem key={l} onClick={() => setLanguage(l)}>
              {i18n.language === l ? <Check /> : <span className="size-4" />}
              {languages[l]}
            </MenuItem>
          ))}
          {info.data?.auth_enabled && (
            <>
              <MenuSeparator />
              <MenuItem onClick={() => logout.mutate()} data-testid="logout">
                <LogOut />
                {t("user.logout")}
              </MenuItem>
            </>
          )}
        </MenuContent>
      </Menu>
      <PasswordDialog open={pwOpen} onOpenChange={setPwOpen} />
    </>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const me = useCurrentUser();
  const info = useInfo();
  const admin = allows(me.role, "admin");
  const summary = useAlarmSummary(info.data?.alarms === true);
  const unacked = summary.data?.unacked ?? 0;
  return (
    <div className="flex h-full">
      <aside className="flex w-14 shrink-0 flex-col border-r bg-card/40 lg:w-56">
        <div className="flex h-14 items-center gap-2 border-b px-4">
          <Zap className="size-5 shrink-0 text-primary" />
          <div className="hidden min-w-0 lg:block">
            <div className="truncate text-sm font-semibold">{info.data?.title ?? "Sparkplug Console"}</div>
            <div className="truncate text-[11px] text-muted-foreground">{t("app.tagline")}</div>
          </div>
        </div>
        <nav className="flex flex-1 flex-col gap-1 p-2">
          <NavLink to="/" icon={<LayoutDashboard />}>
            {t("nav.overview")}
          </NavLink>
          <NavLink
            to="/alarms"
            icon={<Bell />}
            badge={
              unacked > 0 ? (
                <span
                  data-testid="alarm-badge"
                  className="ml-auto rounded-full bg-bad px-1.5 text-[10px] font-semibold text-white tabular-nums"
                >
                  {unacked}
                </span>
              ) : null
            }
          >
            {t("nav.alarms")}
          </NavLink>
          <NavLink to="/events" icon={<Activity />}>
            {t("nav.events")}
          </NavLink>
          {admin && (
            <>
              <div className="mt-4 hidden px-3 pb-1 text-[11px] font-medium tracking-wide text-muted-foreground uppercase lg:block">
                {t("nav.admin")}
              </div>
              <NavLink to="/admin/config" icon={<Settings />}>
                {t("nav.config")}
              </NavLink>
              <NavLink to="/admin/users" icon={<Users />}>
                {t("nav.users")}
              </NavLink>
            </>
          )}
        </nav>
        <div className="hidden border-t p-3 text-[11px] text-muted-foreground lg:block">
          v{info.data?.version}
        </div>
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center justify-end gap-4 border-b px-4">
          <ConnectionIndicator />
          <UserMenu />
        </header>
        <main className="min-h-0 flex-1 overflow-y-auto p-4 lg:p-6">{children}</main>
      </div>
    </div>
  );
}

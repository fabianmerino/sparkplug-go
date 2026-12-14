import { KeyRound, Plus, Trash2, UserRoundCheck, UserRoundX } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Role, User } from "@/api/client";
import { useUserMutations, useUsers } from "@/api/queries";
import { errorMessage, useCurrentUser } from "@/auth/session";
import { ErrorState, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, Label, NativeSelect } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { Tooltip } from "@/components/ui/tooltip";
import { formatDateTime } from "@/lib/format";

const ROLES: Role[] = ["viewer", "operator", "admin"];

function UserDialog({
  open,
  onOpenChange,
  user,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  user?: User; // undefined: create; set: reset password
}) {
  const { t } = useTranslation();
  const { create, update } = useUserMutations();
  const [form, setForm] = useState({ username: "", password: "", role: "viewer" as Role });
  const [error, setError] = useState<string | null>(null);
  const pending = create.isPending || update.isPending;
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        onOpenChange(o);
        setForm({ username: "", password: "", role: "viewer" });
        setError(null);
      }}
    >
      <DialogContent>
        <DialogTitle>{user ? `${t("users.resetPassword")}: ${user.username}` : t("users.add")}</DialogTitle>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            const done = {
              onSuccess: () => {
                toast(t("users.saved"), { type: "success" });
                onOpenChange(false);
              },
              onError: (err: Error) => setError(errorMessage(err)),
            };
            if (user) update.mutate({ username: user.username, password: form.password }, done);
            else create.mutate(form, done);
          }}
        >
          {!user && (
            <div className="grid gap-2">
              <Label htmlFor="u-name">{t("users.username")}</Label>
              <Input
                id="u-name"
                required
                value={form.username}
                onChange={(e) => setForm({ ...form, username: e.target.value })}
              />
            </div>
          )}
          <div className="grid gap-2">
            <Label htmlFor="u-pass">{t("login.password")}</Label>
            <Input
              id="u-pass"
              type="password"
              autoComplete="new-password"
              required
              minLength={8}
              value={form.password}
              onChange={(e) => setForm({ ...form, password: e.target.value })}
            />
          </div>
          {!user && (
            <div className="grid gap-2">
              <Label htmlFor="u-role">{t("users.role")}</Label>
              <NativeSelect
                id="u-role"
                value={form.role}
                onChange={(e) => setForm({ ...form, role: e.target.value as Role })}
              >
                {ROLES.map((r) => (
                  <option key={r} value={r}>
                    {t(`roles.${r}`)}
                  </option>
                ))}
              </NativeSelect>
            </div>
          )}
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button type="submit" disabled={pending}>
              {t("common.save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function UsersPage() {
  const { t } = useTranslation();
  const me = useCurrentUser();
  const users = useUsers();
  const { update, remove } = useUserMutations();
  const [dialog, setDialog] = useState<{ open: boolean; user?: User }>({ open: false });
  const [deleting, setDeleting] = useState<User | null>(null);
  const fail = (e: Error) => toast(t("common.error"), { type: "error", description: errorMessage(e) });

  return (
    <>
      <PageHeader
        title={t("users.title")}
        actions={
          <Button size="sm" onClick={() => setDialog({ open: true })}>
            <Plus />
            {t("users.add")}
          </Button>
        }
      />
      <Card>
        <CardContent className="pt-4">
          {users.isError ? (
            <ErrorState error={users.error} onRetry={() => users.refetch()} />
          ) : !users.data ? (
            <Skeleton className="h-32" />
          ) : (
            <Table data-testid="users-table">
              <THead>
                <TR className="hover:bg-transparent">
                  <TH>{t("users.username")}</TH>
                  <TH>{t("users.role")}</TH>
                  <TH>{t("users.status")}</TH>
                  <TH>{t("users.created")}</TH>
                  <TH className="text-right">{t("common.actions")}</TH>
                </TR>
              </THead>
              <TBody>
                {users.data.map((u) => (
                  <TR key={u.username}>
                    <TD className="font-medium">
                      {u.username}
                      {u.username === me.username && (
                        <span className="ml-2 text-xs text-muted-foreground">({t("users.you")})</span>
                      )}
                    </TD>
                    <TD>
                      <NativeSelect
                        aria-label={t("users.role")}
                        className="h-8"
                        value={u.role}
                        onChange={(e) =>
                          update.mutate(
                            { username: u.username, role: e.target.value as Role },
                            { onError: fail },
                          )
                        }
                      >
                        {ROLES.map((r) => (
                          <option key={r} value={r}>
                            {t(`roles.${r}`)}
                          </option>
                        ))}
                      </NativeSelect>
                    </TD>
                    <TD>
                      <Badge variant={u.disabled ? "idle" : "ok"}>
                        {u.disabled ? t("users.disabled") : t("users.enabled")}
                      </Badge>
                    </TD>
                    <TD className="text-xs text-muted-foreground">{formatDateTime(u.created_at)}</TD>
                    <TD>
                      <div className="flex justify-end gap-1">
                        <Tooltip content={t("users.resetPassword")}>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t("users.resetPassword")}
                            onClick={() => setDialog({ open: true, user: u })}
                          >
                            <KeyRound />
                          </Button>
                        </Tooltip>
                        <Tooltip content={u.disabled ? t("users.enable") : t("users.disable")}>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={u.disabled ? t("users.enable") : t("users.disable")}
                            disabled={u.username === me.username}
                            onClick={() =>
                              update.mutate(
                                { username: u.username, disabled: !u.disabled },
                                { onError: fail },
                              )
                            }
                          >
                            {u.disabled ? <UserRoundCheck /> : <UserRoundX />}
                          </Button>
                        </Tooltip>
                        <Tooltip content={t("common.delete")}>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t("common.delete")}
                            disabled={u.username === me.username}
                            onClick={() => setDeleting(u)}
                          >
                            <Trash2 />
                          </Button>
                        </Tooltip>
                      </div>
                    </TD>
                  </TR>
                ))}
              </TBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <UserDialog open={dialog.open} user={dialog.user} onOpenChange={(o) => setDialog({ open: o })} />
      <AlertDialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogTitle>{t("common.delete")}</AlertDialogTitle>
          <AlertDialogDescription>
            {t("users.deleteConfirm", { name: deleting?.username })}
          </AlertDialogDescription>
          <DialogFooter>
            <AlertDialogClose render={<Button variant="ghost">{t("common.cancel")}</Button>} />
            <Button
              variant="destructive"
              onClick={() =>
                deleting &&
                remove.mutate(deleting.username, { onSuccess: () => setDeleting(null), onError: fail })
              }
            >
              {t("common.delete")}
            </Button>
          </DialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

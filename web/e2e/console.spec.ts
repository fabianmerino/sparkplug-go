import { expect, test } from "@playwright/test";
import { admin, device, devicePath, login } from "./helpers";

test("redirects to login and rejects bad credentials", async ({ page }) => {
  await page.goto(devicePath());
  await expect(page).toHaveURL(/\/login\?redirect=/);
  await page.getByLabel("Usuario").fill(admin.username);
  await page.getByLabel("Contraseña").fill("wrong-password");
  await page.getByRole("button", { name: "Entrar" }).click();
  await expect(page.getByRole("alert")).toContainText("incorrectos");
  // Correct password lands on the page originally requested.
  await page.getByLabel("Contraseña").fill(admin.password);
  await page.getByRole("button", { name: "Entrar" }).click();
  await expect(page.getByRole("heading", { name: device.device })).toBeVisible();
});

test("overview shows the plant and live connection", async ({ page }) => {
  await login(page);
  await expect(page.getByText("En vivo")).toBeVisible();
  await expect(page.getByRole("link", { name: device.node })).toBeVisible();
  await page.getByRole("link", { name: device.node }).click();
  await expect(page.getByRole("heading", { name: device.node })).toBeVisible();
  await expect(page.getByText(device.device).first()).toBeVisible();
});

test("operator writes a metric and sees the new value live", async ({ page }) => {
  await login(page);
  await page.goto(devicePath());
  const table = page.getByTestId("metrics-table");
  await expect(table).toBeVisible();
  const row = table.getByRole("row").filter({ hasText: /^holding_reg02/ });
  const value = String(1000 + Math.floor(Math.random() * 9000));
  await row.getByRole("button", { name: /Escribir/ }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Nuevo valor").fill(value);
  await dialog.getByRole("button", { name: "Escribir" }).click();
  await expect(page.getByText(/Comando enviado/)).toBeVisible();
  // The value comes back through DDATA and the live socket.
  await expect(page.getByTestId("value-holding_reg02")).toHaveText(value, { timeout: 15_000 });

  // The write is audited.
  await page.goto("/events");
  await page.getByRole("tab", { name: "Auditoría" }).click();
  await expect(page.getByTestId("audit-table")).toContainText("holding_reg02");
});

test("read-only metrics cannot be written and invalid input is rejected", async ({ page }) => {
  await login(page);
  await page.goto(devicePath());
  const table = page.getByTestId("metrics-table");
  const readOnly = table.getByRole("row").filter({ hasText: /^di01-08/ });
  await expect(readOnly.getByRole("button", { name: /Escribir/ })).toHaveCount(0);

  const row = table.getByRole("row").filter({ hasText: /^holding_reg02/ });
  await row.getByRole("button", { name: /Escribir/ }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Nuevo valor").fill("70000");
  await dialog.getByRole("button", { name: "Escribir" }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
});

test("metric page shows history and exports CSV", async ({ page }) => {
  await login(page);
  await page.goto(devicePath());
  await page.getByTestId("metrics-table").getByRole("link", { name: "holding_reg01" }).click();
  await expect(page.getByRole("heading", { name: "holding_reg01" })).toBeVisible();
  await expect(page.locator(".uplot")).toBeVisible();
  await page.getByRole("button", { name: "1h" }).click();
  await expect(page.getByText(/muestras/)).toBeVisible();
  const csv = page.getByRole("link", { name: "Exportar CSV" });
  const href = await csv.getAttribute("href");
  const res = await page.request.get(href ?? "");
  expect(res.ok()).toBeTruthy();
  expect(await res.text()).toMatch(/^time,/);
});

test("admin manages users; viewers cannot write", async ({ page, browser }) => {
  const name = `e2e${Date.now().toString(36)}`;
  await login(page);
  await page.goto("/admin/users");
  await page.getByRole("button", { name: "Nuevo usuario" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Usuario").fill(name);
  await dialog.getByLabel("Contraseña").fill("viewer-pass-1");
  await dialog.getByLabel("Rol").selectOption("viewer");
  await dialog.getByRole("button", { name: "Guardar" }).click();
  const row = page.getByTestId("users-table").getByRole("row").filter({ hasText: name });
  await expect(row).toBeVisible();

  // A viewer sees data but no write controls and no admin pages.
  const ctx = await browser.newContext();
  const viewer = await ctx.newPage();
  await login(viewer, name, "viewer-pass-1");
  await viewer.goto(devicePath());
  await expect(viewer.getByTestId("metrics-table")).toBeVisible();
  await expect(viewer.getByRole("button", { name: /Escribir/ })).toHaveCount(0);
  await expect(viewer.getByRole("link", { name: "Usuarios" })).toHaveCount(0);
  await ctx.close();

  await row.getByRole("button", { name: "Eliminar" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Eliminar" }).click();
  await expect(row).toHaveCount(0);
});

test("logout ends the session", async ({ page }) => {
  await login(page);
  await page.getByTestId("user-menu").click();
  await page.getByTestId("logout").click();
  await expect(page).toHaveURL(/\/login/);
  await page.goto("/");
  await expect(page).toHaveURL(/\/login/);
});

test("operator requests a rebirth and the node republishes its birth", async ({ page }) => {
  await login(page);
  await page.goto(`/nodes/${device.group}/${device.node}`);
  const birth = page.getByText(/Último birth:/);
  const before = await birth.textContent();
  await page.waitForTimeout(1100); // births carry second-resolution times in the UI
  await page.getByRole("button", { name: "Solicitar rebirth" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Confirmar" }).click();
  await expect(page.getByText("Rebirth solicitado")).toBeVisible();
  await expect(birth).not.toHaveText(before ?? "", { timeout: 15_000 });
  await expect(page.getByText("En línea").first()).toBeVisible();
});

test("admin edits a server setting, sees its history and reloads", async ({ page }) => {
  await login(page);
  await page.goto("/admin/config");
  const table = page.getByTestId("settings-table");
  const row = table.getByRole("row").filter({ hasText: /^logging\.level/ });
  await row.getByRole("button", { name: "Editar" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Valor").selectOption("debug");
  await dialog.getByRole("button", { name: "Guardar" }).click();
  await expect(row).toContainText("debug");

  await row.getByRole("button", { name: "Historial de cambios" }).click();
  await expect(page.getByTestId("changelog")).toContainText("debug");
  await page.keyboard.press("Escape");

  // Saved is not applied: the reload reports what happened.
  await page.getByRole("button", { name: "Aplicar (recargar)" }).click();
  await expect(page.getByTestId("reload-result")).toBeVisible();

  // Restore the default and check the change is audited.
  await row.getByRole("button", { name: "Restablecer" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Confirmar" }).click();
  await expect(row).toContainText("info");
  await page.goto("/events");
  await page.getByRole("tab", { name: "Auditoría" }).click();
  await expect(page.getByTestId("audit-table")).toContainText("config.change");
});

test("admin edits a driver file: valid is applied, invalid is rejected", async ({ page }) => {
  await login(page);
  await page.goto("/admin/config");
  await page.getByRole("tab", { name: "Drivers del Edge" }).click();
  const card = page.locator('[data-testid^="driver-"]').first();
  const editor = card.getByRole("textbox");
  const original = await editor.inputValue();

  await editor.fill(`${original}\n# edited by e2e ${Date.now()}\n`);
  await card.getByRole("button", { name: "Validar y aplicar" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Confirmar" }).click();
  await expect(card.getByText("Aplicado por el driver")).toBeVisible({ timeout: 20_000 });

  await editor.fill("devices: [[[not yaml");
  await card.getByRole("button", { name: "Validar y aplicar" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Confirmar" }).click();
  await expect(card.getByRole("alert")).toContainText("Rechazado por el driver", { timeout: 20_000 });
  await expect(card.getByRole("alert")).toContainText("previous configuration kept");
  // The previous (valid) file is still the running one.
  await expect(card.getByText("RUNNING")).toBeVisible();
});

test("viewers and operators cannot reach the configuration API", async ({ page, request }) => {
  await login(page);
  await page.goto("/admin/users");
  const name = `op${Date.now().toString(36)}`;
  await page.getByRole("button", { name: "Nuevo usuario" }).click();
  const dlg = page.getByRole("dialog");
  await dlg.getByLabel("Usuario").fill(name);
  await dlg.getByLabel("Contraseña").fill("operator-pass-1");
  await dlg.getByLabel("Rol").selectOption("operator");
  await dlg.getByRole("button", { name: "Guardar" }).click();
  await expect(page.getByTestId("users-table")).toContainText(name);

  const basic = `Basic ${Buffer.from(`${name}:operator-pass-1`).toString("base64")}`;
  const res = await request.get("/api/config-server/settings", { headers: { Authorization: basic } });
  expect(res.status()).toBe(403);
  // An operator cannot write a driver file through the command API either.
  const cmd = await request.post("/api/nodes/command", {
    headers: { Authorization: basic },
    data: {
      group_id: device.group,
      node_id: device.node,
      metrics: [{ name: "Drivers/x/Config", dataType: "String", value: "a: 1" }],
    },
  });
  expect(cmd.status()).toBe(403);

  await page
    .getByTestId("users-table")
    .getByRole("row")
    .filter({ hasText: name })
    .getByRole("button", { name: "Eliminar" })
    .click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Eliminar" }).click();
});

test("alarm rule fires on a live metric, is acknowledged and closes", async ({ page, browser }) => {
  const rule = `e2e alarm ${Date.now().toString(36)}`;
  await login(page);
  await page.goto("/alarms");
  await page.getByRole("tab", { name: "Reglas" }).click();
  await page.getByTestId("add-rule").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Nombre").fill(rule);
  const option = dialog.getByLabel("Métrica").locator("option", { hasText: "holding_reg02" });
  await dialog.getByLabel("Métrica").selectOption((await option.getAttribute("value")) ?? "");
  await dialog.getByLabel("Severidad").selectOption("critical");
  await dialog.getByLabel("Operador").selectOption(">=");
  await dialog.getByLabel("Valor", { exact: true }).fill("0"); // a uint16 register always satisfies it
  await dialog.getByRole("button", { name: "Guardar" }).click();
  const ruleRow = page.getByTestId("rules-table").getByRole("row").filter({ hasText: rule });
  await expect(ruleRow).toBeVisible();

  // The new rule is checked against the current value right away.
  await expect(page.getByTestId("alarm-badge")).toBeVisible({ timeout: 15_000 });
  await page.getByRole("tab", { name: "Abiertas" }).click();
  const alarm = page.getByTestId("alarms-open").getByRole("row").filter({ hasText: rule });
  await expect(alarm).toBeVisible();
  await expect(alarm).toContainText("Activa");
  await expect(page.getByTestId("stat-critical")).not.toHaveText("0");

  // A viewer sees the alarm but cannot acknowledge it nor edit rules.
  const name = `e2ev${Date.now().toString(36)}`;
  await page.goto("/admin/users");
  await page.getByRole("button", { name: "Nuevo usuario" }).click();
  const u = page.getByRole("dialog");
  await u.getByLabel("Usuario").fill(name);
  await u.getByLabel("Contraseña").fill("viewer-pass-1");
  await u.getByLabel("Rol").selectOption("viewer");
  await u.getByRole("button", { name: "Guardar" }).click();
  await expect(page.getByTestId("users-table").getByRole("row").filter({ hasText: name })).toBeVisible();
  const ctx = await browser.newContext();
  const viewer = await ctx.newPage();
  await login(viewer, name, "viewer-pass-1");
  await viewer.goto("/alarms");
  await expect(viewer.getByTestId("alarms-open").getByRole("row").filter({ hasText: rule })).toBeVisible();
  await expect(viewer.getByRole("button", { name: "Reconocer" })).toHaveCount(0);
  await viewer.getByRole("tab", { name: "Reglas" }).click();
  await expect(viewer.getByTestId("add-rule")).toHaveCount(0);
  await ctx.close();

  // Acknowledge, then delete the rule: the alarm closes and moves to history.
  await page.goto("/alarms");
  await page
    .getByTestId("alarms-open")
    .getByRole("row")
    .filter({ hasText: rule })
    .getByRole("button", { name: "Reconocer" })
    .click();
  await expect(page.getByTestId("alarms-open").getByRole("row").filter({ hasText: rule })).toContainText(
    "Reconocida por admin",
  );
  await page.getByRole("tab", { name: "Reglas" }).click();
  await page
    .getByTestId("rules-table")
    .getByRole("row")
    .filter({ hasText: rule })
    .getByRole("button", { name: "Eliminar" })
    .click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Eliminar" }).click();
  await expect(page.getByTestId("rules-table").getByRole("row").filter({ hasText: rule })).toHaveCount(0);
  await page.getByRole("tab", { name: "Historial" }).click();
  const hist = page.getByTestId("alarms-all").getByRole("row").filter({ hasText: rule });
  await expect(hist).toContainText("Normalizada");

  // Audited.
  await page.goto("/events");
  await page.getByRole("tab", { name: "Auditoría" }).click();
  await expect(page.getByTestId("audit-table")).toContainText("alarm.ack");
  await expect(page.getByTestId("audit-table")).toContainText("alarm.rule");

  // Clean up the throwaway user.
  await page.goto("/admin/users");
  const urow = page.getByTestId("users-table").getByRole("row").filter({ hasText: name });
  await urow.getByRole("button", { name: "Eliminar" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Eliminar" }).click();
  await expect(urow).toHaveCount(0);
});

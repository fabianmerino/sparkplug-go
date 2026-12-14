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

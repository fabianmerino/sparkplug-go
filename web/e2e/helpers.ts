import { expect, type Page } from "@playwright/test";

export const admin = {
  username: process.env.E2E_ADMIN_USER ?? "admin",
  password: process.env.E2E_ADMIN_PASSWORD ?? "admin-secret-1",
};
// The simulator device the stack publishes (test/simulators/modbus_server.py).
export const device = {
  group: process.env.E2E_GROUP ?? "SparkplugGroup",
  node: process.env.E2E_NODE ?? "EdgeNode1",
  device: process.env.E2E_DEVICE ?? "modsim001",
};

export async function login(page: Page, username = admin.username, password = admin.password) {
  await page.goto("/login");
  await page.getByLabel("Usuario").fill(username);
  await page.getByLabel("Contraseña").fill(password);
  await page.getByRole("button", { name: "Entrar" }).click();
  await expect(page.getByRole("heading", { name: "Resumen de planta" })).toBeVisible();
}

export function devicePath() {
  return `/nodes/${device.group}/${device.node}/devices/${device.device}`;
}

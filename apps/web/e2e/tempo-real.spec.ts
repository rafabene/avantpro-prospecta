import { expect, test } from "@playwright/test";
import { sessaoDeAdmin } from "./usuario";

// A #82 é sobre **saber quando não dá para confiar na tela**: o stream caiu, ou o canal está
// instável. Sem isso, o atendente olha dado velho achando que é novo.

test("derrubar o tempo real mostra o aviso, e a volta o tira", async ({ page }) => {
  // O stream é barrado: o navegador não consegue conectar, e o aviso tem de aparecer.
  await page.route("**/api/v1/eventos", (rota) => rota.abort());

  await sessaoDeAdmin(page, "tempo-real-queda@escola.test");
  const aviso = page.getByText(/Tempo real desconectado/);
  await expect(aviso).toBeVisible();

  // Liberado, o navegador reconecta sozinho — o `EventSource` reenvia o `Last-Event-ID` —, e o
  // aviso sai porque a tela voltou a estar viva.
  await page.unroute("**/api/v1/eventos");
  await expect(aviso).toBeHidden({ timeout: 20_000 });
});

test("número desconectado mostra a faixa com o motivo", async ({ page }) => {
  await page.route("**/health/channel", (rota) =>
    rota.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        state: "disconnected",
        event: "account_update",
        reason: "numero restrito pelo provedor",
      }),
    }),
  );

  await sessaoDeAdmin(page, "tempo-real-canal@escola.test");

  await expect(page.getByText(/Canal instável, eventos podem estar atrasados/)).toBeVisible();
  await expect(page.getByText(/numero restrito pelo provedor/)).toBeVisible();
});

test("canal ligado não mostra faixa nenhuma", async ({ page }) => {
  await page.route("**/health/channel", (rota) =>
    rota.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ state: "connected" }),
    }),
  );

  await sessaoDeAdmin(page, "tempo-real-ligado@escola.test");

  await expect(page.getByText(/Canal instável/)).toBeHidden();
});

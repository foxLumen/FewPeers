import { test, expect } from "@playwright/test";
import { workbench } from "./support.mjs";
test("a Keychain failure that arrives before the first snapshot is shown", async ({page}, info) => {
  await page.addInitScript(() => {
    let receiver;
    Object.defineProperty(window, "fewpeersReceive", {
      configurable:true,
      get: () => receiver,
      set: (callback) => {
        receiver = callback;
        callback({ event: { kind:"error", error:"有已记住的密钥无法读取" } });
      },
    });
  });
  await workbench(page, info);
  await expect(page.getByText("有已记住的密钥无法读取")).toBeVisible({timeout:1500});
});

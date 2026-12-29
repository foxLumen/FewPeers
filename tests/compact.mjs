import { expect, test } from "@playwright/test";
import { workbench, ask } from "./support.mjs";
const button = (page, name) => page.getByRole("button", { name, exact: true });
const longText = "周末图书馆和社区活动中心都开放，把两种场地的优缺点做个对比。\n".repeat(12);

test("the smallest Mac window keeps both the transcript and send controls accessible with six files and five recipients", async ({
  page,
}, info) => {
  await page.setViewportSize({ width: 900, height: 620 });
  const session = await workbench(page, info, {
    files: Array.from({ length: 6 }, (_, i) => ({
      name: "活动经费明细与核对记录-第一版-" + (i + 1) + ".md",
      text: "活动场地待确认" + i,
    })),
  });
  await ask(page, "活动筹备方案");
  await expect(button(page, "邀请评审")).toBeVisible();
  for (const action of ["加一位", "加一位", "加评审", "加评审"]) await button(page, action).click();
  await expect(page.locator(".participant")).toHaveCount(5);
  await page.getByLabel("附上上一轮问题和回答").check();
  await page.getByLabel("引用的上下文").fill("已选内容-社区活动");
  await button(page, "添加资料").click();
  await expect(page.locator(".attachment")).toHaveCount(6);
  await page.getByLabel("输入问题").fill(longText);
  await page.getByLabel("评审要求").fill("核对预算");
  await page.screenshot({ path: info.outputPath("compact-team.png"), animations: "disabled" });
  await expect(page.getByText("换了回答者，将另开对话")).toBeInViewport({ ratio: 1 });
  await expect(page.locator(".under-composer")).toContainText("3 位");
  await expect(page.locator(".under-composer")).toContainText("2 位");
  const height = await page.locator(".chat-scroll").evaluate((el) => el.clientHeight);
  expect(height).toBeGreaterThanOrEqual(90);
  await expect(button(page, "发送")).toBeInViewport({ ratio: 1 });
  await expect(page.getByLabel("输入问题")).toBeInViewport({ ratio: 0.95 });
  expect(
    await page
      .locator(".conversation")
      .evaluate((el) => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight + 1),
  ).toBe(true);
  for (const target of [
    ".attachment >> nth=5",
    ".participant >> nth=0",
    ".participant >> nth=4",
    ".fork-note textarea",
    ".question-input",
  ]) {
    const el = page.locator(target);
    await el.scrollIntoViewIfNeeded();
    await expect(el).toBeInViewport({ ratio: 0.93 });
    await expect(button(page, "发送")).toBeInViewport({ ratio: 1 });
  }
  await button(page, "发送").click();
  await expect(page.locator("article.judge .markdown")).toHaveCount(2);
  await expect(button(page, "发送")).toBeInViewport({ ratio: 1 });
  expect(session.errors).toEqual([]);
});

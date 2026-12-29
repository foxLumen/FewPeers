// Synthetic answers and IPC records. The Go bridge checks real files in a temporary workspace.
import { chromium, expect } from "@playwright/test";
import { build } from "esbuild";
import { existsSync } from "node:fs";
import { Grants, isPacket } from "../electron/policy.ts";

const image =
  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=";
const project = { id: "p", name: "图册", folder: "/fixture/main", related: ["/fixture/extra"] };
const other = {
  id: "q",
  name: "外部项目",
  folder: "/fixture/other",
  workspaces: [{ id: "team", name: "共享", folder: "/fixture/work" }],
};
const folder = other.workspaces[0].folder;
const name = "图册/原 图.png";
const encoded = encodeURI(name);
const paths = [
  "./" + encoded,
  folder + "/asked.jpg",
  "https://invalid.example/test.png",
  "//invalid.example/test.png",
  "file:///tmp/a.png",
  "../bad.png",
  "%2e%2e/bad.png",
  ".secret/a.png",
  "/fixture/work-2/x.png",
  "/fixture/extra/sample.png",
  "/fixture/main/unrelated.png",
  "data:image/svg+xml;base64,AAAA",
  "foo.png?query=.png",
  "x/a.svg",
];
const answer = paths
  .map((path, i) => {
    const picture = "![图" + i + "](" + path + ")";
    return i === 0 ? "[" + picture + "](https://invalid.example/other)" : picture;
  })
  .join("\n\n");
const bundle = await build({
  stdin: {
    loader: "tsx",
    resolveDir: process.cwd(),
    contents: `
      import { createRoot } from "react-dom/client";
      import { Conversation } from "./ui/chat";
      import { SearchDialog } from "./ui/history";
      import { ShellContext } from "./ui/shell";
      import "./ui/styles.css";
      const project = ${JSON.stringify(project)};
      const other = ${JSON.stringify(other)};
      const target = {route:"codex", model:"fixture"};
      const text = ${JSON.stringify(answer)};
      const history = {title:"外部图册", target, messages:[{role:"assistant", content:text}], preview:text};
      const root = createRoot(document.getElementById("root"));
      window.calls=[];
      window.webkit={messageHandlers:{fewpeers:{postMessage(packet){
        const {id,method,params} = packet;
        window.calls.push(packet);
        if(method==="history.list"){
          const items = params.projectID==="q" && params.workspaceID==="team"
            ? [{title:"外部图册",key:"sample",route:"codex",updated:1}] : [];
          return window.fewpeersReceive({id,result:{items}});
        }
        if(method==="history.preview") return window.fewpeersReceive({id,result:history});
        if(method!=="files.reference") throw Error("unexpected method");
        const result = window.invalid ? {kind:"file",name:"wrong.png",path:"/fake"}
          : {kind:"image",name:"画面.png",text:"",image:${JSON.stringify(image)}};
        if(window.hold) window.release=()=>window.fewpeersReceive({id,result});
        else window.fewpeersReceive({id,result});
      }}}};
      window.render=mode=>{
        const turn={id:"t",at:1,locationRevoked:mode==="revoked",prompt:"请看图",
          replies:[{id:"r",target,status:"done",text}]};
        const chat={projectID:"q",workspaceID:"team",id:"chat",title:"问题",updated:2,
          turns: mode==="origin" || mode==="originRevoked" || mode==="reference" ? [] : [turn],
          origin:mode==="origin" || mode==="originRevoked" ? history : undefined,
          originLocationRevoked:mode==="originRevoked",
          reference:mode==="reference" ? history : undefined};
        const places=mode==="replaced" ? {...other,workspaces:[{...other.workspaces[0],folder:"/fixture/moved"}]}
          : {...other,archived:mode==="archived"};
        const snap={connections:{codex:{available:true}},
          workspace:{projects:[project,places],cards:[],chats:[chat],preferences:{discoveryDisabled:true}}};
        const shell={snap,project,chat,draft:{targets:[target],files:[]},show:()=>{},toast:()=>{}};
        root.render(<ShellContext.Provider value={shell}>
          {mode==="search" ? <SearchDialog close={()=>{}}/> : <Conversation chat={chat}/>}
        </ShellContext.Provider>);
      };
    `,
  },
  plugins: [
    {
      name: "no-composer",
      setup(build) {
        build.onResolve({ filter: /^\.\/composer$/ }, () => ({ path: "composer", namespace: "fixture" }));
        build.onLoad({ filter: /.*/, namespace: "fixture" }, () => ({
          contents: "export function Composer(){return null}",
        }));
      },
    },
  ],
  platform: "browser",
  jsx: "automatic",
  bundle: true,
  write: false,
  outfile: "picture-fixture.js",
  define: { "process.env.NODE_ENV": '"production"' },
});
const browser = await chromium.launch({
  channel: existsSync("/Applications/Google Chrome.app") ? "chrome" : undefined,
});
try {
  const page = await browser.newPage({ viewport: { width: 820, height: 670 }, locale: "zh-CN" });
  page.setDefaultTimeout(3000);
  const issues = [];
  page.on("pageerror", (error) => issues.push(error.message));
  await page.route("**/*", (route) => {
    issues.push("network access");
    return route.abort();
  });
  await page.setContent('<div id="root"></div>');
  for (const file of bundle.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  const show = (mode) =>
    page.evaluate(async (mode) => {
      window.render(mode);
      await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    }, mode);
  const buttons = page.getByRole("button", { name: /^查看工作区图片 / });
  const loaded = page.locator(".markdown .photo img");
  const reads = () => page.evaluate(() => window.calls.filter((c) => c.method === "files.reference"));
  await show("local");
  await expect(buttons).toHaveCount(2);
  await expect(loaded).toHaveCount(0);
  expect(await reads()).toEqual([]);
  await buttons.first().click();
  await expect(loaded).toHaveJSProperty("naturalWidth", 1);
  const [packet] = await reads();
  expect(packet.params).toEqual({
    projectID: "q",
    workspaceID: "team",
    expectedFolder: folder,
    root: 1,
    path: name,
    chatID: "chat",
    turnID: "t",
  });
  expect(isPacket(packet)).toBe(true);
  const grants = new Grants();
  grants.restore({ projects: [project, other] });
  const receive = grants.workspaceAttachmentReceiver(packet.params);
  const photo = { name: "图.png", kind: "image", image, text: "" };
  receive(photo);
  expect(photo).not.toHaveProperty("grant");
  grants.restore({ projects: [project] });
  expect(() => receive(photo)).toThrow();
  await buttons.click();
  await expect(loaded).toHaveCount(2);
  expect((await reads())[1].params.path).toBe("asked.jpg");

  for (const mode of ["revoked", "archived", "reference", "originRevoked"]) {
    await show(mode);
    await expect(buttons).toHaveCount(0);
    await expect(loaded).toHaveCount(0);
  }
  await show("origin");
  await expect(buttons).toHaveCount(2);
  expect(await reads()).toHaveLength(2);
  await page.evaluate(() => (window.invalid = true));
  await buttons.first().click();
  await expect(page.getByText(/图片不可用/)).toBeVisible();
  await expect(loaded).toHaveCount(0);
  expect((await reads()).at(-1).params).toEqual({
    projectID: "q",
    workspaceID: "team",
    expectedFolder: folder,
    root: 1,
    path: name,
    chatID: "chat",
  });

  await page.evaluate(() => {
    window.invalid = false;
    window.hold = true;
  });
  await show("local");
  await buttons.first().click();
  await page.waitForFunction(() => !!window.release);
  await show("replaced");
  await page.evaluate(() => {
    window.release();
    window.hold = false;
  });
  await expect(buttons).toHaveCount(1);
  await expect(loaded).toHaveCount(0);
  await show("search");
  await page.getByText("外部图册", { exact: true }).click();
  await expect(buttons).toHaveCount(2);
  await buttons.first().click();
  await expect(loaded).toHaveJSProperty("naturalWidth", 1);
  expect((await reads()).at(-1).params).toEqual({
    projectID: "q",
    workspaceID: "team",
    expectedFolder: folder,
    root: 1,
    path: name,
  });
  await loaded.click();
  await expect(page.getByRole("dialog", { name: "找对话" })).toBeVisible();
  expect(await reads()).toHaveLength(5);
  expect(
    await page.evaluate(() =>
      window.calls.some((c) => c.method === "native.link" || c.method === "chat.send"),
    ),
  ).toBe(false);
  expect(issues).toEqual([]);
  console.log("Workspace image boundaries passed");
} finally {
  await browser.close();
}

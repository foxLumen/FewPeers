import {test} from "node:test";
import assert from "node:assert/strict";
import {mkdtemp, mkdir, writeFile, rename, symlink, realpath, rm} from "node:fs/promises";
import {join} from "node:path";
import {tmpdir} from "node:os";
import {Grants, isPacket} from "../electron/policy.ts";

test("picked attachments do not read text or turn into project roots", async t=>{
 const parent=await realpath(await mkdtemp(join(tmpdir(),"attachment-policy-")));
 t.after(()=>rm(parent,{recursive:true,force:true}));
 const folder=join(parent,"notes");
 await mkdir(folder);
 const path=join(folder,"thing.go");
 await writeFile(path,Buffer.from([255,254,127]));
 await symlink(path,join(folder,"link"));
 const grants=new Grants();
 const a=await grants.selectAttachment(folder);
 const b=await grants.selectAttachment(path);
 assert.equal(a.kind,"folder");
 assert.equal(b.kind,"file");
 assert.equal(b.text,"");
 assert.equal(grants.canSaveProject({folder}),false);
 await grants.verifyAttachment(a);
 await grants.verifyAttachment(b);
 await assert.rejects(grants.selectAttachment("/"));
 await assert.rejects(grants.selectAttachment(join(folder,"link")));
 await assert.rejects(grants.verifyAttachment({...a,path:parent}));
 await assert.rejects(grants.verifyAttachment({...b,kind:"folder"}));
 await assert.rejects(grants.resolve(path,"open"));
 const packet=files=>isPacket({id:"view-1",method:"chat.send",params:{files}});
 assert.ok(packet([a,b]));
 assert.equal(packet([{...b,text:"pretend extract"}]),false);
 assert.equal(packet([{...b,Stamp:b.stamp}]),false);
 await rename(path,path+".old");
 await writeFile(path,"replacement");
 await assert.rejects(grants.verifyAttachment(b));
});

test("inline picture selections never issue a path grant, including rejected image files", async t => {
  const dir = await realpath(await mkdtemp(join(tmpdir(), "inline-image-")));
  t.after(() => rm(dir, {recursive: true, force: true}));
  const grants = new Grants();
  for (const name of ["one.JPG", "two.jpeg", "three.Gif", "bad.png"]) {
    const path = join(dir, name);
    await writeFile(path, "invalid");
    const picked = await grants.selectAttachment(path);
    assert.equal(picked.grant, undefined);
    await assert.rejects(grants.resolve(path, "reveal"));
    await assert.rejects(grants.verifyAttachment(picked));
  }
  const folder = join(dir, "folder.png");
  await mkdir(folder);
  const picked = await grants.selectAttachment(folder);
  assert.ok(picked.grant);
  await grants.verifyAttachment(picked);
});

test("stored image handles are read-only; they cannot be attached or interpreted as paths", () => {
 const id="a".repeat(64);
 const packet=(method,params)=>isPacket({id:"view-4",method,params});
 assert.ok(packet("pictures.read",{id}));
 assert.ok(!packet("pictures.read",{id:"/tmp/not-selected"}));
 assert.ok(!packet("pictures.read",{id,path:"/tmp/not-selected"}));
 assert.ok(!packet("chat.send",{files:[{kind:"image",name:"a.png",text:"",imageID:id}]}));
});

test("workspace references require the original active location on send and expire on removal", async t => {
  const home = await realpath(await mkdtemp(join(tmpdir(), "reference-grant-")));
  t.after(() => rm(home, { recursive: true, force: true }));
  const [folder, other, related, work] = ["main", "other", "related", "work"].map(d => join(home, d));
  for (const p of [folder, other, related, work]) await mkdir(p);
  const path = join(related, "design.txt");
  await writeFile(path, "no automatic extraction");
  const grants = new Grants();
  const file = await new Grants().selectAttachment(path);
  const a = {projectID: "A", workspaceID: "", folder, related: [related]};
  const b = {projectID: "B", workspaceID: "", folder: other, related: [related]};
  const w = {...a, workspaceID: "W", folder: work};
  const project = {id: "A", folder, related: [related], workspaces: [{id: "W", folder: work}]};
  const second = {id: "B", folder: other, related: [related]};
  grants.restore({revision: 11, projects: [project, second]});
  grants.workspaceAttachmentReceiver({...a, root: 2})(file);
  grants.restore({revision: 19, projects: [project, second]});
  const source = await grants.verifyAttachment(file, a);
  assert.deepEqual(source, {projectID:"A", workspaceID:"", folder, root: related, revision:11});
  assert.ok(!isPacket({id:"view-5", method:"chat.send", params:{files:[{...file, source}]}}));
  assert.ok(!isPacket({id:"view-5", method:"chat.send", params:{files:[{...file, Source:source}]}}));
  await assert.rejects(grants.verifyAttachment(file));
  await assert.rejects(grants.verifyAttachment(file, b));
  await assert.rejects(grants.verifyAttachment(file, w));
  await assert.rejects(grants.verifyAttachment(file, {...a, projectid: "B"}));
  await assert.rejects(grants.verifyAttachment(file, {...a, related: []}));
  grants.restore({projects: [{...project, related: []}, second]});
  await assert.rejects(grants.verifyAttachment(file, a));
  grants.restore({projects: [project, second]});
  await assert.rejects(grants.verifyAttachment(file, a));
  assert.throws(() => grants.workspaceAttachmentReceiver({...w, root: 1})(file));
  await assert.rejects(grants.verifyAttachment(file, w));
  grants.workspaceAttachmentReceiver({...w, root: 2})(file);
  await grants.verifyAttachment(file, w);
  grants.restore({projects: [{...project, archived: true}, second]});
  await assert.rejects(grants.verifyAttachment(file, w));
  const osPick = await grants.selectAttachment(path);
  grants.restore({projects: []});
  assert.equal(await grants.verifyAttachment(osPick, b), undefined, "OS grant is independent");
  await assert.rejects(grants.verifyAttachment(file, b));
  const restored = new Grants();
  restored.restore({projects:[{...project,related:[]}], chats:[{turns:[{files:[{...file,source:{...source,revoked:true}}]}]}]});
  await assert.rejects(restored.resolve(path,"reveal"));
});

test("picture validation and export only accept an inline bounded image", () => {
  const image = "data:image/png;base64,iVBORw0KGgo=";
  for (const method of ["native.saveImage", "pictures.validate"]) {
    const packet = params => isPacket({id: "view-4", method, params});
    assert.ok(packet({image}));
    assert.ok(!packet({image, path: "other"}));
    assert.ok(!packet({image: "https://example.invalid/image.png"}));
    assert.ok(!packet({image: "data:image/svg+xml;base64,AA=="}));
    assert.ok(!packet({image: "data:image/png;base64," + "A".repeat(5600000)}));
  }
});

test("an active workspace pick can reveal README until that root is revoked", async t => {
  const folder = await realpath(await mkdtemp(join(tmpdir(), "fp-reveal-")));
  t.after(() => rm(folder,{recursive:true, force:true}));
  const path = join(folder,"README");
  await writeFile(path,"visible");
  const workspace = new Grants();
  workspace.restore({projects:[{id:"P",folder}]});
  const sample = await new Grants().selectAttachment(path);
  workspace.workspaceAttachmentReceiver({projectID:"P",root:1})(sample);
  assert.equal(await workspace.resolve(path,"reveal"),path);
  await assert.rejects(workspace.resolve(path,"open"));
  workspace.restore({projects:[]});
  await assert.rejects(workspace.resolve(path,"reveal"));
});

test("a delayed workspace pick cannot inherit a replacement parent root or be revived", async t => {
  const parent = await realpath(await mkdtemp(join(tmpdir(), "reference-response-")));
  t.after(() => rm(parent, {recursive:true,force:true}));
  const privateDir = join(parent,"child"), folder = join(parent,"main");
  await mkdir(privateDir);
  await mkdir(folder);
  const path = join(privateDir,"README");
  await writeFile(path,"old selection");
  const file = await new Grants().selectAttachment(path);
  const g = new Grants();
  const view = root => ({projects:[{id:"P", folder, related:[root]}]});
  const loc = root => ({projectID:"P", folder, related:[root], root:2});
  g.restore(view(privateDir));
  const original = loc(privateDir);
  const settle = g.workspaceAttachmentReceiver(original);
  const second = g.workspaceAttachmentReceiver(original);
  g.restore(view(parent));
  assert.throws(()=>settle(file));
  await assert.rejects(g.verifyAttachment(file, {projectID:"P",folder,related:[parent]}));
  g.restore(view(privateDir));
  assert.throws(()=>second(file));
  const valid = g.workspaceAttachmentReceiver(original);
  g.restore(view(privateDir));
  valid(file);
  assert.equal((await g.verifyAttachment(file,{projectID:"P",folder,related:[privateDir]})).root,privateDir);
});


test("a path shared by an OS grant and two overlapping roots keeps the origin of each pick", async t => {
  const folder = await realpath(await mkdtemp(join(tmpdir(), "fp-distinct-pick-")));
  t.after(() => rm(folder, {recursive:true,force:true}));
  const child = join(folder,"subdir");
  await mkdir(child);
  const path = join(child,"README");
  await writeFile(path,"same file");
  const g = new Grants();
  const loc = {projectID:"P",folder,related:[child]};
  const projects = [{id:"P",folder,related:[child]}];
  g.restore({projects,revision:11});
  const explicit = await g.selectAttachment(path);
  const a = {...explicit};
  const b = {...explicit};
  g.workspaceAttachmentReceiver({...loc,root:1})(a);
  g.restore({projects, revision:18});
  g.workspaceAttachmentReceiver({...loc,root:2})(b);
  assert.deepEqual(await g.verifyAttachment(a,loc),{projectID:"P",workspaceID:"",folder,root:folder,revision:11});
  assert.deepEqual(await g.verifyAttachment(b,loc),{projectID:"P",workspaceID:"",folder,root:child,revision:18});
  assert.equal(await g.verifyAttachment(explicit,loc),undefined);
  assert.notEqual(a.grant,b.grant);
  assert.notEqual(a.grant,explicit.grant);
  const other = await g.selectAttachment(child);
  await assert.rejects(g.verifyAttachment({...a,grant:other.grant},loc));
  for (const grant of [undefined, "x", "0".repeat(32)]) {
    await assert.rejects(g.verifyAttachment({...b,grant},loc));
  }
  g.restore({projects:[]});
  await assert.rejects(g.verifyAttachment(a,loc));
  await assert.rejects(g.verifyAttachment(b,loc));
  assert.equal(await g.verifyAttachment(explicit,loc),undefined);
});

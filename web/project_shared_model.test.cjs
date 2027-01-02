const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

test("project owner can save and reset only the current project", async () => {
  const ctx = vm.createContext({
    state: {data: {projects: [{id:"web-console", name:"Web Console"}]}},
    escapeHTML: String,
  });
  vm.runInContext(fs.readFileSync(require.resolve("./app/projects.js"), "utf8"), ctx);

  const fields={},calls=[];
  ctx.afConfirm=async()=>true;
  const host={isConnected:true,querySelector:key=>fields[key] ??= {},
    querySelectorAll:()=>[],insertAdjacentHTML(_,html){this.innerHTML+=html}};
  const form={querySelector:()=>host};
  ctx.api=async(url,opts)=>{
    assert.equal(url,"/api/projects/web-console/shared-model");
    const body=opts&&JSON.parse(opts.body);
    if(body)calls.push(body);
    return {configured:true,editable:true,projectId:"web-console",baseUrl:"https://example.org",
      settings:{inherited:!body||!!body.reset,revision:calls.length,enabled:true,model:body?.model||"base",baseUrl:"https://example.org"}};
  };
  await ctx.loadSharedModelPanel(form,"web-console");
  assert.match(host.innerHTML,/平台默认/);
  assert.match(host.innerHTML,/Web Console/);
  fields["[data-replacement]"].value="";
  fields["[data-shared-id]"].value="custom";
  await fields["[data-save]"].onclick();
  assert.equal(calls[0].model,"custom");
  assert.equal(fields["[data-model-source]"].textContent,"项目自定义");
  await fields["[data-reset-model]"].onclick();
  assert.deepEqual(calls[1],{reset:true,revision:1});
  assert.equal(fields["[data-shared-id]"].value,"base");
});

test("an empty platform can be configured without opening a project", async () => {
  const fields = {};
  const host = {isConnected:true, querySelector:key=>fields[key] ??= {},
    querySelectorAll:()=>[], insertAdjacentHTML(_,html){this.innerHTML+=html}};
  const ctx = vm.createContext({escapeHTML:String, api:async path=>{
    assert.equal(path,"/api/platform/shared-model");
    return {configured:false,editable:true,settings:{model:"",baseUrl:"",enabled:false,revision:0}};
  }});
  vm.runInContext(fs.readFileSync(require.resolve("./app/projects.js"),"utf8"),ctx);
  await ctx.loadSharedModelPanel({querySelector:()=>host}, null);
  assert.match(host.innerHTML,/保存平台默认/);
  assert.equal(fields["[data-model-source]"].textContent,"未配置");
  assert.equal(fields["[data-reset-model]"].hidden,true);
  assert.equal(fields["[data-shared-id]"].value,"");
});

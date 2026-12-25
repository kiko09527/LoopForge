import test from 'node:test';
import assert from 'node:assert/strict';
import { loadApp } from '../lib/load-app.mjs';

test('legacy deployment nodes expose editable timing, validation and reset', async t => {
  const app = await loadApp();
  t.after(app.close);
  app.evaluate(`switchView('flow');
    state.workflow={id:'release',projectId:'project-1',name:'Release',status:'draft',sandboxProfileId:'local',
      nodes:[{id:'deploy',name:'Deploy',type:'script',script:IPAAS_SCRIPT,position:{x:20,y:30}}],edges:[]};
    state.selectedNode='deploy';renderCanvas();renderProperties()`);
  const input = key => app.document.querySelector('[data-deploy="'+key+'"]');
  const change = (key,value) => {
    const field = input(key);
    field.value=value;
    field.dispatchEvent(new app.window.Event('input'));
  };
  assert.equal(input('intervalSeconds').value,'20');
  assert.equal(input('timeoutMinutes').value,'12');
  change('timeoutMinutes','1');
  change('intervalSeconds','61');
  assert.match(app.document.querySelector('#deployWarning').textContent,/不能超过/);
  change('intervalSeconds','23');
  assert.equal(app.document.querySelector('#deployWarning').textContent,'');
  assert.equal(input('prompt').closest('details'),null);
  assert.match(input('prompt').value,/每隔 23 秒/);
  assert.match(input('prompt').value,/超过 1 分钟/);
  change('prompt','我的部署规则');
  change('timeoutMinutes','2');
  assert.equal(input('prompt').value,'我的部署规则');
  app.document.querySelector('#deployPromptReset').click();
  assert.match(input('prompt').value,/超过 2 分钟/);
  change('timeoutMinutes','1');
  change('analyzeFailure','true');
  assert.equal(app.evaluate('state.workflow.nodes[0].deployment.analyzeFailure'),true);
  app.evaluate('renderProperties()');
  assert.equal(input('intervalSeconds').value,'23');
  assert.equal(input('timeoutMinutes').value,'1');
  assert.equal(app.document.querySelectorAll('[data-deploy-path]').length,4);
  app.document.querySelector('#deployReset').click();
  assert.equal(input('intervalSeconds').value,'20');
  assert.equal(input('timeoutMinutes').value,'12');
});

test('deployment connects parallel work to testing through success only', async t => {
  const app = await loadApp();
  t.after(app.close);
  app.evaluate(`switchView('flow');
    state.workflow={id:'release',projectId:'project-1',name:'Release',status:'draft',sandboxProfileId:'local',
      nodes:['dev1','dev2','deploy','test'].map((id,i)=>({id,name:id,type:'script',script:id==='deploy'?IPAAS_SCRIPT:'true',position:{x:20+300*i,y:30}})),edges:[]};
    renderCanvas();`);
  const status=()=>app.evaluate("flowDiagnostics().find(x=>x.nodeId==='deploy').level");
  assert.equal(status(),'error');
  assert.equal(app.document.querySelector('[data-id="deploy"] [data-outlet="reject"]'),null);
  assert.ok(app.document.querySelector('[data-id="deploy"] [data-outlet="success"]'));
  app.evaluate(`state.workflow.edges=[{id:'e1',source:'dev1',target:'deploy'},{id:'e2',source:'dev2',target:'deploy'}]`);
  assert.equal(status(),'error');
  app.evaluate("state.workflow.edges.push({id:'e3',source:'deploy',target:'test'})");
  assert.equal(status(),'ok');
  assert.equal(app.evaluate("flowConnectCheck(state.workflow.nodes[2],state.workflow.nodes[0],'reject').ok"),false);
});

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

// SPDX-License-Identifier: GPL-3.0-or-later
// Split the source closure at statement boundaries, before minification.
// Only immutable helpers cross the boundary. Mutable form and poll state
// stays inside the deferred editor. Keep the source usable as one QA unit.
const acorn = require('acorn');
const source = require('./read-source.cjs')('page-routes.js');
const body = acorn.parse(source,{ecmaVersion:'latest'}).body[0].expression.callee.body.body;
if (body.at(-1).expression?.callee?.property?.name !== 'assign' ||
    body.at(-1).expression.arguments[0]?.name !== 'H') throw Error('Unexpected route exports');
const shared = new Set(`
  subResult subscriptionError omitted streamServices mountServices serviceBases defaults
  presetServices staticServices off ruleLabel ruleTargetText groupName media TARGET_ZH
  serviceName serviceTitles element lt button servicePlan pathsEnabled toggleRule
  assignedServices exitName fronts choiceName mediaRegions exitSummary switchDetails
  recoveryHint usageIndex backup retained disabledRef pathNodes autoIDs USES parts
  partExit regionsOK streams useText useState affected useSummary routeMap pathTail
  pathFallback paths STRAT_ZH usePools useFail dnsLabel rulePosition priorities tier
  groupFront savedServices
`.trim().split(/\s+/));
const hooks=new Set(['serviceOmitted','exitName','exitSummary','switchHistory','nodeImpact','affected',
  'routePath','routeChanges','savedFront']);
const core=[], editor=[], bridge=[];
const text=n=>source.slice(n.start,n.end);
for (const n of body) {
  const names=n.id ? [n.id.name] : n.declarations?.map(d=>d.id.name);
  if (n.directive || names && (names[0]==='H' || !names[0])) {
    // Both closures bind their own H, shared DOM utilities and catalog.
    core.push(text(n));
    editor.push(text(n));
  } else if (names?.some(k=>shared.has(k))) {
    if (n.kind && n.kind!=='const') throw Error('Mutable route dependency');
    for(const k of names) if(!shared.delete(k)) throw Error('Unexpected route helper '+k);
    core.push(text(n));
    bridge.push(...names);
  } else if (hooks.delete(n.expression?.left?.property?.name)) {
    core.push(text(n));
  } else if (n===body.at(-1)) {
    const exports=n.expression.arguments[1].properties.map(p=>p.key.name);
    for(const list of [core,editor]){
      const keys=exports.filter(k=>bridge.includes(k)===(list===core));
      list.push('Object.assign(H,{'+keys.join(',')+'});');
    }
  } else editor.push(text(n));
}
if(shared.size || hooks.size)throw Error('Missing route helpers: '+[...shared,...hooks]);
const tuple='['+bridge.join(',')+']';
core.push('H.routeCore='+tuple+';');
// Import after H has been initialized, ahead of any dependent declarations.
const where=editor.findIndex(s=>s.startsWith('const H = window.HomeNetUI;'));
if (where<0) throw Error('Missing route host');
editor.splice(where+2,0,'const '+tuple+'=H.routeCore;');
const wrap=list=>'(function(){\n'+list.join('\n')+'\n})();';
module.exports={core:wrap(core), editor:wrap(editor)};

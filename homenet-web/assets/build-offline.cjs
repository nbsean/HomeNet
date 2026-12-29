// SPDX-License-Identifier: GPL-3.0-or-later
// Rebuild the browser-only exchange helpers. No runtime dependencies.
const fs = require('node:fs');
const path = require('node:path');
const terser = require('terser');
const pinned = require('./package.json').devDependencies.terser;
if (require('terser/package.json').version !== pinned) throw Error('Use terser ' + pinned);
const acorn = require('acorn');
const crypto = require('node:crypto');
const split = require('./split-routes.cjs');
const fragments = {};
const dictionary = require('./en.json');
// Keep script code executable as-is. Store only static strings, including
// frequently used property names, in the existing content-addressed table.
async function pool(name, code) {
  const declarations = [];
  const entries = new Map();
  const uses = new Map();
  const local = name!=='api.js' && !name.startsWith('page-') && name !== 'app.js';
  const tree = acorn.parse(code, {ecmaVersion: 'latest'});
  function note(value, start, end, member) {
    if (!entries.has(value)) entries.set(value, []);
    entries.get(value).push({start, end, member});
  }
  // Keep the package audit's protocol and status guards directly readable.
  const guards = new Set(['status','contract','HomeNetMessages','REASON_ZH','acme','acme_status']);
  function visit(n, parent) {
    if (!n || typeof n.type !== 'string') return;
    if (n.type==='VariableDeclaration' && n.kind==='const') declarations.push(n.start);
    if (n.type === 'Identifier' && !(parent?.type === 'MemberExpression' && parent.property === n && !parent.computed) &&
        !(parent?.type === 'Property' && parent.key === n && !parent.computed))
      uses.set(n.name, (uses.get(n.name) || 0) + 1);
    // Computed property names can use the same local as a read. Preserve
    // method syntax, destructuring, and the special object prototype setter.
    if (parent?.type === 'ObjectExpression' && n.type === 'Property' && !n.computed &&
        !n.shorthand && !n.method && n.kind==='init' && n.key.type==='Identifier' &&
        n.key.name!=='__proto__' && !guards.has(n.key.name)) {
      note(n.key.name,n.key.start,n.key.end,true);
    } else if (n.type === 'Literal' && typeof n.value === 'string' && !guards.has(n.value) &&
        !(parent.type === 'Property' && parent.key === n) &&
        !(parent.type === 'ExpressionStatement' && parent.directive)) {
      note(n.value, n.start, n.end, false);
    } else if (n.type === 'MemberExpression' && !n.computed && n.property.type === 'Identifier' && !guards.has(n.property.name)) {
      if (code[n.property.start - 1] !== '.') throw Error('Unexpected property layout in '+name);
      note(n.property.name, n.property.start - (n.optional ? 0 : 1), n.end, true);
    }
    for (const child of Object.values(n)) {
      if (Array.isArray(child)) child.forEach(x => visit(x,n));
      else visit(child,n);
    }
  }
  visit(tree);
  const list = [], edits = [], locals = [], singles = [];
  // The minified closure has no writes to const bindings. Preserve block
  // scope and the temporal dead zone while shortening declarations. Only
  // declaration tokens are eligible, never strings or property names.
  for (const start of declarations) edits.push({start,end:start+5,text:'let'});
  if (code.includes('$hn')) throw Error('Reserved identifier in '+name);
  // Avoid locale-dependent ordering.
  const ranked = [...entries].sort(([a,x],[b,y])=>y.length-x.length || (a<b?-1:a>b?1:0));
  // Keep the hottest entries first. Group the rest by suffix so similar
  // HTML and phrases fall inside the same DEFLATE history window.
  if (!local) {
    const tail = ranked.splice(54).map(pair => [Array.from(pair[0]).reverse().join(''), pair]);
    tail.sort(([a],[b]) => a<b?-1:a>b?1:0);
    ranked.push(...tail.map(([,pair])=>pair));
  }
  for (const [value, refs] of ranked) {
    const bytes = Buffer.byteLength(value);
    const known = Object.hasOwn(dictionary,value);
    const savings = refs.reduce((sum,r)=>sum+bytes+(r.member?-1:2),0);
    // Repeated phrases share the translation dictionary. The most
    // frequent aliases need only one byte, others usually need two.
    const cost = (local ? bytes+3 : known ? 1 : bytes/2.5+2) + refs.length*1.75+3;
    if (savings <= cost) continue;
    if (!local && refs.length===1) { singles.push([value,refs[0]]); continue; }
    const id = '$hn'+list.length;
    list.push(value);
    locals.push(id);
    for (const {start,end,member} of refs) edits.push({start,end,text:member?'['+id+']':'('+id+')'});
  }
  // A one-use phrase would otherwise cost two short identifiers and a
  // comma. Store such phrases behind one local table, in suffix order.
  if (singles.length) {
    locals.unshift('$hnTable');
    const alphabet='abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ$_';
    if (singles.length>alphabet.length**2+alphabet.length) throw Error('Too many unique phrases in '+name);
    for (const [i,[value,{start,end,member}]] of singles.entries()) {
      const id='$hnTable.'+(i<54?'':alphabet[Math.floor(i/54)-1])+alphabet[i%54];
      list.push(value);
      edits.push({start,end,text:member?'['+id+']':'('+id+')'});
    }
  }
  if (!local && !singles.length) throw Error('Missing one-use labels in '+name);
  const key = crypto.createHash('sha256').update(JSON.stringify(list)).digest('hex').slice(0,16);
  if (!local) fragments[name] = {key,list};
  // Each offset refers to the original source. Copy every untouched span
  // once instead of rebuilding the whole page for each pooled string.
  const chunks = [];
  let cursor = 0;
  for (const {start,end,text} of edits.sort((a,b)=>a.start-b.start)) {
    if (start < cursor) throw Error('Overlapping edits in '+name);
    chunks.push(code.slice(cursor,start),text);
    cursor = end;
  }
  chunks.push(code.slice(cursor));
  code = chunks.join('');
  // Scripts used independently of the page bundle keep a local table.
  // Preserve short names for high-use local variables in the second
  // pass instead of assigning all one-letter names to fragments.
  const reserved = [...uses.keys()].filter(k=>k.length===1).sort((a,b)=>uses.get(b)-uses.get(a)).slice(0,11);
  // The SPA runs in one document. Keep request, clock, timer and other
  // mutable hooks resolved on each call.
  const builtins = ['Object','Array','Number','String','Boolean','Math','JSON','Set','Map'];
  if (!local) builtins.push('document');
  if (name.startsWith('page-')) builtins.push('window'); // app.js keeps the audited reason lookup explicit.
  const globals = builtins.filter(k => (uses.get(k)-1)*(k.length-2)>4);
  if (globals.length) code = 'const {'+globals.join(',')+'}=globalThis;'+code;
  const data = local ? JSON.stringify(list) : 'window.HomeNetLabels(window.HomeNetFragments["'+key+'"],'+singles.length+')';
  const wrapped = '(function(['+locals.join(',')+']){\n'+code+'\n})('+data+');';
  // The dictionary, styles and fragments share one static fetch per page.
  const ready = local || deferred.includes(name) ? wrapped : 'window.HomeNetReady.then(()=>{'+wrapped+'});';
  return (await terser.minify(ready, {ecma:2020, compress:false, mangle:{reserved}, format:{max_line_len:4000}})).code;
}
// Only receiver-independent intrinsic functions with immutable bindings in
// this console. Never capture mutable timers, request, clock or DOM hooks.
function alias(code) {
  if (code.includes('$intrinsic')) throw Error('Reserved build alias');
  const names = new Set(['Object.keys','Object.values','Object.assign','Object.entries',
    'Array.isArray','JSON.parse','JSON.stringify','Number.isInteger','Number.isSafeInteger',
    'Math.min','Math.floor','Math.max','Math.round']);
  const refs = new Map();
  function visit(n) {
    if (!n?.type) return;
    if (n.type==='CallExpression') {
      const key = code.slice(n.callee.start,n.callee.end);
      if (names.has(key)) {
        if (!refs.has(key)) refs.set(key,[]);
        refs.get(key).push(n.callee);
      }
    }
    for(const v of Object.values(n)) Array.isArray(v)?v.forEach(visit):visit(v);
  }
  visit(acorn.parse(code,{ecmaVersion:'latest'}));
  const locals=[],edits=[];
  for (const [key,nodes] of refs) {
    if (nodes.length<5) continue;
    const id='$intrinsic'+locals.length;
    locals.push('const '+id+'='+key+';');
    for(const {start,end} of nodes) edits.push({start,end,id});
  }
  let offset=0;
  const chunks=[];
  for(const {start,end,id} of edits.sort((a,b)=>a.start-b.start)) {
    chunks.push(code.slice(offset,start),id);
    offset=end;
  }
  chunks.push(code.slice(offset));
  return '(function(){"use strict";'+locals.join('')+'\n'+chunks.join('')+'\n})();';
}
async function build(name, inputs) {
  const sources = inputs.map(key=>split[key]||require('./read-source.cjs')(key));
  // Preserve the two audited wire-key declarations verbatim and privately scoped.
  let wire = '';
  if (name === 'api.js') sources[0] = sources[0].replace(/^  var (?:VIA_)?SUB_KEY = .*$/gm, line => { wire += line+'\n'; return ''; });
  const result = await terser.minify(alias(sources.join('\n')), {sourceMap: false, ecma: 2020, compress: {passes: 5,unsafe_arrows:true,unsafe_methods:true}, mangle: {toplevel: true},
    format: {comments: false, max_line_len: 2000, wrap_func_args: true}});
  result.code=await pool(name,result.code);
  const text = '/* SPDX-License-Identifier: GPL-3.0-or-later */\n' + (wire ? '(function(){\n'+wire+result.code+'\n})();' : result.code) + '\n';
  console.log(name, Buffer.byteLength(text));
  const file = path.join(__dirname, '..', 'www', name);
  if (process.argv.includes('--check')) {
    if (fs.readFileSync(file, 'utf8') !== text) throw Error('Stale offline helpers');
  } else fs.writeFileSync(file, text);
}
const deferred = ['page-inbound.js', 'page-vps.js', 'page-maintenance.js', 'page-routes.js'];
const pages = ['overview', 'routes', 'maintenance', 'inbound', 'vps'].map(id => 'page-' + id + '.js');
const bundles = {
  'app.js': ['app.js', 'core', 'business-review.js', 'business-icons.js',
    'business-groups.js', 'business-dns.js', 'public-apply.js', 'public-context.js',
    'public-update.js', 'draft-merge.js', 'version-history.js', 'predecessor.js'],
  'page-overview.js': ['review.js', 'lookup.js', 'overview-tools.js', 'page-overview.js'],
  'page-routes.js': ['editor', 'business-editor.js', 'business-page.js'],
  'qr.js': ['qr.js', 'client-profile.js']
};
Promise.all(['api.js', 'app.js', 'qr.js', 'lang.js', ...pages].map(name => build(name, bundles[name] || [name])))
  .then(async()=>{
    const source = fs.readFileSync(path.join(__dirname,'loader.js'),'utf8');
    const loader = await terser.minify(source, {
      ecma:2020, compress:{passes:2}, mangle:{toplevel:true}
    });
    const embedded = '// SPDX-License-Identifier: GPL-3.0-or-later\n'+loader.code+'\n';
    const dest = path.join(__dirname,'loader.min.js');
    if(process.argv.includes('--check')){
      if(fs.readFileSync(dest,'utf8')!==embedded) throw Error('Stale loader');
    } else fs.writeFileSync(dest,embedded);
    const file=path.join(__dirname,'markup.json');
    const text=JSON.stringify(Object.fromEntries(['app.js','api.js', ...pages].map(name=>[fragments[name].key,fragments[name].list])))+'\n';
    if(process.argv.includes('--check')){
      if(fs.readFileSync(file,'utf8')!==text) throw Error('Stale static markup');
    } else fs.writeFileSync(file,text);
  })
  .catch(e => { console.error(e.message); process.exitCode = 1; });

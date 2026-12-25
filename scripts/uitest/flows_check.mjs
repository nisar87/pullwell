// Drives the menu bar in headless Chrome: mouse, hover, Alt, Alt+letter, arrows, Escape, and what each menu does.
// Usage: node menu_check.mjs <debug-port> <app-url> <fixtures-url> <out-dir>
import fs from 'node:fs';
const [port, url, fx, out] = process.argv.slice(2);
const H = {'Content-Type': 'application/json', 'X-Pullwell': '1'};
const call = async b => (await fetch(url + 'api/downloads', {method: 'POST', headers: H, body: JSON.stringify(b)})).json();
const sleep = ms => new Promise(r => setTimeout(r, ms));
const results = [];
const check = (name, ok, extra) => { console.error((ok ? "PASS " : "FAIL ") + name); results.push(`${ok ? 'PASS' : 'FAIL'}  ${name}${extra !== undefined ? '  (' + extra + ')' : ''}`); };



const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
const ws = new WebSocket(targets.find(t => t.type === 'page').webSocketDebuggerUrl);
await new Promise(r => ws.onopen = r);
let id = 0; const wait = new Map(); const errors = [];
ws.onmessage = ev => { const m = JSON.parse(ev.data); if (m.id && wait.has(m.id)) { wait.get(m.id)(m); wait.delete(m.id); return; }
  if (m.method === 'Runtime.exceptionThrown') errors.push('exception: ' + (m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text)); };
const send = (method, params = {}) => new Promise(r => { const i = ++id; wait.set(i, r); ws.send(JSON.stringify({id: i, method, params})); });
const js = async expr => (await send('Runtime.evaluate', {expression: expr, awaitPromise: true, returnByValue: true})).result?.result?.value;
const key = async (k, code, vk, mods = 0) => { await send('Input.dispatchKeyEvent', {type: 'rawKeyDown', key: k, code, windowsVirtualKeyCode: vk, modifiers: mods}); await send('Input.dispatchKeyEvent', {type: 'keyUp', key: k, code, windowsVirtualKeyCode: vk, modifiers: mods}); };
await send('Runtime.enable');
await send('Emulation.setDeviceMetricsOverride', {width: 1180, height: 760, deviceScaleFactor: 1, mobile: false});
await send('Page.navigate', {url}); await sleep(2000);
const items = async () => (await (await fetch(url + 'api/downloads')).json()).items;
const fs2 = await import('node:fs');

// a numbered series from the Add dialog
await js(`addDialog('${fx}/file/[1-5]KB')`); await sleep(300);
await js(`document.querySelector('#dlDlg .btn.pri').click()`); await sleep(2500);
let its = await items();
check('a numbered series [1-5] adds five downloads', its.filter(v => /\/file\/[1-5]KB$/.test(v.url)).length === 5, its.map(v => v.url.split('/').pop()).join(','));
// search, select all and delete only what is shown
await js(`document.querySelector('#search').value = '3KB'; document.querySelector('#search').dispatchEvent(new Event('input', {bubbles: true}))`); await sleep(300);
check('search shows only matches', (await js('document.querySelectorAll("#tb tr").length')) === 1);
await js(`document.querySelector('#search').blur(); document.querySelector('#tbl').focus()`);
await key('a', 'KeyA', 65, 2); await sleep(150);
await key('Delete', 'Delete', 46); await sleep(300);
await js(`document.querySelector('#askYes').click()`); await sleep(800);
its = await items();
check('Ctrl+A then Delete removes only the shown download', its.length === 4 && !its.some(v => v.url.endsWith('/3KB')), its.length);
await js(`document.querySelector('#search').value = ''; document.querySelector('#search').dispatchEvent(new Event('input', {bubbles: true}))`); await sleep(300);
// delete with the file
const one = its.find(v => v.url.endsWith('/1KB'));
check('the finished file is on disk', fs2.existsSync(one.path));
await js(`(() => { sel.clear(); sel.add(${JSON.stringify(one.id)}); cur = ${JSON.stringify(one.id)}; render(); })()`);
await js(`void doDelete(true)`); await sleep(300);
check('Shift+Delete asks with "also delete the file" ticked', await js('!!document.querySelector("#askChk") && document.querySelector("#askChk").checked'));
await js(`document.querySelector('#askYes').click()`); await sleep(800);
check('and the file is gone from the disk', !fs2.existsSync(one.path));
// a server that fails twice: the download retries and finishes
await call({action: 'add', url: `${fx}/status503/300KB`, force: true}); await sleep(200);
let v503;
for (let i = 0; i < 60; i++) { v503 = (await items()).find(v => v.url.includes('status503')); if (v503 && v503.state === 'done') break; await sleep(500); }
check('a busy server (503) is tried again and the file finishes', v503 && v503.state === 'done', v503 && v503.state + ' ' + (v503.err || v503.note));
// checksum: right and wrong
const sum = (await (await fetch(`${fx}/sha256/200KB`)).text()).trim().split(/\s/)[0];
await call({action: 'add', url: `${fx}/file/200KB`, hash: 'sha256:' + sum, force: true});
await call({action: 'add', url: `${fx}/file/200KB?bad`, hash: 'sha256:' + '0'.repeat(64), force: true});
await sleep(4000);
its = await items();
const good = its.find(v => v.url.endsWith('/200KB')), bad = its.find(v => v.url.endsWith('?bad'));
check('a right checksum is confirmed', good && good.verify === 'ok', good && good.verify);
check('a wrong checksum is flagged and shown in the list', bad && bad.verify === 'bad' && /NOT match/.test(await js('document.querySelector("#tb").textContent')), bad && bad.verify);
// a 404 stops with plain words, and Resume is offered
await call({action: 'add', url: `${fx}/nothing-here/1KB`, force: true}); await sleep(2500);
const nf = (await items()).find(v => v.url.includes('nothing-here'));
check('a missing file says so in plain words', nf && nf.state === 'error' && /not found/i.test(nf.err), nf && nf.err);
// the list itself says what went wrong, also when the Description column is hidden (small window) and in compact rows
await send('Emulation.setDeviceMetricsOverride', {width: 1000, height: 700, deviceScaleFactor: 1, mobile: false}); await sleep(300);
const noteOf = v => js(`(() => { const e = document.querySelector('tr[data-id="${v.id}"] .file-note'); return e && e.getClientRects().length ? {t: e.innerText, title: e.title} : null; })()`);
let nn = await noteOf(nf);
check('a failed download says why under its name', nn && /not found/i.test(nn.t) && nn.title === nf.err, JSON.stringify(nn));
nn = await noteOf(bad);
check('a wrong checksum is shown under the name', nn && /NOT match/.test(nn.t), JSON.stringify(nn));
nn = await noteOf(good);
check('and a right one too', nn && /checksum/i.test(nn.t), JSON.stringify(nn));
await js(`document.querySelector('#densityToggle').click()`); await sleep(200);
nn = await noteOf(nf);
check('the reason is there in compact rows as well', nn && /not found/i.test(nn.t), JSON.stringify(nn));
await js(`document.querySelector('#densityToggle').click()`);
await send('Emulation.setDeviceMetricsOverride', {width: 1180, height: 760, deviceScaleFactor: 1, mobile: false}); await sleep(200);
// the progress window of a failed download offers what helps
const fixOf = async v => { await js(`progressBox(${JSON.stringify(v.id)})`); await sleep(300); const r = await js(`({main: document.querySelector('#pgMain').textContent, fix: [...document.querySelectorAll('#pgFix button')].map(b => b.dataset.fix).join()})`); return r; };
let fx1 = await fixOf(nf);
check('a missing file: Try again, or another link', fx1.main === 'Try again' && fx1.fix === 'link', JSON.stringify(fx1));
await js(`document.querySelector('#pgFix [data-fix=link]').click()`); await sleep(200);
await js(`document.querySelector('#ibNo').click()`); await sleep(300);
check('leaving the link box goes back to the progress window', await js(`!!document.querySelector('#pgMain')`)); await js('dlClose()');
await call({action: 'add', url: `${fx}/auth/30KB`, force: true}); await sleep(2500);
const au = (await items()).find(v => v.url.includes('/auth/30KB'));
fx1 = await fixOf(au);
check('a refused download: another link, or a login', fx1.fix === 'link,login', JSON.stringify(fx1));
await js(`document.querySelector('#pgFix [data-fix=login]').click()`); await sleep(500);
check('the login box already has the website', (await js(`document.querySelector('#lgHost').value`)) === new URL(fx).hostname, await js(`document.querySelector('#lgHost').value`));
await js(`(() => { document.querySelector('#lgUser').value = 'user'; document.querySelector('#lgPass').value = 'pass'; document.querySelector('#lgSave').click(); })()`); await sleep(900);
check('saving it goes back to the progress window', await js(`!!document.querySelector('#pgMain')`));
await js(`document.querySelector('#pgMain').click()`); await sleep(2500);
check('and Try again downloads the file with the login', (await items()).find(v => v.id === au.id).state === 'done', (await items()).find(v => v.id === au.id).err);
await js('dlClose()');
await call({action: 'loginRemove', host: new URL(fx).hostname}).catch(() => {});
// what is added is selected and in view, also when another group was open
await js(`(() => { view = {k: 'errors'}; render(); })()`);
await js(`addDialog(${JSON.stringify(fx + '/file/31KB\n' + fx + '/file/32KB')})`); await sleep(200);
await js(`document.querySelector('#addOk').click()`); await sleep(2500);
const newIds = (await items()).filter(v => /\/3[12]KB$/.test(v.url) && !v.url.includes('auth')).map(v => v.id).sort();
const selNow = await js(`({view: view.k, sel: [...sel].sort(), seen: (() => { const r = document.querySelector('tr[data-id="${newIds[0]}"]'); if (!r) return false; const b = r.getBoundingClientRect(); return b.top >= 0 && b.bottom <= innerHeight; })()})`);
check('added downloads are selected and shown', newIds.length === 2 && selNow.view === 'all' && JSON.stringify(selNow.sel) === JSON.stringify(newIds) && selNow.seen, JSON.stringify(selNow));
// a link without https:// is understood; a bad one keeps the box and the text, and says why
const ws1 = await js(`['www.example.com/a.zip','example.com:8080/x','files.example.com/a[1-3].zip','magnet:?xt=urn:btih:1','http://a.b/c','example.com','just words/here','C:/file.zip','name.zip','127.0.0.1:8901/a.zip'].map(withScheme)`);
check('https:// is added only to a plain domain/path', JSON.stringify(ws1) === JSON.stringify(['https://www.example.com/a.zip','https://example.com:8080/x','https://files.example.com/a[1-3].zip','magnet:?xt=urn:btih:1','http://a.b/c','example.com','just words/here','C:/file.zip','name.zip','http://127.0.0.1:8901/a.zip']), JSON.stringify(ws1));
await js(`addDialog('not a link')`); await sleep(200);
await js(`document.querySelector('#addOk').click()`); await sleep(1500);
const badAdd = await js(`({text: (document.querySelector('#addUrl') || {}).value, err: (document.querySelector('#addErr') || {}).textContent, shown: !!document.querySelector('#addErr') && document.querySelector('#addErr').getClientRects().length > 0})`);
check('a bad link keeps the box, the text, and says why', badAdd.text === 'not a link' && badAdd.shown && badAdd.err.length > 5, JSON.stringify(badAdd));
await js('dlClose()');
// several lines: the good ones are added, the others stay in the box with the reason
await js(`submitLinks(${JSON.stringify(fx + '/file/41KB\ngarbage\nmagnet:?dn=x')})`); await sleep(1500);
const rest = await js(`({text: (document.querySelector('#addUrl') || {}).value, err: (document.querySelector('#addErr') || {}).textContent})`);
check('lines that are no links stay in the box', rest.text === 'garbage\nmagnet:?dn=x' && rest.err === '1 added. These 2 lines could not be used.' && (await items()).some(v => v.url.endsWith('/41KB')), JSON.stringify(rest));
await js(`dlOptions(); document.querySelector('#oUrl').value = ${JSON.stringify(fx + '/file/42KB\nrubbish')}; document.querySelector('#oGo').click()`); await sleep(1500);
check('the same in Add with options', (await js(`(document.querySelector('#oUrl') || {}).value`)) === 'rubbish');
await js('dlClose()');
// Find links: a search that fails leaves nothing to download
await js(`dlGrab(); dlGrabbed = [{url: 'http://x.example/a'}]; document.querySelector('#gAdd').disabled = false; document.querySelector('#gAdd').textContent = 'Download 1 file'; document.querySelector('#gUrl').value = 'garbage'; document.querySelector('#gFind').click()`); await sleep(1500);
check('Find links: a failed search switches the button off', await js(`document.querySelector('#gAdd').disabled && document.querySelector('#gAdd').textContent === 'Download selected' && !dlGrabbed.length && !!document.querySelector('#gOut .note.bad')`));
await js('dlClose()');
// repairing: a wrong login is replaced from the download itself, a changed file offers Start over
await call({action: 'add', url: `${fx}/auth/43KB`, user: 'me', pass: 'wrong', force: true}); await sleep(3000);
const wl = (await items()).find(v => v.url.endsWith('/auth/43KB'));
check('a wrong login offers "Add a login…"', wl.state === 'error' && await js(`fixesOf(DL.items.find(v => v.id === '${wl.id}')).some(f => f.k === 'login')`), wl.state + ' ' + wl.fix);
await js(`fixesOf(DL.items.find(v => v.id === '${wl.id}')).find(f => f.k === 'login').run(DL.items.find(v => v.id === '${wl.id}'))`); await sleep(600);
await js(`document.querySelector('#lgUser').value = 'user'; document.querySelector('#lgPass').value = 'pass'; document.querySelector('#lgSave').click()`); await sleep(800);
await js(`dlClose()`); await call({action: 'retry', id: wl.id}); await sleep(3000);
check('that login replaces the wrong one', (await items()).find(v => v.id === wl.id).state === 'done');
await call({action: 'loginRemove', host: new URL(fx).hostname}).catch(() => {});
check('a changed file offers "Start over…"', (await js(`fixesOf({id: 'x', state: 'error', fix: 'restart', url: 'http://a.b/c', kind: '', done: 5}).map(f => f.t).join()`)) === 'Start over…');
// a download that waits for its next try can start over when its message says so; Resume all covers it; several failed ones say Try again
const later = 'Date.now() / 1000 + 600';
check('a waiting download offers "Start over…" too', (await js(`fixesOf({id: 'x', state: 'queued', retryAt: ${later}, fix: 'restart', url: 'http://a.b/c', kind: '', done: 5}).map(f => f.t).join() + canStartOver({state: 'queued', retryAt: 0, done: 5})`)) === 'Start over…false');
const menuWords = await js(`(() => { const keep = DL.items, s0 = [...sel]; const names = list => { DL.items = list; sel.clear(); list.forEach(v => sel.add(v.id)); const m = BAR_MENUS.downloads().filter(e => e.t); return [m[2].t, m.find(e => e.t === 'Resume all').off ? 'off' : 'on'].join(' '); };
  const a = {id: 'a', state: 'error', url: 'http://a.b/1', done: 0}, b = {id: 'b', state: 'error', url: 'http://a.b/2', done: 0}, c = {id: 'c', state: 'paused', url: 'http://a.b/3', done: 0}, d = {id: 'd', state: 'queued', retryAt: ${later}, url: 'http://a.b/4', done: 0};
  const r = [names([a, b]), names([a, c]), names([d])]; DL.items = keep; sel.clear(); s0.forEach(i => sel.add(i)); return r; })()`);
check('failed ones: Try again, mixed: Resume, waiting ones: Resume all works', JSON.stringify(menuWords) === JSON.stringify(['Try again on', 'Resume on', 'Resume on']), JSON.stringify(menuWords));
// Space pauses and resumes a running download
await call({action: 'add', url: `${fx}/slow/5MB?bps=50000`, force: true}); await sleep(1500);
const sl = (await items()).find(v => v.url.includes('slow/5MB'));
await js(`(() => { sel.clear(); sel.add(${JSON.stringify(sl.id)}); cur = ${JSON.stringify(sl.id)}; render(); document.activeElement.blur(); })()`);
await key(' ', 'Space', 32); await sleep(1000);
check('Space stops a running download', (await items()).find(v => v.id === sl.id).state === 'paused');
await sleep(600); await key(' ', 'Space', 32); await sleep(2000); // past the Pause/Resume guard (0.9 s) with room for a slow runner
check('Space again resumes it', ['downloading', 'queued'].includes((await items()).find(v => v.id === sl.id).state));
// sidebar counts follow the list
const counts = await js(`[...document.querySelectorAll('#side [data-view]')].map(e => e.textContent.replace(/\\s+/g, ' ').trim()).join(' | ')`);
check('the sidebar counts match the list', new RegExp('All downloads ?' + (await items()).length + '\\b').test(counts), counts);
check('no script errors', errors.length === 0, errors.join(' ; '));
console.log(results.join('\n')); console.log(`${results.filter(r => r.startsWith('PASS')).length}/${results.length} passed`);
ws.close();

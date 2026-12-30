import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import vm from 'node:vm';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { execFileSync } from 'node:child_process';

const require = createRequire(import.meta.url);
const ts = require('typescript');
// Standalone Docker builds receive only manager/. Repository/API parity lives
// in test/manager-feature-contract.test.cjs, executed by the root CI suite.
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const read = name => fs.readFileSync(path.join(root, name), 'utf8');
function load(name, deps = {}, globals = {}) {
  const source = read(name);
  const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS, esModuleInterop: true } }).outputText;
  const module = { exports: {} };
  const context = { module, exports: module.exports, URL, AbortController, Buffer, Date, FormData, File, Blob,
    require: key => { if (!(key in deps)) throw Error('Unexpected dependency: ' + key); return deps[key]; }, ...globals };
  vm.runInNewContext(code, context, { filename: name }); return module.exports;
}
const MANAGER_FEATURE_DEFAULTS = JSON.parse(read('public/assets/feature-defaults.json'));
const defaultFeatures = Object.fromEntries(Object.entries(MANAGER_FEATURE_DEFAULTS).map(([key, [, fallback]]) => [key, fallback]));
const input = load('src/services/test-message-input.ts');

test('production defaults hide all communication screens; test send does not expose contacts', () => {
  const features = defaultFeatures;
  for (const key of ['conversations', 'messages', 'contacts', 'testMessageContacts']) assert.equal(features[key], false);
  assert.equal(features.instanceTestMessage, true);
  assert.ok(!JSON.stringify(features).includes('secret'));
});
function router(features) {
  let config, guard, restored = 0;
  load('src/router/index.ts', {
    'vue-router': { createWebHistory: () => ({}), createRouter: value => { config = value; return { beforeEach: handler => { guard = handler; } }; } },
    '@/config/runtime': { appBasePath: () => '/manager/', runtime: { authMode: 'access-code' }, featureEnabled: (name, fallback) => features[name] ?? fallback },
    '@/services/connect': { connect: { connection: async () => null } },
    '@/services/findhub-channel': load('src/services/findhub-channel.ts'),
    '@/stores/session': { useSessionStore: () => ({ restore: async () => { restored++; return true; }, security: {}, hasPermission: () => true }) },
  });
  return { config, check: async path => { const route = config.routes.find(r => r.path === path); assert.ok(route); return guard({ ...route, meta: route.meta || {} }); }, restored: () => restored };
}
test('hidden deep links redirect before loading session or view data', async () => {
  const r = router(defaultFeatures);
  for (const path of ['/conversas', '/mensagens', '/contatos']) assert.equal(await r.check(path), '/');
  assert.equal(r.restored(), 0);
});
test('explicit true restores all three views without an environment hard lock', async () => {
  const r = router({ ...defaultFeatures, conversations: true, messages: true, contacts: true });
  for (const path of ['/conversas', '/mensagens', '/contatos']) assert.notEqual(await r.check(path), '/');
  assert.equal(r.restored(), 3);
});
test('navigation and route feature identifiers agree', () => {
  const shell = read('src/layouts/AppShell.vue'); const r = router(defaultFeatures);
  for (const [path, feature] of [['/conversas', 'conversations'], ['/mensagens', 'messages'], ['/contatos', 'contacts']]) {
    assert.equal(r.config.routes.find(r => r.path === path).meta.feature, feature);
    assert.ok(shell.split('\n').some(line => line.includes(`to:'${path}'`) && line.includes(`feature:'${feature}'`)));
  }
});
test('test input validates phone without invented country/DDD; selected LID remains a LID', () => {
  assert.equal(input.testMessageDestination('+55 (75) 9623-6940'), '557596236940');
  assert.equal(input.testMessageDestination('', { rawRef: '557596236940:3@s.whatsapp.net' }), '557596236940');
  assert.equal(input.testMessageDestination('', { rawRef: '22654721644999@lid' }), '22654721644999@lid');
  for (const value of ['', '123', 'text 557596236940', '12345@g.us', '22654721644999@lid', 'status@broadcast', '1234567890123456', '0012345678']) assert.throws(() => input.testMessageDestination(value));
  assert.throws(() => input.testMessageDestination('', { rawRef: '22654721644999@lid' }, 'WHATSAPP-BUSINESS'));
  assert.equal(input.testMessageDestination('', { rawRef: '22654721644999@lid', number: '557596236940' }, 'WHATSAPP-BUSINESS'), '557596236940');
});
test('test text is bounded and blank messages are rejected', () => {
  assert.equal(input.testMessageText(' hello '), 'hello');
  assert.throws(() => input.testMessageText(' ')); assert.throws(() => input.testMessageText('x'.repeat(4097)));
  assert.equal(input.testMessageText('x'.repeat(4096)).length, 4096);
});
function currentSession(features) {
  const requests = [];
  const normalizers = load('src/services/normalizers.ts');
  const { current } = load('src/services/current.ts', {
    './retry-after': load('src/services/retry-after.ts'),
    '@/config/runtime': { runtime: { apiBaseUrl: 'https://fixture.invalid', requestTimeoutMs: 30000 }, featureEnabled: (key, fallback) => features[key] ?? fallback },
    './normalizers': normalizers, './whatsapp-destination': load('src/services/whatsapp-destination.ts'), './integration-definitions': {}, './voice-media': {},
  }, {
    sessionStorage: { removeItem() {} }, localStorage: { removeItem() {} }, window: { setTimeout }, clearTimeout,
    fetch: async (url, init) => {
      const target = new URL(url); requests.push({ target, init });
      if (target.pathname === '/instance/fetchInstances') return Response.json([{ id: 'i1', name: 'Atendimento A', token: 'fixture-instance-token' }]);
      if (target.pathname.includes('/findContacts/')) return Response.json(Array.from({ length: 50 }, (_, i) => ({ id: String(i), remoteJid: i === 0 ? '12345@g.us' : `55759623${6940 + i}@s.whatsapp.net`, pushName: `Fixture ${i}` })));
      return Response.json({ ok: true });
    },
  });
  return { current, requests };
}
test('contact selector disabled causes no network request', async () => {
  const { current, requests } = currentSession({ testMessageContacts: false });
  await assert.rejects(() => current.testMessageContacts('i1'), /desabilitada/); assert.equal(requests.length, 0);
});
test('explicit contact picker reads one bounded page for the selected instance, no conversations', async () => {
  const { current, requests } = currentSession({ testMessageContacts: true });
  await current.loginAccess('fixture-global'); assert.equal(requests.length, 1);
  const result = await current.testMessageContacts('i1', 2);
  const request = requests.at(-1);
  assert.equal(request.target.pathname, '/chat/findContacts/Atendimento%20A');
  assert.deepEqual(JSON.parse(request.init.body), { where: {}, page: 2, offset: 50 });
  assert.equal(request.init.headers.apikey, 'fixture-instance-token');
  assert.equal(result.hasMore, true); assert.equal(result.items.length, 49);
  assert.ok(!requests.some(r => /findMessages|findChats/.test(r.target.pathname)));
  const before = requests.length; await assert.rejects(() => current.testMessageContacts('i1', -1)); assert.equal(requests.length, before);
});
test('test sending reuses the native text endpoint, scoped to the chosen instance', async () => {
  const { current, requests } = currentSession({});
  await current.loginAccess('fixture-global');
  await current.sendText('i1', '557596236940', 'Mensagem de teste');
  assert.equal(requests.at(-1).target.pathname, '/message/sendText/Atendimento%20A');
  assert.equal(requests.at(-1).init.method, 'POST');
  assert.deepEqual(JSON.parse(requests.at(-1).init.body), { number: '557596236940', text: 'Mensagem de teste' });
  assert.equal(requests.at(-1).init.headers.apikey, 'fixture-instance-token');
});
test('modal is on-demand, keeps no history and has no background polling/storage', () => {
  const modal = read('src/components/TestMessageModal.vue');
  assert.doesNotMatch(modal, /connect\.(messages|conversations|contacts)\(/);
  assert.doesNotMatch(modal, /setInterval|localStorage|sessionStorage/);
  assert.match(modal, /generation !== sequence/); assert.match(modal, /:dismissible="!busy"/);
  assert.match(modal, /@click="loadContacts\(1\)"/); assert.match(modal, /await connect\.sendText/);
  for (const view of ['InstancesView.vue', 'InstanceView.vue']) assert.match(read('src/views/' + view), /TestMessageModal v-if=/);
});
test('standalone container honors explicit ENV flags without secrets or accumulated old values', () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'connect-flags-'));
  try {
    const output = path.join(directory, 'runtime.js');
    const env = { PATH: process.env.PATH, MANAGER_FEATURE_CONVERSATIONS: 'true', MANAGER_FEATURE_MESSAGES: 'false', MANAGER_FEATURE_CONTACTS: 'true', MANAGER_FEATURE_TEST_MESSAGE_CONTACTS: 'off', MANAGER_FEATURE_DOCS: ' ', AUTHENTICATION_API_KEY: 'do-not-export' };
    const script = path.join(root, 'docker-entrypoint.d/40-manager-features.sh');
    const template = path.join(root, 'public/assets/runtime-config.js');
    const render = () => execFileSync('sh', [script, template, output], { env });
    render(); const before = fs.readFileSync(output, 'utf8'); render(); assert.equal(fs.readFileSync(output, 'utf8'), before);
    const window = { location: { hostname: 'fixture.invalid', protocol: 'https:', port: '' } };
    vm.runInNewContext(before, { window });
    assert.deepEqual(JSON.parse(JSON.stringify(window.__CONNECT_WEB__.features)), { studio: true, ...defaultFeatures, conversations: true, messages: false, contacts: true, testMessageContacts: false });
    assert.ok(!before.includes('do-not-export'));
  } finally { fs.rmSync(directory, { recursive: true, force: true }); }
});

test('standalone development reads its local defaults without imports outside its Docker context', () => {
  assert.match(read('vite.config.ts'), /public\/assets\/feature-defaults\.json/);
  assert.doesNotMatch(read('vite.config.ts'), /from ['"]\.\.\//);
});


test('instance actions share a footer and the test action keeps its feature, permission and connection guards', () => {
  const view = read('src/views/InstancesView.vue');
  const footer = view.match(/<footer class="instance-card-actions" @click\.stop>([\s\S]*?)<\/footer>/)?.[1];
  assert.ok(footer, 'Both card actions must be inside the click-isolated footer');
  const buttons = [...footer.matchAll(/<button\b([^>]*)>([\s\S]*?)<\/button>/g)];
  assert.equal(buttons.length, 2);
  const [send, open] = buttons;
  assert.equal(send[2].trim(), 'Enviar teste');
  assert.match(send[1], /featureEnabled\('instanceTestMessage', true\) && session\.hasPermission\('messages\.send'\)/);
  assert.match(send[1], /:disabled="item\.status !== 'connected' \|\| !item\.capabilities\.messaging"/);
  assert.match(send[1], /aria-haspopup="dialog"/);
  assert.match(send[1], /@click\.stop="testInstance = item"/);
  assert.match(open[1], /instance-card-open/);
  assert.match(open[1], /@click\.stop="router\.push\(`/);
  assert.ok(open[1].includes('encodeURIComponent(item.id)'));
  assert.match(open[2], /Abrir <AppIcon name="arrow" :size="15"\/>/);
  for (const button of buttons) {
    assert.match(button[1], /type="button"/);
    assert.match(button[1], /class="card-link instance-card-action/);
    assert.doesNotMatch(button[1], /class="btn/);
  }
});

test('instance footer styling is scoped, uses the existing link tokens and keeps open right-aligned', () => {
  const view = read('src/views/InstancesView.vue');
  const style = view.match(/<style scoped>([\s\S]*?)<\/style>/)?.[1];
  assert.ok(style);
  assert.match(style, /\.instance-card-actions\s*\{[^}]*align-items:\s*center;[^}]*justify-content:\s*space-between;[^}]*margin-top:\s*auto;/);
  assert.match(style, /\.instance-card-open\s*\{[^}]*margin-left:\s*auto;/);
  assert.match(style, /\.instance-card-action\s*\{[^}]*border:\s*0;[^}]*background:\s*transparent;/);
  assert.match(style, /\.instance-card-action:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--primary\);/);
  assert.match(style, /\.instance-card-action:disabled\s*\{[^}]*cursor:\s*not-allowed;/);
  assert.doesNotMatch(style, /#[0-9a-f]{3,8}\b/i);
});

test('media validation preserves arbitrary documents and distinguishes audio attachment from voice note', () => {
  const file=(name,type,size=100)=>({name,type,size})
  assert.deepEqual(JSON.parse(JSON.stringify(input.testMessageMedia(file('relatorio.xyz',''),'document',' legenda '))), {kind:'document',mime:'application/octet-stream',filename:'relatorio.xyz',caption:'legenda',voiceNote:false})
  assert.equal(input.testMessageMedia(file('foto.jpg',''),'image').mime,'image/jpeg')
  assert.equal(input.testMessageMedia(file('video.mp4','video/mp4'),'video').mime,'video/mp4')
  assert.equal(input.testMessageMedia(file('som.mp3','audio/mpeg'),'audio','ignored').caption,'')
  assert.equal(input.testMessageMedia(file('nota.opus',''),'audio','',true).voiceNote,true)
  assert.equal(input.testMessageMedia(file('nota.ogg','application/ogg'),'audio','',true).mime,'audio/ogg')
  assert.throws(()=>input.testMessageMedia(file('som.mp3','audio/mpeg'),'audio','',true),/OGG/)
  assert.throws(()=>input.testMessageMedia(file('manual.pdf','application/pdf'),'image'))
  assert.throws(()=>input.testMessageMedia(file('huge.bin','',20*1024*1024+1),'document'))
  assert.throws(()=>input.testMessageMedia(file('empty.bin','',0),'document'))
})
test('test media is a single instance-scoped multipart send, no history and no auto retry', async () => {
  const {current,requests}=currentSession({})
  await current.loginAccess('fixture-global')
  const cases=[
    ['image','image/jpeg','fixture.jpg',false,'sendMedia'],
    ['video','video/mp4','fixture.mp4',false,'sendMedia'],
    ['document','application/octet-stream','fixture.bin',false,'sendMedia'],
    ['audio','audio/mpeg','fixture.mp3',false,'sendWhatsAppAudio'],
    ['audio','audio/ogg','fixture.ogg',true,'sendWhatsAppAudio'],
  ]
  for(const [kind,mime,name,voiceNote,endpoint] of cases) {
    const file=new File(['synthetic bytes'],name,{type:mime})
    const media=input.testMessageMedia(file,kind,'Legenda',voiceNote)
    const before=requests.length
    await current.sendTestMedia('i1','557596236940',file,media)
    const calls=requests.slice(before)
    assert.equal(calls.filter(r=>r.init.method==='POST').length,1)
    assert.ok(calls.every(r=>r.init.method==='POST' || r.target.pathname==='/instance/fetchInstances'))
    const {target,init}=requests.at(-1)
    assert.equal(target.pathname,'/message/'+endpoint+'/Atendimento%20A')
    assert.equal(init.headers.apikey,'fixture-instance-token')
    assert.equal(init.headers['content-type'],undefined)
    const form=init.body
    assert.ok(form instanceof FormData)
    assert.equal(form.get('number'),'557596236940')
    assert.equal(form.get('mediatype'),kind)
    assert.equal(form.get('mimetype'),mime)
    assert.equal(form.get('fileName'),name)
    assert.equal(await form.get('file').text(),'synthetic bytes')
    if(kind==='audio') {
      assert.equal(form.get('ptt'),voiceNote?'true':'false')
      assert.equal(form.get('intent'),voiceNote?'voice_note':'attachment')
      assert.equal(form.get('caption'),null)
    } else assert.equal(form.get('caption'),'Legenda')
  }
  assert.ok(!requests.some(r=>/findMessages|findChats/.test(r.target.pathname)))
})

test('disabled communication adapters make no history or contact requests', async () => {
  const { current, requests } = currentSession(defaultFeatures);
  for (const run of [() => current.conversations('i1'), () => current.messages('i1'), () => current.contacts('i1')]) {
    await assert.rejects(run, /desabilitada/);
  }
  assert.equal(requests.length, 0);
});
test('Status remains a reachable menu and uses independent published-status endpoint', async () => {
  const r = router(defaultFeatures);
  assert.equal(await r.check('/status'), true);
  const shell = read('src/layouts/AppShell.vue');
  assert.ok(shell.split('\n').some(line => line.includes("to:'/status'") && !line.includes('feature:')));
  const { current, requests } = currentSession(defaultFeatures);
  await current.loginAccess('fixture-global');
  await current.statuses('i1');
  assert.equal(requests.at(-1).target.pathname, '/chat/findPublishedStatuses/Atendimento%20A');
  assert.ok(!requests.some(r => /findMessages|findChats|findContacts/.test(r.target.pathname)));
  const instance = read('src/views/InstanceView.vue');
  assert.match(instance, /WhatsAppStatusModal/);
  assert.match(instance, /connect\.deleteStatus/);
});

test('desktop sidebar collapse is independent of mobile overlay and persists only appearance', () => {
  const storage = new Map();
  const {useUiStore} = load('src/stores/ui.ts', {pinia: {defineStore: (_id, def) => () => {
    const store = def.state(); for (const [name, callback] of Object.entries(def.actions)) store[name] = callback.bind(store);
    return store;
  }}}, {localStorage: {getItem: key=>storage.get(key)||null,setItem:(key,value)=>storage.set(key,value)}});
  const ui=useUiStore(); assert.equal(ui.sidebarCollapsed,false);
  ui.toggleSidebarCollapsed(); assert.equal(ui.sidebarCollapsed,true);
  assert.equal(ui.sidebarOpen,false); assert.equal(useUiStore().sidebarCollapsed,true);
  ui.toggleSidebar(); assert.equal(ui.sidebarOpen,true); assert.equal(ui.sidebarCollapsed,true);
  ui.closeSidebar(); assert.equal(ui.sidebarOpen,false); assert.equal(ui.sidebarCollapsed,true);
  ui.toggleSidebarCollapsed(); assert.equal(useUiStore().sidebarCollapsed,false);
  const shell=read('src/layouts/AppShell.vue');
  assert.match(shell,/sidebar-brand\{height:var\(--topbar\)/);
  assert.match(shell,/sidebar-toggle-desktop[^\n]*@click="ui.toggleSidebarCollapsed"/);
  assert.match(shell,/sidebar-toggle-mobile[^\n]*@click="ui.toggleSidebar"/);
  assert.match(shell,/\.app-shell\.sidebar-collapsed\{--sidebar-width:72px\}/);
  assert.match(shell,/sidebar-full-brand\{width:min\(188px,100%\)/);
  assert.match(shell,/sidebar-full-brand :deep\(\.brand-mark img\)\{width:100%;height:auto;max-width:100%;max-height:58px;object-fit:contain\}/);
  assert.match(shell,/sidebar-compact-brand\{display:none;width:34px;height:34px;object-fit:contain\}/);
  assert.match(shell,/:aria-label="item.label"/);
});

"""Real Manager browser against Go HTTP handlers + synthetic WhatsApp IQ only.
Run after Manager build with CONNECT_CATALOG_TEST_BINARY, CONNECT_CATALOG_MANAGER_DIST,
CATALOG_CHROMIUM_PATH (optional), and CATALOG_SCREENSHOTS if desired.
"""
import json, os, pathlib, subprocess, tempfile, time
from playwright.sync_api import sync_playwright, expect

root=tempfile.TemporaryDirectory(prefix='catalog-fixture-')
path=pathlib.Path(root.name)/'handoff.json'
exe=os.environ['CONNECT_CATALOG_TEST_BINARY']
process=subprocess.Popen([exe,'-test.run=^TestBusinessCatalogBrowserFixture$'],env={**os.environ,'CONNECT_CATALOG_BROWSER':str(path)})
try:
    for _ in range(100):
        if path.exists():break
        if process.poll() is not None:raise RuntimeError('fixture process exited')
        time.sleep(.1)
    else:raise RuntimeError('fixture not ready')
    info=json.loads(path.read_text());url=info['url']
    with sync_playwright() as p:
        args={'executable_path':os.environ['CATALOG_CHROMIUM_PATH']} if os.environ.get('CATALOG_CHROMIUM_PATH') else {'channel':'chrome'}
        browser=p.chromium.launch(headless=True,args=['--no-sandbox'],**args)
        page=browser.new_page(viewport={'width':1440,'height':900});errors=[];requests=[]
        page.on('pageerror',lambda e:errors.append(str(e)))
        page.on('request',lambda req:requests.append(req.url))
        page.route('**/*',lambda r:r.continue_() if r.request.url.startswith(url+'/') else r.abort())
        page.goto(url+'/manager/login')
        page.get_by_label('Código de acesso').fill(info['admin']);page.get_by_role('button',name='Entrar',exact=True).click()
        expect(page.get_by_role('heading',name='Visão Geral',exact=True)).to_be_visible(timeout=15000)
        def select(name):
            page.evaluate("(name)=>{history.pushState({},'', '/manager/instancias/'+name);window.dispatchEvent(new PopStateEvent('popstate'))}",name)
            expect(page.get_by_role('heading',name='Catálogo comercial do WhatsApp')).to_be_visible(timeout=15000)
        select('catalog-one')
        expect(page.get_by_text('Catálogo comercial (experimental)',exact=True)).to_be_visible()
        assert not any('/business/getCatalog/' in x for x in requests),'automatic upstream query'
        btn=page.get_by_role('button',name='Consultar catálogo',exact=True);btn.click()
        expect(page.get_by_text('5511999999999-first',exact=False)).to_be_visible()
        page.get_by_role('button',name='Próxima página').click();expect(page.get_by_text('5511999999999-second',exact=False)).to_be_visible()
        expect(page.get_by_role('button',name='Próxima página')).not_to_be_visible()
        assert not any('mmg.whatsapp.net' in x for x in requests),'image loaded without consent'
        expect(page.get_by_text('BRL 25,99',exact=True).first).to_be_visible()
        # Real mutation modal -> instance REST -> exact synthetic provider IQ.
        import struct,zlib
        def png_chunk(kind,data):return struct.pack('!I',len(data))+kind+data+struct.pack('!I',zlib.crc32(kind+data)&0xffffffff)
        image=b'\x89PNG\r\n\x1a\n'+png_chunk(b'IHDR',struct.pack('!2I5B',16,16,8,2,0,0,0))+png_chunk(b'IDAT',zlib.compress((b'\x00'+b'\x1e\x3c\x5a'*16)*16))+png_chunk(b'IEND',b'')
        def modal(): return page.locator('.app-modal')
        page.get_by_role('button',name='Novo produto',exact=True).click()
        expect(modal().get_by_role('button',name='Novo produto',exact=True)).to_be_disabled()
        modal().get_by_label('Nome',exact=True).fill('Produto novo sintético')
        modal().get_by_label('Preço',exact=True).fill('25,99')
        modal().get_by_label('Imagens PNG/JPEG',exact=True).set_input_files({'name':'fixture.png','mimeType':'image/png','buffer':image})
        modal().get_by_text('Confirmo esta operação na conta indicada.').click()
        modal().get_by_role('button',name='Novo produto',exact=True).click()
        expect(modal().get_by_role('status')).to_contain_text('Operação confirmada pelo WhatsApp')
        modal().get_by_role('button',name='Consultar situação local').click()
        expect(modal().get_by_role('status')).to_contain_text('101')
        modal().get_by_role('button',name='Fechar',exact=True).click()
        btn.click();page.get_by_role('button',name='Editar produto').first.click()
        modal().get_by_label('Nome',exact=True).fill('Produto editado')
        modal().get_by_label('País de origem',exact=True).fill('BR')
        modal().get_by_text('Confirmo esta operação na conta indicada.').click()
        modal().get_by_role('button',name='Editar produto',exact=True).click()
        expect(modal().get_by_role('status')).to_contain_text('Operação confirmada pelo WhatsApp')
        modal().get_by_role('button',name='Fechar',exact=True).click()
        btn.click();page.get_by_role('button',name='Excluir produto').first.click()
        expect(modal().get_by_role('button',name='Excluir produto',exact=True)).to_be_disabled()
        modal().get_by_label('Confirmar ID do produto').fill('551199999999901')
        modal().get_by_text('Confirmo esta operação na conta indicada.').click()
        modal().get_by_role('button',name='Excluir produto',exact=True).click()
        expect(modal().get_by_role('status')).to_contain_text('Operação confirmada pelo WhatsApp')
        modal().get_by_role('button',name='Fechar',exact=True).click()
        assert sum('/business/productCreate/' in x for x in requests)==1
        assert sum('/business/productUpdate/' in x for x in requests)==1
        assert sum('/business/productDelete/' in x for x in requests)==1
        page.get_by_role('button',name='Novo produto',exact=True).click()
        modal().get_by_label('Nome',exact=True).fill('Timeout Fixture')
        modal().get_by_label('Imagens PNG/JPEG',exact=True).set_input_files({'name':'fixture.png','mimeType':'image/png','buffer':image})
        modal().get_by_text('Confirmo esta operação na conta indicada.').click()
        modal().get_by_role('button',name='Novo produto',exact=True).click()
        expect(modal().get_by_role('alert')).to_be_visible()
        modal().get_by_role('button',name='Consultar situação local').click()
        expect(modal().get_by_role('status')).to_contain_text('Não repita')
        assert sum('/business/productCreate/' in x for x in requests)==2
        modal().get_by_role('button',name='Fechar',exact=True).click()
        page.get_by_label('Consulta',exact=True).select_option('getCollections');btn.click();expect(page.get_by_text('Coleção sintética',exact=False)).to_be_visible()
        page.get_by_label('Consulta',exact=True).select_option('getCatalog');number=page.get_by_label('Número ou JID (opcional)');number.fill('5511777777777');btn.click()
        alert=page.locator('section.panel-card').filter(has=page.get_by_role('heading',name='Catálogo comercial do WhatsApp')).get_by_role('alert');expect(alert).to_contain_text('IQ 403');expect(alert).not_to_contain_text('SECRET_MUST_NOT_APPEAR')
        expect(page.get_by_text('O WhatsApp confirmou uma página sem produtos.')).not_to_be_visible()
        number.fill('5511666666666');btn.click();expect(page.get_by_text('O WhatsApp confirmou uma página sem produtos.')).to_be_visible()
        # Switch through the real instance list; previous data cannot survive navigation.
        page.evaluate("()=>{history.pushState({},'', '/manager/instancias');window.dispatchEvent(new PopStateEvent('popstate'))}")
        expect(page.get_by_role('heading',name='Instâncias',exact=True)).to_be_visible();select('catalog-two');btn.click()
        expect(page.get_by_text('5511888888888-first',exact=False)).to_be_visible();expect(page.get_by_text('5511999999999-first',exact=False)).not_to_be_visible()
        for width,height in [(1440,900),(1024,560),(390,844)]:
            page.set_viewport_size({'width':width,'height':height});page.get_by_role('heading',name='Catálogo comercial do WhatsApp').scroll_into_view_if_needed()
            metrics=page.evaluate('''()=>({width:innerWidth,document:document.documentElement.scrollWidth,over:[...document.querySelectorAll('body *')].map(e=>({tag:e.tagName,cls:typeof e.className==='string'?e.className:'',right:Math.round(e.getBoundingClientRect().right),width:e.clientWidth,scroll:e.scrollWidth})).filter(x=>x.right>innerWidth+3).slice(0,30)})''')
            assert metrics['document']<=width+2,metrics
            if os.getenv('CATALOG_SCREENSHOTS'):
                out=pathlib.Path(os.environ['CATALOG_SCREENSHOTS']);out.mkdir(parents=True,exist_ok=True);page.screenshot(path=str(out/f'catalog-{width}.png'),full_page=True)
            page.get_by_role('button',name='Novo produto',exact=True).click()
            expect(modal().get_by_role('button',name='Novo produto',exact=True)).to_be_visible()
            modal_metrics=modal().evaluate('e=>({width:e.scrollWidth,client:e.clientWidth,rect:e.getBoundingClientRect().toJSON(),viewport:innerWidth})')
            assert modal_metrics['width']<=modal_metrics['client']+2 and modal_metrics['rect']['right']<=width+2,modal_metrics
            if os.getenv('CATALOG_SCREENSHOTS'):
                page.screenshot(path=str(out/f'catalog-mutation-{width}.png'))
            modal().get_by_role('button',name='Voltar',exact=True).click()
        assert not errors,errors
        browser.close()
        print('CHROMIUM_APP_CATALOG_NATIVE_REST_IQ_CRUD_CONFIRMATION_UNKNOWN_NO_REPLAY_CURSOR_COLLECTIONS_ERRORS_AUTH_RESPONSIVE_PASSED')
finally:
    pathlib.Path(str(path)+'.stop').touch()
    try: code=process.wait(timeout=8)
    except subprocess.TimeoutExpired:process.terminate();process.wait(timeout=8);code=1
    root.cleanup()
    if code:raise RuntimeError('synthetic fixture failed')

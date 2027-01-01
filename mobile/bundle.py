"""Collect just the public Gate and ALAS build artifacts. No keys, database or device files."""
import json
import os
from pathlib import Path
import re
import sys
import zipfile

ROOT = Path(__file__).resolve().parent
GATE = Path(os.getenv("GATE_UI_DIST", ROOT.parent / 'server/internal/web/dist')).resolve()
ALAS = Path(os.getenv("ALAS_UI_DIST", ROOT.parent.parent / 'Alas/frontend/dist')).resolve()
MIME = {'.js':'text/javascript','.mjs':'text/javascript','.css':'text/css','.json':'application/json',
        '.webp':'image/webp','.svg':'image/svg+xml','.jpg':'image/jpeg','.jpeg':'image/jpeg',
        '.png':'image/png','.gif':'image/gif','.woff2':'font/woff2','.woff':'font/woff',
        '.otf':'font/otf','.ttf':'font/ttf','.ico':'image/x-icon','.wasm':'application/wasm'}
PAGES = '/ /mirror /login /gate/ /admin /devices /users /quality /site /mirror-admin /alas /security /logs /push'.split()


def collect(output):
    entry=json.loads((GATE/'manifest.json').read_text('utf-8'))['src/main.ts']
    gate_entry='/static/'+entry['file']
    if 'RedawnClient' not in (GATE/entry['file']).read_text('utf-8'):
        raise SystemExit('Rebuild frontend with the ReDawn client support first.')
    index=(ALAS/'index.html').read_text('utf-8')
    def urls(kind):
        return re.findall(r'(?:src|href)="\./(assets/[a-zA-Z0-9_.-]+\.'+kind+r')"',index)
    scripts=[f for f in urls('js') if f.startswith('assets/index-')]
    if len(scripts)!=1 or not urls('css'): raise ValueError('invalid ReDawnUI entry')
    prefix='/alas/embed/proxy/'
    def styles(files):
        return '\n'.join('<link rel="stylesheet" href="'+f+'">' for f in files)
    head='''<!doctype html><html lang="zh-CN" data-motion-strength="strong"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<meta name="referrer" content="no-referrer"><meta name="theme-color" content="#101e2c">'''
    main=head+'''<meta name="csrf-token" content=""><title>ReDawn Gate</title>
<link rel="icon" href="/favicon.ico">'''+styles('/static/'+s for s in entry['css'])+'''
<script src="/__rd/options.js"></script><script defer src="/__rd/start.js"></script>
</head><body><div id="app"><div class="empty">正在连接 Gate…</div></div></body></html>'''
    panel=head+'<title>ALAS++</title>'+styles(prefix+s for s in urls('css'))+'''
<script defer src="/__rd/panel.js"></script></head>
<body><div id="root" data-local-panel>正在连接 ALAS…</div></body></html>'''
    def text(path): return (ROOT/path).read_text('utf-8')
    boot=text('app/assets/compat.js')+';\n'+text('app/assets/media.js')+'(!!window.__rdForceRelay,false);\n'
    boot+=text('ui/start.js').replace('__GATE_ENTRY__',gate_entry)
    keys=set()
    routes=[]
    with zipfile.ZipFile(output,'w',compression=zipfile.ZIP_DEFLATED,compresslevel=5) as z:
        def add(paths,mime,data):
            name='files/'+str(len(routes))
            z.writestr(name,data)
            for path in paths:
                if not path.startswith('/') or path in keys or re.search(r'[%\\?#\t\r\n]|(?:^|/)\.\.?(/|$)',path):
                    raise ValueError('unsafe asset path: '+path)
                keys.add(path)
                routes.append('\t'.join((name,mime,path)))
        add(PAGES,'text/html',main)
        add(['/__rd/start.js'],'text/javascript',boot)
        add(['/__rd/panel.js'],'text/javascript',text('ui/panel.js').replace('__ALAS_ENTRY__',prefix+scripts[0]))
        add(['/__rd/bridge.js'],'text/javascript',text('../server/internal/api/native/redawn-embed.js'))
        add([prefix+'client.html'],'text/html',panel)
        add(['/favicon.ico'],'image/svg+xml',re.search(r'const Favicon = .(<svg.*</svg>)',text('../server/internal/web/pages.go'))[1])
        for folder,base in [(GATE,'/static/'),(ALAS,prefix)]:
            for f in sorted(folder.rglob('*')):
                if not f.is_file() or f.suffix.lower() not in MIME: continue
                rel=f.relative_to(folder)
                if not f.resolve().is_relative_to(folder) or any(v.startswith('.') for v in rel.parts):
                    raise ValueError('unexpected path')
                if folder==GATE:
                    if rel.parts[0]!='assets': continue
                elif len(rel.parts)>1:
                    if rel.parts[0] not in ('assets','ship-cards','setup-illustrations'): continue
                elif not f.suffix.lower() in ('.svg','.webp','.png','.woff2'): continue
                add([base+rel.as_posix()],MIME[f.suffix.lower()],f.read_bytes())
        if gate_entry not in keys or prefix+scripts[0] not in keys: raise ValueError('missing entry')
        # ALAS statistics uses public URL aliases rather than the artwork's file names.
        # Only the packaged presentation files are mapped, never API responses or personal media.
        assets=ALAS.parent.parent/'assets'
        art=assets/'redawn_stats/inventory_artwork'
        display=assets/'redawn_statistics_display'
        manifest=json.loads((art/'sources.json').read_text('utf-8'))
        rows=[(art,e.get('inventoryIcon'),e) for e in manifest['files']]
        for group in ('statistics','resources'):
            rows.extend((art,e.get('icon'),e) for e in manifest[group])
        rows.extend((display,e.get('icon'),e) for e in json.loads((display/'manifest.json').read_text('utf-8'))['items'])
        by_url={}
        for folder,icon,row in rows:
            if not icon or not re.fullmatch(r'assets/(redawn_stats|redawn_statistics_display)/[^\\?#%]+[.](png|webp|jpg|jpeg)',icon):
                continue
            f=folder/row['path']
            if f.resolve().parent!=folder.resolve() or f.suffix not in ('.png','.webp','.jpg','.jpeg'):
                raise ValueError('invalid artwork')
            by_url[prefix+'api/v1/statistics/icons/'+icon]=f
        groups={}
        for url,f in by_url.items():
            groups.setdefault(f,[]).append(url)
        for f,urls in groups.items():
            add(urls,MIME[f.suffix],f.read_bytes())
        for f,license_path in [(GATE/'licenses.txt','Gate-dependencies.txt'),(ROOT.parent/'LICENSE','Gate-LICENSE'),
                               (ROOT.parent/'THIRD_PARTY.md','Gate-THIRD_PARTY.md'),
                               (GATE/'assets/LUCIDE_LICENSE','Lucide.txt')]:
            z.write(f,'licenses/'+license_path)
        for f in (ALAS/'licenses').iterdir():
            if f.name in ('GPL-3.0.txt','JetBrainsMono-OFL.txt','THIRD_PARTY.md'):
                z.write(f,'licenses/ALAS-'+f.name)
        z.writestr('routes.tsv','\n'.join(routes)+'\n')
    print('Local UI:',len(routes),'routes,',output.stat().st_size,'bytes')


if __name__=='__main__':
    collect(Path(sys.argv[1]))

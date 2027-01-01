"""Exercise the exact archive shared by Android and Windows."""
import os, pathlib, tempfile, zipfile, subprocess, sys

root = pathlib.Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory() as folder:
    bundle = pathlib.Path(folder) / 'ui.zip'
    subprocess.run([sys.executable, root/'bundle.py', bundle], check=True)
    with zipfile.ZipFile(bundle) as z:
        table = [row.split('\t') for row in z.read('routes.tsv').decode().splitlines()]
        index = {path:(mime, z.read(name)) for name,mime,path in table}
        assert len(index)==len(table)
        assert index['/mirror']==index['/login']==index['/admin']
        assert index['/mirror'][0]=='text/html'
        assert b'/__rd/start.js' in index['/mirror'][1]
        assert b'/api/access-status?client=1' in index['/__rd/start.js'][1]
        assert b'/api/auth/login' in b''.join(data for url,(_,data) in index.items() if url.startswith('/static/assets/Login'))
        assert b'data-local-panel' in index['/alas/embed/proxy/client.html'][1]
        assert b'__REDawnGate' in index['/__rd/bridge.js'][1]
        assert b'application/json' in index['/__rd/panel.js'][1]
        assert b'assets/index-' in index['/__rd/panel.js'][1]
        assert sum(name.endswith('.webp') for name in index)>1100
        assert '/alas/embed/proxy/ship-cards/portraits/manifest.json' in index
        icons='/alas/embed/proxy/api/v1/statistics/icons/assets/'
        for key in ('Oil','Coin','Gem','Cube','Pt','Core','Chip'):
            url=icons+'redawn_stats/resource_items/'+key+'.png'
            assert index[url][0].startswith('image/')
        assert not any('/../' in name or '?' in name or ('/api/' in name and not name.startswith(icons)) or name.startswith('/ws/') for name in index)
        assert not any(name.endswith(('.map','.key','.p12','.env','.db')) for name in z.namelist())
        assert index.get('/alas/embed/proxy/') is None
        assert index.get('/alas/embed/') is None
        assert len(index)>1200
        print(len(index),'local route checks passed')

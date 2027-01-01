"""Build a self-contained ReDawn Gate APK using Android SDK 36 and JDK 17."""
import json
import os
import pathlib
import secrets
import shutil
import subprocess
import tempfile
import zipfile
from bundle import collect

P = pathlib.Path
ROOT = P(__file__).resolve().parent
APP = ROOT / 'app'
BT = P(os.environ['ANDROID_HOME']) / 'build-tools' / '36.0.0'
JAR = P(os.environ['ANDROID_HOME']) / 'platforms' / 'android-36' / 'android.jar'
JAVA = P(os.environ['JAVA_HOME']) / 'bin'
EXE = '.exe' if os.name == 'nt' else ''
OUTPUT = P(os.environ.get('GATE_BUILD', ROOT / 'build')).resolve()
SIGN = P(os.environ.get('GATE_SIGN_DIR', OUTPUT / 'signing')).resolve()


def run(*cmd):
    subprocess.run([str(c) for c in cmd], check=True)


def build(tmp):
    for name in ('classes', 'dex', 'gen'):
        (tmp / name).mkdir()
    aapt = BT / ('aapt2' + EXE)
    run(aapt, 'compile', '--dir', APP/'res', '-o', tmp/'res.zip')
    run(aapt, 'link', '-I', JAR, '--manifest', APP/'AndroidManifest.xml', '-A', APP/'assets',
        '-o', tmp/'base.apk', tmp/'res.zip', '--java', tmp/'gen',
        '--min-sdk-version', '28', '--target-sdk-version', '36',
        '--version-code', '1', '--version-name', '1.0.0')
    lan = json.dumps(os.environ.get('GATE_DEFAULT_LAN', ''))
    relay = json.dumps(os.environ.get('GATE_DEFAULT_RELAY', ''))
    if lan == relay == '""':
        raise SystemExit('Set GATE_DEFAULT_RELAY or GATE_DEFAULT_LAN to a Gate origin before packaging.')
    (tmp/'gen'/'Preset.java').write_text(
        'package io.redawn.gate;\nfinal class Preset { static final String LAN = '+lan+', RELAY = '+relay+'; }\n',
        encoding='utf-8')
    run(JAVA/('javac'+EXE), '-J-Duser.language=en', '-encoding', 'UTF-8', '--release', '11',
        '-cp', JAR, '-d',tmp/'classes', *sorted((APP/'src').rglob('*.java')), *sorted((tmp/'gen').rglob('*.java')))
    run(JAVA/('java'+EXE), '-cp', BT/'lib'/'d8.jar','com.android.tools.r8.D8','--release',
        '--lib', JAR, '--min-api','28','--output',tmp/'dex', *sorted((tmp/'classes').rglob('*.class')))
    with zipfile.ZipFile(tmp/'base.apk','a',compression=zipfile.ZIP_DEFLATED) as z:
        z.write(tmp/'dex'/'classes.dex','classes.dex')
        ui = P(os.environ['GATE_UI_PACK']) if 'GATE_UI_PACK' in os.environ else tmp/'ui.zip'
        if ui == tmp/'ui.zip':
            collect(ui)
        with zipfile.ZipFile(ui) as local:
            for name in local.namelist():
                if name == 'routes.tsv' or name.startswith(('files/','licenses/')):
                    z.writestr('assets/ui/'+name,local.read(name))
    run(BT/('zipalign'+EXE),'-f','4',tmp/'base.apk',tmp/'aligned.apk')
    SIGN.mkdir(mode=0o700, parents=True, exist_ok=True)
    key, pw = SIGN/'redawn-gate.p12', SIGN/'local.pass'
    if not key.exists():
        if not pw.exists():
            with pw.open('x', encoding='ascii') as f:
                f.write(secrets.token_hex(32))
            pw.chmod(0o600)
        run(JAVA/('keytool'+EXE), '-genkeypair', '-keystore', key, '-storetype','PKCS12',
            '-storepass:file',pw, '-alias','gate','-keyalg','RSA','-keysize','3072',
            '-validity','12000','-dname','CN=ReDawn Gate Local')
        key.chmod(0o600)
    sign = [JAVA/('java'+EXE), '-jar',BT/'lib'/'apksigner.jar']
    run(*sign,'sign','--ks',key,'--ks-pass','file:'+str(pw),'--v1-signing-enabled','false',
        '--v4-signing-enabled','false','--out',tmp/'app.apk',tmp/'aligned.apk')
    run(*sign,'verify','--verbose',tmp/'app.apk')
    run(BT/('zipalign'+EXE),'-c','4',tmp/'app.apk')
    target = OUTPUT / 'ReDawnGate-1.0.0.apk'
    os.replace(tmp/'app.apk',target)
    print(target, target.stat().st_size, 'bytes')


if __name__ == '__main__':
    OUTPUT.mkdir(exist_ok=True,parents=True)
    with tempfile.TemporaryDirectory(prefix='build-',dir=OUTPUT) as d:
        build(P(d))

"""Portable local encoder check. Only generates testsrc2; never touches a device."""
import argparse
import json
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile
import time

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--ffmpeg',default='ffmpeg')
    parser.add_argument('--frames',type=int,default=300)
    parser.add_argument('--output',type=Path,default=Path('codec-check.json'))
    args=parser.parse_args()
    if not 30<=args.frames<=1800:parser.error('frames must be 30..1800')
    executable=shutil.which(args.ffmpeg)
    if not executable:parser.error('FFmpeg was not found')
    executable=str(Path(executable).resolve())
    result={'system':platform.platform(),'machine':platform.machine(),'processor':platform.processor(),
            'width':1280,'height':720,'source_fps':30,'frames':args.frames,'threads':2,
            'target_bps':2000000,'note':'Synthetic single-run throughput, not Gate FPS, equivalent visual quality or hardware performance.',
            'ffmpeg':subprocess.check_output([executable,'-version'],text=True).splitlines()[0],'codecs':{}}
    with tempfile.TemporaryDirectory(prefix='gate-codecs-') as folder:
        for codec,encoder in [('h264','libx264'),('vp8','libvpx'),('vp9','libvpx-vp9')]:
            path=Path(folder)/(codec+('.h264' if codec=='h264' else '.ivf'))
            command=[executable,'-hide_banner','-loglevel','error','-f','lavfi','-i','testsrc2=size=1280x720:rate=30',
                     '-frames:v',str(args.frames),'-an','-threads','2','-c:v',encoder,'-b:v','2000000','-g','15']
            if codec=='h264':command+=['-preset','ultrafast','-tune','zerolatency','-bf','0']
            else:command+=['-deadline','realtime','-cpu-used','8','-lag-in-frames','0','-auto-alt-ref','0','-error-resilient','1']
            if codec=='vp9':command+=['-row-mt','1']
            command+=['-f','h264' if codec=='h264' else 'ivf',str(path)]
            try:
                start=time.perf_counter();subprocess.run(command,check=True,capture_output=True,timeout=300)
                encode=time.perf_counter()-start
                start=time.perf_counter()
                decoded=subprocess.run([executable,'-hide_banner','-loglevel','error','-threads','2','-i',str(path),
                    '-an','-progress','pipe:1','-f','null','-'],check=True,capture_output=True,text=True,timeout=300)
                decode=time.perf_counter()-start
                counts=[int(line[6:]) for line in decoded.stdout.splitlines() if line.startswith('frame=')]
                if not counts or counts[-1]!=args.frames:raise ValueError('decoded frame count mismatch')
                result['codecs'][codec]={'ok':True,'encode_fps':round(args.frames/encode,2),'decode_fps':round(args.frames/decode,2),
                    'decoded_frames':counts[-1],'bytes':path.stat().st_size,'actual_mbps':round(path.stat().st_size*8/(args.frames/30)/1e6,3)}
            except (subprocess.SubprocessError,ValueError) as error:
                result['codecs'][codec]={'ok':False,'error':str(error)}
    args.output.write_text(json.dumps(result,ensure_ascii=False,indent=2)+chr(10),encoding='utf-8')
    print(json.dumps(result,ensure_ascii=True,indent=2))
    return 0 if all(c['ok'] for c in result['codecs'].values()) else 1

if __name__=='__main__':raise SystemExit(main())

import json, os, socket, subprocess, sys, threading
from pathlib import Path
cfg=json.loads(sys.argv[1])
base=Path('.agentflow') / 'dev-services'
base.mkdir(parents=True,exist_ok=True)
name=cfg['name']
log=(base/(name+'.log')).absolute()
state=(base/(name+'.json')).absolute()
def report(status):
    tmp=state.with_suffix('.new')
    tmp.write_text(json.dumps(dict(status=status)))
    tmp.replace(state)
report('installing')
port=cfg['port']
home=(base/'home').absolute()
home.mkdir(exist_ok=True)
os.chdir(cfg['dir'])
env=dict(os.environ, HOME=str(home), BROWSER='none', ESLINT='none', DISABLE_V8_COMPILE_CACHE='1',
         NODE_OPTIONS='--max-old-space-size=4096 --openssl-legacy-provider',
         LF_STATE=str(state), LF_PORT=str(port))
def execute(args,limit):
    p=subprocess.Popen(args,env=env,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
    def drain():
        for line in iter(p.stdout.readline,b''):
            if output.tell()>256*1024:
                output.seek(0)
                output.truncate()
            output.write(line[:8192])
            if not port and b'compiled successfully' in line.lower(): report('ready')
    t=threading.Thread(target=drain,daemon=True)
    t.start()
    try:
        rc=p.wait(timeout=limit)
        t.join(2)
        if rc: raise RuntimeError('process exited '+str(rc))
    except subprocess.TimeoutExpired:
        p.terminate()
        raise RuntimeError('timeout')
with log.absolute().open('wb',buffering=0) as output:
    try:
        if port:
            with socket.socket() as sock:
                sock.bind(('127.0.0.1',port))
        if not Path('node_modules/.bin/'+('webpack' if port else 'taro')).exists() or (port and '@lie-xyh/integral-page-sdk' in json.loads(Path('package.json').read_text()).get('dependencies',{}) and not Path('node_modules/@lie-xyh/integral-page-sdk/package.json').exists()):
            execute(['npm','install','--no-audit','--no-fund','--legacy-peer-deps','--package-lock=false'],cfg['timeout'])
        report('building')
        if port:
            execute(['node','-e',sys.argv[2]],None)
        else:
            execute(['npm','run','dev:weapp'],None)
    except Exception as e:
        output.write(str(e).encode())
        report('error')
        raise

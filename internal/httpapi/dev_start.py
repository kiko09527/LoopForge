import json, os, re, socket, subprocess, sys, threading, time
from pathlib import Path
cfg=json.loads(sys.argv[1])
base=Path('.agentflow') / 'dev-services'
base.mkdir(parents=True,exist_ok=True)
name=cfg['name']
log=(base/(name+'.log')).absolute()
state=(base/(name+'.json')).absolute()
def report(status):
    tmp=state.with_suffix('.new')
    tmp.write_text(json.dumps(dict(status=status, hash=str(time.time_ns()) if status=="ready" else "")))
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
            if not port and not limit:
                text=re.sub(rb"\x1b\[[0-9;]*[a-zA-Z]", b"", line).lower()
                if b'compiled with errors' in text or b'failed to compile' in text:
                    report('error')
                elif b'compiling' in text or b'webpack building' in text:
                    report('building')
                elif (b'compiled successfully' in text or b'compiled with warnings' in text or b'watching...' in text) and Path('dist/weapp/app.json').is_file() and Path('dist/weapp/app.js').is_file():
                    report('ready')
    t=threading.Thread(target=drain,daemon=True)
    t.start()
    try:
        if limit:
            start=time.monotonic()
            while p.poll() is None:
                elapsed=int(time.monotonic()-start)
                if elapsed>=limit: raise subprocess.TimeoutExpired(args,limit)
                try: p.wait(timeout=min(15,limit-elapsed))
                except subprocess.TimeoutExpired:
                    output.write(("依赖安装中，已用 %d 秒\n"%int(time.monotonic()-start)).encode())
        rc=p.wait()
        t.join(2)
        if rc: raise RuntimeError('process exited '+str(rc))
    except subprocess.TimeoutExpired:
        p.terminate()
        raise RuntimeError('依赖安装超时，请检查 npm 源和网络')
with log.absolute().open('wb',buffering=0) as output:
    try:
        if port:
            with socket.socket() as sock:
                # Match Node's restart behavior without sharing a live listener.
                sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                sock.bind(('127.0.0.1',port))
        # npm ignores the Yarn resolutions when package-lock is disabled.
        # Taro 3.6.15's progress plugin and resolver require the locked pair.
        pins=[]
        repair=False
        if not port and name=="benefit-app" and Path("yarn.lock").is_file():
            deps=json.loads(Path("package.json").read_text()).get("devDependencies",{})
            lock=Path("yarn.lock").read_text()
            if deps.get("@tarojs/cli")=="3.6.15" and deps.get("webpack")=="^5.88.2":
                for package,version in (("webpack","5.89.0"),("enhanced-resolve","5.15.0")):
                    if re.search(r"^"+re.escape(package)+r"@[^\n]+:\s+version \""+re.escape(version)+r'"',lock,re.M):
                        pins.append(package+"@"+version)
                        installed=Path("node_modules")/package/"package.json"
                        if not installed.is_file() or json.loads(installed.read_text()).get("version")!=version:
                            repair=True
        if repair or not Path('node_modules/.bin/'+('webpack' if port else 'taro')).exists() or (port and '@lie-xyh/integral-page-sdk' in json.loads(Path('package.json').read_text()).get('dependencies',{}) and not Path('node_modules/@lie-xyh/integral-page-sdk/package.json').exists()):
            registry=cfg.get("registry")
            args=["npm","install"]
            if pins:
                args.extend(["--no-save",*pins])
            project_registry=any(line.strip().partition("=")[0].strip()=="registry" for line in (Path(".npmrc").read_text().splitlines() if Path(".npmrc").is_file() else []))
            if registry and not project_registry:
                args.append("--registry="+registry)
            source="工程配置" if project_registry else ("平台配置" if registry else "npm 默认配置")
            output.write(("正在安装依赖，使用"+source+"，首次安装可能需要几分钟\n").encode())
            execute(args+['--prefer-offline','--no-audit','--no-fund','--legacy-peer-deps','--package-lock=false'],cfg['timeout'])
        report('building')
        if port:
            execute(['node','-e',sys.argv[2]],None)
        else:
            execute(['npm','run','dev:weapp'],None)
            # build.js can exit zero after its forked watcher crashes.
            raise RuntimeError('小程序编译监听已退出，请检查上方日志')
    except Exception as e:
        output.write(str(e).encode())
        report('error')
        raise

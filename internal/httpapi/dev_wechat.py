"""One disposable IDE per viewer. No repository checkout or host mounts."""
import base64, io, json, os, pathlib, subprocess, sys, tarfile, time
from PIL import Image
from pyzbar.pyzbar import decode, ZBarSymbol

def emit(event, image=None):
    data = {"event": event}
    if image:
        raw = image.read_bytes()
        if not 0 < len(raw) <= 512 * 1024:
            raise ValueError("invalid QR")
        data["image"] = base64.b64encode(raw).decode("ascii")
    print(json.dumps(data), flush=True)

def cli(*args):
    return subprocess.Popen(["wechat-devtools-cli", *args], stdin=subprocess.DEVNULL,
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

def receive(dest):
    size = int(sys.stdin.buffer.readline(24))
    if not 0 < size <= 160 * 1024 * 1024:
        raise ValueError("invalid size")
    with tarfile.open(fileobj=io.BytesIO(sys.stdin.buffer.read(size)), mode="r:") as tf:
        for item in tf:
            path = pathlib.PurePosixPath(item.name)
            if not item.isfile() or path.is_absolute() or ".." in path.parts:
                raise ValueError("unsafe path")
            target = dest / path
            target.parent.mkdir(parents=True, exist_ok=True)
            with target.open("xb") as out:
                out.write(tf.extractfile(item).read())

def main():
    root = pathlib.Path("/tmp/preview")
    root.mkdir(mode=0o700)
    os.chdir(root)
    # Enable CLI only inside the disposable profile. No port is published.
    profile = pathlib.Path.home() / ".config/wechat-devtools/app/Default"
    profile.mkdir(parents=True, exist_ok=True)
    (profile / ".ide-status").write_text("On")
    # The Linux port needs the interactive first-login window before the
    # CLI service comes up. Only send the QR crop from this fresh display.
    launcher = pathlib.Path("/usr/local/bin/wechat-devtools-cli").resolve().with_name("wechat-devtools")
    ide = subprocess.Popen([str(launcher), "--disable-gpu", "--enable-service-port",
                            "--ide-http-port", "32918"], stdin=subprocess.DEVNULL,
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    shown = False
    for _ in range(95):
        time.sleep(2)
        if ide.poll() is not None:
            raise RuntimeError("IDE closed")
        if shown and (profile / ".ide").is_file():
            check = subprocess.run(["wechat-devtools-cli", "islogin"], timeout=25,
                                   stdin=subprocess.DEVNULL, capture_output=True)
            if b'"login":true' in b''.join(check.stdout.split()):
                break
        if shown:
            continue
        frame = subprocess.run(["import", "-window", "root", "png:-"],
                               capture_output=True, timeout=6, stdin=subprocess.DEVNULL)
        if frame.returncode:
            continue
        with Image.open(io.BytesIO(frame.stdout)) as image:
            codes = decode(image, symbols=[ZBarSymbol.QRCODE])
            if len(codes) != 1:
                continue
            x, y, w, h = codes[0].rect
            if not (80 <= w <= 380 and 80 <= h <= 380):
                continue
            buf = io.BytesIO()
            image.crop((x-10, y-10, x+w+10, y+h+10)).save(buf, format="PNG")
            print(json.dumps({"event":"login", "image":base64.b64encode(buf.getvalue()).decode("ascii")}), flush=True)
            shown = True
    else:
        raise RuntimeError("login timeout")
    i = 0
    while True:
        emit("request")
        project = root / str(i)
        receive(project)
        i += 1
        qr = root / ("preview-%d.jpg" % i)
        result = cli("preview", "--project", str(project), "--qr-format", "image",
                     "--qr-output", str(qr)).wait(timeout=180)
        if result:
            raise RuntimeError("preview failed")
        emit("preview", qr)
        # Keep only the active project in the temporary filesystem.
        if i > 1:
            import shutil
            shutil.rmtree(root / str(i - 2), ignore_errors=True)

if __name__ == "__main__":
    main()

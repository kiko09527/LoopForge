"""One disposable IDE per viewer. No repository checkout or host mounts."""
import base64, io, json, os, pathlib, subprocess, sys, tarfile, time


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

def start_service():
    # The pinned Electron build ignores --enable-service-port on first run.
    # Use its Settings > Security switch in a private, fixed-size X display.
    import ctypes as c
    from PIL import Image
    from pyzbar.pyzbar import decode, ZBarSymbol

    launcher = pathlib.Path("/usr/local/bin/wechat-devtools-cli").resolve().with_name("wechat-devtools")
    profile = pathlib.Path.home() / ".config/wechat-devtools/app/Default"
    profile.mkdir(parents=True, exist_ok=True)
    ide = subprocess.Popen([str(launcher), "--disable-gpu", "--ide-http-port", "32918"],
                           stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    x = c.CDLL("libX11.so.6")
    test = c.CDLL("libXtst.so.6")
    x.XOpenDisplay.restype = c.c_void_p
    display = c.c_void_p(x.XOpenDisplay(None))
    if not display:
        return False

    def frame():
        shot = subprocess.run(["import", "-window", "root", "png:-"], capture_output=True,
                              timeout=6, check=True, stdin=subprocess.DEVNULL)
        return Image.open(io.BytesIO(shot.stdout)).convert("RGB")

    def click(px, py):
        test.XTestFakeMotionEvent(display, 0, px, py, 0)
        test.XTestFakeButtonEvent(display, 1, 1, 0)
        test.XTestFakeButtonEvent(display, 1, 0, 80)
        x.XSync(display, 0)
        time.sleep(1)

    for _ in range(35):
        time.sleep(1)
        if ide.poll() is not None:
            return False
        screen = frame()
        if screen.size != (1280, 1024):
            return False
        if len(decode(screen.crop((310, 260, 480, 500)), symbols=[ZBarSymbol.QRCODE])) == 1:
            break
    else:
        return False
    click(513, 182)
    if min(frame().getpixel((610, 200))) < 220:
        return False
    click(556, 208)
    time.sleep(2)
    click(364, 203)
    screen = frame()
    # Verify selected security tab and the white knob at the left (off).
    r, g, b = screen.getpixel((350, 198))
    if g < r + 70 or min(screen.getpixel((401, 281))) < 220:
        return False
    click(406, 281)
    x.XCloseDisplay(display)
    for _ in range(10):
        if (profile / ".ide").is_file():
            return login_state() is False
        time.sleep(1)
    return False


def login_state():
    result = subprocess.run(["wechat-devtools-cli", "islogin"], timeout=12,
                            stdin=subprocess.DEVNULL, capture_output=True)
    if not result.returncode:
        for line in result.stdout.splitlines():
            try:
                data = json.loads(line)
            except ValueError:
                continue
            if isinstance(data, dict) and isinstance(data.get("login"), bool):
                return data["login"]
    return None


def login(root):
    try:
        if not start_service():
            return False
    except (OSError, subprocess.SubprocessError, ImportError):
        return False
    code = root / "login.jpg"
    proc = cli("login", "--qr-format", "image", "--qr-output", str(code))
    try:
        for _ in range(60):
            time.sleep(.5)
            if code.is_file() and code.read_bytes().endswith((b"\xff\xd9", b"IEND\xaeB\x60\x82")):
                emit("login", code)
                break
            if proc.poll() is not None:
                return False
        else:
            return False
        deadline = time.monotonic() + 180
        while time.monotonic() < deadline:
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                pass
            if login_state() is True:
                return True
            if proc.poll() is not None:
                break
    except subprocess.TimeoutExpired:
        pass
    finally:
        code.unlink(missing_ok=True)
    emit("login_timeout")
    return None


def classify_error(output):
    # Never forward raw CLI output, as it can include per-user identifiers.
    message = output.decode("utf-8", errors="replace").lower()
    for kind, needles in (
        ("size", ("80051", "exceed max", "exceed the max", "too large", "包大小超过", "包体积超过", "超过限制")),
        ("permission", ("no permission", "not authorized", "无权限", "没有权限", "非项目成员", "不是该小程序的开发者")),
        ("network", ("econnreset", "etimedout", "eai_again", "enotfound", "网络错误", "网络请求失败")),
        ("project", ("invalid appid", "invalid project", "project.config.json 格式", "项目路径不存在", "不合法的appid")),
        ("compile", ("compile failed", "compilation failed", "syntaxerror", "编译失败", "编译错误")),
    ):
        if any(part in message for part in needles):
            return "preview_" + kind
    return "preview_error"


def preview(project, qr):
    try:
        result = subprocess.run(
            ["wechat-devtools-cli", "preview", "--project", str(project), "--qr-format", "image",
             "--qr-output", str(qr), "--lang", "zh"], stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=240)
    except subprocess.TimeoutExpired:
        emit("preview_timeout")
        return
    if result.returncode or not qr.is_file() or not qr.stat().st_size:
        emit(classify_error(result.stdout))
        return
    emit("preview", qr)
    qr.unlink(missing_ok=True)


def main():
    root = pathlib.Path("/tmp/preview")
    root.mkdir(mode=0o700)
    os.chdir(root)
    confirmed = login(root)
    if not confirmed:
        if confirmed is False:
            emit("unavailable")
        return
    i = 0
    while True:
        emit("request")
        project = root / str(i)
        receive(project)
        i += 1
        qr = root / ("preview-%d.jpg" % i)
        preview(project, qr)
        # The host waits for a new build hash before sending another archive.
        # Keep only the active project in the temporary filesystem.
        if i > 1:
            import shutil
            shutil.rmtree(root / str(i - 2), ignore_errors=True)

if __name__ == "__main__":
    main()

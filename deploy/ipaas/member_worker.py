"""Fixed member-python Docker deployment. No client-supplied Docker options or host paths."""
import base64
import fcntl
import io
import json
import re
import socket
import subprocess
import tarfile
import tempfile
import time
from pathlib import Path

CONFIG = Path("/etc/loopforge-member-python")
IMAGE = "member-python:local"
CONTAINER = "member-python-api-1"
LOCK = "/var/lib/loopforge-member-python/deploy.lock"
COMPOSE = ("compose", "--project-name", "member-python", "--env-file", str(CONFIG / "runtime.env"),
           "-f", str(CONFIG / "compose.yaml"), "up", "--no-build", "--no-deps", "-d", "api")


def unpack(data, directory):
    raw = base64.b64decode(data["source"], validate=True)
    if len(raw) > 16 << 20 or not re.fullmatch("[a-f0-9]{40}(?:[a-f0-9]{24})?", data["sha"]):
        raise ValueError()
    required = {"app/main.py", "requirements.txt"}
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as archive:
        if archive.pax_headers.get("comment") != data["sha"]:
            raise ValueError()
        for entry in archive:
            path = Path(entry.name)
            if (path.is_absolute() or ".." in path.parts or not path.parts
                    or (path.parts[0] != "app" and entry.name != "requirements.txt")):
                raise ValueError()
            if entry.isdir():
                continue
            if not entry.isfile() or entry.sparse is not None or not 0 <= entry.size <= len(raw):
                raise ValueError()
            target = directory / path
            target.parent.mkdir(parents=True, exist_ok=True)
            with target.open("xb") as dest:
                dest.write(archive.extractfile(entry).read())
            # Docker COPY preserves modes. The application runs as UID 10001.
            target.chmod(0o644)
            required.discard(entry.name)
    if required:
        raise ValueError()
    for entry in (directory / "app").rglob("*"):
        if entry.is_dir():
            entry.chmod(0o755)
    (directory / "app").chmod(0o755)


def docker(*args, timeout=15):
    return subprocess.run(["/usr/bin/docker", *args], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          timeout=timeout, check=True, text=True).stdout.strip()


def current():
    return docker("inspect", "-f", "{{.Image}} {{.State.Health.Status}}", CONTAINER).split()


def healthy(image, deadline):
    while time.monotonic() < deadline:
        try:
            if current() == [image, "healthy"]:
                return True
        except subprocess.CalledProcessError:
            pass
        time.sleep(2)
    return False


def release(data, directory):
    minutes = data["minutes"]
    if type(minutes) is not int or not 1 <= minutes <= 60:
        raise ValueError()
    deadline = time.monotonic() + minutes * 60
    old, status = current()
    if docker("image", "inspect", "-f", "{{.Id}}", IMAGE) != old:
        return False, "运行镜像与本机标签不一致，请核对"
    if data["check"]:
        docker("compose", "--env-file", str(CONFIG / "runtime.env"), "-f", str(CONFIG / "compose.yaml"),
               "config", "--quiet")
        return (CONFIG / "Dockerfile").is_file(), "Docker 预检"
    if status == "healthy" and docker("inspect", "-f", '{{index .Config.Labels "loopforge.sha"}}',
                                       CONTAINER) == data["sha"]:
        return True, "相同版本已健康运行，跳过"
    candidate = "member-python:lf-candidate"
    try:
        docker("build", "--quiet", "--label", "loopforge.sha=" + data["sha"], "-t", candidate,
               "-f", str(CONFIG / "Dockerfile"), str(directory), timeout=max(1, deadline-time.monotonic()))
        image = docker("image", "inspect", "-f", "{{.Id}}", candidate)
        if current()[0] != old or time.monotonic() >= deadline:
            return False, "构建超时或容器已变化，未切换"
    except subprocess.SubprocessError:
        return False, "Docker 构建失败或超时，未切换"
    try:
        docker("tag", old, "member-python:previous")
        docker("tag", image, IMAGE)
        docker(*COMPOSE, timeout=min(60, max(1, deadline-time.monotonic())))
        if healthy(image, deadline):
            return True, "部署成功，健康检查通过"
    except subprocess.SubprocessError:
        pass
    docker("tag", old, IMAGE)
    docker(*COMPOSE, timeout=45)
    if healthy(old, time.monotonic()+45):
        return False, "部署失败，已恢复旧版本"
    return False, "部署失败，旧版本健康状态未确认"


def handle(data):
    with open(LOCK, "a") as lock, tempfile.TemporaryDirectory() as tmp:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return False, "已有 member-python 发布运行中"
        directory = Path(tmp)
        unpack(data, directory)
        return release(data, directory)


if __name__ == "__main__":
    conn = socket.socket(fileno=0)
    conn.settimeout(15)
    try:
        success, label = handle(json.loads(conn.makefile("rb").readline(23 << 20)))
    except Exception:
        success, label = False, "Docker 执行异常，请核对容器与健康状态"
    conn.sendall(json.dumps(dict(success=success, label=label)).encode()+b"\n")

"""One trusted local socket per run. No shell, workspace imports or credentials in replies."""
import concurrent.futures
import hashlib
import importlib.util
import json
import os
import re
import socket
import sqlite3
import threading
import time
from pathlib import Path
from urllib.parse import quote

INTERVAL = 20
LIMIT = 720
LOCAL = "member-python"
LOCAL_SOCKET = "/run/loopforge-member-python.sock"


def docker_call(item, minutes, check=False):
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(15 if check else minutes * 60 + 120)
        conn.connect(LOCAL_SOCKET)
        data = dict(sha=item["SHA"], source=item["Source"], minutes=minutes, check=check)
        conn.sendall((json.dumps(data) + "\n").encode())
        return json.loads(conn.makefile("rb").readline(4096))


def docker_job(journal, job, item, progress, minutes):
    rid, _, action, _, status, elapsed = job
    if action == "success":
        return "已成功，跳过", None, status, elapsed, True
    start = time.monotonic()
    progress("member-python · 本机 Docker 构建和健康检查")
    try:
        reply = docker_call(item, minutes)
        ok, label = reply["success"], reply["label"]
        state = "success" if ok else "failed"
    except Exception:
        state, ok, label = "unknown", False, "Docker 结果未确认，请核对容器状态"
    elapsed = int(time.monotonic() - start)
    journal.save(rid, state, None, None, elapsed)
    progress(f"member-python · {label}")
    return label, None, None, elapsed, ok


def load_client(path):
    spec = importlib.util.spec_from_file_location("ipaas_client", path)
    client = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(client)
    return client


def catalog_url(url):
    url = url.strip().rstrip("/")
    return url[:-4] if url.endswith(".git") else url


def link_issue(request, catalog, client, config):
    link = request["Link"]
    if not link["issueId"] or not link["projectId"]:
        raise ValueError()
    service = link.get("service")
    if service:
        keyword = link["keyword"]
        if (service == LOCAL or not re.fullmatch(r"[\w.-]+", service, re.ASCII)
                or not any(catalog_url(x["url"]) == catalog_url(request["URL"]) and x["name"] == service for x in catalog)
                or not re.fullmatch("[A-Za-z0-9]+", keyword)
                or request["Base"] != "master" or type(link["taskId"]) is not int or link["taskId"] <= 0):
            raise ValueError()
        path = "/v2/" + quote(service) + "/branch"
        body = dict(category="Feature", keyword=keyword, tasks=[link["taskId"]], base="master")
    else:
        path = "/task/task"
        body = {k: config[k] for k in ("category","priority","teamid","director","relater","developer","tester")}
        body["title"] = request["Title"].strip()
        if not body["title"]:
            raise ValueError()
    try:
        client.configure()
    except Exception:
        return {"Error": "iPaaS 登录失败，尚未创建", "Rejected": True}
    try:
        data = client.request(path, body)
        if isinstance(data, dict):
            ident = client.field(data, "ID", "id", "taskid", "taskId")
        else:
            ident = data
        result = {"ID": client.number(ident)}
        if service:
            result["Branch"] = data["name"]
        return result
    except Exception as exc:
        status = getattr(exc, "business_status", None)
        if status is not None:
            return {"Error": f"iPaaS 拒绝创建 ({status})，请核对任务和分支参数", "Rejected": True}
        return {"Error": "iPaaS 返回结果未确认，请核对记录，勿重复创建"}


def targets(request, catalog):
    names = {catalog_url(row["url"]): row["name"] for row in catalog}
    rows = {}
    if not all(request.get(k) for k in ("Project", "Issue", "Run", "Node", "Actor", "Attempt")):
        raise ValueError()
    if not 1 <= len(request["Targets"]) <= 20:
        raise ValueError()
    for item in request["Targets"]:
        name = names[catalog_url(item["URL"])]
        branch = item["Branch"]
        if (not re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.-]*", name)
                or name != catalog_url(item["URL"]).split("/")[-1]
                or name in rows or branch in ("master", "main")
                or not re.fullmatch(r"[\w][\w./+-]{0,239}", branch)
                or ".." in branch or not re.fullmatch(r"[a-f0-9]{40}(?:[a-f0-9]{24})?", item["SHA"])):
            raise ValueError()
        rows[name] = item
    return rows


class Journal:
    """Commit the intent before any POST. An unknown POST outcome blocks replay."""
    def __init__(self, path):
        self.db = sqlite3.connect(path, timeout=10, check_same_thread=False)
        self.lock = threading.Lock()
        self.db.execute("""CREATE TABLE IF NOT EXISTS history(
            id INTEGER PRIMARY KEY, key TEXT, stamp INTEGER, actor INTEGER,
            project TEXT, issue TEXT, run TEXT, node TEXT, attempt INTEGER,
            service TEXT, branch TEXT, sha TEXT, app INTEGER, pid INTEGER,
            result TEXT, status INTEGER, elapsed INTEGER)""")
        self.db.execute("CREATE INDEX IF NOT EXISTS history_key ON history(key,id)")

    def reserve(self, req, rows, plan):
        jobs = []
        with self.db:
            self.db.execute("BEGIN IMMEDIATE")
            for body in plan:
                name = body["name"]
                item = rows[name]
                key = hashlib.sha256(json.dumps([req["Project"], req["Issue"], req["Run"],
                                                  name, item["Branch"], item["SHA"]]).encode()).hexdigest()
                prior = self.db.execute("SELECT result,pid,status,elapsed FROM history WHERE key=? ORDER BY id DESC LIMIT 1",
                                        (key,)).fetchone()
                action, pid, status, elapsed = prior or ("new", None, None, 0)
                if action == "failed":
                    action, pid, status, elapsed = "new", None, None, 0
                if action in ("pending", "unknown"):
                    raise RuntimeError("存在进行中或提交结果未知的流水线，请先核对平台记录")
                row = self.db.execute("INSERT INTO history VALUES(NULL,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                    (key, int(time.time()), req["Actor"], req["Project"], req["Issue"], req["Run"],
                     req["Node"], req["Attempt"], name, item["Branch"], item["SHA"], body["appid"],
                     pid, "success" if action == "success" else "pending", status, elapsed))
                jobs.append((row.lastrowid, body, action, pid, status, elapsed))
        return jobs

    def save(self, rid, result, pid, status, elapsed):
        with self.lock, self.db:
            self.db.execute("UPDATE history SET result=?,pid=?,status=?,elapsed=? WHERE id=?",
                            (result, pid, status, elapsed, rid))


def execute(client, journal, job, progress, clock=time.monotonic, sleep=time.sleep,
            interval=INTERVAL, limit=LIMIT):
    rid, body, action, pid, status, elapsed = job
    name = body["name"]
    if action == "success":
        return "已成功，跳过", pid, status, elapsed, True
    if action == "new":
        try:
            response = client.request("/publish/publish/" + quote(name), body)
            pid = client.number(client.field(response, "id", "ID", "pipelineId", "pipelineid")
                                if isinstance(response, dict) else response)
        except Exception:
            journal.save(rid, "unknown", None, None, 0)
            return "发布未确认，请核对平台记录", None, None, 0, False
    start = clock()
    journal.save(rid, "tracking", pid, status, 0)
    progress(f"{name} · 跟踪流水线 {pid}")
    result = "tracking"
    offset = min(interval, limit)
    while True:
        sleep(max(0, start + offset - clock()))
        final = offset == limit
        try:
            status = client.detail(pid, 5 if final else min(15, limit - offset))
        except Exception:
            progress(f"{name} · 流水线 {pid} 查询异常")
            if final:
                break
        else:
            progress(f"{name} · 流水线 {pid} · 状态 {status} · {offset} 秒")
            if status == 4:
                result = "success"
                break
            if final:
                result = "failed"
                break
        offset = min(limit, max(offset + interval, (int(clock()-start)//interval + 1)*interval))
    elapsed = int(clock() - start)
    journal.save(rid, result, pid, status, elapsed)
    label = {"success": "成功", "failed": f"失败（{limit//60} 分钟未成功）",
             "tracking": "失败（查询异常，重跑续查原流水线）"}[result]
    progress(f"{name} · {label}")
    return label, pid, status, elapsed, result == "success"


def batch(req, catalog, client, journal, progress):
    interval = req.get("IntervalSeconds", INTERVAL)
    minutes = req.get("TimeoutMinutes", LIMIT // 60)
    if (type(interval) is not int or type(minutes) is not int
            or not 5 <= interval <= 300 or not 1 <= minutes <= 60 or interval > minutes * 60):
        raise ValueError("invalid polling settings")
    rows = targets(req, catalog)
    remote = [name for name in rows if name != LOCAL]
    plan = []
    if LOCAL in rows:
        try:
            ready = docker_call(rows[LOCAL], minutes, check=True)["success"]
        except (KeyError, OSError, ValueError):
            ready = False
        if not ready:
            return {"Success": False, "Report": "member-python 本机 Docker 预检失败，未发布"}
    if remote:
        client = client or load_client(os.environ["IPAAS_CLIENT"])
        client.configure()
        plan = client.plan([name + "=" + rows[name]["Branch"] for name in remote])
        if ([p["name"] for p in plan] != remote
                or any(p["envid"] != 0 or p["canary"] != 0 or p["deploybranch"] != rows[p["name"]]["Branch"]
                       for p in plan)):
            raise ValueError()
    if LOCAL in rows:
        plan.append(dict(name=LOCAL, appid=None, deploybranch=rows[LOCAL]["Branch"]))
    jobs = journal.reserve(req, rows, plan)
    progress(f"预检通过 · {len(jobs)} 个工程 · 并行部署至测试环境")
    lines, results = [], []
    count = 0
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(jobs)) as pool:
        futures = [pool.submit(docker_job, journal, job, rows[LOCAL], progress, minutes)
                   if job[1]["name"] == LOCAL else
                   pool.submit(execute, client, journal, job, progress, interval=interval, limit=minutes*60)
                   for job in jobs]
        for job, future in zip(jobs, futures):
            body = job[1]
            name = body["name"]
            try:
                label, pid, status, elapsed, ok = future.result()
            except Exception:
                label, pid, status, elapsed, ok = "执行异常，核对记录", None, None, 0, False
            count += int(ok)
            results.append(dict(name=name, branch=body["deploybranch"], sha=rows[name]["SHA"],
                                method="docker" if name == LOCAL else "ipaas",
                                appId=body["appid"], pipelineId=pid, status=status,
                                elapsedSeconds=elapsed, success=ok, label=label))
            if name == LOCAL:
                lines.append(f"- **{name}** · 本机 Docker · `{body['deploybranch']}` · "
                             f"`{rows[name]['SHA']}` · {label} · {elapsed} 秒")
                continue
            log = f"[流水线 {pid}]({client.BASE}/appcenter/log?id={pid})" if pid else "无流水线编号"
            lines.append(f"- **{name}** · 应用 {body['appid']} · `{body['deploybranch']}` · "
                         f"`{rows[name]['SHA']}` · {label} · {elapsed} 秒 · 状态 {status if status is not None else '未知'} · {log}")
    return {"Results": results, "Success": count == len(jobs),
            "Report": f"成功 {count} 个，失败或未确认 {len(jobs)-count} 个\n\n" + "\n".join(lines)}


def main():
    conn = socket.socket(fileno=0)
    lock = threading.Lock()

    def send(data):
        with lock:
            try:
                conn.sendall((json.dumps(data) + "\n").encode())
            except OSError:
                pass  # Keep recording accepted pipelines if the caller disconnects.

    conn.settimeout(10)
    try:
        request = json.loads(conn.makefile("rb").readline(23 << 20))
        catalog = json.loads(Path(os.environ["LOOPFORGE_REPOSITORY_CATALOG_FILE"]).read_text())
        journal = Journal(os.environ["IPAAS_HISTORY"])
        if "Link" in request:
            config = json.loads(Path(os.environ["IPAAS_TASK_CONFIG"]).read_text())
            result = link_issue(request, catalog, load_client(os.environ["IPAAS_CLIENT"]), config)
        elif request == {"Check": True}:
            client = load_client(os.environ["IPAAS_CLIENT"])
            client.configure()
            result = {"Success": True, "Report": f"工程清单 {len(catalog)} 项，认证正常"}
        else:
            result = batch(request, catalog, None, journal, lambda msg: send({"Progress": msg}))
    except Exception as exc:
        message = "部署预检或记录异常，请检查工程清单、登录、应用与锁分支，核对平台后重试"
        if type(exc) is RuntimeError and str(exc).startswith("存在进行中"):
            message = str(exc)
        result = {"Success": False, "Report": message}
    send(result)


if __name__ == "__main__":
    main()

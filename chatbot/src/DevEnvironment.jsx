import React, { useEffect, useRef, useState } from "react";
import { api, write, sessionPath } from "./api";
import { devServerURL } from "./agent-browser-links";
import HarnessIcon from "./HarnessIcon";
import "./dev-environment.css";

// Some projects detect the test environment from the full page URL and
// require top-level navigation for corporate sign-in.
export function externalPreview(app, live, env = import.meta.env) {
  const hint = app?.name === "scrm-system" ? env.VITE_PREVIEW_SCRM_ENV
    : app?.name === "huiyuan-system" ? env.VITE_PREVIEW_HUIYUAN_ENV : "";
  if (!hint || !live?.run || !app.port) return "";
  const url = devServerURL(live.run, app.port, app.path);
  return url + (url.includes("?") ? "&" : "?") + new URLSearchParams({ previewEnv: hint });
}
function PreviewSignIn({ app }) {
  if (!["scrm-system", "huiyuan-system"].includes(app.name)) return null;
  const portal = import.meta.env.VITE_PREVIEW_SSO_PORTAL;
  if (!portal) return null;
  let url;
  try {
    url = new URL(portal);
  } catch {
    return null;
  }
  if (url.protocol !== "https:" || url.username || url.password || url.search || url.hash) return null;
  return (
    <small>
      <a href={url.href} target="_blank" rel="noopener noreferrer"
        aria-label={app.title + "，SSO 登录"} style={{ color: "var(--accent)" }}>
        SSO 登录 ↗
      </a>{" "}
      {app.name === "scrm-system" ? "在工作台选择「商家中心测试」，再选择企业。" : "在工作台选择对应的测试应用。"}
      当前预览不会自动同步工作台登录状态。
    </small>
  );
}

function OpenExternal({ href, title }) {
  return (
    <a className="primary" target="_blank" rel="noopener noreferrer"
      href={href} aria-label={title + "，新标签页打开预览"}
      style={{ padding: "7px 10px", borderRadius: 7, fontSize: 12, textDecoration: "none" }}>
      打开预览 ↗
    </a>
  );
}
const labels = {
  starting: "准备工作区",
  installing: "安装依赖",
  building: "编译中",
  ready: "运行中",
  error: "启动或编译错误",
  expired: "已回收",
  stopping: "停止中",
};
export default function DevEnvironment({ chat, commandRef }) {
  const path = sessionPath(chat.session.id) + "/dev-environment";
  const [open, show] = useState(false),
    [data, set] = useState(),
    [error, fail] = useState(""),
    [logs, log] = useState(""),
    [preview, view] = useState("");
  const [notice, notify] = useState("");
  const [chosen, choose] = useState({}),
    [branches, list] = useState({}),
    [busy, wait] = useState(false);
  const frame = useRef(),
    last = useRef(""),
    trigger = useRef(),
    seq = useRef(0);
  const state = data?.state || {},
    apps = data?.apps || [],
    current = apps.find((a) => a.name === preview),
    live = state[preview];
  const count = Object.values(state).filter(
    (v) => !v.error && !["expired", "error", "stopping"].includes(v.status),
  ).length;
  async function refresh() {
    const n = ++seq.current;
    try {
      const next = await api(
        path + (logs ? "?log=" + encodeURIComponent(logs) : ""),
      );
      if (n === seq.current) {
        set(next);
        fail("");
      }
    } catch (e) {
      if (n === seq.current) {
        fail(e.message);
        set(null);
      }
    }
  }
  useEffect(() => {
    if (!open && !count) return;
    refresh();
    const timer = setInterval(refresh, open ? 2500 : 15000);
    return () => {
      clearInterval(timer);
      seq.current++;
    };
  }, [open, logs, !!count, path]);
  useEffect(() => {
    if (!open) return;
    const esc = (e) => {
      if (e.key === "Escape") {
        show(false);
        trigger.current?.focus();
      }
    };
    document.addEventListener("keydown", esc);
    return () => document.removeEventListener("keydown", esc);
  }, [open]);
  useEffect(() => {
    if (!open || !live?.hash || live.status !== "ready") return;
    if (last.current && last.current !== live.hash) {
      try {
        frame.current?.contentWindow.location.reload();
      } catch {
        if (frame.current) frame.current.src = frame.current.src;
      }
    }
    last.current = live.hash;
  }, [open, preview, live?.status, live?.hash]);
  async function load(a) {
    list((b) => ({ ...b, [a.name]: { loading: true } }));
    try {
      const items = await api(path + "?name=" + encodeURIComponent(a.name));
      list((b) => ({ ...b, [a.name]: { items } }));
    } catch (e) {
      list((b) => ({ ...b, [a.name]: { error: e.message } }));
    }
  }
  const selected = (a) => chosen[a.name] ?? state[a.name]?.branch ?? a.branch;
  async function act(targets, operation) {
    wait(true);
    notify("");
    if (targets.some((a) => a.name === preview)) {
      view("");
      last.current = "";
    }
    const failures = [];
    for (const a of targets) {
      try {
        await write(path, {
          name: a.name,
          issue: data.issue,
          operation,
          branch: selected(a),
        });
      } catch (e) {
        failures.push(a.title + " · " + e.message);
      }
    }
    await refresh();
    wait(false);
    if (failures.length) notify(failures.join(" / "));
  }
  useEffect(() => {
    const command = async (event) => {
      const { operation, target } = event.detail;
      show(true);
      notify("");
      let next;
      try {
        next = await api(path);
      } catch (e) {
        fail(e.message);
        return;
      }
      set(next);
      const matches = next.apps.filter(
        (a) =>
          a.repository &&
          (target === "全部" || a.name === target || a.title === target),
      );
      if (!matches.length) {
        notify("该工程未关联当前项目");
        return;
      }
      if (operation === "日志") {
        log(matches[0].name);
        return;
      }
      if (operation === "预览") {
        const v = next.state[matches[0].name];
        if (v?.status === "ready" && matches[0].port) {
          last.current = v.hash;
          view(matches[0].name);
        } else notify("服务尚未就绪，请先启动并检查日志");
        return;
      }
      wait(true);
      try {
        for (const a of matches) {
          const v = next.state[a.name];
          if ((operation === "停止" && !v) || (operation === "启动" && v))
            continue;
          await write(path, {
            issue: next.issue,
            name: a.name,
            operation:
              operation === "停止"
                ? "stop"
                : operation === "重启"
                  ? "restart"
                  : "start",
            branch: chosen[a.name] || v?.branch || a.branch,
          });
        }
        await refresh();
      } catch (e) {
        notify(e.message);
      } finally {
        wait(false);
      }
    };
    if (!commandRef) return;
    commandRef.current = command;
    return () => {
      commandRef.current = null;
    };
  }, [path, chosen]);
  const startable = apps.filter(
    (a) => a.repository && !state[a.name] && selected(a),
  );
  const running = apps.filter(
    (a) =>
      state[a.name] && !["starting", "stopping"].includes(state[a.name].status),
  );
  return (
    <>
      <button
        ref={trigger}
        type="button"
        className="context-pill dev-trigger"
        title="开发环境"
        aria-label="开发环境"
        aria-expanded={open}
        onClick={() => show(!open)}
      >
        <HarnessIcon name="monitor" size={15} />
        <span>开发环境</span>
        {count > 0 && <b>{count}</b>}
      </button>
      {open && (
        <aside
          className={"lf-dev" + (current ? " wide" : "")}
          aria-label="开发环境面板"
        >
          <header>
            <HarnessIcon name="monitor" size={17} />
            <strong>开发环境</strong>
            <button onClick={refresh} aria-label="刷新环境">
              <HarnessIcon name="refresh" size={15} />
            </button>
            <button aria-label="关闭开发环境" onClick={() => show(false)}>
              <HarnessIcon name="close" size={16} />
            </button>
          </header>
          {notice && <p role="alert">{notice}</p>}
          {error && <p role="alert">{error}</p>}
          {!data && !error && <p>正在读取当前需求…</p>}
          {data && (
            <>
              <div className="lf-dev-info">
                <strong>
                  #{data.number}　{data.title}
                </strong>
                <p>同一需求的项目成员共享环境。切换分支、重启或停止会影响其他成员，预览分支不改变需求关联。</p>
              </div>
              {current && live ? (
                <>
                  <div className="lf-dev-actions">
                    <button onClick={() => view("")}>← 工程列表</button>
                    <strong>{current.title}</strong>
                    <span>{labels[live.status]}</span>
                  </div>
                  {externalPreview(current, live) ? (
                    <div className="lf-dev-actions">
                      <OpenExternal href={externalPreview(current, live)} title={current.title} />
                      <small>请在新标签页完成测试环境登录。</small>
                    </div>
                  ) : (
                  <>
                  <small>{live.branch} · 编译成功后自动刷新</small>
                  {live.status === "error" && (
                    <p role="alert">
                      编译失败，保留上次页面。返回工程列表查看日志。
                    </p>
                  )}
                  <iframe
                    key={live.run + preview}
                    title={current.title + "预览"}
                    ref={frame}
                    src={devServerURL(live.run, current.port, current.path)}
                    sandbox="allow-scripts allow-forms allow-same-origin allow-downloads"
                  />
                  </>
                  )}
                </>
              ) : (
                <div className="lf-dev-scroll">
                  <div className="lf-dev-actions">
                    <button
                      className="primary"
                      disabled={busy || !startable.length}
                      onClick={() => act(startable, "start")}
                    >
                      启动未运行工程
                    </button>
                    <button
                      disabled={busy || !running.length}
                      onClick={() => act(running, "stop")}
                    >
                      全部停止
                    </button>
                  </div>
                  {apps.map((a) => {
                    const k = a.name,
                      v = state[k],
                      opts = branches[k],
                      sel = selected(a),
                      pending = ["starting", "stopping"].includes(v?.status);
                    return (
                      <section key={k}>
                        <div className="lf-dev-line">
                          <strong>{a.title}</strong>
                          <span className={v?.status}>
                            {a.repository
                              ? v?.progress || labels[v?.status] || "未启动"
                              : "项目未关联"}
                          </span>
                        </div>
                        <small>
                          {k} ·{" "}
                          {a.port ? "Web · " + a.port : "微信小程序 · 仅编译"}
                        </small>
                        {a.repository && (
                          <>
                            <PreviewSignIn app={a} />
                            <label>
                              预览分支{" "}
                              <small>
                                {sel === a.branch
                                  ? sel === "master"
                                    ? "默认主分支"
                                    : "当前需求"
                                  : "手动选择"}
                              </small>
                              <input
                                type="search"
                                value={sel}
                                aria-label={a.title + "预览分支"}
                                list={"lf-branches-" + k}
                                disabled={pending}
                                onFocus={(e) => {
                                  e.target.select();
                                  if (!opts?.items && !opts?.loading) load(a);
                                }}
                                onChange={(e) =>
                                  choose({ ...chosen, [k]: e.target.value })
                                }
                              />
                            </label>
                            <datalist id={"lf-branches-" + k}>
                              {(opts?.items || [a.branch, "master"]).map(
                                (b, i) => (
                                  <option key={i} value={b}>
                                    {b === a.branch
                                      ? "需求默认"
                                      : b === "master"
                                        ? "主分支"
                                        : ""}
                                  </option>
                                ),
                              )}
                            </datalist>
                            {opts?.loading && <small>读取远程分支…</small>}
                            {opts?.error && <p role="alert">{opts.error}</p>}
                            {v?.dir && (
                              <small>
                                正在使用 {v.branch} · 目录 {v.dir}
                              </small>
                            )}
                            {v?.error && <p role="alert">{v.error}</p>}
                            <div className="lf-dev-actions">
                              {v?.status === "ready" && !!a.port && (externalPreview(a, v) ? (
                                <OpenExternal href={externalPreview(a, v)} title={a.title} />
                              ) : (
                                <button
                                  className="primary"
                                  onClick={() => {
                                    last.current = v.hash;
                                    view(k);
                                  }}
                                >
                                  打开预览
                                </button>
                              ))}
                              <button
                                disabled={
                                  busy ||
                                  pending ||
                                  !sel ||
                                  (!!opts?.items && !opts.items.includes(sel))
                                }
                                onClick={() =>
                                  act([a], v ? "restart" : "start")
                                }
                              >
                                {v
                                  ? sel !== v.branch
                                    ? "切换并重启"
                                    : "重启"
                                  : a.port
                                    ? "启动"
                                    : "编译"}
                              </button>
                              {v && (
                                <>
                                  <button
                                    onClick={() => log(logs === k ? "" : k)}
                                  >
                                    日志
                                  </button>
                                  <button
                                    disabled={pending || busy}
                                    onClick={() => act([a], "stop")}
                                  >
                                    停止
                                  </button>
                                </>
                              )}
                              <button
                                disabled={opts?.loading}
                                onClick={() => load(a)}
                              >
                                刷新分支
                              </button>
                            </div>
                            {logs === k && (
                              <pre>{v?.progress || v?.log || v?.error || labels[v?.status] || "等待构建输出…"}</pre>
                            )}
                          </>
                        )}
                      </section>
                    );
                  })}
                  <p>
                    每人最多 {data.perUser} 个服务，全站最多 {data.total}{" "}
                    个。关闭面板后继续运行，工作区空闲 {data.idle}{" "}
                    分钟后可回收。
                  </p>
                </div>
              )}
            </>
          )}
        </aside>
      )}
    </>
  );
}

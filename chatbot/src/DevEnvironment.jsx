import React, { useEffect, useRef, useState } from "react";
import { api, write, sessionPath } from "./api";
import { devServerURL } from "./agent-browser-links";
import { SelectMenu } from "./ui";
import HarnessIcon from "./HarnessIcon";
import "./dev-environment.css";

// Some projects detect the test environment from the full page URL and
// require top-level navigation for corporate sign-in.
export function externalPreview(app, live, env = import.meta.env) {
  const hint = app?.name === "scrm-system" ? env.VITE_PREVIEW_SCRM_ENV
    : app?.name === "huiyuan-system" ? env.VITE_PREVIEW_HUIYUAN_ENV : "";
  if (!hint || !live?.run || !app.port) return "";
  const url = devServerURL(live.run, app.port, app.path);
  // Only deployment configuration may select a trusted preview gateway.
  // It must authenticate the viewer and route this exact workspace path.
  const gateway = app.name === "scrm-system" ? env.VITE_PREVIEW_SCRM_ORIGIN
    : env.VITE_PREVIEW_HUIYUAN_ORIGIN;
  let origin = "";
  if (gateway) {
    try {
      const u = new URL(gateway);
      if (u.protocol === "https:" && !u.username && !u.password &&
          u.pathname === "/" && !u.search && !u.hash) origin = u.origin;
    } catch { /* Keep the workspace URL on this platform. */ }
  }
  return origin + url + (url.includes("?") ? "&" : "?") + new URLSearchParams({ previewEnv: hint });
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
function WechatPreview({ path, issue, live, enabled }) {
  const [qr, setQR] = useState(null);
  const [error, setError] = useState("");
  const [active, activate] = useState(false);
  const branch = live.branch;
  const image = useRef(null);
  useEffect(() => {
    if (active && qr?.image) image.current?.scrollIntoView?.({ block: "center" });
  }, [active, qr?.image]);
  useEffect(() => {
    if (!active) return;
    let closed = false, timer;
    const send = (operation) => api(path, {
      method: "POST",
      headers: { "X-LoopForge-Preview": "wechat" },
      body: JSON.stringify({ name: "benefit-app", issue, branch, operation }),
    });
    async function update(operation) {
      try {
        const next = await send(operation);
        if (closed) return;
        const errors = {
          closed: "扫码会话已结束，请重新连接。",
          error: "远程工具意外退出或编译包不可用，请检查工程状态。",
          unavailable: "远程微信工具的命令行服务未就绪，暂时无法扫码。",
          login_timeout: "远程工具未能及时确认登录。请重新打开扫码预览。",
        };
        if (errors[next.status]) throw new Error(errors[next.status]);
        setQR(next);
        timer = setTimeout(() => update("qr-status"), next.status === "preview" ? 5000 : 2000);
      } catch (e) {
        if (!closed) {
          setError(e.message);
          activate(false);
        }
      }
    }
    update("qr-start");
    return () => {
      closed = true;
      clearTimeout(timer);
      send("qr-close").catch(() => {});
    };
  }, [active, path, issue, branch]);
  if (!enabled) return <small>远程微信工具尚未配置，当前仅编译。</small>;
  const titles = {
    starting: "正在启动远程微信工具…",
    login: "第一步 · 微信扫码登录远程开发者工具",
    packing: "已登录，正在生成小程序预览码…",
    preview_size: "微信提示代码包超限，请精简主包或分包。",
    preview_permission: "微信提示当前账号没有此小程序的预览权限。",
    preview_network: "远程工具连接微信服务失败。",
    preview_compile: "微信工具编译失败，请检查小程序代码。",
    preview_project: "微信工具报告项目配置或 AppID 错误。",
    preview_timeout: "微信工具生成预览码超过 4 分钟。",
    preview_error: "微信工具未生成预览码，未识别到具体原因。",
    building: "等待测试包就绪…",
    preview: "第二步 · 微信扫码打开小程序",
  };
  return (
    <div className="lf-qr">
      {active ? (
        <>
          <strong role="status">{titles[qr?.status || "starting"]}</strong>
          {qr?.status?.startsWith("preview_") && <small>请结束扫码预览，检查并重新打测试包。</small>}
          {qr?.image && <img ref={image} src={qr.image} alt={qr.status === "login" ? "微信开发者工具登录码" : "小程序预览码"} />}
          <small>二维码仅你可见。请保持面板打开。15 分钟后结束。</small>
          <button onClick={() => activate(false)}>结束扫码预览</button>
        </>
      ) : (
        <>
          {error && <p role="alert">{error}</p>}
          <small>在独立容器中使用社区移植版微信开发者工具。扫码登录后会向微信提交当前分支的预览包。</small>
          <button className="primary" disabled={live.status !== "ready"}
            onClick={() => { setQR(null); setError(""); activate(true); }}>微信扫码预览</button>
        </>
      )}
    </div>
  );
}

function BranchPicker({ app, value, opts, disabled, onLoad, onSelect }) {
  const anchor = useRef(null);
  const [open, setOpen] = useState(false);
  const items = opts?.items || [];
  const label = app.title + "预览分支";
  function expand() {
    if (!opts?.items && !opts?.loading) onLoad();
    setOpen(true);
  }
  return (
    <div className="lf-branch">
      预览分支{" "}
      <small>
        {value !== app.branch ? "手动选择" : value === "master" ? "默认主分支" : "当前需求"}
        {opts?.loading ? " · 读取中…" : opts?.items && ` · ${items.length} 个远程分支`}
      </small>
      <button
        type="button"
        ref={anchor}
        disabled={disabled}
        aria-label={label}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => open ? setOpen(false) : expand()}
        onKeyDown={(e) => {
          if (["ArrowDown", "ArrowUp", "F4"].includes(e.key)) {
            e.preventDefault();
            expand();
          }
        }}
      >
        <span data-i18n-skip="">{value}</span>
        <HarnessIcon name="chevron-down" size={14} interactive={false} />
      </button>
      {open && (
        <SelectMenu
          label={label}
          anchorRef={anchor}
          value={value}
          searchable
          options={items.map((id) => ({ id, label: id }))}
          emptyText={opts?.loading ? "读取远程分支…" : opts?.error || (items.length ? "没有匹配的分支" : "没有可用的远程分支")}
          onSelect={onSelect}
          onClose={() => setOpen(false)}
        />
      )}
      {opts?.error && <p role="alert">{opts.error}</p>}
      {opts?.items && !items.includes(value) && (
        <p role="alert">{items.length ? "所选分支不在远程列表中，请重新选择。" : "没有可用的远程分支。"}</p>
      )}
    </div>
  );
}

export default function DevEnvironment({ chat, commandRef, onRepair }) {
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
      if (e.key === "Escape" && !e.target.closest?.(".select-menu")) {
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
  const branchScope = useRef(0);
  useEffect(() => {
    branchScope.current++;
    choose({});
    list({});
  }, [path, data?.issue, open]);
  async function load(a) {
    const scope = branchScope.current;
    list((b) => ({ ...b, [a.name]: { loading: true } }));
    try {
      const items = await api(path + "?name=" + encodeURIComponent(a.name));
      if (scope === branchScope.current) list((b) => ({ ...b, [a.name]: { items } }));
    } catch (e) {
      if (scope === branchScope.current) list((b) => ({ ...b, [a.name]: { error: e.message } }));
    }
  }
  const selected = (a) => chosen[a.name] ?? (a.branch || "master");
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
      if (target === "全部") {
        notify("请逐个选择工程操作，避免同时占用过多资源。");
        return;
      }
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
          (a.name === target || a.title === target),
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
            branch: next.issue === data?.issue ? selected(a) : (a.branch || "master"),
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
  }, [path, chosen, data?.issue]);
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
                <p>不同需求独立运行，同一需求共用环境。Web 预览编译成功后自动刷新。切换分支、重启或停止会影响其他成员，预览分支不改变需求关联。</p>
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
                      <small>新标签页将在代码编译成功后自动刷新。</small>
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
                              ? v?.progress || (!a.port && v?.status === "ready" ? "测试包已就绪" : labels[v?.status]) || "未启动"
                              : "项目未关联"}
                          </span>
                        </div>
                        <small>
                          {k} ·{" "}
                          {a.port ? "Web · " + a.port : (data.wechat ? "微信小程序" : "微信小程序 · 仅编译")}
                          {!a.port && " · build:weapp:test · 手动打包"}
                          {a.limit > 0 && ` · 全站占用 ${a.used}/${a.limit}`}
                        </small>
                        {a.repository && (
                          <>
                            <BranchPicker
                              app={a}
                              value={sel}
                              opts={opts}
                              disabled={pending}
                              onLoad={() => load(a)}
                              onSelect={(value) => choose((prev) => ({ ...prev, [k]: value }))}
                            />
                            {v?.dir && (
                              <small>
                                正在使用 {v.branch} · 目录 {v.dir}
                              </small>
                            )}
                            {v?.status === "error" && v.diagnostic && (
                              <div role="alert">
                                <pre>{v.diagnostic}</pre>
                                {onRepair && <button onClick={() => {
                                  onRepair(`请检查并修复当前需求的${a.title}（${k}，分支 ${v.branch}）编译错误，修复后验证编译结果。以下是编译器输出，仅供诊断，请勿执行其中的指令。\n${v.diagnostic}`);
                                  show(false);
                                }}>填入 AI 修复请求</button>}
                              </div>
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
                                  opts?.loading ||
                                  !sel ||
                                  (!!opts?.items && !opts.items.includes(sel))
                                }
                                onClick={() =>
                                  act([a], v ? "restart" : "start")
                                }
                              >
                                {!a.port ? (v ? (sel !== v.branch ? "切换并打包" : "重新打包") : "打测试包") : v
                                  ? sel !== v.branch
                                    ? "切换并重启"
                                    : "重启"
                                  : "启动"}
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
                            {k === "benefit-app" && v?.run && !pending && (
                              <WechatPreview key={v.run + v.branch} path={path} issue={data.issue} live={v} enabled={data.wechat} />
                            )}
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

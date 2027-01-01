import React from "react";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import DevEnvironment, { externalPreview } from "../src/DevEnvironment";
import { api, write } from "../src/api";
vi.mock("../src/api", () => ({
  api: vi.fn(),
  write: vi.fn(),
  sessionPath: (id) => "/sessions/" + id,
}));
const chat = { session: { id: "chat1" } };
const app = {
  name: "scrm-system",
  title: "商家中心",
  used: 2,
  limit: 4,
  repository: "repo",
  port: 8090,
  path: "/user/login",
  branch: "master",
};
test("uses requirement scope and lets users override the preview branch", async () => {
  api.mockImplementation(async (p) =>
    p.includes("?name")
      ? ["master", "Feature-R2"]
      : { issue: "req", number: 1, title: "Demo", apps: [app], state: {} },
  );
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  const input = await screen.findByLabelText("商家中心预览分支");
  expect(screen.getByText(/全站占用 2\/4/)).toBeTruthy();
  expect(input).toHaveTextContent("master");
  input.getBoundingClientRect = () => new DOMRect(10, 20, 210, 36);
  fireEvent.click(input);
  const search = await screen.findByPlaceholderText("搜索商家中心预览分支");
  expect(search.value).toBe("");
  expect(await screen.findByRole("option", {name:"master"})).toBeTruthy();
  expect(screen.getByRole("option", {name:"Feature-R2"})).toBeTruthy();
  fireEvent.change(search, { target: { value: "r2" } });
  expect(screen.queryByRole("option", {name:"master"})).toBeNull();
  fireEvent.click(screen.getByRole("option"));
  expect(input).toHaveTextContent("Feature-R2");
  fireEvent.click(screen.getByText("启动"));
  await waitFor(() =>
    expect(write).toHaveBeenCalledWith("/sessions/chat1/dev-environment", {
      name: app.name,
      branch: "Feature-R2",
      issue: "req",
      operation: "start",
    }),
  );
});
test("uses the matching workspace and keeps the page on build errors", async () => {
  const live = {
    run: "run-one",
    branch: "Feature-R1",
    status: "ready",
    hash: "a",
  };
  api.mockImplementation(async () => ({
    issue: "req",
    apps: [app],
    state: { [app.name]: { ...live } },
  }));
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  fireEvent.click(await screen.findByText("打开预览"));
  expect(screen.getByText(/不同需求独立运行/)).toBeTruthy();
  const frame = screen.getByTitle("商家中心预览");
  expect(frame.getAttribute("src")).toBe("/devpreview/run-one/8090/user/login");
  live.status = "error";
  fireEvent.click(screen.getByLabelText("刷新环境"));
  await screen.findByText(/编译失败/);
  expect(screen.getByTitle("商家中心预览")).toBe(frame);
});
test("shows sandbox preparation before the build log exists", async () => {
  const progress = "启动 Docker 沙箱，首次准备最多 3 分钟";
  api.mockResolvedValue({
    issue: "req", apps: [app],
    state: { [app.name]: { status: "starting", progress } },
  });
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  await screen.findByText(progress);
  fireEvent.click(screen.getByText("日志"));
  expect(screen.getAllByText(progress)).toHaveLength(2);
});

test("opens test SSO in its own tab under the correct workspace", async () => {
  vi.stubEnv("VITE_PREVIEW_SCRM_ENV", "shop-local.example.org");
  vi.stubEnv("VITE_PREVIEW_HUIYUAN_ENV", "admin-local.example.org");
  try {
    const other = { ...app, name: "huiyuan-system", title: "星济运营平台", port: 8085, path: "/home" };
    const live = { run: "run-test", status: "ready", branch: "master" };
    api.mockResolvedValue({ issue: "req", apps: [app, other], state: { [app.name]: live, [other.name]: live } });
    render(<DevEnvironment chat={chat} />);
    fireEvent.click(screen.getByLabelText("开发环境"));
    const links = await screen.findAllByRole("link", { name: /新标签页打开预览/ });
    expect(links.map(a => a.getAttribute("href"))).toEqual([
      "/devpreview/run-test/8090/user/login?previewEnv=shop-local.example.org",
      "/devpreview/run-test/8085/home?previewEnv=admin-local.example.org",
    ]);
    expect(links.every(a => a.target === "_blank" && a.rel.includes("noopener"))).toBe(true);
  } finally {
    vi.unstubAllEnvs();
  }
});

test("routes each preview to its configured gateway and preserves the selected run", () => {
  const env = {
    VITE_PREVIEW_SCRM_ENV: "shop-local.example.org",
    VITE_PREVIEW_SCRM_ORIGIN: "https://shop-preview.example.org/",
    VITE_PREVIEW_HUIYUAN_ENV: "admin-local.example.org",
    VITE_PREVIEW_HUIYUAN_ORIGIN: "https://admin-preview.example.org",
  };
  for (const run of ["run-one", "run-two"]) {
    expect(externalPreview(app, { run }, env)).toBe(
      `https://shop-preview.example.org/devpreview/${run}/8090/user/login?previewEnv=shop-local.example.org`);
    const admin = { name: "huiyuan-system", port: 8085, path: "/home" };
    expect(externalPreview(admin, { run }, env)).toBe(
      `https://admin-preview.example.org/devpreview/${run}/8085/home?previewEnv=admin-local.example.org`);
  }
  for (const value of ["http://test.example", "https://a@b", "/path", "https://a/path", "https://a?x=1", "https://a/#a"]) {
    expect(externalPreview(app, { run: "run-a" }, { ...env, VITE_PREVIEW_SCRM_ORIGIN: value }))
      .toMatch(/^\/devpreview\/run-a\/8090\//);
  }
});

test("offers a repair draft without batch controls or automatic writes", async () => {
  const onRepair = vi.fn();
  write.mockClear();
  const commandRef = {current: null};
  const diagnostic = "index.js (1:14) Unexpected token";
  api.mockResolvedValue({issue:"req", apps:[app], state:{[app.name]:{branch:"r1",status:"error",diagnostic}}});
  render(<DevEnvironment chat={chat} commandRef={commandRef} onRepair={onRepair} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  await screen.findByText(diagnostic);
  expect(screen.queryByText("全部停止")).toBeNull();
  expect(screen.queryByText("启动未运行工程")).toBeNull();
  await commandRef.current({detail:{operation:"重启",target:"全部"}});
  await screen.findByText(/请逐个选择工程/);
  fireEvent.click(screen.getByText("填入 AI 修复请求"));
  expect(onRepair).toHaveBeenCalledWith(expect.stringContaining(diagnostic));
  expect(write).not.toHaveBeenCalled();
});

test("remote WeChat login starts only on demand and closes with panel", async () => {
  const mini = {...app, name:"benefit-app", title:"小程序", port:0};
  api.mockImplementation(async (_, options) => options?.body
    ? {status:"login", image:"data:image/png;base64,AA=="}
    : {issue:"req", wechat:true, apps:[mini], state:{[mini.name]:{run:"test",branch:"master",status:"ready"}}});
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  fireEvent.click(await screen.findByText("微信扫码预览"));
  expect(await screen.findByAltText("微信开发者工具登录码")).toBeTruthy();
  fireEvent.click(screen.getByLabelText("关闭开发环境"));
  expect(api.mock.calls.some(([,opts]) => opts?.body?.includes("qr-close"))).toBe(true);
  expect(screen.queryByAltText("微信开发者工具登录码")).toBeNull();
});

test("distinguishes a missing IDE service from a WeChat permission error", async () => {
  const mini = {...app, name:"benefit-app", title:"小程序", port:0};
  api.mockImplementation(async (_, options) => options?.body
    ? {status:"unavailable"}
    : {issue:"req", wechat:true, apps:[mini], state:{[mini.name]:{run:"test",branch:"master",status:"ready"}}});
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  fireEvent.click(await screen.findByText("微信扫码预览"));
  expect(await screen.findByText(/命令行服务未就绪/)).toBeTruthy();
  expect(screen.queryByAltText("微信开发者工具登录码")).toBeNull();
});

test("keeps the viewer session open after a package size error", async () => {
  const mini = {...app, name:"benefit-app", title:"小程序", port:0};
  api.mockImplementation(async (_, options) => options?.body
    ? {status:"preview_size"}
    : {issue:"req", wechat:true, apps:[mini], state:{[mini.name]:{run:"test",branch:"master",status:"ready"}}});
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  fireEvent.click(await screen.findByText("微信扫码预览"));
  expect(await screen.findByText(/代码包超限/)).toBeTruthy();
  expect(screen.getByText("结束扫码预览")).toBeTruthy();
  expect(screen.queryByAltText("微信开发者工具登录码")).toBeNull();
});

test("mini programs use a manual test build", async () => {
  const mini = {...app, name:"benefit-app", title:"小程序", port:0};
  api.mockResolvedValue({issue:"req", wechat:true, apps:[mini], state:{}});
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  expect(await screen.findByText("打测试包")).toBeTruthy();
  expect(screen.getByText(/build:weapp:test/)).toBeTruthy();
});

test("defaults by issue and repository, independently of the live preview branch", async () => {
  const second = {...app, name:"huiyuan-system", title:"星济运营平台"};
  const first = {...app, branch:"feature/需求"};
  const items = ["master", "feature/需求", ...Array.from({length:120}, (_,i) => "release/"+i)];
  api.mockImplementation(async (p) => p.includes("?name") ? items : {
    issue:"req", apps:[first,second], state:{[app.name]:{branch:"other",dir:"app",status:"ready"}},
  });
  render(<DevEnvironment chat={chat} />);
  fireEvent.click(screen.getByLabelText("开发环境"));
  const trigger = await screen.findByLabelText("商家中心预览分支");
  expect(trigger).toHaveTextContent("feature/需求");
  expect(screen.getByText(/正在使用 other/)).toBeTruthy();
  expect(screen.getByLabelText("星济运营平台预览分支")).toHaveTextContent("master");
  trigger.getBoundingClientRect = () => new DOMRect(10, 20, 210, 36);
  fireEvent.click(trigger);
  expect((await screen.findAllByRole("option")).length).toBe(items.length);
  fireEvent.click(screen.getByRole("option", {name:"release/119"}));
  expect(trigger).toHaveTextContent("release/119");
  fireEvent.click(trigger);
  expect(screen.getAllByRole("option")).toHaveLength(items.length);
  fireEvent.keyDown(screen.getByRole("combobox"), {key:"Escape"});
  expect(screen.getByLabelText("关闭开发环境")).toBeTruthy();
  fireEvent.click(screen.getByLabelText("关闭开发环境"));
  fireEvent.click(screen.getByLabelText("开发环境"));
  expect(await screen.findByLabelText("商家中心预览分支")).toHaveTextContent("feature/需求");
});

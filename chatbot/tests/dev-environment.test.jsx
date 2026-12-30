import React from "react";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import DevEnvironment from "../src/DevEnvironment";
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
  expect(input.value).toBe("master");
  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: "Feature-R2" } });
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
  expect(screen.getByText(/同一需求的项目成员共享环境/)).toBeTruthy();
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

test("opens test previews in their own tabs under the correct workspace", async () => {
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

test("offers a separate SSO portal before startup without forwarding workspace data", async () => {
  vi.stubEnv("VITE_PREVIEW_SSO_PORTAL", "https://sso.example.org/");
  try {
    const other = { ...app, name: "huiyuan-system", title: "星济运营平台", port: 8085 };
    const mini = { ...app, name: "benefit-app", title: "小程序", port: 0 };
    api.mockResolvedValue({ issue: "req", apps: [app, other, mini], state: {} });
    render(<DevEnvironment chat={chat} />);
    fireEvent.click(screen.getByLabelText("开发环境"));
    const links = await screen.findAllByRole("link", { name: /SSO 登录/ });
    expect(links).toHaveLength(2);
    for (const link of links) {
      expect(link.href).toBe("https://sso.example.org/");
      expect(link.target).toBe("_blank");
      expect(link.rel).toBe("noopener noreferrer");
    }
    expect(screen.getByText(/再选择企业/)).toBeTruthy();
  } finally {
    vi.unstubAllEnvs();
  }
});
test.each(["", "http://sso.example.org", "javascript:alert(1)", "https://sso.example.org/?token=example"])("ignores invalid portal %s", async (portal) => {
  vi.stubEnv("VITE_PREVIEW_SSO_PORTAL", portal);
  try {
    api.mockResolvedValue({ issue: "req", apps: [app], state: {} });
    render(<DevEnvironment chat={chat} />);
    fireEvent.click(screen.getByLabelText("开发环境"));
    await screen.findByLabelText("商家中心预览分支");
    expect(screen.queryByRole("link", { name: /SSO 登录/ })).toBeNull();
  } finally {
    vi.unstubAllEnvs();
  }
});

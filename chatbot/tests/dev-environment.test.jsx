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

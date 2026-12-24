import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { useWorkspaceChanges } from "../src/useWorkspaceChanges.js";

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

afterEach(() => {
  vi.unstubAllGlobals();
  delete document.hidden;
});

test("keeps the Git warning when only the diff request loses its sandbox", async () => {
  const warning = "当前无法读取 Git 变更和历史，工作区文件仍可浏览。";
  vi.stubGlobal("fetch", vi.fn(async (path) => ({
    ok: true,
    json: async () => path.endsWith("/diff")
      ? { gitUnavailable: true, warning, diff: "" }
      : { available: true, changes: [] },
  })));
  const { result } = renderHook(() => useWorkspaceChanges("r1"));
  await waitFor(() => expect(result.current).toMatchObject({ status: "ready", gitUnavailable: true, warning }));
});

test("a hidden tab stops polling so the workspace can still go idle", async () => {
  let hidden = false;
  Object.defineProperty(document, "hidden", {
    configurable: true,
    get: () => hidden,
  });
  const fetchMock = vi.fn(async (path) => ({
    ok: true,
    status: 200,
    json: async () =>
      path.endsWith("/diff") ? { diff: "" } : { available: true, changes: [] },
  }));
  vi.stubGlobal("fetch", fetchMock);

  renderHook(() => useWorkspaceChanges("r1", { active: true, interval: 20 }));
  await waitFor(() =>
    expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(4),
  );

  hidden = true;
  await sleep(40);
  const settled = fetchMock.mock.calls.length;
  await sleep(150);
  expect(fetchMock.mock.calls.length).toBe(settled);

  hidden = false;
  await waitFor(() =>
    expect(fetchMock.mock.calls.length).toBeGreaterThan(settled),
  );
});

const reclaimed = {
  available: false, reclaimed: true, restorable: true,
  checkpointSavedAt: "2026-01-02T03:04:05Z", checkpointBytes: 4200, idleTimeoutSeconds: 3600,
};
const response = data => ({ ok: true, json: async () => data });

test("only explicit preview reads the saved diff, and it cannot leak to another run", async () => {
  const fetchMock = vi.fn(async path => response(path.includes("?checkpoint=")
    ? { diff: "diff --git a/demo b/demo\n--- a/demo\n+++ b/demo\n@@ -1 +1 @@\n-old\n+new\n" }
    : reclaimed));
  vi.stubGlobal("fetch", fetchMock);
  const { result, rerender } = renderHook(id => useWorkspaceChanges(id), { initialProps: "r1" });
  await waitFor(() => expect(result.current.snapshot?.restorable).toBe(true));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  await act(async () => { await result.current.preview(); });
  expect(result.current.saved).toBe(true);
  expect(result.current.files[0].path).toBe("demo");
  expect(result.current.loadFile).toBeNull();
  expect(fetchMock.mock.calls[1][0]).toContain("/diff?checkpoint=2026-01-02T03%3A04%3A05Z");
  rerender("r2");
  expect(result.current.files).toEqual([]);
  expect(result.current.saved).toBe(false);
  await waitFor(() => expect(result.current.snapshot?.restorable).toBe(true));
});

test("restore uses one async request and waits for readiness before fetching live changes", async () => {
  let ready = false;
  const fetchMock = vi.fn(async (path, opt) => {
    if (opt.method === "POST") return response({ workspaceRestore: { status: "restoring" } });
    if (path.endsWith("/restore")) {
      ready = true;
      return response({ status: "ready" });
    }
    if (path.endsWith("/diff")) return response({ diff: "" });
    return response(ready ? { available: true, changes: [{ path: "ok", worktree: "M" }] } : reclaimed);
  });
  vi.stubGlobal("fetch", fetchMock);
  const { result } = renderHook(() => useWorkspaceChanges("r1", { active: true }));
  await waitFor(() => expect(result.current.snapshot?.restorable).toBe(true));
  await act(async () => { await Promise.all([result.current.restore(), result.current.restore()]); });
  expect(result.current.restoring).toBe(true);
  expect(fetchMock.mock.calls[1][1].headers.Prefer).toBe("respond-async");
  expect(fetchMock.mock.calls.filter(([,opt]) => opt.method === "POST")).toHaveLength(1);
  expect(fetchMock.mock.calls.some(([path]) => path.endsWith("/diff"))).toBe(false);
  await waitFor(() => expect(result.current.status).toBe("ready"), { timeout: 4500 });
  expect(result.current.files[0].path).toBe("ok");
  expect(result.current.restoring).toBe(false);
});

test("no restore or preview for a reader without permission", async () => {
  const mock = vi.fn(async () => response({ ...reclaimed, restorable: false }));
  vi.stubGlobal("fetch", mock);
  const { result } = renderHook(() => useWorkspaceChanges("r1"));
  await waitFor(() => expect(result.current.status).toBe("unavailable"));
  await act(async () => { await result.current.restore(); await result.current.preview(); });
  expect(mock).toHaveBeenCalledTimes(1);
});

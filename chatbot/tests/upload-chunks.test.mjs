import { expect, test, vi, afterEach } from "vitest";
import { uploadChatFile } from "../src/api.js";

afterEach(() => vi.unstubAllGlobals());

test("large chat files are uploaded in order with the server's upload ID", async () => {
  const requests = [];
  const progress = [];
  vi.stubGlobal("fetch", async (url, { body }) => {
    const part = body.get("file");
    requests.push([url, body.get("uploadId"), body.get("offset"), part.size, part.name, body.get("projectId")]);
    return { ok: true, json: async () => requests.length === 1 ? { uploadId: "abc", offset: 8388608 } : { id: "abc" } };
  });
  const file = new File([new Uint8Array(12 * 1024 * 1024)], "demo.zip");
  expect(await uploadChatFile(file, "project", n => progress.push(n))).toEqual({ id: "abc" });
  const path = "/api/assistant/attachments?chunk=1";
  expect(requests).toEqual([
    [path, "", "0", 8388608, "demo.zip", "project"],
    [path, "abc", "8388608", 4194304, "demo.zip", "project"],
  ]);
  expect(progress).toEqual([0, 66]);
});

test("wrong server offsets stop the upload before any more data is sent", async () => {
  const fetch = vi.fn(async () => ({ ok: true, json: async () => ({ uploadId: "abc", offset: 4 }) }));
  vi.stubGlobal("fetch", fetch);
  await expect(uploadChatFile(new File([new Uint8Array(9 * 1024 * 1024)], "x.zip"), "", vi.fn())).rejects.toThrow();
  expect(fetch).toHaveBeenCalledTimes(1);
});

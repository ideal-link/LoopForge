import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "./api";
import {
  addedFileDiff,
  diffTotals,
  findPatch,
  mergeChanges,
  parseUnifiedDiff,
} from "./changes";

const IDLE = {
  status: "idle",
  reason: "",
  warning: "",
  truncated: false,
  files: [],
  repositories: [],
  additions: 0,
  deletions: 0,
};

export const workspacePath = (runId) => `/api/runs/${encodeURIComponent(runId)}/workspace`;

// Read the conversation workspace git state: the changed file list plus the
// combined patch. Refreshes on demand and, while the panel is open, on a timer
// so edits streaming in from a running generation show up.
export function useWorkspaceChanges(runId, { active = false, interval = 6000 } = {}) {
  const [state, setState] = useState(IDLE);
  const [nonce, setNonce] = useState(0);
  const runIdRef = useRef(runId);
  runIdRef.current = runId;
  const refresh = useCallback(() => setNonce((value) => value + 1), []);

  const [action, setAction] = useState(null);
  const [preview, setPreview] = useState(null);
  const operation = useRef(null);
  const view = state.runId === runId ? state : IDLE;
  const snapshot = view.snapshot;
  const currentAction = action?.runId === runId ? action : null;
  const restoring = currentAction?.kind === "restore";
  const saved = preview?.runId === runId && snapshot && preview?.at === snapshot.savedAt ? preview : null;

  useEffect(() => {
    setAction(null);
    setPreview(null);
    return () => {
      operation.current?.abort();
      operation.current = null;
    };
  }, [runId]);

  useEffect(() => {
    if (!runId || restoring) return;
    const controller = new AbortController();
    const { signal } = controller;
    const base = workspacePath(runId);
    setState(previous => previous.runId === runId && previous.status !== "error"
      ? previous : { ...IDLE, runId, status: "loading" });
    async function read() {
      const info = await api(base, { signal });
      if (signal.aborted) return;
      const repositories = info?.repositoryDetails || [];
      if (info?.available === false) {
        const snapshot = info.reclaimed ? {
          savedAt: info.checkpointSavedAt, bytes: info.checkpointBytes,
          restorable: !!info.restorable, idleSeconds: info.idleTimeoutSeconds,
          restore: info.restore,
        } : null;
        setState({ ...IDLE, runId, status: "unavailable", snapshot, repositories,
          reason: info.reason || "工作区不可用" });
        return;
      }
      const patch = await api(`${base}/diff`, { signal }).catch(() => null);
      if (signal.aborted) return;
      const files = mergeChanges(info?.changes || [], parseUnifiedDiff(patch?.diff || ""));
      setPreview(null);
      setState({
        ...IDLE, runId, status: "ready", repositories,
        warning: info?.warning || patch?.warning || "",
        gitUnavailable: Boolean(info?.gitUnavailable || patch?.gitUnavailable),
        truncated: Boolean(patch?.truncated), files, ...diffTotals(files),
      });
    }
    read().catch(error => {
      if (!signal.aborted)
        setState({ ...IDLE, runId, status: "error", reason: error.message });
    });
    return () => controller.abort();
  }, [runId, nonce, restoring]);

  // Use the durable server status after a refresh, including restores
  // started in another tab. A 202 only acknowledges starting the transfer.
  const pending = restoring || (!currentAction && !!snapshot?.restorable && snapshot.restore?.status === "restoring");
  useEffect(() => {
    if (!active || !runId || !pending || currentAction?.submitting) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer;
    async function poll() {
      if (signal.aborted) return;
      if (!document.hidden) {
        try {
          const result = await api(`${workspacePath(runId)}/restore`, { signal });
          if (signal.aborted) return;
          if (result.status === "ready") {
            setAction(null);
            refresh();
            return;
          }
          if (result.status !== "restoring")
            throw new Error(result.error || "恢复已中断，请重试。");
        } catch (error) {
          if (!signal.aborted) setAction({ runId, kind: "failed", error: error.message });
          return;
        }
      }
      timer = setTimeout(poll, 1500);
    }
    timer = setTimeout(poll, 1000);
    return () => { controller.abort(); clearTimeout(timer); };
  }, [runId, active, pending, currentAction?.submitting, refresh]);

  useEffect(() => {
    if (!active || !runId || pending) return;
    const timer = setInterval(() => {
      if (!document.hidden) refresh();
    }, interval);
    return () => clearInterval(timer);
  }, [active, runId, interval, pending, refresh]);

  async function request(kind) {
    if (!runId || !snapshot?.restorable || pending || operation.current) return;
    const controller = new AbortController();
    operation.current = controller;
    const { signal } = controller;
    const base = workspacePath(runId);
    setAction({ runId, kind, submitting: true });
    try {
      if (kind === "restore") {
        const result = await api(`${base}/restore`, {
          method: "POST", headers: { Prefer: "respond-async" }, signal,
        });
        if (signal.aborted) return;
        if (result.workspaceRestore?.status === "restoring") {
          setAction({ runId, kind });
          return;
        }
        if (!result.restored) throw new Error("未能确认恢复状态，请刷新改动。");
        setAction(null);
        refresh();
      } else {
        const at = snapshot.savedAt;
        const patch = await api(`${base}/diff?checkpoint=${encodeURIComponent(at)}`, { signal });
        if (signal.aborted) return;
        const files = mergeChanges([], parseUnifiedDiff(patch.diff));
        setPreview({ runId, at, files, ...diffTotals(files), truncated: !!patch.truncated,
          warning: patch.partial ? "部分仓库无法预览，请恢复工作区后核对。" : "" });
        setAction(null);
      }
    } catch (error) {
      if (!signal.aborted) setAction({ runId, kind: "failed", error: error.message });
    } finally {
      if (operation.current === controller) operation.current = null;
    }
  }

  // Untracked files have no patch in the combined diff; load their content on
  // demand and present it as a fully added file.
  const loadFile = useCallback(async (file) => {
    const id = runIdRef.current;
    if (!id || !file) return null;
    if (file.patch) return file.patch;
    const payload = await api(
      `${workspacePath(id)}/diff?path=${encodeURIComponent(file.path)}`,
    );
    const found = findPatch(parseUnifiedDiff(payload?.diff || ""), file.path);
    if (found) return found;
    if (typeof payload?.modified === "string" && payload.modified)
      return addedFileDiff(file.path, payload.modified);
    return null;
  }, []);

  return {
    ...view, ...saved, saved: !!saved, refresh, loadFile: saved ? null : loadFile,
    restore: () => request("restore"), preview: () => request("preview"),
    restoring: pending, previewing: currentAction?.kind === "preview",
    actionError: currentAction?.error || (!currentAction && snapshot?.restore?.error) || "",
  };
}

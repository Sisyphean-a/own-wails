import type { Fault, Server, Snapshot } from "./api";
import { FileRows } from "./fileRows.ts";

type Backend = Pick<
  typeof import("./api"),
  "openBrowser" | "closeBrowser" | "answer" | "cancel" | "fault" | "snapshot"
>;

export interface BrowserRequest {
  serverId: string;
  serverName: string;
  initialPath?: string;
  operationId: string;
  error: Fault | null;
}

interface BrowserSession {
  opened: Promise<Snapshot>;
  closed: Promise<void> | null;
  preserveError: boolean;
}

export type SnapshotView = Omit<Snapshot, "files"> & { files: FileRows };

interface OperationState {
  operationSnapshot: SnapshotView | null;
  browserSnapshot: SnapshotView | null;
  browserRequest: BrowserRequest | null;
  dismissedChallenge: string;
  secretInput: string;
  closeDialog: boolean;
}

export const terminal = (s?: Pick<Snapshot, "state"> | null) =>
  !!s && ["completed", "failed", "cancelled"].includes(s.state);

function activeSnapshot(state: OperationState) {
  return state.browserRequest ? state.browserSnapshot : state.operationSnapshot;
}

// Rule: 任务状态与浏览连接属于同一会话；表单和目录列表不参与生命周期协调。
export class OperationSession {
  private backend: Backend;
  private browser: BrowserSession | null = null;
  private listeners = new Set<() => void>();
  private recovery = new Map<string, Promise<void>>();
  private recoveryWanted = new Map<string, Snapshot>();
  private retired = new Set<string>();
  private state: OperationState = {
    operationSnapshot: null,
    browserSnapshot: null,
    browserRequest: null,
    dismissedChallenge: "",
    secretInput: "",
    closeDialog: false,
  };

  constructor(backend: Backend) {
    this.backend = backend;
  }

  getState = () => this.state;
  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };
  get snapshot() { return activeSnapshot(this.state); }
  get busy() {
    return !!this.state.browserRequest ||
      (!!this.state.operationSnapshot && !terminal(this.state.operationSnapshot));
  }

  private update(patch: Partial<OperationState>) {
    const previousChallenge = this.snapshot?.challenge?.id;
    this.state = { ...this.state, ...patch };
    if (previousChallenge !== this.snapshot?.challenge?.id)
      this.state = { ...this.state, secretInput: "" };
    this.listeners.forEach((listener) => listener());
  }

  accept = (incoming: Snapshot) => {
    const key = incoming.kind === "browse" ? "browserSnapshot" : "operationSnapshot";
    const old = this.state[key];
    if (this.retired.has(incoming.operationId)) return;
    if (old?.operationId === incoming.operationId && old.revision >= incoming.revision)
      return;
    let view: SnapshotView;
    if (incoming.filesDelta) {
      const files = old?.operationId === incoming.operationId && old.revision === incoming.baseRevision
        ? old.files.withUpdates(incoming.fileUpdates ?? []) : null;
      if (!files) {
        this.recoverSnapshot(incoming);
        return;
      }
      view = { ...incoming, files, filesDelta: false, fileUpdates: [] };
    } else {
      view = { ...incoming, files: FileRows.from(incoming.files ?? []) };
    }
    if (old && old.operationId !== incoming.operationId) this.retired.add(old.operationId);
    this.update({ [key]: view });
  };

  private recoverSnapshot(incoming: Snapshot) {
    const id = incoming.operationId;
    this.recoveryWanted.set(id, incoming);
    if (this.recovery.has(id)) return;
    const key = incoming.kind === "browse" ? "browserSnapshot" : "operationSnapshot";
    const previous = this.state[key]?.operationId;
    let recovered = false;
    const request = this.backend.snapshot(id).then((snapshot) => {
      recovered = true;
      const current = this.state[key];
      if (current?.operationId !== previous && current?.operationId !== id) return;
      this.accept(snapshot);
    }).catch((error) => {
      const current = this.state[key];
      if (current?.operationId === id || !current)
        this.update({ [key]: { ...(current ?? incoming), files: current?.files ?? FileRows.from([]), error: this.backend.fault(error) } });
    }).finally(() => {
      this.recovery.delete(id);
      const wanted = this.recoveryWanted.get(id);
      this.recoveryWanted.delete(id);
      const current = this.state[key];
      if (recovered && wanted && !this.retired.has(id) &&
          current?.operationId === id && current.revision < wanted.revision)
        this.accept(wanted);
    });
    this.recovery.set(id, request);
  }

  run = async (action: () => Promise<Snapshot>) => {
    this.accept(await action());
  };
  setDismissedChallenge = (id: string) => this.update({ dismissedChallenge: id });
  setSecretInput = (secretInput: string) => this.update({ secretInput });
  setCloseDialog = (closeDialog: boolean) => this.update({ closeDialog });

  answer = async (decision: string) => {
    const snapshot = this.snapshot;
    if (!snapshot?.challenge) return;
    await this.backend.answer(snapshot, decision, this.state.secretInput);
    this.setSecretInput("");
  };
  cancel = async () => {
    if (this.snapshot) await this.backend.cancel(this.snapshot.operationId);
  };

  openBrowser = (
    server: Server,
    secret: string | null,
    options: { initialPath?: string; preserveError?: boolean } = {},
  ) => {
    this.update({
      browserSnapshot: null,
      browserRequest: {
        serverId: server.id,
        serverName: server.name,
        initialPath: options.initialPath,
        operationId: "",
        error: null,
      },
    });
    const browser: BrowserSession = {
      opened: this.backend.openBrowser(server, secret),
      closed: null,
      preserveError: options.preserveError ?? false,
    };
    this.browser = browser;
    void browser.opened.then(
      (snapshot) => {
        if (this.browser !== browser) return;
        this.accept(snapshot);
        this.update({
          browserRequest: { ...this.state.browserRequest!, operationId: snapshot.operationId },
        });
      },
      (error) => {
        if (this.browser !== browser) return;
        this.update({
          browserRequest: { ...this.state.browserRequest!, error: this.backend.fault(error) },
        });
      },
    );
  };

  // Rule: 关闭可以先于打开完成；并发关闭复用同一结果，真实失败允许再次显式尝试。
  releaseBrowser = () => {
    const browser = this.browser;
    if (!browser) return Promise.resolve();
    if (!browser.closed) {
      browser.closed = browser.opened.then(
        (snapshot) => this.backend.closeBrowser(snapshot.operationId),
        () => undefined,
      ).catch((error) => {
        const fault = this.backend.fault(error);
        if (fault.code !== "BROWSER_CLOSED") {
          browser.closed = null;
          throw fault;
        }
      });
    }
    return browser.closed;
  };

  dismissBrowser = async (onClosed?: () => void) => {
    const browser = this.browser;
    await this.releaseBrowser();
    if (this.browser !== browser) return;
    onClosed?.();
    const errorSnapshot = browser?.preserveError && this.state.browserSnapshot?.error
      ? this.state.browserSnapshot : null;
    this.browser = null;
    this.update({
      browserRequest: null,
      ...(errorSnapshot ? { operationSnapshot: errorSnapshot } : {}),
    });
  };
}

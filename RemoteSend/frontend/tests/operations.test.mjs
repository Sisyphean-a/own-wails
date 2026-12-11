import assert from "node:assert/strict";
import { test } from "node:test";
import { OperationSession } from "../src/operations.ts";

const server = { id: "server-1", name: "测试服务器" };
function snapshot(operationId, kind = "upload", patch = {}) {
  return {
    operationId, kind, revision: 1, state: "connecting",
    challenge: null, error: null, files: [], cleanup: [], ...patch,
  };
}
function deferred() {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
}
function session(overrides = {}) {
  return new OperationSession({
    openBrowser: async () => snapshot("browser-1", "browse"),
    closeBrowser: async () => {},
    answer: async () => {},
    cancel: async () => {},
    fault: (error) => error,
    ...overrides,
  });
}

// Rule: 较早的调用回包不能覆盖已推送的新快照，浏览也不能覆盖上传结果。
test("事件先于调用回包时保留新版本，关闭浏览后仍能重试原上传", async () => {
  const operations = session();
  const upload = snapshot("upload-1", "upload", {
    revision: 5, state: "completed", files: [{ id: "failed-file", state: "failed" }],
    cleanup: [{ endpoint: "host-1", path: "/upload/residue.part" }],
  });
  operations.accept(upload);
  await operations.run(async () => snapshot("upload-1", "upload", { revision: 2 }));
  operations.openBrowser(server, null);
  await Promise.resolve();
  operations.accept(snapshot("browser-1", "browse", { revision: 4, state: "browsing" }));
  operations.accept(snapshot("browser-1", "browse", { revision: 2 }));
  assert.equal(operations.snapshot.state, "browsing");
  assert.equal(operations.busy, true);
  await operations.dismissBrowser();
  assert.equal(operations.snapshot.operationId, upload.operationId);
  assert.equal(operations.snapshot.revision, upload.revision);
  assert.deepEqual(operations.snapshot.files.slice(0, 1), upload.files);
  assert.deepEqual(operations.snapshot.cleanup, upload.cleanup);
  assert.equal(operations.busy, false);
});

test("打开期间的并发关闭等待会话建立，远端确认关闭后才交付选择", async () => {
  const opening = deferred(), closing = deferred();
  const closedIds = [], selected = [];
  const operations = session({
    openBrowser: () => opening.promise,
    closeBrowser: (id) => { closedIds.push(id); return closing.promise; },
  });
  operations.openBrowser(server, null);
  const dismiss = operations.dismissBrowser(() => selected.push("/chosen"));
  const dispose = operations.releaseBrowser();
  assert.deepEqual(closedIds, []);
  assert.deepEqual(selected, []);
  opening.resolve(snapshot("late-browser", "browse"));
  await Promise.resolve();
  assert.deepEqual(closedIds, ["late-browser"]);
  assert.deepEqual(selected, []);
  closing.resolve();
  await Promise.all([dismiss, dispose]);
  assert.deepEqual(closedIds, ["late-browser"]);
  assert.deepEqual(selected, ["/chosen"]);
  assert.equal(operations.getState().browserRequest, null);
});

test("打开失败不制造待关闭连接，用户仍能退出错误界面", async () => {
  const opening = deferred();
  const error = { code: "AUTH_FAILED", message: "认证失败" };
  const closedIds = [];
  const operations = session({
    openBrowser: () => opening.promise,
    closeBrowser: async (id) => { closedIds.push(id); },
  });
  operations.openBrowser(server, null);
  opening.reject(error);
  await Promise.resolve();
  assert.equal(operations.getState().browserRequest.error, error);
  await operations.dismissBrowser();
  assert.deepEqual(closedIds, []);
  assert.equal(operations.busy, false);
});

test("关闭真实失败保持界面和选择未交付，显式重试可以重新释放连接", async () => {
  const error = { code: "CLOSE_FAILED", message: "关闭失败" };
  let fail = true;
  const selected = [];
  const operations = session({
    closeBrowser: async () => { if (fail) throw error; },
  });
  operations.openBrowser(server, null);
  await assert.rejects(operations.dismissBrowser(() => selected.push("/chosen")),
    (actual) => actual === error);
  assert.equal(operations.busy, true);
  assert.deepEqual(selected, []);
  fail = false;
  await operations.dismissBrowser(() => selected.push("/chosen"));
  assert.deepEqual(selected, ["/chosen"]);
  assert.equal(operations.busy, false);
});

test("已被后端关闭视为释放成功，不吞掉其他关闭错误", async () => {
  const operations = session({
    closeBrowser: async () => { throw { code: "BROWSER_CLOSED", message: "已关闭" }; },
  });
  operations.openBrowser(server, null);
  await operations.dismissBrowser();
  assert.equal(operations.getState().browserRequest, null);
});

test("挑战和取消只发给当前可见任务，新挑战不复用旧秘密", async () => {
  const answers = [], cancelled = [];
  const operations = session({
    answer: async (s, decision, secret) => answers.push([s.operationId, s.challenge.id, decision, secret]),
    cancel: async (id) => cancelled.push(id),
  });
  operations.accept(snapshot("upload-1", "upload", {
    challenge: { id: "upload-secret", kind: "secret_input" },
  }));
  operations.setSecretInput("upload-password");
  operations.openBrowser(server, null);
  await Promise.resolve();
  operations.accept(snapshot("browser-1", "browse", {
    revision: 2, challenge: { id: "browser-secret", kind: "secret_input" },
  }));
  assert.equal(operations.getState().secretInput, "");
  operations.setSecretInput("browser-password");
  await operations.answer("submit");
  await operations.cancel();
  await operations.dismissBrowser();
  await operations.cancel();
  assert.deepEqual(answers, [["browser-1", "browser-secret", "submit", "browser-password"]]);
  assert.deepEqual(cancelled, ["browser-1", "upload-1"]);
  assert.equal(operations.getState().secretInput, "");
});

test("只有管理入口在关闭浏览时保留浏览错误，发送入口保留上传结果", async () => {
  for (const preserveError of [false, true]) {
    const operations = session();
    const upload = snapshot("upload-1", "upload", { state: "completed" });
    const failedBrowser = snapshot("browser-1", "browse", {
      revision: 2, state: "failed", error: { code: "AUTH_FAILED", message: "认证失败" },
    });
    operations.accept(upload);
    operations.openBrowser(server, null, { preserveError });
    await Promise.resolve();
    operations.accept(failedBrowser);
    await operations.dismissBrowser();
    const expected = preserveError ? failedBrowser : upload;
    assert.equal(operations.snapshot.operationId, expected.operationId);
    assert.equal(operations.snapshot.state, expected.state);
    assert.deepEqual(operations.snapshot.error, expected.error);
  }
});
